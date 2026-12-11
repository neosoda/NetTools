package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nettools/internal/audit"
	"nettools/internal/backup"
	"nettools/internal/db"
	"nettools/internal/db/models"
	"nettools/internal/diff"
	"nettools/internal/enginelock"
	"nettools/internal/logger"
	"nettools/internal/playbook"
	"nettools/internal/scheduler"
	"nettools/internal/secret"
	"nettools/internal/snmp"
	"nettools/internal/ssh"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
)

// App is the main Wails application struct
type App struct {
	ctx         context.Context
	dataDir     string
	secretMgr   *secret.Manager
	backupMgr   *backup.Manager
	auditEngine *audit.Engine
	sched       *scheduler.Scheduler

	mu          sync.Mutex
	scanCancel  context.CancelFunc // cancel running scan
	taskCancels map[string]context.CancelFunc // named task cancellations
	lastScanIDs []string           // device IDs from last scan

	hostKeyPolicy atomic.Value // string: tofu|strict|off

	mode       string             // desktop|headless|service
	startedAt  time.Time          // engine start
	engineLock *enginelock.Lock   // exclusive use of the data directory
	cancelRun  context.CancelFunc // stops background maintenance
	remote     *remoteEngine      // desktop connected to another engine

	gui    bool                        // Wails runtime available (false in headless mode)
	events func(name string, data any) // API event sink (SSE, job progress)
	apiRt  *apiRuntime                 // REST/MCP API server
}

func NewApp() *App {
	return &App{
		taskCancels: make(map[string]context.CancelFunc),
	}
}

// defaultDataDir returns %APPDATA%\NetTools (or ~/NetTools elsewhere).
func defaultDataDir() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		home, _ := os.UserHomeDir()
		appData = home
	}
	return filepath.Join(appData, "NetTools")
}

// startup is called at application start
func (a *App) startup(ctx context.Context) {
	a.gui = true
	a.ctx = ctx
	dataDir := defaultDataDir()
	// An engine (service, headless) already uses this data, or the interface
	// was configured to use a remote engine: connect to it instead of
	// starting a second engine.
	if a.startRemoteIfNeeded(ctx, dataDir) {
		return
	}
	if err := a.initCore(ctx, dataDir); err != nil {
		var busy *enginelock.BusyError
		if errors.As(err, &busy) {
			a.startRemote(ctx, dataDir, busy.Holder)
			return
		}
		runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
			Type:    runtime.ErrorDialog,
			Title:   "Database Error",
			Message: "Failed to initialize database: " + err.Error(),
		})
		runtime.Quit(ctx)
		return
	}
	a.autoStartAPI()
}

// initCore initializes the business engine shared by the desktop interface,
// the REST/MCP API and the headless service.
func (a *App) initCore(ctx context.Context, dataDir string) error {
	a.ctx = ctx
	a.dataDir = dataDir
	if err := a.acquireEngine(dataDir); err != nil {
		return err
	}

	// Initialize logger
	logDir := filepath.Join(a.dataDir, "logs")
	if err := logger.Init(logDir); err != nil {
		fmt.Println("logger init error:", err)
	}

	// Initialize database
	if err := db.Init(a.dataDir); err != nil {
		logger.Error("database init failed", err)
		a.engineLock.Release()
		a.engineLock = nil
		return err
	}

	// Initialize services
	a.secretMgr = secret.New()
	a.rewrapSecrets()

	// Backup dir: user Downloads folder by default, overridden by settings
	backupDir := filepath.Join(a.dataDir, "backups") // fallback (and service default)
	if homeDir, err := os.UserHomeDir(); err == nil && a.mode != modeService {
		backupDir = filepath.Join(homeDir, "Downloads", "NetTools_Backups")
	}
	// Load saved settings and apply custom backup dir if configured
	var saved AppSettings
	settingsPath := filepath.Join(a.dataDir, "settings.json")
	if data, err := os.ReadFile(settingsPath); err == nil {
		if json.Unmarshal(data, &saved) == nil && saved.BackupDir != "" {
			backupDir = saved.BackupDir
		}
	}
	a.backupMgr = backup.New(backupDir)
	a.auditEngine = audit.New()
	a.installHostKeyVerifier()

	// Initialize scheduler
	a.sched = scheduler.Init(func(ctx context.Context, jobType string, payload map[string]interface{}) error {
		return a.runScheduledJob(ctx, jobType, payload)
	})
	a.sched.Start(ctx)

	// Persistent inventory is the default. The legacy ephemeral behavior remains
	// an explicit, opt-in setting for environments that require it.
	if saved.EphemeralInventory && db.Ready() {
		if err := db.DB.Where("1 = 1").Delete(&models.Device{}).Error; err != nil {
			logger.Error("failed to reset ephemeral inventory on startup", err)
		} else {
			logger.Info("Inventaire réinitialisé (mode éphémère activé)")
		}
	}

	// Clean old logs based on retention setting
	a.cleanOldLogs()

	a.initAPI()
	logger.Info("NetTools démarré")
	return nil
}

// cleanOldLogs removes audit log DB entries and log files older than retention days
func (a *App) cleanOldLogs() {
	settings, err := a.GetSettings()
	if err != nil || settings.LogRetentionDays <= 0 {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -settings.LogRetentionDays)
	if db.DB == nil {
		return
	}
	result := db.DB.Where("created_at < ?", cutoff).Delete(&models.AuditLog{})
	if result.RowsAffected > 0 {
		logger.Info(fmt.Sprintf("nettoyage: %d anciens logs DB supprimés (rétention %d jours)", result.RowsAffected, settings.LogRetentionDays))
	}
	// Clean log files on disk
	logDir := filepath.Join(a.dataDir, "logs")
	logger.CleanOldFiles(logDir, settings.LogRetentionDays)
}

func (a *App) shutdown(ctx context.Context) {
	a.stopEngine(20 * time.Second)
}

// ─────────────────────────────────────────────
// STOP ALL TASKS
// ─────────────────────────────────────────────

// wailsEmit is the Wails runtime emitter (replaceable in tests).
var wailsEmit = runtime.EventsEmit

func (a *App) emitEvent(eventName string, optionalData ...interface{}) {
	if a.events != nil {
		var data any
		if len(optionalData) > 0 {
			data = optionalData[0]
		}
		a.events(eventName, data)
	}
	// The Wails runtime aborts the process when called without a GUI context.
	if a.ctx == nil || !a.gui {
		return
	}
	defer func() {
		_ = recover()
	}()
	wailsEmit(a.ctx, eventName, optionalData...)
}

func (a *App) registerTaskCancel(taskType string, cancel context.CancelFunc) func() {
	a.mu.Lock()
	if a.taskCancels == nil {
		a.taskCancels = make(map[string]context.CancelFunc)
	}
	if existing, ok := a.taskCancels[taskType]; ok && existing != nil {
		existing()
	}
	a.taskCancels[taskType] = cancel
	a.mu.Unlock()

	return func() {
		a.mu.Lock()
		if cur, ok := a.taskCancels[taskType]; ok && cur != nil {
			delete(a.taskCancels, taskType)
		}
		a.mu.Unlock()
	}
}

// CancelTask cancels a specific running task by name ("playbook", "backup", "scan")
func (a *App) CancelTask(taskType string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	canceled := false
	if a.taskCancels != nil {
		if cancel, ok := a.taskCancels[taskType]; ok && cancel != nil {
			cancel()
			delete(a.taskCancels, taskType)
			canceled = true
		}
	}
	if taskType == "scan" && a.scanCancel != nil {
		a.scanCancel()
		a.scanCancel = nil
		canceled = true
	}

	if canceled {
		a.emitEvent("task:cancelled", map[string]interface{}{"task": taskType, "message": "Arrêt demandé…"})
		logger.Info(fmt.Sprintf("Tâche '%s' interrompue par l'utilisateur", taskType))
	}
	return canceled
}

// CancelPlaybook cancels the active playbook run
func (a *App) CancelPlaybook() bool {
	return a.CancelTask("playbook")
}

// CancelBackup cancels active backup operations
func (a *App) CancelBackup() bool {
	return a.CancelTask("backup")
}

// CancelScan cancels active SNMP scan
func (a *App) CancelScan() bool {
	return a.CancelTask("scan")
}

// StopAllTasks cancels any running scan, playbook, backup or background task
func (a *App) StopAllTasks() string {
	a.mu.Lock()
	defer a.mu.Unlock()

	hadTasks := false
	if a.taskCancels != nil {
		for name, cancel := range a.taskCancels {
			if cancel != nil {
				cancel()
				hadTasks = true
			}
			delete(a.taskCancels, name)
		}
	}
	if a.scanCancel != nil {
		a.scanCancel()
		a.scanCancel = nil
		hadTasks = true
	}

	if hadTasks {
		a.emitEvent("tasks:stopped", map[string]interface{}{"message": "Toutes les tâches ont été arrêtées"})
		logger.Info("Toutes les tâches ont été arrêtées par l'utilisateur")
		return "stopped"
	}
	return "nothing_running"
}

// ─────────────────────────────────────────────
// DEVICE GROUPS
// ─────────────────────────────────────────────

func (a *App) GetDeviceGroups() ([]models.DeviceGroup, error) {
	if !db.Ready() {
		return []models.DeviceGroup{}, nil
	}
	var groups []models.DeviceGroup
	err := db.DB.Order("name ASC").Find(&groups).Error
	return groups, err
}

func (a *App) SaveDeviceGroup(group models.DeviceGroup) (*models.DeviceGroup, error) {
	if !db.Ready() {
		return nil, fmt.Errorf("database not ready")
	}
	name := strings.TrimSpace(group.Name)
	if name == "" {
		return nil, fmt.Errorf("le nom du groupe ne peut pas être vide")
	}
	group.Name = name

	if group.ID == "" {
		var existing models.DeviceGroup
		if err := db.DB.Where("LOWER(name) = LOWER(?)", name).First(&existing).Error; err == nil {
			return nil, fmt.Errorf("un groupe avec le nom '%s' existe déjà", name)
		}
		group.ID = uuid.NewString()
		if err := db.DB.Create(&group).Error; err != nil {
			return nil, err
		}
		logger.AuditAction(a.ctx, "group_created", "device_group", group.ID, group.Name, "success", 0)
	} else {
		var existing models.DeviceGroup
		if err := db.DB.First(&existing, "id = ?", group.ID).Error; err != nil {
			return nil, fmt.Errorf("groupe introuvable: %w", err)
		}
		var duplicate models.DeviceGroup
		if err := db.DB.Where("LOWER(name) = LOWER(?) AND id != ?", name, group.ID).First(&duplicate).Error; err == nil {
			return nil, fmt.Errorf("un autre groupe avec le nom '%s' existe déjà", name)
		}
		existing.Name = name
		existing.Description = group.Description
		if err := db.DB.Save(&existing).Error; err != nil {
			return nil, err
		}
		_ = db.DB.Model(&models.Device{}).Where("group_id = ?", group.ID).Update("group_name", name).Error
		group = existing
		logger.AuditAction(a.ctx, "group_updated", "device_group", group.ID, group.Name, "success", 0)
	}
	return &group, nil
}

func (a *App) DeleteDeviceGroup(id string) error {
	if !db.Ready() {
		return fmt.Errorf("database not ready")
	}
	// When a group is deleted, unassign affected devices to "Non classés"
	if err := db.DB.Model(&models.Device{}).Where("group_id = ?", id).Updates(map[string]interface{}{
		"group_id":   "",
		"group_name": "",
	}).Error; err != nil {
		return err
	}
	err := db.DB.Delete(&models.DeviceGroup{}, "id = ?", id).Error
	if err == nil {
		logger.AuditAction(a.ctx, "group_deleted", "device_group", id, "", "success", 0)
	}
	return err
}

func (a *App) AssignDevicesToGroup(deviceIDs []string, groupID string) error {
	if !db.Ready() {
		return fmt.Errorf("database not ready")
	}
	if len(deviceIDs) == 0 {
		return nil
	}
	groupID = strings.TrimSpace(groupID)
	groupName := ""
	if groupID != "" && groupID != "none" && groupID != "unassigned" {
		var g models.DeviceGroup
		if err := db.DB.First(&g, "id = ?", groupID).Error; err != nil {
			return fmt.Errorf("groupe introuvable: %w", err)
		}
		groupID = g.ID
		groupName = g.Name
	} else {
		groupID = ""
		groupName = ""
	}

	err := db.DB.Model(&models.Device{}).Where("id IN ?", deviceIDs).Updates(map[string]interface{}{
		"group_id":   groupID,
		"group_name": groupName,
	}).Error
	if err == nil {
		logger.AuditAction(a.ctx, "devices_assigned_to_group", "device_group", groupID, fmt.Sprintf("%d devices", len(deviceIDs)), "success", 0)
	}
	return err
}

// ─────────────────────────────────────────────
// DEVICES
// ─────────────────────────────────────────────

func (a *App) GetDevices() ([]models.Device, error) {
	if !db.Ready() {
		return []models.Device{}, nil
	}
	var devices []models.Device
	err := db.DB.Order("hostname, ip").Find(&devices).Error
	return devices, err
}

func (a *App) GetDevice(id string) (*models.Device, error) {
	var device models.Device
	err := db.DB.First(&device, "id = ?", id).Error
	return &device, err
}

func (a *App) SaveDevice(device models.Device) (*models.Device, error) {
	if device.ID == "" {
		device.ID = uuid.NewString()
		var existing models.Device
		if err := db.DB.Where("ip = ?", device.IP).First(&existing).Error; err == nil {
			return nil, fmt.Errorf("un équipement avec l'adresse %s existe déjà", device.IP)
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		if err := db.DB.Create(&device).Error; err != nil {
			return nil, err
		}
		logger.AuditAction(a.ctx, "device_created", "device", device.ID, device.IP, "success", 0)
	} else {
		if err := db.DB.Save(&device).Error; err != nil {
			return nil, err
		}
		logger.AuditAction(a.ctx, "device_updated", "device", device.ID, device.IP, "success", 0)
	}
	return &device, nil
}

func (a *App) DeleteDevice(id string) error {
	err := db.DB.Delete(&models.Device{}, "id = ?", id).Error
	if err == nil {
		logger.AuditAction(a.ctx, "device_deleted", "device", id, "", "success", 0)
	}
	return err
}

// ClearInventory removes all devices from the inventory
func (a *App) ClearInventory() error {
	if err := db.DB.Where("1 = 1").Delete(&models.Device{}).Error; err != nil {
		return err
	}
	logger.AuditAction(a.ctx, "clear_inventory", "device", "all", "", "success", 0)
	return nil
}

// inventoryExportDevices returns the selected devices, or the entire inventory
// when no device IDs are supplied.
func inventoryExportDevices(database *gorm.DB, deviceIDs []string) ([]models.Device, error) {
	devices := make([]models.Device, 0)
	query := database.Order("hostname, ip")
	if len(deviceIDs) > 0 {
		query = query.Where("id IN ?", deviceIDs)
	}
	err := query.Find(&devices).Error
	return devices, err
}

// ExportInventory opens a save dialog and writes the selected inventory in the
// requested format: "json", "csv" or "xlsx". An empty selection exports all.
func (a *App) ExportInventory(format string, deviceIDs []string) error {
	if a.remote != nil {
		_, err := a.remoteFile(http.MethodGet, "/api/v1/inventory/export", idsQuery(format, deviceIDs), nil, "Exporter l'inventaire", "", "*.*")
		return err
	}
	devices, err := inventoryExportDevices(db.DB, deviceIDs)
	if err != nil {
		return err
	}
	if len(deviceIDs) > 0 && len(devices) == 0 {
		return errors.New("aucun équipement sélectionné disponible pour l'export")
	}

	switch strings.ToLower(format) {
	case "csv":
		return a.exportDevicesCSV(devices, "inventaire", "Exporter l'inventaire en CSV")
	case "xlsx":
		return a.exportDevicesXLSX(devices, "inventaire", "Exporter l'inventaire en Excel")
	default:
		return a.exportDevicesJSON(devices, "inventaire", "Exporter l'inventaire en JSON")
	}
}

func (a *App) exportDevicesJSON(devices []models.Device, baseName, title string) error {
	data, err := json.MarshalIndent(devices, "", "  ")
	if err != nil {
		return err
	}
	savePath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           title,
		DefaultFilename: baseName + ".json",
		Filters:         []runtime.FileFilter{{DisplayName: "JSON (*.json)", Pattern: "*.json"}},
	})
	if err != nil || savePath == "" {
		return nil
	}
	return os.WriteFile(savePath, data, 0644)
}

func (a *App) exportDevicesCSV(devices []models.Device, baseName, title string) error {
	savePath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           title,
		DefaultFilename: baseName + ".csv",
		Filters:         []runtime.FileFilter{{DisplayName: "CSV (*.csv)", Pattern: "*.csv"}},
	})
	if err != nil || savePath == "" {
		return nil
	}
	return writeDevicesCSV(savePath, devices)
}

// writeDevicesCSV writes the inventory CSV export.
func writeDevicesCSV(destPath string, devices []models.Device) error {
	f, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	headers := []string{"IP", "Hostname", "Adresse MAC", "Fabricant", "Modèle", "Version OS", "Uptime (s)", "Location", "Contact", "Numéro de série", "Tags", "SNMP", "Port SNMP", "Port SSH", "Groupe", "Vu le", "État connectivité", "Créé le", "Modifié le"}
	if err := w.Write(headers); err != nil {
		return err
	}
	for _, d := range devices {
		lastSeen := ""
		if d.LastSeenAt != nil {
			lastSeen = d.LastSeenAt.Format("02/01/2006 15:04")
		}
		record := []string{
			d.IP, d.Hostname, d.MACAddress, d.Vendor, d.Model, d.OSVersion,
			strconv.FormatInt(d.UptimeSeconds, 10), d.Location, d.Contact, d.SerialNumber,
			d.Tags, d.SNMPVersion, strconv.Itoa(d.SNMPPort), strconv.Itoa(d.SSHPort),
			d.GroupName, lastSeen, d.ConnectivityStatus,
			d.CreatedAt.Format("02/01/2006 15:04"), d.UpdatedAt.Format("02/01/2006 15:04"),
		}
		if err := w.Write(record); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) exportDevicesXLSX(devices []models.Device, baseName, title string) error {
	savePath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           title,
		DefaultFilename: baseName + ".xlsx",
		Filters:         []runtime.FileFilter{{DisplayName: "Fichier Excel (*.xlsx)", Pattern: "*.xlsx"}},
	})
	if err != nil || savePath == "" {
		return nil
	}
	return writeDevicesXLSX(savePath, devices)
}

// writeDevicesXLSX writes a styled Excel workbook from a device list.
func writeDevicesXLSX(destPath string, devices []models.Device) error {
	f := excelize.NewFile()
	defer f.Close()

	sheet := "Équipements"
	f.SetSheetName("Sheet1", sheet)

	headerStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF", Size: 11},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"1E3A5F"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
		Border:    []excelize.Border{{Type: "bottom", Color: "4472C4", Style: 2}},
	})
	evenStyle, _ := f.NewStyle(&excelize.Style{
		Fill:   excelize.Fill{Type: "pattern", Color: []string{"EBF0FA"}, Pattern: 1},
		Font:   &excelize.Font{Size: 10},
		Border: []excelize.Border{{Type: "left", Color: "D0D8EC", Style: 1}, {Type: "right", Color: "D0D8EC", Style: 1}},
	})
	oddStyle, _ := f.NewStyle(&excelize.Style{
		Fill:   excelize.Fill{Type: "pattern", Color: []string{"FFFFFF"}, Pattern: 1},
		Font:   &excelize.Font{Size: 10},
		Border: []excelize.Border{{Type: "left", Color: "D0D8EC", Style: 1}, {Type: "right", Color: "D0D8EC", Style: 1}},
	})
	ipStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "1F4E79", Size: 10, Family: "Courier New"},
		Alignment: &excelize.Alignment{Horizontal: "left"},
	})

	headers := []string{"#", "Adresse IP", "Hostname", "Adresse MAC", "Fabricant", "Modèle", "Version OS", "Uptime", "Location", "Contact", "Numéro de série", "Tags", "Groupe", "Vu le", "État"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		f.SetCellValue(sheet, cell, h)
		f.SetCellStyle(sheet, cell, cell, headerStyle)
	}

	colWidths := []float64{5, 16, 22, 20, 14, 18, 18, 12, 22, 18, 20, 16, 16, 18, 14}
	for i := range colWidths {
		col, _ := excelize.ColumnNumberToName(i + 1)
		f.SetColWidth(sheet, col, col, colWidths[i])
	}
	f.SetRowHeight(sheet, 1, 22)

	for i, d := range devices {
		row := i + 2
		style := oddStyle
		if i%2 == 0 {
			style = evenStyle
		}
		uptime := ""
		if d.UptimeSeconds > 0 {
			days := d.UptimeSeconds / 86400
			hours := (d.UptimeSeconds % 86400) / 3600
			minutes := (d.UptimeSeconds % 3600) / 60
			if days > 0 {
				uptime = fmt.Sprintf("%dj %dh%02dm", days, hours, minutes)
			} else {
				uptime = fmt.Sprintf("%dh%02dm", hours, minutes)
			}
		}
		lastSeen := ""
		if d.LastSeenAt != nil {
			lastSeen = d.LastSeenAt.Format("02/01/2006 15:04")
		}
		values := []interface{}{
			i + 1, d.IP, d.Hostname, d.MACAddress, d.Vendor, d.Model, d.OSVersion,
			uptime, d.Location, d.Contact, d.SerialNumber, d.Tags, d.GroupName, lastSeen, d.ConnectivityStatus,
		}
		for j, v := range values {
			cell, _ := excelize.CoordinatesToCellName(j+1, row)
			f.SetCellValue(sheet, cell, v)
			if j == 1 {
				f.SetCellStyle(sheet, cell, cell, ipStyle)
			} else {
				f.SetCellStyle(sheet, cell, cell, style)
			}
		}
		f.SetRowHeight(sheet, row, 18)
	}

	f.SetPanes(sheet, &excelize.Panes{
		Freeze: true, Split: false, XSplit: 0, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft",
	})
	f.SetActiveSheet(0)

	if err := f.SaveAs(destPath); err != nil {
		return fmt.Errorf("save excel: %w", err)
	}
	return nil
}

// ImportInventoryJSON opens an open dialog and merges JSON devices into the inventory.
func (a *App) ImportInventoryJSON() (int, error) {
	if a.remote != nil {
		return a.remoteImportInventory()
	}
	openPath, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Importer un inventaire",
		Filters: []runtime.FileFilter{{DisplayName: "JSON", Pattern: "*.json"}},
	})
	if err != nil || openPath == "" {
		return 0, nil
	}
	data, err := os.ReadFile(openPath)
	if err != nil {
		return 0, fmt.Errorf("lecture du fichier: %w", err)
	}
	var devices []models.Device
	if err := json.Unmarshal(data, &devices); err != nil {
		return 0, fmt.Errorf("format JSON invalide: %w", err)
	}
	imported, err := mergeImportedDevices(db.DB, devices)
	if err != nil {
		return 0, err
	}
	logger.AuditAction(a.ctx, "inventory_imported", "device", "all", openPath, "success", 0)
	return imported, nil
}

func mergeImportedDevices(database *gorm.DB, devices []models.Device) (int, error) {
	imported := 0
	seenIPs := make(map[string]struct{}, len(devices))

	err := database.Transaction(func(tx *gorm.DB) error {
		for _, importedDevice := range devices {
			importedDevice.IP = strings.TrimSpace(importedDevice.IP)
			if importedDevice.IP == "" {
				continue
			}
			if _, alreadyHandled := seenIPs[importedDevice.IP]; alreadyHandled {
				continue
			}
			seenIPs[importedDevice.IP] = struct{}{}

			// Ensure group exists if specified
			gName := strings.TrimSpace(importedDevice.GroupName)
			if gName != "" {
				var g models.DeviceGroup
				if err := tx.Where("LOWER(name) = LOWER(?)", gName).First(&g).Error; err != nil {
					newGID := importedDevice.GroupID
					if newGID == "" {
						newGID = uuid.NewString()
					}
					var existingByID models.DeviceGroup
					if tx.First(&existingByID, "id = ?", newGID).Error == nil {
						newGID = uuid.NewString()
					}
					g = models.DeviceGroup{ID: newGID, Name: gName}
					_ = tx.Create(&g).Error
				}
				importedDevice.GroupID = g.ID
				importedDevice.GroupName = g.Name
			}

			var existing models.Device
			err := tx.Where("ip = ?", importedDevice.IP).First(&existing).Error
			switch {
			case err == nil:
				merged := mergeImportedDevice(existing, importedDevice)
				if err := tx.Save(&merged).Error; err != nil {
					return err
				}
			case errors.Is(err, gorm.ErrRecordNotFound):
				if importedDevice.ID == "" {
					importedDevice.ID = uuid.NewString()
				} else {
					var idOwner models.Device
					if idErr := tx.First(&idOwner, "id = ?", importedDevice.ID).Error; idErr == nil {
						importedDevice.ID = uuid.NewString()
					} else if !errors.Is(idErr, gorm.ErrRecordNotFound) {
						return idErr
					}
				}
				if err := tx.Create(&importedDevice).Error; err != nil {
					return err
				}
			default:
				return err
			}
			imported++
		}
		return nil
	})

	return imported, err
}

func mergeImportedDevice(existing, imported models.Device) models.Device {
	if imported.Hostname != "" {
		existing.Hostname = imported.Hostname
	}
	if imported.Vendor != "" {
		existing.Vendor = imported.Vendor
	}
	if imported.Model != "" {
		existing.Model = imported.Model
	}
	if imported.OSVersion != "" {
		existing.OSVersion = imported.OSVersion
	}
	if imported.Location != "" {
		existing.Location = imported.Location
	}
	if imported.UptimeSeconds != 0 {
		existing.UptimeSeconds = imported.UptimeSeconds
	}
	if imported.MACAddress != "" {
		existing.MACAddress = imported.MACAddress
	}
	if imported.SerialNumber != "" {
		existing.SerialNumber = imported.SerialNumber
	}
	if imported.Tags != "" {
		existing.Tags = imported.Tags
	}
	if imported.SNMPVersion != "" {
		existing.SNMPVersion = imported.SNMPVersion
	}
	if imported.SNMPPort != 0 {
		existing.SNMPPort = imported.SNMPPort
	}
	if imported.SSHPort != 0 {
		existing.SSHPort = imported.SSHPort
	}
	if imported.CredentialID != "" {
		existing.CredentialID = imported.CredentialID
	}
	if imported.Description != "" {
		existing.Description = imported.Description
	}
	if imported.LastSeenAt != nil {
		existing.LastSeenAt = imported.LastSeenAt
	}
	if imported.LastConnectivityCheckAt != nil {
		existing.LastConnectivityCheckAt = imported.LastConnectivityCheckAt
	}
	if imported.ConnectivityStatus != "" {
		existing.ConnectivityStatus = imported.ConnectivityStatus
	}
	if imported.GroupID != "" {
		existing.GroupID = imported.GroupID
	}
	if imported.GroupName != "" {
		existing.GroupName = imported.GroupName
	}
	return existing
}

func mergeDiscoveredDevice(existing, discovered models.Device) models.Device {
	if discovered.Hostname != "" {
		existing.Hostname = discovered.Hostname
	}
	if discovered.Vendor != "" {
		existing.Vendor = discovered.Vendor
	}
	if discovered.Model != "" {
		existing.Model = discovered.Model
	}
	if discovered.OSVersion != "" {
		existing.OSVersion = discovered.OSVersion
	}
	if discovered.Description != "" {
		existing.Description = discovered.Description
	}
	if discovered.Location != "" {
		existing.Location = discovered.Location
	}
	if discovered.Contact != "" {
		existing.Contact = discovered.Contact
	}
	if discovered.MACAddress != "" {
		existing.MACAddress = discovered.MACAddress
	}
	if discovered.UptimeSeconds != 0 {
		existing.UptimeSeconds = discovered.UptimeSeconds
	}
	existing.LastSeenAt = discovered.LastSeenAt
	return existing
}

func (a *App) recordConnectivityCheck(deviceID, status string) {
	now := time.Now()
	if err := db.DB.Model(&models.Device{}).Where("id = ?", deviceID).Updates(map[string]interface{}{
		"last_connectivity_check_at": now,
		"connectivity_status":        status,
	}).Error; err != nil {
		logger.Error("failed to record device connectivity", err)
	}
}

// GetDevicesByIPs returns devices matching a list of IP addresses
func (a *App) GetDevicesByIPs(ips []string) []models.Device {
	if len(ips) == 0 {
		return []models.Device{}
	}
	var devices []models.Device
	db.DB.Where("ip IN ?", ips).Order("hostname, ip").Find(&devices)
	return devices
}

// TestDeviceConnection tests SSH connectivity to a device
func (a *App) TestDeviceConnection(deviceID string) map[string]interface{} {
	return a.testDeviceConnection(a.ctx, deviceID)
}

func (a *App) testDeviceConnection(parent context.Context, deviceID string) map[string]interface{} {
	var device models.Device
	if err := db.DB.First(&device, "id = ?", deviceID).Error; err != nil {
		return map[string]interface{}{"success": false, "error": err.Error()}
	}

	username, password, _, err := a.getCredentials(device.CredentialID)
	if err != nil {
		return map[string]interface{}{"success": false, "error": "credentials not found: " + err.Error()}
	}

	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()

	sess, err := ssh.Connect(ctx, ssh.ConnectParams{
		Host:     device.IP,
		Port:     device.SSHPort,
		Username: username,
		Password: password,
		Vendor:   device.Vendor,
		Timeout:  10 * time.Second,
	})
	if err != nil {
		a.recordConnectivityCheck(device.ID, "unreachable")
		return map[string]interface{}{"success": false, "error": err.Error()}
	}
	sess.Close()
	a.recordConnectivityCheck(device.ID, "reachable")
	return map[string]interface{}{"success": true}
}

// ─────────────────────────────────────────────
// CREDENTIALS
// ─────────────────────────────────────────────

func (a *App) GetCredentials() ([]models.CredentialView, error) {
	if !db.Ready() {
		return []models.CredentialView{}, nil
	}
	var creds []models.Credential
	if err := db.DB.Find(&creds).Error; err != nil {
		return nil, err
	}
	views := make([]models.CredentialView, 0, len(creds))
	for _, c := range creds {
		views = append(views, models.CredentialView{
			ID:               c.ID,
			Name:             c.Name,
			Username:         c.Username,
			HasPassword:      len(c.PasswordEnc) > 0,
			HasPrivateKey:    len(c.PrivateKeyEnc) > 0,
			HasSNMPCommunity: len(c.SNMPCommunityEnc) > 0,
			SNMPVersion:      c.SNMPVersion,
			SNMPAuthProtocol: c.SNMPAuthProtocol,
			SNMPPrivProtocol: c.SNMPPrivProtocol,
			SNMPUsername:     c.SNMPUsername,
			CreatedAt:        c.CreatedAt,
		})
	}
	return views, nil
}

// CredentialInput is the input type for creating/updating credentials
type CredentialInput struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Username         string `json:"username"`
	Password         string `json:"password"`
	PrivateKey       string `json:"private_key"`
	SNMPCommunity    string `json:"snmp_community"`
	SNMPAuthKey      string `json:"snmp_auth_key"`
	SNMPPrivKey      string `json:"snmp_priv_key"`
	SNMPVersion      string `json:"snmp_version"`
	SNMPAuthProtocol string `json:"snmp_auth_protocol"`
	SNMPPrivProtocol string `json:"snmp_priv_protocol"`
	SNMPUsername     string `json:"snmp_username"`
}

func (a *App) SaveCredential(input CredentialInput) (*models.CredentialView, error) {
	var (
		cred     models.Credential
		isUpdate bool
	)

	if input.ID != "" {
		err := db.DB.First(&cred, "id = ?", input.ID).Error
		if err == nil {
			isUpdate = true
		} else if err == gorm.ErrRecordNotFound {
			cred.ID = input.ID
		} else {
			return nil, err
		}
	}
	if cred.ID == "" {
		cred.ID = uuid.NewString()
	}

	cred.Name = input.Name
	cred.Username = input.Username
	cred.SNMPVersion = input.SNMPVersion
	cred.SNMPAuthProtocol = input.SNMPAuthProtocol
	cred.SNMPPrivProtocol = input.SNMPPrivProtocol
	cred.SNMPUsername = input.SNMPUsername

	var err error
	if input.Password != "" {
		cred.PasswordEnc, err = a.secretMgr.Encrypt(input.Password)
		if err != nil {
			return nil, fmt.Errorf("encrypt password: %w", err)
		}
	}
	if input.PrivateKey != "" {
		cred.PrivateKeyEnc, err = a.secretMgr.Encrypt(input.PrivateKey)
		if err != nil {
			return nil, fmt.Errorf("encrypt private key: %w", err)
		}
	}
	if input.SNMPCommunity != "" {
		cred.SNMPCommunityEnc, err = a.secretMgr.Encrypt(input.SNMPCommunity)
		if err != nil {
			return nil, fmt.Errorf("encrypt snmp community: %w", err)
		}
	}
	if input.SNMPAuthKey != "" {
		cred.SNMPAuthEnc, err = a.secretMgr.Encrypt(input.SNMPAuthKey)
		if err != nil {
			return nil, fmt.Errorf("encrypt snmp auth key: %w", err)
		}
	}
	if input.SNMPPrivKey != "" {
		cred.SNMPPrivEnc, err = a.secretMgr.Encrypt(input.SNMPPrivKey)
		if err != nil {
			return nil, fmt.Errorf("encrypt snmp priv key: %w", err)
		}
	}

	if strings.EqualFold(strings.TrimSpace(cred.SNMPVersion), "v3") {
		v3params := snmp.ScanParams{
			Version:   "v3",
			Username:  cred.SNMPUsername,
			AuthProto: cred.SNMPAuthProtocol,
			PrivProto: cred.SNMPPrivProtocol,
		}
		if len(cred.SNMPAuthEnc) > 0 {
			v3params.AuthKey, err = a.secretMgr.Decrypt(cred.SNMPAuthEnc)
			if err != nil {
				return nil, fmt.Errorf("decrypt snmp auth key: %w", err)
			}
		}
		if len(cred.SNMPPrivEnc) > 0 {
			v3params.PrivKey, err = a.secretMgr.Decrypt(cred.SNMPPrivEnc)
			if err != nil {
				return nil, fmt.Errorf("decrypt snmp priv key: %w", err)
			}
		}
		if err := snmp.ValidateV3Security(v3params); err != nil {
			return nil, fmt.Errorf("invalid SNMPv3 credential: %w", err)
		}
	}

	if err := db.DB.Save(&cred).Error; err != nil {
		return nil, err
	}
	if isUpdate {
		logger.AuditAction(a.ctx, "credential_updated", "credential", cred.ID, cred.Name, "success", 0)
	} else {
		logger.AuditAction(a.ctx, "credential_created", "credential", cred.ID, cred.Name, "success", 0)
	}

	view := &models.CredentialView{
		ID:               cred.ID,
		Name:             cred.Name,
		Username:         cred.Username,
		HasPassword:      len(cred.PasswordEnc) > 0,
		HasPrivateKey:    len(cred.PrivateKeyEnc) > 0,
		HasSNMPCommunity: len(cred.SNMPCommunityEnc) > 0,
		SNMPVersion:      cred.SNMPVersion,
		SNMPAuthProtocol: cred.SNMPAuthProtocol,
		SNMPPrivProtocol: cred.SNMPPrivProtocol,
		SNMPUsername:     cred.SNMPUsername,
		CreatedAt:        cred.CreatedAt,
	}
	return view, nil
}

func (a *App) DeleteCredential(id string) error {
	return db.DB.Delete(&models.Credential{}, "id = ?", id).Error
}

// getCredentials decrypts credentials for internal use
func (a *App) getCredentials(credentialID string) (username, password, privateKey string, err error) {
	if credentialID == "" {
		return "", "", "", fmt.Errorf("no credential ID")
	}
	var cred models.Credential
	if err = db.DB.First(&cred, "id = ?", credentialID).Error; err != nil {
		return
	}
	username = cred.Username
	if len(cred.PasswordEnc) > 0 {
		password, err = a.secretMgr.Decrypt(cred.PasswordEnc)
		if err != nil {
			return
		}
	}
	if len(cred.PrivateKeyEnc) > 0 {
		privateKey, err = a.secretMgr.Decrypt(cred.PrivateKeyEnc)
	}
	return
}

func (a *App) getSNMPParams(credentialID string) (snmp.ScanParams, error) {
	params := snmp.ScanParams{
		Community: "public",
		Version:   "v2c",
	}
	if credentialID == "" {
		return params, nil
	}

	var cred models.Credential
	if err := db.DB.First(&cred, "id = ?", credentialID).Error; err != nil {
		return params, err
	}
	if strings.TrimSpace(cred.SNMPVersion) != "" {
		params.Version = strings.ToLower(strings.TrimSpace(cred.SNMPVersion))
	}
	params.Username = cred.SNMPUsername
	params.AuthProto = cred.SNMPAuthProtocol
	params.PrivProto = cred.SNMPPrivProtocol

	var err error
	if len(cred.SNMPCommunityEnc) > 0 {
		params.Community, err = a.secretMgr.Decrypt(cred.SNMPCommunityEnc)
		if err != nil {
			return params, fmt.Errorf("decrypt snmp community: %w", err)
		}
	}
	if len(cred.SNMPAuthEnc) > 0 {
		params.AuthKey, err = a.secretMgr.Decrypt(cred.SNMPAuthEnc)
		if err != nil {
			return params, fmt.Errorf("decrypt snmp auth key: %w", err)
		}
	}
	if len(cred.SNMPPrivEnc) > 0 {
		params.PrivKey, err = a.secretMgr.Decrypt(cred.SNMPPrivEnc)
		if err != nil {
			return params, fmt.Errorf("decrypt snmp priv key: %w", err)
		}
	}
	return params, nil
}

// ─────────────────────────────────────────────
// SNMP DISCOVERY
// ─────────────────────────────────────────────

// ScanRequest is the input for a network scan
type ScanRequest struct {
	CIDR         string   `json:"cidr"`
	IPList       []string `json:"ip_list"` // Manual list of IPs (alternative to CIDR)
	Community    string   `json:"community"`
	CredentialID string   `json:"credential_id"`
	Workers      int      `json:"workers"`
	TimeoutSec   int      `json:"timeout_sec"`
}

func (a *App) ScanNetwork(req ScanRequest) ([]models.Device, error) {
	return a.scanNetwork(a.ctx, req)
}

func (a *App) scanNetwork(parent context.Context, req ScanRequest) ([]models.Device, error) {
	params, err := a.getSNMPParams(req.CredentialID)
	if err != nil {
		return nil, fmt.Errorf("load SNMP credential: %w", err)
	}
	if req.Community != "" && params.Version != "v3" {
		params.Community = req.Community
	}
	version := params.Version

	// Validate inputs
	if req.CIDR != "" {
		if !strings.Contains(req.CIDR, "/") {
			// Single IP - validate format
			if net.ParseIP(req.CIDR) == nil {
				return nil, fmt.Errorf("adresse IP invalide: %s", req.CIDR)
			}
		} else {
			if _, _, err := net.ParseCIDR(req.CIDR); err != nil {
				return nil, fmt.Errorf("CIDR invalide: %w", err)
			}
		}
	}
	for _, ip := range req.IPList {
		ip = strings.TrimSpace(ip)
		if ip != "" && net.ParseIP(ip) == nil {
			return nil, fmt.Errorf("adresse IP invalide dans la liste: %s", ip)
		}
	}

	// Cancel any existing scan and create new cancellable context
	a.mu.Lock()
	if a.scanCancel != nil {
		a.scanCancel()
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	a.scanCancel = cancel
	if a.taskCancels == nil {
		a.taskCancels = make(map[string]context.CancelFunc)
	}
	a.taskCancels["scan"] = cancel
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		a.scanCancel = nil
		a.mu.Unlock()
		cancel()
	}()

	workers := req.Workers
	if workers <= 0 {
		workers = 50
	}

	timeoutSec := req.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 3
	}

	params.CIDR = req.CIDR
	params.IPs = req.IPList
	params.Workers = workers
	params.Timeout = time.Duration(timeoutSec) * time.Second
	params.RateDelay = 50 * time.Millisecond

	start := time.Now()
	results, err := snmp.Scan(ctx, params, func(ip string, done, total int) {
		pct := 0
		if total > 0 {
			pct = done * 100 / total
		}
		a.emitEvent("scan:progress", map[string]interface{}{
			"ip":      ip,
			"done":    done,
			"total":   total,
			"percent": pct,
		})
	})
	if err != nil {
		logger.AuditAction(a.ctx, "network_scan", "scan", req.CIDR,
			fmt.Sprintf(`{"error":"%s"}`, err.Error()), "failed", time.Since(start).Milliseconds())
		return nil, err
	}

	// Persist discovered devices
	var discovered []models.Device
	var discoveredIDs []string
	for _, r := range results {
		if !r.Reachable {
			continue
		}
		device := a.resultToDevice(r, req.CredentialID, version)
		now := time.Now()
		device.LastSeenAt = &now

		var existing models.Device
		dbErr := db.DB.Where("ip = ?", r.IP).First(&existing).Error
		if errors.Is(dbErr, gorm.ErrRecordNotFound) {
			if err := db.DB.Create(&device).Error; err != nil {
				logger.Error("save discovered device", err)
				continue
			}
			discovered = append(discovered, device)
			discoveredIDs = append(discoveredIDs, device.ID)
		} else if dbErr != nil {
			logger.Error("load discovered device", dbErr)
			continue
		} else {
			merged := mergeDiscoveredDevice(existing, device)
			if err := db.DB.Save(&merged).Error; err != nil {
				logger.Error("update discovered device", err)
				continue
			}
			discovered = append(discovered, merged)
			discoveredIDs = append(discoveredIDs, merged.ID)
		}
	}

	responded, noResponse := 0, 0
	for _, r := range results {
		if r.Reachable {
			responded++
		} else {
			noResponse++
		}
	}

	// Save last scan device IDs
	a.mu.Lock()
	a.lastScanIDs = discoveredIDs
	a.mu.Unlock()

	scanTarget := req.CIDR
	if len(req.IPList) > 0 {
		scanTarget = fmt.Sprintf("%d IPs manuelles", len(req.IPList))
	}
	logger.AuditAction(a.ctx, "network_scan", "scan", scanTarget,
		fmt.Sprintf(`{"found":%d,"duration_ms":%d}`, len(discovered), time.Since(start).Milliseconds()),
		"success", time.Since(start).Milliseconds())
	a.emitEvent("scan:complete", map[string]interface{}{
		"found":       len(discovered),
		"responded":   responded,
		"no_response": noResponse,
		"processed":   len(results),
		"duration":    time.Since(start).Milliseconds(),
	})

	return discovered, nil
}

// GetLastScanDevices returns devices discovered during the last scan
func (a *App) GetLastScanDevices() []models.Device {
	a.mu.Lock()
	ids := make([]string, len(a.lastScanIDs))
	copy(ids, a.lastScanIDs)
	a.mu.Unlock()

	if len(ids) == 0 {
		return []models.Device{}
	}
	var devices []models.Device
	db.DB.Where("id IN ?", ids).Order("hostname, ip").Find(&devices)
	return devices
}

// SNMPTestResult is the result of a single-IP SNMP test
type SNMPTestResult struct {
	IP        string            `json:"ip"`
	Reachable bool              `json:"reachable"`
	Data      map[string]string `json:"data"`
	Error     string            `json:"error"`
}

func (a *App) TestSNMPHost(ip, community, version string, timeoutSec int) SNMPTestResult {
	if community == "" {
		community = "public"
	}
	if timeoutSec <= 0 {
		timeoutSec = 5
	}
	r := snmp.ProbeIPWithFallback(ip, 161, community, timeoutSec, snmp.ScanParams{Version: version})
	return makeSNMPTestResult(r)
}

// TestSNMPHostWithCredential tests one host with the complete SNMP
// configuration stored in an encrypted credential.
func (a *App) TestSNMPHostWithCredential(ip, credentialID string, timeoutSec int) SNMPTestResult {
	params, err := a.getSNMPParams(credentialID)
	if err != nil {
		return SNMPTestResult{IP: ip, Error: fmt.Sprintf("load SNMP credential: %v", err)}
	}
	if timeoutSec <= 0 {
		timeoutSec = 5
	}
	r := snmp.ProbeIPWithFallback(ip, 161, params.Community, timeoutSec, params)
	return makeSNMPTestResult(r)
}

func makeSNMPTestResult(r snmp.ScanResult) SNMPTestResult {
	errStr := ""
	if r.Error != nil {
		errStr = r.Error.Error()
	}
	return SNMPTestResult{
		IP:        r.IP,
		Reachable: r.Reachable,
		Data:      r.Data,
		Error:     errStr,
	}
}

var firmwareRe = []*regexp.Regexp{
	regexp.MustCompile(`(?i)Version\s+([0-9][^\s,;]+)`),
	regexp.MustCompile(`(?i)revision\s+([A-Z0-9][^\s,;]+)`),
	regexp.MustCompile(`(?i)SW:\s*([^\s,;]+)`),
	regexp.MustCompile(`(?i)firmware[:\s]+([^\s,;]+)`),
}

func parseFirmwareFromDescr(descr string) string {
	for _, re := range firmwareRe {
		if m := re.FindStringSubmatch(descr); len(m) > 1 {
			return m[1]
		}
	}
	return ""
}

func formatUptime(ticks uint64) string {
	totalSec := ticks / 100
	days := totalSec / 86400
	hours := (totalSec % 86400) / 3600
	minutes := (totalSec % 3600) / 60
	if days > 0 {
		return fmt.Sprintf("%dj %dh%02dm", days, hours, minutes)
	}
	return fmt.Sprintf("%dh%02dm", hours, minutes)
}

func (a *App) resultToDevice(r snmp.ScanResult, credID, snmpVersion string) models.Device {
	hostname := strings.TrimSpace(r.Data["sysName"])
	description := strings.TrimSpace(r.Data["sysDescr"])
	location := strings.TrimSpace(r.Data["sysLocation"])
	contact := strings.TrimSpace(r.Data["sysContact"])
	sysObjectID := strings.TrimSpace(r.Data["sysObjectID"])
	mac := strings.TrimSpace(r.Data["sysMACAddress"])

	// Uptime from TimeTicks (hundredths of seconds)
	var uptimeSec int64
	if uptimeStr, ok := r.Data["sysUpTime"]; ok && uptimeStr != "" {
		if ticks, err := strconv.ParseUint(uptimeStr, 10, 64); err == nil {
			uptimeSec = int64(ticks / 100)
		}
	}

	// Firmware version: try SNMP-provided first, then parse from sysDescr
	firmware := ""
	if fw, ok := r.Data["firmware"]; ok && fw != "" {
		firmware = fw
	} else {
		firmware = parseFirmwareFromDescr(description)
	}

	// Use actual version that responded (may differ from requested)
	if v, ok := r.Data["_version"]; ok && v != "" {
		snmpVersion = v
	}

	// Model: OID lookup first (most precise), then sysDescr parsing
	model := snmp.ParseModelFromOID(sysObjectID)
	vendor := snmp.ParseVendorFromOID(sysObjectID)
	if model == "" || vendor == "" {
		v2, m2 := snmp.ParseVendorModelFromDescr(description)
		if vendor == "" {
			vendor = v2
		}
		if model == "" {
			model = m2
		}
	}

	return models.Device{
		ID:            uuid.NewString(),
		IP:            r.IP,
		Hostname:      hostname,
		Description:   description,
		Location:      location,
		Contact:       contact,
		Vendor:        vendor,
		Model:         model,
		MACAddress:    mac,
		OSVersion:     firmware,
		UptimeSeconds: uptimeSec,
		SNMPVersion:   snmpVersion,
		SNMPPort:      161,
		SSHPort:       22,
		CredentialID:  credID,
	}
}

// ExportScan exports scan results in the requested format: "json", "csv" or "xlsx".
func (a *App) ExportScan(format string, deviceIDs []string) (string, error) {
	if a.remote != nil {
		return a.remoteFile(http.MethodGet, "/api/v1/discovery/export", idsQuery(format, deviceIDs), nil, "Exporter les résultats", "", "*.*")
	}
	var devices []models.Device
	if len(deviceIDs) > 0 {
		db.DB.Where("id IN ?", deviceIDs).Order("ip").Find(&devices)
	} else {
		db.DB.Order("ip").Find(&devices)
	}

	stamp := time.Now().Format("20060102_150405")
	baseName := fmt.Sprintf("scan_%s", stamp)

	switch strings.ToLower(format) {
	case "csv":
		savePath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
			Title:           "Exporter le scan en CSV",
			DefaultFilename: baseName + ".csv",
			Filters:         []runtime.FileFilter{{DisplayName: "CSV (*.csv)", Pattern: "*.csv"}},
		})
		if err != nil || savePath == "" {
			return "", err
		}
		if err := a.writeScanCSV(savePath, devices); err != nil {
			return "", err
		}
		logger.AuditAction(a.ctx, "export_csv", "scan", savePath,
			fmt.Sprintf(`{"devices":%d}`, len(devices)), "success", 0)
		return savePath, nil
	case "xlsx":
		savePath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
			Title:           "Exporter le scan vers Excel",
			DefaultFilename: baseName + ".xlsx",
			Filters:         []runtime.FileFilter{{DisplayName: "Fichier Excel (*.xlsx)", Pattern: "*.xlsx"}},
		})
		if err != nil || savePath == "" {
			return "", err
		}
		if err := a.writeScanXLSX(savePath, devices); err != nil {
			return "", err
		}
		logger.AuditAction(a.ctx, "export_excel", "scan", savePath,
			fmt.Sprintf(`{"devices":%d}`, len(devices)), "success", 0)
		return savePath, nil
	default:
		savePath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
			Title:           "Exporter le scan en JSON",
			DefaultFilename: baseName + ".json",
			Filters:         []runtime.FileFilter{{DisplayName: "JSON (*.json)", Pattern: "*.json"}},
		})
		if err != nil || savePath == "" {
			return "", err
		}
		data, err := json.MarshalIndent(devices, "", "  ")
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(savePath, data, 0644); err != nil {
			return "", err
		}
		logger.AuditAction(a.ctx, "export_json", "scan", savePath,
			fmt.Sprintf(`{"devices":%d}`, len(devices)), "success", 0)
		return savePath, nil
	}
}

func (a *App) writeScanCSV(destPath string, devices []models.Device) error {
	f, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	headers := []string{"Adresse IP", "Hostname", "Adresse MAC", "Fabricant", "Modèle", "Version Firmware", "Uptime", "Location", "Découvert le"}
	if err := w.Write(headers); err != nil {
		return err
	}
	for _, d := range devices {
		uptime := ""
		if d.UptimeSeconds > 0 {
			days := d.UptimeSeconds / 86400
			hours := (d.UptimeSeconds % 86400) / 3600
			minutes := (d.UptimeSeconds % 3600) / 60
			if days > 0 {
				uptime = fmt.Sprintf("%dj %dh%02dm", days, hours, minutes)
			} else {
				uptime = fmt.Sprintf("%dh%02dm", hours, minutes)
			}
		}
		lastSeen := ""
		if d.LastSeenAt != nil {
			lastSeen = d.LastSeenAt.Format("02/01/2006 15:04")
		}
		record := []string{d.IP, d.Hostname, d.MACAddress, d.Vendor, d.Model, d.OSVersion, uptime, d.Location, lastSeen}
		if err := w.Write(record); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) writeScanXLSX(destPath string, devices []models.Device) error {
	f := excelize.NewFile()
	defer f.Close()

	sheet := "Scan réseau"
	f.SetSheetName("Sheet1", sheet)

	headerStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF", Size: 11},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"1E3A5F"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: false},
		Border:    []excelize.Border{{Type: "bottom", Color: "4472C4", Style: 2}},
	})
	evenStyle, _ := f.NewStyle(&excelize.Style{
		Fill:   excelize.Fill{Type: "pattern", Color: []string{"EBF0FA"}, Pattern: 1},
		Font:   &excelize.Font{Size: 10},
		Border: []excelize.Border{{Type: "left", Color: "D0D8EC", Style: 1}, {Type: "right", Color: "D0D8EC", Style: 1}},
	})
	oddStyle, _ := f.NewStyle(&excelize.Style{
		Fill:   excelize.Fill{Type: "pattern", Color: []string{"FFFFFF"}, Pattern: 1},
		Font:   &excelize.Font{Size: 10},
		Border: []excelize.Border{{Type: "left", Color: "D0D8EC", Style: 1}, {Type: "right", Color: "D0D8EC", Style: 1}},
	})
	ipStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "1F4E79", Size: 10, Family: "Courier New"},
		Alignment: &excelize.Alignment{Horizontal: "left"},
	})

	headers := []string{"#", "Adresse IP", "Hostname", "Adresse MAC", "Fabricant", "Modèle", "Version Firmware", "Uptime", "Location", "Découvert le"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		f.SetCellValue(sheet, cell, h)
		f.SetCellStyle(sheet, cell, cell, headerStyle)
	}

	colWidths := []float64{5, 16, 22, 20, 14, 18, 18, 12, 22, 22}
	cols := []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J"}
	for i, col := range cols {
		f.SetColWidth(sheet, col, col, colWidths[i])
	}
	f.SetRowHeight(sheet, 1, 22)

	for i, d := range devices {
		row := i + 2
		style := oddStyle
		if i%2 == 0 {
			style = evenStyle
		}
		uptime := ""
		if d.UptimeSeconds > 0 {
			days := d.UptimeSeconds / 86400
			hours := (d.UptimeSeconds % 86400) / 3600
			minutes := (d.UptimeSeconds % 3600) / 60
			if days > 0 {
				uptime = fmt.Sprintf("%dj %dh%02dm", days, hours, minutes)
			} else {
				uptime = fmt.Sprintf("%dh%02dm", hours, minutes)
			}
		}
		lastSeen := ""
		if d.LastSeenAt != nil {
			lastSeen = d.LastSeenAt.Format("02/01/2006 15:04")
		}
		values := []interface{}{i + 1, d.IP, d.Hostname, d.MACAddress, d.Vendor, d.Model, d.OSVersion, uptime, d.Location, lastSeen}
		for j, v := range values {
			cell, _ := excelize.CoordinatesToCellName(j+1, row)
			f.SetCellValue(sheet, cell, v)
			if j == 1 {
				f.SetCellStyle(sheet, cell, cell, ipStyle)
			} else {
				f.SetCellStyle(sheet, cell, cell, style)
			}
		}
		f.SetRowHeight(sheet, row, 18)
	}

	f.SetPanes(sheet, &excelize.Panes{
		Freeze: true, Split: false, XSplit: 0, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft",
	})

	summarySheet := "Résumé"
	f.NewSheet(summarySheet)
	summaryStyle, _ := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Size: 12},
	})
	f.SetCellValue(summarySheet, "A1", "Rapport de scan réseau")
	f.SetCellStyle(summarySheet, "A1", "A1", summaryStyle)
	f.SetCellValue(summarySheet, "A3", "Date d'exportation")
	f.SetCellValue(summarySheet, "B3", time.Now().Format("02/01/2006 15:04:05"))
	f.SetCellValue(summarySheet, "A4", "Total équipements")
	f.SetCellValue(summarySheet, "B4", len(devices))

	vendorCount := map[string]int{}
	for _, d := range devices {
		v := d.Vendor
		if v == "" {
			v = "inconnu"
		}
		vendorCount[v]++
	}
	row := 6
	f.SetCellValue(summarySheet, "A5", "Fabricant")
	f.SetCellValue(summarySheet, "B5", "Nombre")
	for vendor, count := range vendorCount {
		f.SetCellValue(summarySheet, fmt.Sprintf("A%d", row), vendor)
		f.SetCellValue(summarySheet, fmt.Sprintf("B%d", row), count)
		row++
	}
	f.SetColWidth(summarySheet, "A", "A", 25)
	f.SetColWidth(summarySheet, "B", "B", 15)

	f.SetActiveSheet(0)

	if err := f.SaveAs(destPath); err != nil {
		return fmt.Errorf("save excel: %w", err)
	}
	return nil
}

// ─────────────────────────────────────────────
// BACKUP
// ─────────────────────────────────────────────

// BackupRequest is the input for a backup operation
type BackupRequest struct {
	DeviceIDs    []string `json:"device_ids"`
	ConfigType   string   `json:"config_type"`   // running|startup
	CredentialID string   `json:"credential_id"` // global fallback credential
	Username     string   `json:"username"`      // inline override (no credential needed)
	Password     string   `json:"password"`      // inline override
	IPList       []string `json:"ip_list"`       // backup by IP directly (no inventory needed)
}

func (a *App) RunBackup(req BackupRequest) ([]models.Backup, error) {
	return a.runBackup(a.ctx, req)
}

func (a *App) runBackup(parent context.Context, req BackupRequest) ([]models.Backup, error) {
	configType := req.ConfigType
	if configType == "" {
		configType = "running"
	}

	// Collect devices from IDs
	var devices []models.Device
	for _, deviceID := range req.DeviceIDs {
		var device models.Device
		if err := db.DB.First(&device, "id = ?", deviceID).Error; err != nil {
			logger.Error(fmt.Sprintf("device not found: %s", deviceID), err)
			continue
		}
		devices = append(devices, device)
	}

	// Also collect from direct IP list (no inventory required)
	for _, ip := range req.IPList {
		ip = strings.TrimSpace(ip)
		if ip == "" {
			continue
		}
		var existing models.Device
		if db.DB.Where("ip = ?", ip).First(&existing).Error == nil {
			devices = append(devices, existing)
		} else {
			devices = append(devices, models.Device{
				ID:      uuid.NewString(),
				IP:      ip,
				SSHPort: 22,
				Vendor:  "unknown",
			})
		}
	}

	// Build backup requests with credential resolution
	var backupReqs []backup.BackupRequest
	var failedResults []models.Backup
	for _, device := range devices {
		if device.SSHPort == 0 {
			device.SSHPort = 22
		}

		var username, password, privateKey string
		if req.Username != "" {
			username = req.Username
			password = req.Password
		} else {
			credID := device.CredentialID
			if credID == "" {
				credID = req.CredentialID
			}
			var err error
			username, password, privateKey, err = a.getCredentials(credID)
			if err != nil {
				errMsg := fmt.Sprintf("credentials manquants pour %s: %v", device.IP, err)
				logger.Error(errMsg, err)
				failedResults = append(failedResults, models.Backup{
					DeviceID:     device.ID,
					Status:       "failed",
					ErrorMessage: errMsg,
				})
				a.emitEvent("backup:progress", map[string]interface{}{
					"device_id": device.ID,
					"device_ip": device.IP,
					"status":    "failed",
					"error":     errMsg,
				})
				continue
			}
		}

		a.emitEvent("backup:progress", map[string]interface{}{
			"device_id": device.ID,
			"device_ip": device.IP,
			"status":    "running",
			"message":   fmt.Sprintf("Connexion SSH à %s...", device.IP),
		})

		backupReqs = append(backupReqs, backup.BackupRequest{
			Device:     device,
			ConfigType: configType,
			Username:   username,
			Password:   password,
			PrivateKey: privateKey,
		})
	}

	// Build device ID -> IP map for O(1) lookups in callbacks
	deviceIPMap := make(map[string]string, len(devices))
	for _, d := range devices {
		deviceIPMap[d.ID] = d.IP
	}

	// Run backups concurrently (5 workers by default)
	backupCtx, cancel := context.WithCancel(parent)
	cleanup := a.registerTaskCancel("backup", cancel)
	defer cleanup()
	defer cancel()

	ctx, timeoutCancel := context.WithTimeout(backupCtx, 10*time.Minute)
	defer timeoutCancel()

	start := time.Now()
	concurrentResults := a.backupMgr.RunConcurrent(ctx, backupReqs, 5, func(br backup.BackupResult, done, total int) {
		status := "success"
		errMsg := ""
		deviceIP := ""
		deviceID := ""
		if br.Backup != nil {
			deviceID = br.Backup.DeviceID
			status = br.Backup.Status
			if status != "success" {
				errMsg = br.Backup.ErrorMessage
			}
		}
		if br.Error != nil {
			status = "failed"
			errMsg = br.Error.Error()
		}

		// Find device IP for the event
		deviceIP = deviceIPMap[deviceID]

		pct := 0
		if total > 0 {
			pct = done * 100 / total
		}
		a.emitEvent("backup:progress", map[string]interface{}{
			"device_id": deviceID,
			"device_ip": deviceIP,
			"status":    status,
			"error":     errMsg,
			"done":      done,
			"total":     total,
			"percent":   pct,
		})
	})

	// Collect results
	var results []models.Backup
	results = append(results, failedResults...)
	for _, br := range concurrentResults {
		if br.Backup != nil {
			results = append(results, *br.Backup)
		}
		status := "success"
		if br.Backup != nil {
			status = br.Backup.Status
		}
		if br.Error != nil {
			status = "failed"
		}
		deviceIP := ""
		deviceID := ""
		if br.Backup != nil {
			deviceID = br.Backup.DeviceID
		}
		deviceIP = deviceIPMap[deviceID]
		logger.AuditAction(a.ctx, "backup", "device", deviceID,
			fmt.Sprintf(`{"ip":"%s","config_type":"%s","result":"%s"}`, deviceIP, configType, status),
			status, time.Since(start).Milliseconds())
	}

	a.emitEvent("backup:complete", map[string]interface{}{
		"total":    len(results),
		"success":  countStatus(results, "success"),
		"suspect":  countStatus(results, "suspect"),
		"failed":   countStatus(results, "failed"),
		"duration": time.Since(start).Milliseconds(),
	})

	return results, nil
}

func (a *App) GetBackups(deviceID string) ([]models.Backup, error) {
	return a.backupMgr.ListForDevice(deviceID)
}

func (a *App) GetBackupContent(backupID string) (string, error) {
	return a.backupMgr.GetContent(backupID)
}

func (a *App) ExportBackupsZip(backupIDs []string) (string, error) {
	if a.remote != nil {
		return a.remoteFile(http.MethodPost, "/api/v1/backups/export", nil, map[string]any{"backup_ids": backupIDs}, "Export Backups", "", "*.zip")
	}
	destPath, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "Export Backups",
		DefaultFilename: fmt.Sprintf("backups_%s.zip", time.Now().Format("20060102")),
		Filters: []runtime.FileFilter{
			{DisplayName: "ZIP Archive", Pattern: "*.zip"},
		},
	})
	if err != nil || destPath == "" {
		return "", err
	}
	return destPath, a.backupMgr.ExportZip(backupIDs, destPath)
}

// ─────────────────────────────────────────────
// TERMINAL SSH
// ─────────────────────────────────────────────

// RunTerminalCommand executes a command on a device via SSH and streams output
func (a *App) RunTerminalCommand(deviceID string, command string, credentialID string) (string, error) {
	return a.runTerminalCommand(a.ctx, deviceID, command, credentialID)
}

func (a *App) runTerminalCommand(parent context.Context, deviceID string, command string, credentialID string) (string, error) {
	var device models.Device
	if err := db.DB.First(&device, "id = ?", deviceID).Error; err != nil {
		return "", fmt.Errorf("équipement introuvable: %w", err)
	}

	if device.SSHPort == 0 {
		device.SSHPort = 22
	}

	emitLine := func(line string, isError bool) {
		a.emitEvent("terminal:output", map[string]interface{}{
			"device_id": deviceID,
			"line":      line,
			"error":     isError,
		})
	}

	credID := device.CredentialID
	if credID == "" {
		credID = credentialID
	}
	username, password, privateKey, err := a.getCredentials(credID)
	if err != nil {
		emitLine(fmt.Sprintf("ERREUR credentials: %v\n", err), true)
		return "", err
	}

	emitLine(fmt.Sprintf("Connexion SSH à %s (%s) port %d...\n", device.Hostname, device.IP, device.SSHPort), false)

	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()

	sess, err := ssh.Connect(ctx, ssh.ConnectParams{
		Host:       device.IP,
		Port:       device.SSHPort,
		Username:   username,
		Password:   password,
		PrivateKey: privateKey,
		Vendor:     device.Vendor,
		Timeout:    30 * time.Second,
	})
	if err != nil {
		emitLine(fmt.Sprintf("ERREUR connexion: %v\n", err), true)
		logger.AuditAction(a.ctx, "terminal_command", "device", deviceID,
			fmt.Sprintf(`{"ip":"%s","command":"%s","error":"%v"}`, device.IP, command, err),
			"failed", 0)
		return "", err
	}
	defer sess.Close()

	emitLine(fmt.Sprintf("Connecté. Exécution: %s\n", command), false)
	emitLine(strings.Repeat("─", 60)+"\n", false)

	start := time.Now()
	output, err := sess.RunCommandInteractive(ctx, command)
	duration := time.Since(start)

	if err != nil {
		emitLine(fmt.Sprintf("\nERREUR: %v\n", err), true)
		logger.AuditAction(a.ctx, "terminal_command", "device", deviceID,
			fmt.Sprintf(`{"ip":"%s","command":"%s","error":"%v"}`, device.IP, command, err),
			"failed", duration.Milliseconds())
		return "", err
	}

	emitLine(output+"\n", false)
	emitLine(fmt.Sprintf("\n%s\nTerminé en %s\n", strings.Repeat("─", 60), duration.Round(time.Millisecond)), false)

	logger.AuditAction(a.ctx, "terminal_command", "device", deviceID,
		fmt.Sprintf(`{"ip":"%s","command":"%s","output_len":%d}`, device.IP, command, len(output)),
		"success", duration.Milliseconds())

	return output, nil
}

// ─────────────────────────────────────────────
// DIFF
// ─────────────────────────────────────────────

// DiffRequest is the input for a diff operation
type DiffRequest struct {
	TextA            string   `json:"text_a"`
	TextB            string   `json:"text_b"`
	IgnorePatterns   []string `json:"ignore_patterns"`
	IgnoreCase       bool     `json:"ignore_case"`
	IgnoreWhitespace bool     `json:"ignore_whitespace"`
	TrimTrailing     bool     `json:"trim_trailing"`
}

func (a *App) CompareDiff(req DiffRequest) (*diff.DiffResult, error) {
	return diff.Compare(req.TextA, req.TextB, diff.CompareOptions{
		IgnorePatterns:   req.IgnorePatterns,
		IgnoreCase:       req.IgnoreCase,
		IgnoreWhitespace: req.IgnoreWhitespace,
		TrimTrailing:     req.TrimTrailing,
	})
}

// ExportDiffHTML generates a diff, opens a save-file dialog, and writes a standalone HTML file.
// Returns the saved file path on success.
func (a *App) ExportDiffHTML(req DiffRequest, nameA, nameB string) (string, error) {
	if a.remote != nil {
		return a.remoteFile(http.MethodPost, "/api/v1/diff/html", nil, map[string]any{"text_a": req.TextA, "text_b": req.TextB, "ignore_patterns": req.IgnorePatterns,
			"ignore_case": req.IgnoreCase, "ignore_whitespace": req.IgnoreWhitespace, "trim_trailing": req.TrimTrailing, "name_a": nameA, "name_b": nameB}, "Exporter le diff", "", "*.html")
	}
	result, err := diff.Compare(req.TextA, req.TextB, diff.CompareOptions{
		IgnorePatterns:   req.IgnorePatterns,
		IgnoreCase:       req.IgnoreCase,
		IgnoreWhitespace: req.IgnoreWhitespace,
		TrimTrailing:     req.TrimTrailing,
	})
	if err != nil {
		return "", err
	}

	htmlContent := diff.ExportHTML(result, nameA, nameB)

	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		DefaultFilename: "diff.html",
		Filters: []runtime.FileFilter{
			{DisplayName: "HTML (*.html)", Pattern: "*.html"},
		},
	})
	if err != nil || path == "" {
		return "", err
	}

	if err := os.WriteFile(path, []byte(htmlContent), 0644); err != nil {
		return "", fmt.Errorf("écriture fichier: %w", err)
	}
	return path, nil
}

// GetAllBackups returns all backups across all devices (for comparison feature)
func (a *App) GetAllBackups() ([]models.Backup, error) {
	var backups []models.Backup
	err := db.DB.Order("created_at DESC").Limit(200).Find(&backups).Error
	return backups, err
}

func (a *App) CompareBackups(backupIDA, backupIDB string) (*diff.DiffResult, error) {
	textA, err := a.backupMgr.GetContent(backupIDA)
	if err != nil {
		return nil, fmt.Errorf("backup A: %w", err)
	}
	textB, err := a.backupMgr.GetContent(backupIDB)
	if err != nil {
		return nil, fmt.Errorf("backup B: %w", err)
	}
	return diff.Compare(textA, textB, diff.CompareOptions{})
}

// ─────────────────────────────────────────────
// AUDIT
// ─────────────────────────────────────────────

func (a *App) RunAudit(deviceIDs []string) ([]audit.AuditReport, error) {
	return a.runAudits(a.ctx, deviceIDs, nil)
}

// RunAuditFiltered runs audit with specific device IDs and rule IDs (empty ruleIDs = all enabled rules)
func (a *App) RunAuditFiltered(deviceIDs []string, ruleIDs []string) ([]audit.AuditReport, error) {
	return a.runAudits(a.ctx, deviceIDs, ruleIDs)
}

func (a *App) runAudits(ctx context.Context, deviceIDs, ruleIDs []string) ([]audit.AuditReport, error) {
	var reports []audit.AuditReport

	for _, deviceID := range deviceIDs {
		if err := ctx.Err(); err != nil {
			return reports, err
		}
		var device models.Device
		if err := db.DB.First(&device, "id = ?", deviceID).Error; err != nil {
			reports = append(reports, audit.AuditReport{DeviceID: deviceID, Status: "error", ErrorMessage: "Équipement introuvable dans l’inventaire."})
			continue
		}
		report := a.auditDevice(ctx, device, ruleIDs)
		reports = append(reports, report)
		auditStatus := "success"
		if report.Status == "error" {
			auditStatus = "failed"
		}
		logger.AuditAction(a.ctx, "audit", "device", deviceID,
			fmt.Sprintf(`{"ip":"%s","score":%.0f,"assessed":%d,"total":%d,"rules":%d}`,
				device.IP, report.Score, report.Assessed, report.TotalRules, len(ruleIDs)), auditStatus, 0)
	}
	return reports, nil
}

func (a *App) auditDevice(parent context.Context, device models.Device, ruleIDs []string) audit.AuditReport {
	base := audit.AuditReport{DeviceID: device.ID, DeviceIP: device.IP, DeviceHost: device.Hostname, Status: "error"}
	var latestBackup models.Backup
	if err := db.DB.Where("device_id = ?", device.ID).Order("created_at DESC").First(&latestBackup).Error; err != nil {
		base.ErrorMessage = "Aucune sauvegarde disponible. Créez une sauvegarde validée avant de relancer l’audit."
		return base
	}
	base.BackupID = latestBackup.ID
	base.BackupStatus = latestBackup.Status
	base.BackupAt = &latestBackup.CreatedAt
	if latestBackup.Status != "success" {
		base.ErrorMessage = fmt.Sprintf("La dernière sauvegarde est au statut %q et ne peut pas servir de preuve d’audit.", latestBackup.Status)
		return base
	}
	content, err := a.backupMgr.GetContent(latestBackup.ID)
	if err != nil || strings.TrimSpace(content) == "" {
		base.ErrorMessage = "La sauvegarde validée est inaccessible ou vide. Relancez une sauvegarde avant l’audit."
		return base
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	report, err := a.auditEngine.Run(ctx, audit.AuditRequest{Device: device, Config: content, RuleIDs: ruleIDs})
	if err != nil || report == nil {
		base.ErrorMessage = "Impossible d’exécuter correctement les contrôles d’audit."
		return base
	}
	report.BackupID = latestBackup.ID
	report.BackupStatus = latestBackup.Status
	report.BackupAt = &latestBackup.CreatedAt
	return *report
}

func (a *App) GetAuditRules() ([]models.AuditRule, error) {
	var rules []models.AuditRule
	err := db.DB.Find(&rules).Error
	return rules, err
}

func (a *App) SaveAuditRule(rule models.AuditRule) (*models.AuditRule, error) {
	if rule.ID == "" {
		rule.ID = uuid.NewString()
	}
	// Validate regex pattern
	testPattern := rule.Pattern
	if strings.Contains(testPattern, " AND ") {
		for _, part := range strings.Split(testPattern, " AND ") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if _, err := regexp.Compile("(?im)" + part); err != nil {
				return nil, fmt.Errorf("pattern regex invalide '%s': %w", part, err)
			}
		}
	} else {
		if _, err := regexp.Compile("(?im)" + testPattern); err != nil {
			return nil, fmt.Errorf("pattern regex invalide: %w", err)
		}
	}
	err := db.DB.Save(&rule).Error
	return &rule, err
}

func (a *App) DeleteAuditRule(id string) error {
	return db.DB.Delete(&models.AuditRule{}, "id = ?", id).Error
}

// ─────────────────────────────────────────────
// SSH / PLAYBOOKS
// ─────────────────────────────────────────────

// SSHCommandRequest is the input for mass SSH commands
type SSHCommandRequest struct {
	DeviceIDs []string `json:"device_ids"`
	Commands  []string `json:"commands"`
}

func (a *App) RunSSHCommands(req SSHCommandRequest) ([]ssh.Result, error) {
	return a.runSSHCommands(a.ctx, req)
}

func (a *App) runSSHCommands(parent context.Context, req SSHCommandRequest) ([]ssh.Result, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()

	engine := ssh.NewEngine(10)
	engine.Start(ctx)

	for _, deviceID := range req.DeviceIDs {
		var device models.Device
		if err := db.DB.First(&device, "id = ?", deviceID).Error; err != nil {
			continue
		}
		username, password, privateKey, err := a.getCredentials(device.CredentialID)
		if err != nil {
			continue
		}
		engine.Submit(ssh.Job{
			DeviceID: deviceID,
			IP:       device.IP,
			Commands: req.Commands,
			Params: ssh.ConnectParams{
				Host:       device.IP,
				Port:       device.SSHPort,
				Username:   username,
				Password:   password,
				PrivateKey: privateKey,
				Vendor:     device.Vendor,
				Timeout:    60 * time.Second,
			},
		})
	}
	engine.Stop()

	var results []ssh.Result
	for r := range engine.Results() {
		results = append(results, r)
	}
	return results, nil
}

func (a *App) GetPlaybooks() ([]models.Playbook, error) {
	var pbs []models.Playbook
	err := db.DB.Order("name").Find(&pbs).Error
	return pbs, err
}

func (a *App) SavePlaybook(pb models.Playbook) (*models.Playbook, error) {
	if pb.ID == "" {
		pb.ID = uuid.NewString()
	}
	// Validate YAML
	if _, err := playbook.Parse(pb.Content); err != nil {
		return nil, fmt.Errorf("invalid playbook YAML: %w", err)
	}
	err := db.DB.Save(&pb).Error
	return &pb, err
}

func (a *App) DeletePlaybook(id string) error {
	return db.DB.Delete(&models.Playbook{}, "id = ?", id).Error
}

// PlaybookRunRequest is the input for running a playbook
type PlaybookRunRequest struct {
	PlaybookID   string   `json:"playbook_id"`
	DeviceIDs    []string `json:"device_ids"`
	CredentialID string   `json:"credential_id"` // fallback when device has no credential
}

func (a *App) RunPlaybook(req PlaybookRunRequest) ([]playbook.ExecutionResult, error) {
	return a.runPlaybook(a.ctx, req)
}

func (a *App) runPlaybook(parent context.Context, req PlaybookRunRequest) ([]playbook.ExecutionResult, error) {
	var pb models.Playbook
	if err := db.DB.First(&pb, "id = ?", req.PlaybookID).Error; err != nil {
		return nil, fmt.Errorf("playbook not found: %w", err)
	}

	def, err := playbook.Parse(pb.Content)
	if err != nil {
		return nil, err
	}

	totalDevices := len(req.DeviceIDs)
	var results []playbook.ExecutionResult

	playbookCtx, cancel := context.WithCancel(parent)
	cleanup := a.registerTaskCancel("playbook", cancel)
	defer cleanup()
	defer cancel()

	successCount := 0
	failedCount := 0
	cancelledCount := 0

	// Initial progress state
	a.emitEvent("playbook:progress", map[string]interface{}{
		"total":           totalDevices,
		"processed":       0,
		"success_count":   0,
		"failed_count":    0,
		"cancelled_count": 0,
		"remaining_count": totalDevices,
		"percent":         0,
		"status":          "running",
	})

	for i, deviceID := range req.DeviceIDs {
		select {
		case <-playbookCtx.Done():
			cancelledCount += (totalDevices - i)
			percent := 0
			if totalDevices > 0 {
				percent = i * 100 / totalDevices
			}
			a.emitEvent("playbook:progress", map[string]interface{}{
				"total":           totalDevices,
				"processed":       i,
				"success_count":   successCount,
				"failed_count":    failedCount,
				"cancelled_count": cancelledCount,
				"remaining_count": 0,
				"percent":         percent,
				"status":          "cancelled",
				"message":         "Annulé par l'utilisateur",
			})
			a.emitEvent("playbook:stopped", map[string]interface{}{
				"message": "Annulé par l'utilisateur",
			})
			return results, nil
		default:
		}

		var device models.Device
		if err := db.DB.First(&device, "id = ?", deviceID).Error; err != nil {
			failedCount++
			continue
		}
		if device.SSHPort == 0 {
			device.SSHPort = 22
		}
		credID := device.CredentialID
		if credID == "" {
			credID = req.CredentialID
		}
		username, password, _, err := a.getCredentials(credID)
		if err != nil {
			failedCount++
			continue
		}

		deviceLabel := device.Hostname
		if deviceLabel == "" {
			deviceLabel = device.IP
		}
		a.emitEvent("playbook:step", map[string]interface{}{
			"type":          "device_start",
			"device_id":     device.ID,
			"device_ip":     device.IP,
			"device_label":  deviceLabel,
			"device_index":  i + 1,
			"total_devices": totalDevices,
		})

		ctx, deviceCancel := context.WithTimeout(playbookCtx, 5*time.Minute)
		result, runErr := playbook.Run(ctx, def, device, username, password, func(evt playbook.StepEvent) {
			data := map[string]interface{}{
				"type":          "step_update",
				"device_id":     evt.DeviceID,
				"device_ip":     evt.DeviceIP,
				"device_label":  evt.DeviceLabel,
				"device_index":  i + 1,
				"total_devices": totalDevices,
				"step_index":    evt.StepIndex,
				"total_steps":   evt.TotalSteps,
				"step_name":     evt.StepName,
				"command":       evt.Command,
				"done":          evt.Done,
			}
			if evt.Done {
				data["output"] = evt.Output
				data["passed"] = evt.Passed
				data["error"] = evt.Error
			}
			a.emitEvent("playbook:step", data)
		})
		deviceCancel()

		if result != nil {
			results = append(results, *result)
		}

		status := "success"
		isCancelled := errors.Is(runErr, context.Canceled) || playbookCtx.Err() != nil
		if isCancelled {
			status = "cancelled"
			cancelledCount++
		} else if runErr != nil {
			status = "failed"
			failedCount++
		} else {
			successCount++
		}

		processed := i + 1
		percent := 0
		if totalDevices > 0 {
			percent = processed * 100 / totalDevices
		}

		a.emitEvent("playbook:progress", map[string]interface{}{
			"device_id":       deviceID,
			"device_ip":       device.IP,
			"device_label":    deviceLabel,
			"device_index":    i + 1,
			"total_devices":   totalDevices,
			"status":          status,
			"processed":       processed,
			"total":           totalDevices,
			"success_count":   successCount,
			"failed_count":    failedCount,
			"cancelled_count": cancelledCount,
			"remaining_count": totalDevices - processed,
			"percent":         percent,
		})

		logger.AuditAction(a.ctx, "playbook_run", "device", deviceID,
			fmt.Sprintf(`{"ip":"%s","playbook":"%s","status":"%s"}`, device.IP, pb.Name, status),
			status, 0)

		if isCancelled {
			a.emitEvent("playbook:stopped", map[string]interface{}{
				"message": "Annulé par l'utilisateur",
			})
			break
		}
	}
	return results, nil
}

// ─────────────────────────────────────────────
// SCHEDULER
// ─────────────────────────────────────────────

func (a *App) GetScheduledJobs() ([]models.ScheduledJob, error) {
	var jobs []models.ScheduledJob
	err := db.DB.Order("name").Find(&jobs).Error
	return jobs, err
}

func (a *App) SaveScheduledJob(job models.ScheduledJob) (*models.ScheduledJob, error) {
	if job.ID == "" {
		job.ID = uuid.NewString()
	}
	err := a.sched.AddJob(a.ctx, &job)
	return &job, err
}

func (a *App) DeleteScheduledJob(id string) error {
	return a.sched.RemoveJob(id)
}

func (a *App) ToggleScheduledJob(id string, enabled bool) error {
	return a.sched.ToggleJob(a.ctx, id, enabled)
}

// RunScheduledJobNow immediately executes a scheduled job (for manual/one-time triggers)
func (a *App) RunScheduledJobNow(id string) error {
	var job models.ScheduledJob
	if err := db.DB.First(&job, "id = ?", id).Error; err != nil {
		return fmt.Errorf("job not found: %w", err)
	}
	var payload map[string]interface{}
	if job.Payload != "" {
		if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil {
			logger.Error(fmt.Sprintf("invalid payload for job %s", id), err)
			return fmt.Errorf("invalid job payload: %w", err)
		}
	}
	return a.runScheduledJob(a.ctx, job.JobType, payload)
}

// ─────────────────────────────────────────────
// AUDIT LOGS & JOURNAUX
// ─────────────────────────────────────────────

// AuditLogQuery defines filtering for audit logs
type AuditLogQuery struct {
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
	Action string `json:"action"`
}

func (a *App) GetAuditLogs(query AuditLogQuery) ([]models.AuditLog, error) {
	if query.Limit <= 0 {
		query.Limit = 500
	}
	var logs []models.AuditLog
	q := db.DB.Order("created_at DESC").Limit(query.Limit).Offset(query.Offset)
	if query.Action != "" {
		q = q.Where("action LIKE ? OR entity_type LIKE ? OR details LIKE ?",
			"%"+query.Action+"%", "%"+query.Action+"%", "%"+query.Action+"%")
	}
	err := q.Find(&logs).Error
	return logs, err
}

// GetLogFiles lists available log files in the logs directory
func (a *App) GetLogFiles() []string {
	logDir := filepath.Join(a.dataDir, "logs")
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return []string{}
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".log") {
			files = append(files, e.Name())
		}
	}
	return files
}

// GetLogFileContent reads the content of a log file (security: only log files allowed)
func (a *App) GetLogFileContent(filename string) (string, error) {
	// Security: reject path traversal attempts
	clean := filepath.Base(filename)
	if clean != filename || strings.Contains(filename, "..") {
		return "", fmt.Errorf("nom de fichier invalide")
	}
	if !strings.HasSuffix(clean, ".log") {
		return "", fmt.Errorf("seuls les fichiers .log sont accessibles")
	}
	logDir := filepath.Join(a.dataDir, "logs")
	content, err := os.ReadFile(filepath.Join(logDir, clean))
	if err != nil {
		return "", fmt.Errorf("lecture du journal: %w", err)
	}
	return string(content), nil
}

// ─────────────────────────────────────────────
// SETTINGS
// ─────────────────────────────────────────────

// AppSettings holds user preferences
type AppSettings struct {
	Theme              string `json:"theme"`
	Language           string `json:"language"`
	BackupDir          string `json:"backup_dir"`
	MaxWorkers         int    `json:"max_workers"`
	LogRetentionDays   int    `json:"log_retention_days"`
	EphemeralInventory bool   `json:"ephemeral_inventory"`
	// SSHHostKeyPolicy: "tofu" (default: record the first key, refuse a
	// changed key), "strict" (only keys approved by an administrator) or
	// "off" (no verification, legacy behaviour).
	SSHHostKeyPolicy string `json:"ssh_host_key_policy"`
	// AllowedNetworks limits automated operations (API, MCP, scheduled jobs)
	// to these CIDR blocks or addresses; empty means no restriction.
	AllowedNetworks []string `json:"allowed_networks"`
}

func (a *App) GetSettings() (*AppSettings, error) {
	// Default backup dir: user Downloads folder
	defaultBackupDir := filepath.Join(a.dataDir, "backups")
	if homeDir, err := os.UserHomeDir(); err == nil && a.mode != modeService {
		defaultBackupDir = filepath.Join(homeDir, "Downloads", "NetTools_Backups")
	}

	settingsPath := filepath.Join(a.dataDir, "settings.json")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return &AppSettings{
			Theme:            "dark",
			Language:         "fr",
			BackupDir:        defaultBackupDir,
			MaxWorkers:       50,
			LogRetentionDays: 90,
			SSHHostKeyPolicy: "tofu",
		}, nil
	}
	var settings AppSettings
	if err := json.Unmarshal(data, &settings); err != nil {
		logger.Error("failed to parse settings.json", err)
	}
	if settings.BackupDir == "" {
		settings.BackupDir = defaultBackupDir
	}
	if settings.SSHHostKeyPolicy == "" {
		settings.SSHHostKeyPolicy = "tofu"
	}
	return &settings, nil
}

func (a *App) SaveSettings(settings AppSettings) error {
	switch settings.SSHHostKeyPolicy {
	case "":
		settings.SSHHostKeyPolicy = "tofu"
	case "tofu", "strict", "off":
	default:
		return fmt.Errorf("politique de clé d'hôte SSH inconnue : %q (tofu, strict ou off)", settings.SSHHostKeyPolicy)
	}
	_, nets, err := parseNetworks(settings.AllowedNetworks)
	if err != nil {
		return err
	}
	settings.AllowedNetworks = nets
	// The interface may choose a network share; system locations are refused.
	if cur, err := a.GetSettings(); err != nil || cur.BackupDir != settings.BackupDir {
		if err := validateStorageDir(settings.BackupDir, true); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	settingsPath := filepath.Join(a.dataDir, "settings.json")
	if err := os.WriteFile(settingsPath, data, 0600); err != nil {
		return err
	}
	// Apply backup dir change to the running manager
	if settings.BackupDir != "" && a.backupMgr != nil {
		a.backupMgr.SetBackupDir(settings.BackupDir)
	}
	a.hostKeyPolicy.Store(settings.SSHHostKeyPolicy)
	return setAutomationScope(settings.AllowedNetworks)
}

// ─────────────────────────────────────────────
// INTERNAL SCHEDULER RUNNER
// ─────────────────────────────────────────────

func (a *App) runScheduledJob(ctx context.Context, jobType string, payload map[string]interface{}) error {
	logger.AuditAction(a.ctx, "scheduled_job_start", "scheduler", jobType,
		fmt.Sprintf(`{"job_type":"%s"}`, jobType), "running", 0)

	start := time.Now()
	err := scheduledJobInScope(jobType, payload)

	switch {
	case err != nil:
		// outside the authorized network scope: nothing is executed
	case jobType == "backup":
		deviceIDs := extractStringSlice(payload, "device_ids")
		configType := extractString(payload, "config_type", "running")
		credID := extractString(payload, "credential_id", "")
		_, err = a.RunBackup(BackupRequest{DeviceIDs: deviceIDs, ConfigType: configType, CredentialID: credID})
	case jobType == "scan":
		cidr := extractString(payload, "cidr", "")
		credID := extractString(payload, "credential_id", "")
		if cidr == "" {
			err = fmt.Errorf("scan job missing cidr")
		} else {
			_, err = a.ScanNetwork(ScanRequest{CIDR: cidr, CredentialID: credID})
		}
	case jobType == "audit":
		deviceIDs := extractStringSlice(payload, "device_ids")
		if len(deviceIDs) == 0 {
			err = fmt.Errorf("audit job missing device_ids")
		} else {
			_, err = a.RunAudit(deviceIDs)
		}
	case jobType == "playbook":
		playbookID := extractString(payload, "playbook_id", "")
		deviceIDs := extractStringSlice(payload, "device_ids")
		if playbookID == "" || len(deviceIDs) == 0 {
			err = fmt.Errorf("playbook job missing playbook_id or device_ids")
		} else {
			_, err = a.RunPlaybook(PlaybookRunRequest{PlaybookID: playbookID, DeviceIDs: deviceIDs})
		}
	case jobType == "ssh_command":
		deviceIDs := extractStringSlice(payload, "device_ids")
		commands := extractStringSlice(payload, "commands")
		if len(deviceIDs) == 0 || len(commands) == 0 {
			err = fmt.Errorf("ssh_command job missing device_ids or commands")
		} else {
			_, err = a.RunSSHCommands(SSHCommandRequest{DeviceIDs: deviceIDs, Commands: commands})
		}
	default:
		err = fmt.Errorf("unknown job type: %s", jobType)
	}

	status := "success"
	details := fmt.Sprintf(`{"job_type":"%s","duration_ms":%d}`, jobType, time.Since(start).Milliseconds())
	if err != nil {
		status = "failed"
		details = fmt.Sprintf(`{"job_type":"%s","error":"%v","duration_ms":%d}`, jobType, err, time.Since(start).Milliseconds())
	}
	logger.AuditAction(a.ctx, "scheduled_job_end", "scheduler", jobType, details, status, time.Since(start).Milliseconds())
	return err
}

func countStatus(backups []models.Backup, status string) int {
	n := 0
	for _, b := range backups {
		if b.Status == status {
			n++
		}
	}
	return n
}

func extractString(m map[string]interface{}, key, def string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return def
}

func extractStringSlice(m map[string]interface{}, key string) []string {
	if v, ok := m[key]; ok {
		switch val := v.(type) {
		case []string:
			return val
		case []interface{}:
			result := make([]string, 0, len(val))
			for _, item := range val {
				if s, ok := item.(string); ok {
					result = append(result, s)
				}
			}
			return result
		}
	}
	return nil
}

// ─────────────────────────────────────────────
// PORT TRACKER
// ─────────────────────────────────────────────
