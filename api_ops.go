package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"nettools/internal/api"
	"nettools/internal/audit"
	"nettools/internal/db"
	"nettools/internal/db/models"
	"nettools/internal/diff"
	"nettools/internal/logger"
	"nettools/internal/playbook"
	"nettools/internal/ssh"

	"gorm.io/gorm"
)

// This file exposes the NetTools engine through the API registry. Handlers
// only translate API inputs into calls to the App methods used by the desktop
// interface, so both share the same business logic.

// ─── Shared API types ────────────────────────────────────────

// IDInput identifies a resource by path.
type IDInput struct {
	ID string `json:"id" in:"path" required:"true"`
}

// FileContent carries an exported file.
type FileContent struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Encoding    string `json:"encoding" enum:"utf-8,base64" doc:"utf-8 for text formats, base64 for binary formats (xlsx, zip)."`
	Size        int    `json:"size"`
	SHA256      string `json:"sha256"`
	Content     string `json:"content"`
}

func fileContent(filename, contentType string, data []byte, binary bool) FileContent {
	sum := sha256.Sum256(data)
	fc := FileContent{Filename: filename, ContentType: contentType, Size: len(data), SHA256: hex.EncodeToString(sum[:])}
	if binary {
		fc.Encoding, fc.Content = "base64", base64.StdEncoding.EncodeToString(data)
	} else {
		fc.Encoding, fc.Content = "utf-8", string(data)
	}
	return fc
}

// writeTemp runs an existing file writer and returns the produced bytes.
func writeTemp(pattern string, write func(path string) error) ([]byte, error) {
	dir, err := os.MkdirTemp("", "nettools-api-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, pattern)
	if err := write(path); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// DeletedResult confirms a deletion.
type DeletedResult struct {
	ID      string `json:"id"`
	Deleted bool   `json:"deleted"`
}

// CountResult reports a number of affected items.
type CountResult struct {
	Count int `json:"count"`
}

// ─── Group restrictions ─────────────────────────────────────

func loadDevices(ids []string) ([]models.Device, error) {
	var devices []models.Device
	if len(ids) == 0 {
		return devices, nil
	}
	if err := db.DB.Where("id IN ?", ids).Find(&devices).Error; err != nil {
		return nil, err
	}
	return devices, nil
}

// apiCheckDevices verifies that every device exists and is reachable by the
// caller's group restrictions.
func apiCheckDevices(ctx context.Context, ids []string) ([]models.Device, error) {
	devices, err := loadDevices(ids)
	if err != nil {
		return nil, err
	}
	byID := map[string]models.Device{}
	for _, d := range devices {
		byID[d.ID] = d
	}
	p := api.PrincipalFrom(ctx)
	ordered := make([]models.Device, 0, len(ids))
	var missing []string
	for _, id := range ids {
		d, ok := byID[id]
		if !ok {
			missing = append(missing, id)
			continue
		}
		if !p.GroupAllowed(d.GroupID) {
			return nil, api.Forbidden("device %s is outside the groups allowed for this key", id)
		}
		ordered = append(ordered, d)
	}
	if len(missing) > 0 {
		e := api.NotFound("unknown device id(s): %s", strings.Join(missing, ", "))
		e.Details = missing
		return nil, e
	}
	return ordered, nil
}

func filterDevices(ctx context.Context, devices []models.Device) []models.Device {
	p := api.PrincipalFrom(ctx)
	if !p.Restricted() {
		return devices
	}
	out := make([]models.Device, 0, len(devices))
	for _, d := range devices {
		if p.GroupAllowed(d.GroupID) {
			out = append(out, d)
		}
	}
	return out
}

func deviceAllowed(ctx context.Context, deviceID string) error {
	_, err := apiCheckDevices(ctx, []string{deviceID})
	return err
}

// DeviceTarget summarizes a device in previews.
type DeviceTarget struct {
	ID         string `json:"id"`
	IP         string `json:"ip"`
	Hostname   string `json:"hostname"`
	Vendor     string `json:"vendor"`
	GroupName  string `json:"group_name"`
	Credential string `json:"credential" enum:"ok,missing" doc:"Whether credentials can be resolved for SSH."`
}

func (a *App) targets(devices []models.Device, fallbackCred string) []DeviceTarget {
	out := make([]DeviceTarget, 0, len(devices))
	for _, d := range devices {
		cred := d.CredentialID
		if cred == "" {
			cred = fallbackCred
		}
		status := "ok"
		if _, _, _, err := a.getCredentials(cred); err != nil {
			status = "missing"
		}
		out = append(out, DeviceTarget{ID: d.ID, IP: d.IP, Hostname: d.Hostname, Vendor: d.Vendor, GroupName: d.GroupName, Credential: status})
	}
	return out
}

// ─── Inventory types ────────────────────────────────────────

// DeviceListInput filters the inventory.
type DeviceListInput struct {
	Vendor             string   `json:"vendor" doc:"Exact vendor (cisco, aruba, allied, huawei, fortinet...)."`
	GroupID            string   `json:"group_id" doc:"Group ID; 'none' for unassigned devices."`
	ConnectivityStatus string   `json:"connectivity_status" enum:"unknown,reachable,unreachable"`
	IPs                []string `json:"ips" doc:"Only these IP addresses (comma-separated)."`
}

// DeviceInput creates a device.
type DeviceInput struct {
	IP           string `json:"ip" required:"true" doc:"IPv4/IPv6 management address (unique)." example:"192.0.2.10"`
	Hostname     string `json:"hostname" max:"255"`
	Vendor       string `json:"vendor" max:"64" doc:"cisco, aruba, allied, huawei, fortinet, unknown..."`
	Model        string `json:"model" max:"255"`
	OSVersion    string `json:"os_version" max:"255"`
	Location     string `json:"location" max:"255"`
	Contact      string `json:"contact" max:"255"`
	SerialNumber string `json:"serial_number" max:"255"`
	MACAddress   string `json:"mac_address" max:"64"`
	Tags         string `json:"tags" max:"2000" doc:"JSON array string, e.g. [\"core\"]."`
	Description  string `json:"description" max:"2000"`
	SNMPVersion  string `json:"snmp_version" enum:"v1,v2c,v3"`
	SNMPPort     int    `json:"snmp_port" min:"1" maxval:"65535"`
	SSHPort      int    `json:"ssh_port" min:"1" maxval:"65535"`
	CredentialID string `json:"credential_id"`
	GroupID      string `json:"group_id"`
	// HostKeyPolicy "legacy" skips SSH host-key verification for this device.
	HostKeyPolicy string `json:"host_key_policy" enum:",legacy" doc:"Empty (verify the SSH host key) or legacy (old device: no verification). Requires credentials:write."`
}

// DevicePatch updates selected device fields.
type DevicePatch struct {
	ID           string  `json:"id" in:"path" required:"true"`
	IP           *string `json:"ip"`
	Hostname     *string `json:"hostname"`
	Vendor       *string `json:"vendor"`
	Model        *string `json:"model"`
	OSVersion    *string `json:"os_version"`
	Location     *string `json:"location"`
	Contact      *string `json:"contact"`
	SerialNumber *string `json:"serial_number"`
	MACAddress   *string `json:"mac_address"`
	Tags         *string `json:"tags"`
	Description  *string `json:"description"`
	SNMPVersion  *string `json:"snmp_version"`
	SNMPPort     *int    `json:"snmp_port"`
	SSHPort      *int    `json:"ssh_port"`
	CredentialID *string `json:"credential_id"`
	GroupID      *string `json:"group_id" doc:"Group ID, or empty string to unassign."`
	// HostKeyPolicy: see DeviceInput.
	HostKeyPolicy *string `json:"host_key_policy" enum:",legacy" doc:"Empty (verify the SSH host key) or legacy (no verification). Requires credentials:write."`
}

// DeviceChange previews an update.
type DeviceChange struct {
	Before models.Device `json:"before"`
	After  models.Device `json:"after"`
}

// ExportInput selects an export.
type ExportInput struct {
	Format    string   `json:"format" enum:"json,csv,xlsx" doc:"Default json."`
	DeviceIDs []string `json:"device_ids" doc:"Devices to export (comma-separated); empty = all accessible devices."`
}

// ImportInput imports devices.
type ImportInput struct {
	Devices []models.Device `json:"devices" required:"true" max:"10000" doc:"Devices in the NetTools JSON export format. Existing IPs are merged."`
}

// ImportPreview summarizes an import.
type ImportPreview struct {
	Total    int      `json:"total"`
	New      int      `json:"new"`
	Existing int      `json:"existing"`
	Invalid  []string `json:"invalid"`
}

// ImportResult reports an import.
type ImportResult struct {
	Imported int `json:"imported"`
}

// ConnectionTest is the result of an SSH connectivity test.
type ConnectionTest struct {
	DeviceID string `json:"device_id"`
	Success  bool   `json:"success"`
	Error    string `json:"error,omitempty"`
}

func validIP(ip string) bool { return net.ParseIP(strings.TrimSpace(ip)) != nil }

func (a *App) resolveGroup(groupID string) (string, string, error) {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return "", "", nil
	}
	var g models.DeviceGroup
	if err := db.DB.First(&g, "id = ?", groupID).Error; err != nil {
		return "", "", api.BadRequest("unknown group_id %s", groupID)
	}
	return g.ID, g.Name, nil
}

func checkCredential(id string) error {
	if id == "" {
		return nil
	}
	var c models.Credential
	if err := db.DB.First(&c, "id = ?", id).Error; err != nil {
		return api.BadRequest("unknown credential_id %s", id)
	}
	return nil
}

// credentialGuard prevents a key without credentials:write from redirecting
// stored credentials: pointing a device that uses a credential to another
// address or port, attaching a credential, or disabling host-key verification
// would let it collect the secrets on a host it controls.
func credentialGuard(ctx context.Context, before *models.Device, after models.Device) error {
	p := api.PrincipalFrom(ctx)
	if p == nil || p.HasScope("credentials:write") {
		return nil
	}
	var reason string
	switch {
	case before == nil && after.CredentialID != "":
		reason = "associer un identifiant"
	case after.HostKeyPolicy != "" && (before == nil || before.HostKeyPolicy != after.HostKeyPolicy):
		reason = "désactiver la vérification de la clé d'hôte SSH"
	case before != nil && after.CredentialID != "" && after.CredentialID != before.CredentialID:
		reason = "changer l'identifiant"
	case before != nil && after.CredentialID != "" && (after.IP != before.IP || after.SSHPort != before.SSHPort || after.SNMPPort != before.SNMPPort):
		reason = "changer l'adresse ou le port d'un équipement qui utilise un identifiant"
	default:
		return nil
	}
	return api.Errorf(403, "forbidden", "le scope credentials:write est requis pour %s", reason)
}

func importGuard(ctx context.Context, devices []models.Device) error {
	p := api.PrincipalFrom(ctx)
	if p == nil || p.HasScope("credentials:write") {
		return nil
	}
	for _, d := range devices {
		if d.CredentialID != "" || d.HostKeyPolicy != "" {
			return api.Errorf(403, "forbidden", "le scope credentials:write est requis pour importer des équipements avec un identifiant ou une politique de clé d'hôte (%s)", d.IP)
		}
	}
	return nil
}

func (a *App) buildDevice(in *DeviceInput) (models.Device, error) {
	if !validIP(in.IP) {
		return models.Device{}, api.BadRequest("invalid ip %q", in.IP)
	}
	if err := checkCredential(in.CredentialID); err != nil {
		return models.Device{}, err
	}
	gid, gname, err := a.resolveGroup(in.GroupID)
	if err != nil {
		return models.Device{}, err
	}
	d := models.Device{
		IP: strings.TrimSpace(in.IP), Hostname: in.Hostname, Vendor: strings.ToLower(in.Vendor), Model: in.Model,
		OSVersion: in.OSVersion, Location: in.Location, Contact: in.Contact, SerialNumber: in.SerialNumber,
		MACAddress: in.MACAddress, Tags: in.Tags, Description: in.Description, SNMPVersion: in.SNMPVersion,
		SNMPPort: in.SNMPPort, SSHPort: in.SSHPort, CredentialID: in.CredentialID, GroupID: gid, GroupName: gname,
		ConnectivityStatus: "unknown", HostKeyPolicy: in.HostKeyPolicy,
	}
	if d.Vendor == "" {
		d.Vendor = "unknown"
	}
	if d.SNMPPort == 0 {
		d.SNMPPort = 161
	}
	if d.SSHPort == 0 {
		d.SSHPort = 22
	}
	return d, nil
}

func (a *App) patchDevice(in *DevicePatch) (DeviceChange, error) {
	var d models.Device
	if err := db.DB.First(&d, "id = ?", in.ID).Error; err != nil {
		return DeviceChange{}, err
	}
	before := d
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	if in.IP != nil && !validIP(*in.IP) {
		return DeviceChange{}, api.BadRequest("invalid ip %q", *in.IP)
	}
	set(&d.IP, in.IP)
	set(&d.Hostname, in.Hostname)
	set(&d.Vendor, in.Vendor)
	set(&d.Model, in.Model)
	set(&d.OSVersion, in.OSVersion)
	set(&d.Location, in.Location)
	set(&d.Contact, in.Contact)
	set(&d.SerialNumber, in.SerialNumber)
	set(&d.MACAddress, in.MACAddress)
	set(&d.Tags, in.Tags)
	set(&d.Description, in.Description)
	set(&d.SNMPVersion, in.SNMPVersion)
	if in.SNMPPort != nil {
		d.SNMPPort = *in.SNMPPort
	}
	if in.SSHPort != nil {
		d.SSHPort = *in.SSHPort
	}
	if in.CredentialID != nil {
		if err := checkCredential(*in.CredentialID); err != nil {
			return DeviceChange{}, err
		}
		d.CredentialID = *in.CredentialID
	}
	if in.GroupID != nil {
		gid, gname, err := a.resolveGroup(*in.GroupID)
		if err != nil {
			return DeviceChange{}, err
		}
		d.GroupID, d.GroupName = gid, gname
	}
	if in.HostKeyPolicy != nil {
		if *in.HostKeyPolicy != "" && *in.HostKeyPolicy != "legacy" {
			return DeviceChange{}, api.BadRequest("host_key_policy must be empty or legacy")
		}
		d.HostKeyPolicy = *in.HostKeyPolicy
	}
	return DeviceChange{Before: before, After: d}, nil
}

func importPreview(devices []models.Device) ImportPreview {
	pv := ImportPreview{Total: len(devices), Invalid: []string{}}
	for _, d := range devices {
		if !validIP(d.IP) {
			pv.Invalid = append(pv.Invalid, d.IP)
			continue
		}
		var existing models.Device
		if db.DB.Where("ip = ?", strings.TrimSpace(d.IP)).First(&existing).Error == nil {
			pv.Existing++
		} else {
			pv.New++
		}
	}
	return pv
}

// ─── Groups types ────────────────────────────────────────────

// GroupInput creates a group.
type GroupInput struct {
	Name        string `json:"name" required:"true" max:"100"`
	Description string `json:"description" max:"2000"`
}

// GroupUpdate renames or describes a group.
type GroupUpdate struct {
	ID          string `json:"id" in:"path" required:"true"`
	Name        string `json:"name" required:"true" max:"100"`
	Description string `json:"description" max:"2000"`
}

// GroupDetail is a group with its devices.
type GroupDetail struct {
	models.DeviceGroup
	Devices []models.Device `json:"devices"`
}

// GroupSummary is a group with its device count.
type GroupSummary struct {
	models.DeviceGroup
	DeviceCount int `json:"device_count"`
}

// AssignInput moves devices into a group.
type AssignInput struct {
	GroupID   string   `json:"group_id" doc:"Target group ID; empty to unassign."`
	DeviceIDs []string `json:"device_ids" required:"true" max:"10000"`
}

// ─── Credentials types ──────────────────────────────────────

// CredentialBody creates or updates a credential. Secrets are write-only.
type CredentialBody struct {
	ID               string `json:"id" in:"path" doc:"Only for updates."`
	Name             string `json:"name" required:"true" max:"200"`
	Username         string `json:"username" max:"200"`
	Password         string `json:"password" max:"1024" doc:"Write-only; never returned. Empty keeps the stored value on update."`
	PrivateKey       string `json:"private_key" max:"20000" doc:"Write-only PEM SSH key."`
	SNMPCommunity    string `json:"snmp_community" max:"256" doc:"Write-only."`
	SNMPAuthKey      string `json:"snmp_auth_key" max:"256" doc:"Write-only."`
	SNMPPrivKey      string `json:"snmp_priv_key" max:"256" doc:"Write-only."`
	SNMPVersion      string `json:"snmp_version" enum:"v1,v2c,v3"`
	SNMPAuthProtocol string `json:"snmp_auth_protocol"`
	SNMPPrivProtocol string `json:"snmp_priv_protocol"`
	SNMPUsername     string `json:"snmp_username"`
}

func (c CredentialBody) toInput() CredentialInput {
	return CredentialInput{ID: c.ID, Name: c.Name, Username: c.Username, Password: c.Password, PrivateKey: c.PrivateKey,
		SNMPCommunity: c.SNMPCommunity, SNMPAuthKey: c.SNMPAuthKey, SNMPPrivKey: c.SNMPPrivKey, SNMPVersion: c.SNMPVersion,
		SNMPAuthProtocol: c.SNMPAuthProtocol, SNMPPrivProtocol: c.SNMPPrivProtocol, SNMPUsername: c.SNMPUsername}
}

// ─── Discovery types ────────────────────────────────────────

// ScanInput describes an SNMP discovery.
type ScanInput struct {
	CIDR         string   `json:"cidr" doc:"Network to scan (e.g. 192.0.2.0/24) or single IP." example:"192.0.2.0/24"`
	IPList       []string `json:"ip_list" max:"4096" doc:"Explicit list of IPs (alternative to cidr)."`
	CredentialID string   `json:"credential_id" doc:"SNMP credential (v2c community or v3 USM)."`
	Community    string   `json:"community" max:"256" doc:"SNMP v2c community override (write-only, not logged)."`
	Workers      int      `json:"workers" min:"1" maxval:"256"`
	TimeoutSec   int      `json:"timeout_sec" min:"1" maxval:"30"`
}

// ScanPreview summarizes a scan before it runs.
type ScanPreview struct {
	Targets    int      `json:"targets"`
	Sample     []string `json:"sample"`
	SNMP       string   `json:"snmp_version"`
	Workers    int      `json:"workers"`
	TimeoutSec int      `json:"timeout_sec"`
}

// SNMPTestInput tests one host.
type SNMPTestInput struct {
	IP           string `json:"ip" required:"true"`
	CredentialID string `json:"credential_id"`
	Community    string `json:"community" max:"256" doc:"v2c community if no credential is given (write-only)."`
	Version      string `json:"version" enum:"v1,v2c"`
	TimeoutSec   int    `json:"timeout_sec" min:"1" maxval:"30"`
}

// ─── Backups types ──────────────────────────────────────────

// BackupInput launches configuration backups.
type BackupInput struct {
	DeviceIDs    []string `json:"device_ids" max:"5000"`
	GroupID      string   `json:"group_id" doc:"Back up every device of this group (combined with device_ids)."`
	IPList       []string `json:"ip_list" max:"5000" doc:"IPs outside the inventory (not allowed for group-restricted keys)."`
	ConfigType   string   `json:"config_type" enum:"running,startup" doc:"Default running."`
	CredentialID string   `json:"credential_id" doc:"Fallback credential for devices without one."`
	Username     string   `json:"username" max:"200" doc:"Inline username override (not stored)."`
	Password     string   `json:"password" max:"1024" doc:"Inline password override (write-only, never logged)."`
}

// BackupPreview lists what a backup run would do.
type BackupPreview struct {
	ConfigType string         `json:"config_type"`
	Devices    []DeviceTarget `json:"devices"`
	ExtraIPs   []string       `json:"extra_ips"`
}

// BackupListInput filters backups.
type BackupListInput struct {
	DeviceID string `json:"device_id"`
	Status   string `json:"status" enum:"success,suspect,failed"`
}

// BackupContentInput reads a backup.
type BackupContentInput struct {
	ID  string `json:"id" in:"path" required:"true"`
	Raw bool   `json:"raw" doc:"Return unmasked content (scope backups:raw). By default lines with secrets are masked."`
}

// BackupContent is a backup file content.
type BackupContent struct {
	BackupID string `json:"backup_id"`
	Redacted bool   `json:"redacted"`
	Lines    int    `json:"lines"`
	Content  string `json:"content"`
}

// BackupCompareInput compares two backups.
type BackupCompareInput struct {
	BackupA string `json:"backup_a" required:"true"`
	BackupB string `json:"backup_b" required:"true"`
}

// BackupZipInput exports backups.
type BackupZipInput struct {
	BackupIDs []string `json:"backup_ids" required:"true" max:"1000"`
}

func redactConfig(content string) string { return api.RedactText(content) }

func (a *App) backupDevice(ctx context.Context, backupID string) (models.Backup, error) {
	var b models.Backup
	if err := db.DB.First(&b, "id = ?", backupID).Error; err != nil {
		return b, err
	}
	if p := api.PrincipalFrom(ctx); p.Restricted() {
		var d models.Device
		if err := db.DB.First(&d, "id = ?", b.DeviceID).Error; err != nil || !p.GroupAllowed(d.GroupID) {
			return b, api.Forbidden("backup %s is outside the groups allowed for this key", backupID)
		}
	}
	return b, nil
}

// ─── Commands and playbooks types ───────────────────────────

// CommandsInput runs CLI commands on devices.
type CommandsInput struct {
	DeviceIDs []string `json:"device_ids" max:"1000" doc:"Target devices (or use group_id)."`
	GroupID   string   `json:"group_id" doc:"Run on every device of this group."`
	Commands  []string `json:"commands" required:"true" max:"100" doc:"CLI commands, executed in order in one interactive session per device."`
}

// CommandResult is the output of commands on one device.
type CommandResult struct {
	DeviceID   string            `json:"device_id"`
	IP         string            `json:"ip"`
	Outputs    map[string]string `json:"outputs" doc:"command -> output"`
	Error      string            `json:"error,omitempty"`
	DurationMs int64             `json:"duration_ms"`
}

// CommandsPreview shows what would be executed.
type CommandsPreview struct {
	Devices         []DeviceTarget `json:"devices"`
	Commands        []string       `json:"commands"`
	ReadOnly        bool           `json:"read_only" doc:"True when every command is a read-only show/display/get command."`
	RequiresConfirm bool           `json:"requires_confirmation"`
}

// TerminalInput runs one command on one device.
type TerminalInput struct {
	ID           string `json:"id" in:"path" required:"true"`
	Command      string `json:"command" required:"true" max:"2000"`
	CredentialID string `json:"credential_id" doc:"Fallback credential when the device has none."`
}

// TerminalResult is the output of a terminal command.
type TerminalResult struct {
	DeviceID string `json:"device_id"`
	Command  string `json:"command"`
	Output   string `json:"output"`
}

var readOnlyCommandRe = regexp.MustCompile(`(?i)^\s*(show|display|get|ping|traceroute|tracert|dir|more|terminal length|terminal width|screen-length|no page|terminal pager)\b`)

// pipeWriteRe detects output modifiers that write files (Cisco "| redirect",
// "| tee", "| append", Huawei/HPE "| save"...): such commands are not read-only.
var pipeWriteRe = regexp.MustCompile(`(?i)\|\s*(redirect|tee|append|save|copy|out)\b`)

func commandsReadOnly(cmds []string) bool {
	if len(cmds) == 0 {
		return false
	}
	for _, c := range cmds {
		if !readOnlyCommandRe.MatchString(c) || strings.ContainsAny(c, ";\r\n>") || pipeWriteRe.MatchString(c) {
			return false
		}
	}
	return true
}

func validateCommands(cmds []string) error {
	for _, c := range cmds {
		if strings.TrimSpace(c) == "" {
			return api.BadRequest("empty command")
		}
		if strings.ContainsAny(c, "\r\n\x00") {
			return api.BadRequest("commands must be single lines (no CR/LF/NUL)")
		}
		if len(c) > 2000 {
			return api.BadRequest("command too long")
		}
	}
	return nil
}

// PlaybookInput creates or updates a playbook.
type PlaybookInput struct {
	ID          string `json:"id" in:"path" doc:"Only for updates."`
	Name        string `json:"name" required:"true" max:"200"`
	Description string `json:"description" max:"2000"`
	Content     string `json:"content" required:"true" max:"200000" doc:"Playbook YAML (name, timeout, executor, steps[name, command|commands, expect, on_error])."`
}

// PlaybookValidateInput validates YAML.
type PlaybookValidateInput struct {
	Content string `json:"content" required:"true" max:"200000"`
}

// PlaybookPlan is the parsed playbook.
type PlaybookPlan struct {
	Name     string         `json:"name"`
	Executor string         `json:"executor"`
	Timeout  string         `json:"timeout"`
	Steps    []PlaybookStep `json:"steps"`
}

// PlaybookStep is one parsed step.
type PlaybookStep struct {
	Name     string   `json:"name"`
	Commands []string `json:"commands"`
	Expect   string   `json:"expect,omitempty"`
	OnError  string   `json:"on_error"`
}

// PlaybookRunInput runs a playbook.
type PlaybookRunInput struct {
	ID           string   `json:"id" in:"path" required:"true"`
	DeviceIDs    []string `json:"device_ids" max:"1000"`
	GroupID      string   `json:"group_id" doc:"Run on every device of this group."`
	CredentialID string   `json:"credential_id" doc:"Fallback credential for devices without one."`
}

// PlaybookRunPreview shows the deployment plan.
type PlaybookRunPreview struct {
	Playbook PlaybookPlan   `json:"playbook"`
	Devices  []DeviceTarget `json:"devices"`
	Warning  string         `json:"warning"`
}

// PlaybookDeviceResult is the playbook outcome on one device.
type PlaybookDeviceResult struct {
	DeviceID string                `json:"device_id"`
	DeviceIP string                `json:"device_ip"`
	Status   string                `json:"status"`
	TotalMs  int64                 `json:"total_ms"`
	Steps    []playbook.StepResult `json:"steps"`
}

func planOf(def *playbook.PlaybookDef) PlaybookPlan {
	plan := PlaybookPlan{Name: def.Name, Executor: def.Executor, Timeout: def.Timeout}
	if plan.Executor == "" {
		plan.Executor = "native"
	}
	for _, st := range def.Steps {
		cmds := st.Commands
		if len(cmds) == 0 && st.Command != "" {
			cmds = []string{st.Command}
		}
		onErr := st.OnError
		if onErr == "" {
			onErr = "abort"
		}
		plan.Steps = append(plan.Steps, PlaybookStep{Name: st.Name, Commands: cmds, Expect: st.Expect, OnError: onErr})
	}
	return plan
}

// resolveTargets merges explicit device IDs and a group.
func resolveTargets(ctx context.Context, ids []string, groupID string) ([]models.Device, error) {
	all := append([]string(nil), ids...)
	if groupID != "" {
		var g models.DeviceGroup
		if err := db.DB.First(&g, "id = ?", groupID).Error; err != nil {
			return nil, api.BadRequest("unknown group_id %s", groupID)
		}
		var members []models.Device
		db.DB.Where("group_id = ?", groupID).Order("hostname, ip").Find(&members)
		for _, d := range members {
			all = append(all, d.ID)
		}
	}
	seen := map[string]bool{}
	var uniq []string
	for _, id := range all {
		if !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	if len(uniq) == 0 {
		return nil, api.BadRequest("no target device: provide device_ids or a non-empty group_id")
	}
	return apiCheckDevices(ctx, uniq)
}

func deviceIDs(devices []models.Device) []string {
	ids := make([]string, len(devices))
	for i, d := range devices {
		ids[i] = d.ID
	}
	return ids
}

// ─── Audit, diff, scheduler, logs, settings types ───────────

// AuditRunInput runs a compliance audit.
type AuditRunInput struct {
	DeviceIDs []string `json:"device_ids" max:"5000"`
	GroupID   string   `json:"group_id"`
	RuleIDs   []string `json:"rule_ids" doc:"Rules to evaluate; empty = all enabled rules."`
}

// AuditRuleInput creates or updates an audit rule.
type AuditRuleInput struct {
	ID          string `json:"id" in:"path" doc:"Only for updates."`
	Name        string `json:"name" required:"true" max:"200"`
	Description string `json:"description" max:"2000"`
	Category    string `json:"category" max:"200"`
	Risk        string `json:"risk" max:"2000"`
	Pattern     string `json:"pattern" required:"true" max:"2000" doc:"Regular expression (multi-line); 'p1 AND p2' for several patterns."`
	MustMatch   bool   `json:"must_match" doc:"true: the pattern must be present; false: it must be absent."`
	Vendor      string `json:"vendor" doc:"Empty for every vendor."`
	Severity    string `json:"severity" enum:"critical,high,medium,low"`
	Remediation string `json:"remediation" max:"5000"`
	Enabled     *bool  `json:"enabled" doc:"Default true."`
}

// DiffInput compares two texts.
type DiffInput struct {
	TextA            string   `json:"text_a" max:"5000000"`
	TextB            string   `json:"text_b" max:"5000000"`
	IgnorePatterns   []string `json:"ignore_patterns" max:"100"`
	IgnoreCase       bool     `json:"ignore_case"`
	IgnoreWhitespace bool     `json:"ignore_whitespace"`
	TrimTrailing     bool     `json:"trim_trailing"`
	NameA            string   `json:"name_a" doc:"Label for HTML export."`
	NameB            string   `json:"name_b" doc:"Label for HTML export."`
}

func (d DiffInput) req() DiffRequest {
	return DiffRequest{TextA: d.TextA, TextB: d.TextB, IgnorePatterns: d.IgnorePatterns, IgnoreCase: d.IgnoreCase, IgnoreWhitespace: d.IgnoreWhitespace, TrimTrailing: d.TrimTrailing}
}

// ScheduledJobInput creates or updates a scheduled job.
type ScheduledJobInput struct {
	ID             string         `json:"id" in:"path" doc:"Only for updates."`
	Name           string         `json:"name" required:"true" max:"200"`
	JobType        string         `json:"job_type" required:"true" enum:"scan,backup,audit,playbook,ssh_command"`
	CronExpression string         `json:"cron_expression" required:"true" doc:"6-field cron with seconds, e.g. '0 0 2 * * *' (02:00 daily)."`
	Payload        map[string]any `json:"payload" doc:"Job parameters: cidr/credential_id (scan), device_ids/config_type/credential_id (backup), device_ids (audit), playbook_id/device_ids (playbook), device_ids/commands (ssh_command)."`
	Enabled        *bool          `json:"enabled" doc:"Default true."`
}

// ToggleInput enables or disables a job.
type ToggleInput struct {
	ID      string `json:"id" in:"path" required:"true"`
	Enabled bool   `json:"enabled"`
}

// AuditLogInput filters the audit log.
type AuditLogInput struct {
	Action string `json:"action" doc:"Substring searched in action, entity type and details."`
	Limit  int    `json:"limit" maxval:"5000" doc:"Default 200."`
	Offset int    `json:"offset"`
}

// LogFileInput reads a log file.
type LogFileInput struct {
	Name string `json:"name" in:"path" required:"true"`
	Tail int    `json:"tail" maxval:"100000" doc:"Only the last N lines."`
}

// SettingsInput updates settings (omitted fields are kept).
type SettingsInput struct {
	Theme              *string `json:"theme" enum:"dark,light"`
	Language           *string `json:"language"`
	BackupDir          *string `json:"backup_dir" doc:"Absolute local path; network shares and system locations are refused. Requires api:admin."`
	MaxWorkers         *int    `json:"max_workers" min:"1" maxval:"512"`
	LogRetentionDays   *int    `json:"log_retention_days" maxval:"3650"`
	EphemeralInventory *bool   `json:"ephemeral_inventory"`
	// Changing these two settings requires the api:admin scope.
	AllowedNetworks *[]string `json:"allowed_networks" max:"256" doc:"Authorized network scope for API, MCP and scheduled operations (CIDR or IP); empty list = no restriction. Requires api:admin."`
}

// SettingsChange previews a settings update.
type SettingsChange struct {
	Before AppSettings `json:"before"`
	After  AppSettings `json:"after"`
}

// TaskInput names an engine task.
type TaskInput struct {
	Type string `json:"type" in:"path" required:"true" enum:"scan,backup,playbook"`
}

// TaskStopResult reports cancellations.
type TaskStopResult struct {
	Engine        string `json:"engine" doc:"stopped or nothing_running"`
	CancelledJobs int    `json:"cancelled_jobs"`
}

func (a *App) applySettings(ctx context.Context, in *SettingsInput) (SettingsChange, error) {
	cur, err := a.GetSettings()
	if err != nil {
		return SettingsChange{}, err
	}
	if (in.BackupDir != nil || in.AllowedNetworks != nil) && !api.PrincipalFrom(ctx).HasScope("api:admin") {
		return SettingsChange{}, api.Forbidden("changing backup_dir or allowed_networks requires the api:admin scope")
	}
	next := *cur
	if in.Theme != nil {
		next.Theme = *in.Theme
	}
	if in.Language != nil {
		next.Language = *in.Language
	}
	if in.BackupDir != nil {
		if err := validateStorageDir(*in.BackupDir, false); err != nil {
			return SettingsChange{}, api.BadRequest("%v", err)
		}
		next.BackupDir = *in.BackupDir
	}
	if in.AllowedNetworks != nil {
		_, nets, err := parseNetworks(*in.AllowedNetworks)
		if err != nil {
			return SettingsChange{}, api.BadRequest("%v", err)
		}
		if nets == nil {
			nets = []string{}
		}
		next.AllowedNetworks = nets
	}
	if in.MaxWorkers != nil {
		next.MaxWorkers = *in.MaxWorkers
	}
	if in.LogRetentionDays != nil {
		next.LogRetentionDays = *in.LogRetentionDays
	}
	if in.EphemeralInventory != nil {
		next.EphemeralInventory = *in.EphemeralInventory
	}
	return SettingsChange{Before: *cur, After: next}, nil
}

func notFoundIfMissing(model any, id string) error {
	if err := db.DB.First(model, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return api.NotFound("%s not found", id)
		}
		return err
	}
	return nil
}

// ─── Registration ───────────────────────────────────────────

func (a *App) registerAPIOperations(r *api.Registry) {
	a.registerInventoryOps(r)
	a.registerExecutionOps(r)
	a.registerAdminOps(r)
	a.registerDesktopOps(r)
	a.registerHostKeyOps(r)
}

func (a *App) registerInventoryOps(r *api.Registry) {
	r.Add(
		api.Define(api.Operation{ID: "inventory.devices.list", Method: "GET", Path: "/devices", Tag: "inventory", Scope: "inventory:read", Risk: api.RiskRead, GroupAware: true, Paginated: true, Idempotent: true,
			Summary: "Lister les équipements", Description: "Inventaire filtrable (fabricant, groupe, état, IP) et paginé ; q recherche dans tous les champs."},
			func(ctx context.Context, in *DeviceListInput) ([]models.Device, error) {
				devices, err := a.GetDevices()
				if err != nil {
					return nil, err
				}
				ips := map[string]bool{}
				for _, ip := range in.IPs {
					ips[strings.TrimSpace(ip)] = true
				}
				out := []models.Device{}
				for _, d := range filterDevices(ctx, devices) {
					if in.Vendor != "" && !strings.EqualFold(d.Vendor, in.Vendor) {
						continue
					}
					if in.GroupID == "none" && d.GroupID != "" || in.GroupID != "" && in.GroupID != "none" && d.GroupID != in.GroupID {
						continue
					}
					if in.ConnectivityStatus != "" && d.ConnectivityStatus != in.ConnectivityStatus {
						continue
					}
					if len(ips) > 0 && !ips[d.IP] {
						continue
					}
					out = append(out, d)
				}
				return out, nil
			}),
		api.Define(api.Operation{ID: "inventory.devices.get", Method: "GET", Path: "/devices/{id}", Tag: "inventory", Scope: "inventory:read", Risk: api.RiskRead, GroupAware: true, Idempotent: true,
			Summary: "Consulter un équipement", Description: "Détail complet d'un équipement de l'inventaire."},
			func(ctx context.Context, in *IDInput) (models.Device, error) {
				devices, err := apiCheckDevices(ctx, []string{in.ID})
				if err != nil {
					return models.Device{}, err
				}
				return devices[0], nil
			}),
		api.WithDryRun(api.Define(api.Operation{ID: "inventory.devices.create", Method: "POST", Path: "/devices", Tag: "inventory", Scope: "inventory:write", Risk: api.RiskWrite,
			Summary: "Ajouter un équipement", Description: "Crée un équipement ; l'adresse IP doit être unique."},
			func(ctx context.Context, in *DeviceInput) (*models.Device, error) {
				d, err := a.buildDevice(in)
				if err != nil {
					return nil, err
				}
				if err := credentialGuard(ctx, nil, d); err != nil {
					return nil, err
				}
				return a.SaveDevice(d)
			}),
			func(ctx context.Context, in *DeviceInput) (any, error) {
				d, err := a.buildDevice(in)
				if err != nil {
					return nil, err
				}
				if err := credentialGuard(ctx, nil, d); err != nil {
					return nil, err
				}
				var existing models.Device
				if db.DB.Where("ip = ?", d.IP).First(&existing).Error == nil {
					return nil, api.Conflict("a device with ip %s already exists (%s)", d.IP, existing.ID)
				}
				return map[string]any{"would_create": d}, nil
			}),
		api.WithDryRun(api.Define(api.Operation{ID: "inventory.devices.update", Method: "PATCH", Path: "/devices/{id}", Tag: "inventory", Scope: "inventory:write", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Modifier un équipement", Description: "Mise à jour partielle : seuls les champs fournis sont modifiés."},
			func(ctx context.Context, in *DevicePatch) (*models.Device, error) {
				ch, err := a.patchDevice(in)
				if err != nil {
					return nil, err
				}
				if err := credentialGuard(ctx, &ch.Before, ch.After); err != nil {
					return nil, err
				}
				return a.SaveDevice(ch.After)
			}),
			func(ctx context.Context, in *DevicePatch) (any, error) {
				ch, err := a.patchDevice(in)
				if err != nil {
					return nil, err
				}
				return ch, credentialGuard(ctx, &ch.Before, ch.After)
			}),
		api.WithDryRun(api.Define(api.Operation{ID: "inventory.devices.delete", Method: "DELETE", Path: "/devices/{id}", Tag: "inventory", Scope: "inventory:write", Risk: api.RiskDestructive, Idempotent: true,
			Summary: "Supprimer un équipement", Description: "Retire l'équipement de l'inventaire (ses sauvegardes restent sur disque)."},
			func(ctx context.Context, in *IDInput) (DeletedResult, error) {
				if err := notFoundIfMissing(&models.Device{}, in.ID); err != nil {
					return DeletedResult{}, err
				}
				return DeletedResult{ID: in.ID, Deleted: true}, a.DeleteDevice(in.ID)
			}),
			func(ctx context.Context, in *IDInput) (any, error) {
				var d models.Device
				if err := notFoundIfMissing(&d, in.ID); err != nil {
					return nil, err
				}
				var backups int64
				db.DB.Model(&models.Backup{}).Where("device_id = ?", in.ID).Count(&backups)
				return map[string]any{"would_delete": d, "backups_kept": backups}, nil
			}),
		api.Define(api.Operation{ID: "inventory.devices.test_connection", Method: "POST", Path: "/devices/{id}/test-connection", Tag: "inventory", Scope: "commands:run", Risk: api.RiskExecute, GroupAware: true, Idempotent: true, Timeout: 30 * time.Second,
			Summary: "Tester la connexion SSH", Description: "Ouvre puis ferme une session SSH avec l'identifiant de l'équipement et met à jour son état de connectivité."},
			func(ctx context.Context, in *IDInput) (ConnectionTest, error) {
				if err := networkDeviceAllowed(ctx, in.ID); err != nil {
					return ConnectionTest{}, err
				}
				res := a.testDeviceConnection(ctx, in.ID)
				ok, _ := res["success"].(bool)
				msg, _ := res["error"].(string)
				return ConnectionTest{DeviceID: in.ID, Success: ok, Error: msg}, nil
			}),
		api.WithDryRun(api.Define(api.Operation{ID: "inventory.clear", Method: "POST", Path: "/inventory/clear", Tag: "inventory", Scope: "inventory:write", Risk: api.RiskDestructive,
			Summary: "Vider l'inventaire", Description: "Supprime tous les équipements de l'inventaire."},
			func(ctx context.Context, _ *api.NoInput) (CountResult, error) {
				var n int64
				db.DB.Model(&models.Device{}).Count(&n)
				return CountResult{Count: int(n)}, a.ClearInventory()
			}),
			func(ctx context.Context, _ *api.NoInput) (any, error) {
				var n int64
				db.DB.Model(&models.Device{}).Count(&n)
				return map[string]any{"devices_to_delete": n}, nil
			}),
		api.Define(api.Operation{ID: "inventory.export", Method: "GET", Path: "/inventory/export", Tag: "inventory", Scope: "inventory:read", Risk: api.RiskRead, GroupAware: true, Idempotent: true,
			Summary: "Exporter l'inventaire", Description: "Même contenu que l'export de l'application (JSON, CSV ou XLSX). Le fichier est renvoyé en texte ou en base64."},
			func(ctx context.Context, in *ExportInput) (FileContent, error) {
				ids := in.DeviceIDs
				if len(ids) > 0 {
					if _, err := apiCheckDevices(ctx, ids); err != nil {
						return FileContent{}, err
					}
				}
				devices, err := inventoryExportDevices(db.DB, ids)
				if err != nil {
					return FileContent{}, err
				}
				devices = filterDevices(ctx, devices)
				stamp := time.Now().Format("20060102_150405")
				switch strings.ToLower(in.Format) {
				case "csv":
					data, err := writeTemp("inventaire.csv", func(p string) error { return writeDevicesCSV(p, devices) })
					return fileContent("inventaire_"+stamp+".csv", "text/csv", data, false), err
				case "xlsx":
					data, err := writeTemp("inventaire.xlsx", func(p string) error { return writeDevicesXLSX(p, devices) })
					return fileContent("inventaire_"+stamp+".xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", data, true), err
				default:
					data, err := json.MarshalIndent(devices, "", "  ")
					return fileContent("inventaire_"+stamp+".json", "application/json", data, false), err
				}
			}),
		api.WithDryRun(api.Define(api.Operation{ID: "inventory.import", Method: "POST", Path: "/inventory/import", Tag: "inventory", Scope: "inventory:write", Risk: api.RiskWrite,
			Summary: "Importer des équipements", Description: "Fusionne une liste d'équipements (format d'export JSON) dans l'inventaire, avec la logique de fusion de l'application."},
			func(ctx context.Context, in *ImportInput) (ImportResult, error) {
				if err := importGuard(ctx, in.Devices); err != nil {
					return ImportResult{}, err
				}
				n, err := mergeImportedDevices(db.DB, in.Devices)
				if err == nil {
					details, _ := json.Marshal(map[string]any{"source": "api", "devices": n})
					auditAPI(a, "inventory_imported", "device", "all", string(details))
				}
				return ImportResult{Imported: n}, err
			}),
			func(ctx context.Context, in *ImportInput) (any, error) {
				return importPreview(in.Devices), importGuard(ctx, in.Devices)
			}),
		api.Define(api.Operation{ID: "groups.list", Method: "GET", Path: "/groups", Tag: "groups", Scope: "inventory:read", Risk: api.RiskRead, GroupAware: true, Paginated: true, Idempotent: true,
			Summary: "Lister les groupes d'équipements", Description: "Groupes avec leur nombre d'équipements."},
			func(ctx context.Context, _ *api.NoInput) ([]GroupSummary, error) {
				groups, err := a.GetDeviceGroups()
				if err != nil {
					return nil, err
				}
				p := api.PrincipalFrom(ctx)
				out := []GroupSummary{}
				for _, g := range groups {
					if !p.GroupAllowed(g.ID) {
						continue
					}
					var n int64
					db.DB.Model(&models.Device{}).Where("group_id = ?", g.ID).Count(&n)
					out = append(out, GroupSummary{DeviceGroup: g, DeviceCount: int(n)})
				}
				return out, nil
			}),
		api.Define(api.Operation{ID: "groups.get", Method: "GET", Path: "/groups/{id}", Tag: "groups", Scope: "inventory:read", Risk: api.RiskRead, GroupAware: true, Idempotent: true,
			Summary: "Consulter un groupe et ses équipements", Description: "Retourne le groupe et la liste de ses équipements, prête pour une opération de masse."},
			func(ctx context.Context, in *IDInput) (GroupDetail, error) {
				var g models.DeviceGroup
				if err := notFoundIfMissing(&g, in.ID); err != nil {
					return GroupDetail{}, err
				}
				if !api.PrincipalFrom(ctx).GroupAllowed(g.ID) {
					return GroupDetail{}, api.Forbidden("group outside the groups allowed for this key")
				}
				devices := []models.Device{}
				db.DB.Where("group_id = ?", g.ID).Order("hostname, ip").Find(&devices)
				return GroupDetail{DeviceGroup: g, Devices: devices}, nil
			}),
		api.Define(api.Operation{ID: "groups.create", Method: "POST", Path: "/groups", Tag: "groups", Scope: "inventory:write", Risk: api.RiskWrite,
			Summary: "Créer un groupe", Description: "Le nom doit être unique (insensible à la casse)."},
			func(ctx context.Context, in *GroupInput) (*models.DeviceGroup, error) {
				return a.SaveDeviceGroup(models.DeviceGroup{Name: in.Name, Description: in.Description})
			}),
		api.Define(api.Operation{ID: "groups.update", Method: "PUT", Path: "/groups/{id}", Tag: "groups", Scope: "inventory:write", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Renommer ou décrire un groupe", Description: "Le nom est répercuté sur les équipements du groupe."},
			func(ctx context.Context, in *GroupUpdate) (*models.DeviceGroup, error) {
				if err := notFoundIfMissing(&models.DeviceGroup{}, in.ID); err != nil {
					return nil, err
				}
				return a.SaveDeviceGroup(models.DeviceGroup{ID: in.ID, Name: in.Name, Description: in.Description})
			}),
		api.WithDryRun(api.Define(api.Operation{ID: "groups.delete", Method: "DELETE", Path: "/groups/{id}", Tag: "groups", Scope: "inventory:write", Risk: api.RiskDestructive, Idempotent: true,
			Summary: "Supprimer un groupe", Description: "Les équipements du groupe deviennent « non classés » (ils ne sont pas supprimés)."},
			func(ctx context.Context, in *IDInput) (DeletedResult, error) {
				if err := notFoundIfMissing(&models.DeviceGroup{}, in.ID); err != nil {
					return DeletedResult{}, err
				}
				return DeletedResult{ID: in.ID, Deleted: true}, a.DeleteDeviceGroup(in.ID)
			}),
			func(ctx context.Context, in *IDInput) (any, error) {
				var g models.DeviceGroup
				if err := notFoundIfMissing(&g, in.ID); err != nil {
					return nil, err
				}
				var n int64
				db.DB.Model(&models.Device{}).Where("group_id = ?", in.ID).Count(&n)
				return map[string]any{"would_delete": g, "devices_unassigned": n}, nil
			}),
		api.WithDryRun(api.Define(api.Operation{ID: "groups.assign", Method: "POST", Path: "/groups/assign", Tag: "groups", Scope: "inventory:write", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Affecter des équipements à un groupe", Description: "group_id vide pour retirer les équipements de leur groupe."},
			func(ctx context.Context, in *AssignInput) (CountResult, error) {
				if _, err := apiCheckDevices(ctx, in.DeviceIDs); err != nil {
					return CountResult{}, err
				}
				return CountResult{Count: len(in.DeviceIDs)}, a.AssignDevicesToGroup(in.DeviceIDs, in.GroupID)
			}),
			func(ctx context.Context, in *AssignInput) (any, error) {
				devices, err := apiCheckDevices(ctx, in.DeviceIDs)
				if err != nil {
					return nil, err
				}
				_, gname, err := a.resolveGroup(in.GroupID)
				if err != nil {
					return nil, err
				}
				moves := []map[string]string{}
				for _, d := range devices {
					moves = append(moves, map[string]string{"device_id": d.ID, "ip": d.IP, "from": d.GroupName, "to": gname})
				}
				return map[string]any{"moves": moves}, nil
			}),
		api.Define(api.Operation{ID: "credentials.list", Method: "GET", Path: "/credentials", Tag: "credentials", Scope: "credentials:read", Risk: api.RiskRead, Paginated: true, Idempotent: true,
			Summary: "Lister les identifiants", Description: "Indique seulement la présence des secrets (has_password...), jamais leur valeur."},
			func(ctx context.Context, _ *api.NoInput) ([]models.CredentialView, error) { return a.GetCredentials() }),
		api.Define(api.Operation{ID: "credentials.create", Method: "POST", Path: "/credentials", Tag: "credentials", Scope: "credentials:write", Risk: api.RiskWrite,
			Summary: "Créer un identifiant chiffré", Description: "SSH (mot de passe ou clé privée) et/ou SNMP (v2c ou v3 USM). Les secrets sont chiffrés (DPAPI sous Windows) et ne sont jamais renvoyés."},
			func(ctx context.Context, in *CredentialBody) (*models.CredentialView, error) {
				in.ID = ""
				return a.SaveCredential(in.toInput())
			}),
		api.Define(api.Operation{ID: "credentials.update", Method: "PUT", Path: "/credentials/{id}", Tag: "credentials", Scope: "credentials:write", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Modifier un identifiant", Description: "Un secret vide conserve la valeur enregistrée."},
			func(ctx context.Context, in *CredentialBody) (*models.CredentialView, error) {
				if err := notFoundIfMissing(&models.Credential{}, in.ID); err != nil {
					return nil, err
				}
				return a.SaveCredential(in.toInput())
			}),
		api.WithDryRun(api.Define(api.Operation{ID: "credentials.delete", Method: "DELETE", Path: "/credentials/{id}", Tag: "credentials", Scope: "credentials:write", Risk: api.RiskDestructive, Idempotent: true,
			Summary: "Supprimer un identifiant", Description: "Les équipements qui l'utilisent n'auront plus d'identifiant."},
			func(ctx context.Context, in *IDInput) (DeletedResult, error) {
				if err := notFoundIfMissing(&models.Credential{}, in.ID); err != nil {
					return DeletedResult{}, err
				}
				err := a.DeleteCredential(in.ID)
				if err == nil {
					auditAPI(a, "credential_deleted", "credential", in.ID, "")
				}
				return DeletedResult{ID: in.ID, Deleted: true}, err
			}),
			func(ctx context.Context, in *IDInput) (any, error) {
				if err := notFoundIfMissing(&models.Credential{}, in.ID); err != nil {
					return nil, err
				}
				var n int64
				db.DB.Model(&models.Device{}).Where("credential_id = ?", in.ID).Count(&n)
				return map[string]any{"credential_id": in.ID, "devices_using_it": n}, nil
			}),
	)
}

func auditAPI(a *App, action, entityType, entityID, details string) {
	logger.AuditAction(a.ctx, action, entityType, entityID, details, "success", 0)
}

func (a *App) registerExecutionOps(r *api.Registry) {
	r.Add(
		api.WithDryRun(api.Define(api.Operation{ID: "discovery.scan", Method: "POST", Path: "/discovery/scan", Tag: "discovery", Scope: "discovery:run", Risk: api.RiskExecute,
			Async: true, Exclusive: "scan", EventPrefixes: []string{"scan:"}, Timeout: 11 * time.Minute,
			Summary: "Lancer une découverte SNMP", Description: "Interroge un réseau (CIDR) ou une liste d'IP en SNMP et enrichit l'inventaire avec les équipements qui répondent.",
			ResultHint: "liste des équipements découverts (Device[])."},
			func(ctx context.Context, in *ScanInput) ([]models.Device, error) {
				if in.CIDR == "" && len(in.IPList) == 0 {
					return nil, api.BadRequest("cidr or ip_list is required")
				}
				if err := scanInScope(in); err != nil {
					return nil, err
				}
				devices, err := a.scanNetwork(ctx, ScanRequest{CIDR: in.CIDR, IPList: in.IPList, Community: in.Community, CredentialID: in.CredentialID, Workers: in.Workers, TimeoutSec: in.TimeoutSec})
				if devices == nil {
					devices = []models.Device{}
				}
				return devices, err
			}),
			func(ctx context.Context, in *ScanInput) (any, error) {
				if err := scanInScope(in); err != nil {
					return nil, err
				}
				targets := append([]string(nil), in.IPList...)
				if in.CIDR != "" {
					if strings.Contains(in.CIDR, "/") {
						_, n, err := net.ParseCIDR(in.CIDR)
						if err != nil {
							return nil, api.BadRequest("invalid cidr: %v", err)
						}
						ones, bits := n.Mask.Size()
						count := 1 << uint(bits-ones)
						if bits-ones >= 2 && bits == 32 {
							count -= 2
						}
						pv := ScanPreview{Targets: count + len(in.IPList)}
						ip := n.IP.Mask(n.Mask)
						for i := 0; i < 5 && i < count; i++ {
							next := make(net.IP, len(ip))
							copy(next, ip)
							next[len(next)-1] += byte(i + 1)
							pv.Sample = append(pv.Sample, next.String())
						}
						return a.scanPreview(pv, in)
					}
					if !validIP(in.CIDR) {
						return nil, api.BadRequest("invalid ip %q", in.CIDR)
					}
					targets = append(targets, in.CIDR)
				}
				if len(targets) == 0 {
					return nil, api.BadRequest("cidr or ip_list is required")
				}
				sample := targets
				if len(sample) > 5 {
					sample = sample[:5]
				}
				return a.scanPreview(ScanPreview{Targets: len(targets), Sample: sample}, in)
			}),
		api.Define(api.Operation{ID: "discovery.last_results", Method: "GET", Path: "/discovery/last", Tag: "discovery", Scope: "inventory:read", Risk: api.RiskRead, Paginated: true, Idempotent: true,
			Summary: "Résultats de la dernière découverte", Description: "Équipements trouvés par le dernier scan (depuis le démarrage de NetTools)."},
			func(ctx context.Context, _ *api.NoInput) ([]models.Device, error) { return a.GetLastScanDevices(), nil }),
		api.Define(api.Operation{ID: "discovery.snmp_test", Method: "POST", Path: "/discovery/snmp-test", Tag: "discovery", Scope: "discovery:run", Risk: api.RiskExecute, Idempotent: true, Timeout: 40 * time.Second,
			Summary: "Tester SNMP sur un hôte", Description: "Interroge un hôte avec un identifiant SNMP enregistré ou une communauté v2c et renvoie les informations système."},
			func(ctx context.Context, in *SNMPTestInput) (SNMPTestResult, error) {
				if !validIP(in.IP) {
					return SNMPTestResult{}, api.BadRequest("invalid ip %q", in.IP)
				}
				if err := checkScopeIPs(in.IP); err != nil {
					return SNMPTestResult{}, err
				}
				if in.CredentialID != "" {
					return a.TestSNMPHostWithCredential(in.IP, in.CredentialID, in.TimeoutSec), nil
				}
				return a.TestSNMPHost(in.IP, in.Community, in.Version, in.TimeoutSec), nil
			}),
		api.Define(api.Operation{ID: "discovery.export", Method: "GET", Path: "/discovery/export", Tag: "discovery", Scope: "inventory:read", Risk: api.RiskRead, Idempotent: true,
			Summary: "Exporter les résultats de scan", Description: "Format de l'export « Scan réseau » de l'application (JSON, CSV ou XLSX)."},
			func(ctx context.Context, in *ExportInput) (FileContent, error) {
				var devices []models.Device
				q := db.DB.Order("ip")
				if len(in.DeviceIDs) > 0 {
					q = q.Where("id IN ?", in.DeviceIDs)
				}
				if err := q.Find(&devices).Error; err != nil {
					return FileContent{}, err
				}
				stamp := time.Now().Format("20060102_150405")
				switch strings.ToLower(in.Format) {
				case "csv":
					data, err := writeTemp("scan.csv", func(p string) error { return a.writeScanCSV(p, devices) })
					return fileContent("scan_"+stamp+".csv", "text/csv", data, false), err
				case "xlsx":
					data, err := writeTemp("scan.xlsx", func(p string) error { return a.writeScanXLSX(p, devices) })
					return fileContent("scan_"+stamp+".xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", data, true), err
				default:
					data, err := json.MarshalIndent(devices, "", "  ")
					return fileContent("scan_"+stamp+".json", "application/json", data, false), err
				}
			}),
		api.WithDryRun(api.Define(api.Operation{ID: "backups.run", Method: "POST", Path: "/backups/run", Tag: "backups", Scope: "backups:run", Risk: api.RiskExecute,
			Async: true, Exclusive: "backup", GroupAware: true, EventPrefixes: []string{"backup:"}, Timeout: 11 * time.Minute,
			Summary: "Sauvegarder les configurations", Description: "Sauvegarde SSH (running ou startup) d'équipements, d'un groupe ou d'IP hors inventaire. Lecture seule sur les équipements.",
			ResultHint: "liste des sauvegardes (Backup[]) avec statut success, suspect ou failed."},
			func(ctx context.Context, in *BackupInput) ([]models.Backup, error) {
				devices, err := a.backupTargets(ctx, in)
				if err != nil {
					return nil, err
				}
				res, err := a.runBackup(ctx, BackupRequest{DeviceIDs: deviceIDs(devices), IPList: in.IPList, ConfigType: in.ConfigType, CredentialID: in.CredentialID, Username: in.Username, Password: in.Password})
				if res == nil {
					res = []models.Backup{}
				}
				return res, err
			}),
			func(ctx context.Context, in *BackupInput) (any, error) {
				devices, err := a.backupTargets(ctx, in)
				if err != nil {
					return nil, err
				}
				ct := in.ConfigType
				if ct == "" {
					ct = "running"
				}
				pv := BackupPreview{ConfigType: ct, Devices: a.targets(devices, in.CredentialID), ExtraIPs: in.IPList}
				if in.Username != "" {
					for i := range pv.Devices {
						pv.Devices[i].Credential = "ok"
					}
				}
				return pv, nil
			}),
		api.Define(api.Operation{ID: "backups.list", Method: "GET", Path: "/backups", Tag: "backups", Scope: "backups:read", Risk: api.RiskRead, GroupAware: true, Paginated: true, Idempotent: true,
			Summary: "Lister les sauvegardes", Description: "Historique des sauvegardes (200 dernières, ou toutes celles d'un équipement), les plus récentes d'abord."},
			func(ctx context.Context, in *BackupListInput) ([]models.Backup, error) {
				var (
					list []models.Backup
					err  error
				)
				if in.DeviceID != "" {
					if err := deviceAllowed(ctx, in.DeviceID); err != nil {
						return nil, err
					}
					list, err = a.GetBackups(in.DeviceID)
				} else {
					list, err = a.GetAllBackups()
				}
				if err != nil {
					return nil, err
				}
				p := api.PrincipalFrom(ctx)
				groups := map[string]string{}
				if p.Restricted() {
					var devices []models.Device
					db.DB.Select("id, group_id").Find(&devices)
					for _, d := range devices {
						groups[d.ID] = d.GroupID
					}
				}
				out := []models.Backup{}
				for _, b := range list {
					if in.Status != "" && b.Status != in.Status {
						continue
					}
					if p.Restricted() && !p.GroupAllowed(groups[b.DeviceID]) {
						continue
					}
					out = append(out, b)
				}
				return out, nil
			}),
		api.Define(api.Operation{ID: "backups.get", Method: "GET", Path: "/backups/{id}", Tag: "backups", Scope: "backups:read", Risk: api.RiskRead, GroupAware: true, Idempotent: true,
			Summary: "Consulter une sauvegarde", Description: "Métadonnées : équipement, type, taille, empreinte SHA-256, statut."},
			func(ctx context.Context, in *IDInput) (models.Backup, error) { return a.backupDevice(ctx, in.ID) }),
		api.Define(api.Operation{ID: "backups.content", Method: "GET", Path: "/backups/{id}/content", Tag: "backups", Scope: "backups:read", Risk: api.RiskRead, UntrustedOutput: true, GroupAware: true, Idempotent: true,
			Summary: "Lire le contenu d'une sauvegarde", Description: "Par défaut, les lignes contenant des secrets (password, secret, community, key...) sont masquées. raw=true exige le scope backups:raw."},
			func(ctx context.Context, in *BackupContentInput) (BackupContent, error) {
				if _, err := a.backupDevice(ctx, in.ID); err != nil {
					return BackupContent{}, err
				}
				if in.Raw && !api.PrincipalFrom(ctx).HasScope("backups:raw") {
					return BackupContent{}, api.Errorf(403, "insufficient_scope", "scope backups:raw required for raw=true")
				}
				content, err := a.GetBackupContent(in.ID)
				if err != nil {
					return BackupContent{}, err
				}
				if !in.Raw {
					content = redactConfig(content)
				}
				return BackupContent{BackupID: in.ID, Redacted: !in.Raw, Lines: strings.Count(content, "\n") + 1, Content: content}, nil
			}),
		api.Define(api.Operation{ID: "backups.compare", Method: "POST", Path: "/backups/compare", Tag: "backups", Scope: "backups:read", Risk: api.RiskRead, UntrustedOutput: true, GroupAware: true, Idempotent: true,
			Summary: "Comparer deux sauvegardes", Description: "Différences ligne à ligne entre deux sauvegardes (moteur du comparateur)."},
			func(ctx context.Context, in *BackupCompareInput) (*diff.DiffResult, error) {
				for _, id := range []string{in.BackupA, in.BackupB} {
					if _, err := a.backupDevice(ctx, id); err != nil {
						return nil, err
					}
				}
				if api.PrincipalFrom(ctx).HasScope("backups:raw") {
					return a.CompareBackups(in.BackupA, in.BackupB)
				}
				textA, err := a.backupMgr.GetContent(in.BackupA)
				if err != nil {
					return nil, err
				}
				textB, err := a.backupMgr.GetContent(in.BackupB)
				if err != nil {
					return nil, err
				}
				// Without backups:raw, secrets are masked on both sides.
				return diff.Compare(redactConfig(textA), redactConfig(textB), diff.CompareOptions{})
			}),
		api.Define(api.Operation{ID: "backups.export_zip", Method: "POST", Path: "/backups/export", Tag: "backups", Scope: "backups:raw", Risk: api.RiskRead, Idempotent: true,
			Summary: "Exporter des sauvegardes en ZIP", Description: "Archive ZIP vérifiée (intégrité SHA-256) renvoyée en base64. Contient les configurations brutes."},
			func(ctx context.Context, in *BackupZipInput) (FileContent, error) {
				data, err := writeTemp("backups.zip", func(p string) error { return a.backupMgr.ExportZip(in.BackupIDs, p) })
				if err != nil {
					return FileContent{}, err
				}
				return fileContent(fmt.Sprintf("backups_%s.zip", time.Now().Format("20060102")), "application/zip", data, true), nil
			}),
		api.WithConfirmIf(api.WithDryRun(api.Define(api.Operation{ID: "commands.run", Method: "POST", Path: "/commands/run", Tag: "commands", Scope: "commands:run", Risk: api.RiskDestructive, UntrustedOutput: true,
			Async: true, Exclusive: "commands", GroupAware: true, Timeout: 6 * time.Minute,
			Summary: "Exécuter des commandes CLI sur plusieurs équipements", Description: "Exécute les commandes dans une session SSH interactive par équipement (10 en parallèle). Une confirmation est exigée sauf si toutes les commandes sont en lecture seule (show, display, get...).",
			ResultHint: "liste CommandResult (sorties par commande et par équipement)."},
			func(ctx context.Context, in *CommandsInput) ([]CommandResult, error) {
				if err := validateCommands(in.Commands); err != nil {
					return nil, err
				}
				devices, err := networkTargets(ctx, in.DeviceIDs, in.GroupID)
				if err != nil {
					return nil, err
				}
				raw, err := a.runSSHCommands(ctx, SSHCommandRequest{DeviceIDs: deviceIDs(devices), Commands: in.Commands})
				return commandResults(ctx, devices, raw), err
			}),
			func(ctx context.Context, in *CommandsInput) (any, error) {
				if err := validateCommands(in.Commands); err != nil {
					return nil, err
				}
				devices, err := networkTargets(ctx, in.DeviceIDs, in.GroupID)
				if err != nil {
					return nil, err
				}
				ro := commandsReadOnly(in.Commands)
				return CommandsPreview{Devices: a.targets(devices, ""), Commands: in.Commands, ReadOnly: ro, RequiresConfirm: !ro}, nil
			}),
			func(in *CommandsInput) bool { return !commandsReadOnly(in.Commands) }),
		api.WithConfirmIf(api.Define(api.Operation{ID: "commands.terminal", Method: "POST", Path: "/devices/{id}/terminal", Tag: "commands", Scope: "commands:run", Risk: api.RiskDestructive, UntrustedOutput: true,
			Async: true, Exclusive: "terminal", GroupAware: true, EventPrefixes: []string{"terminal:"}, Timeout: 3 * time.Minute,
			Summary: "Exécuter une commande sur un équipement (terminal)", Description: "Équivalent du terminal SSH de l'application, avec flux de sortie (événements terminal:output). Confirmation exigée sauf commande en lecture seule.",
			ResultHint: "TerminalResult (sortie complète)."},
			func(ctx context.Context, in *TerminalInput) (TerminalResult, error) {
				if err := validateCommands([]string{in.Command}); err != nil {
					return TerminalResult{}, err
				}
				if err := networkDeviceAllowed(ctx, in.ID); err != nil {
					return TerminalResult{}, err
				}
				out, err := a.runTerminalCommand(ctx, in.ID, in.Command, in.CredentialID)
				return TerminalResult{DeviceID: in.ID, Command: in.Command, Output: deviceOutput(ctx, out)}, err
			}),
			func(in *TerminalInput) bool { return !commandsReadOnly([]string{in.Command}) }),
		api.Define(api.Operation{ID: "playbooks.list", Method: "GET", Path: "/playbooks", Tag: "playbooks", Scope: "playbooks:read", Risk: api.RiskRead, Paginated: true, Idempotent: true,
			Summary: "Lister les playbooks", Description: "Playbooks YAML enregistrés."},
			func(ctx context.Context, _ *api.NoInput) ([]models.Playbook, error) { return a.GetPlaybooks() }),
		api.Define(api.Operation{ID: "playbooks.get", Method: "GET", Path: "/playbooks/{id}", Tag: "playbooks", Scope: "playbooks:read", Risk: api.RiskRead, Idempotent: true,
			Summary: "Consulter un playbook", Description: "Contenu YAML et plan d'exécution analysé."},
			func(ctx context.Context, in *IDInput) (map[string]any, error) {
				var pb models.Playbook
				if err := notFoundIfMissing(&pb, in.ID); err != nil {
					return nil, err
				}
				out := map[string]any{"playbook": pb}
				if def, err := playbook.Parse(pb.Content); err == nil {
					out["plan"] = planOf(def)
				}
				return out, nil
			}),
		api.Define(api.Operation{ID: "playbooks.validate", Method: "POST", Path: "/playbooks/validate", Tag: "playbooks", Scope: "playbooks:read", Risk: api.RiskRead, Idempotent: true,
			Summary: "Valider un playbook YAML", Description: "Analyse le YAML sans l'enregistrer et renvoie le plan d'exécution."},
			func(ctx context.Context, in *PlaybookValidateInput) (PlaybookPlan, error) {
				def, err := playbook.Parse(in.Content)
				if err != nil {
					return PlaybookPlan{}, api.BadRequest("%v", err)
				}
				return planOf(def), nil
			}),
		api.Define(api.Operation{ID: "playbooks.create", Method: "POST", Path: "/playbooks", Tag: "playbooks", Scope: "playbooks:write", Risk: api.RiskWrite,
			Summary: "Créer un playbook", Description: "Le YAML est validé avant enregistrement."},
			func(ctx context.Context, in *PlaybookInput) (*models.Playbook, error) {
				return a.SavePlaybook(models.Playbook{Name: in.Name, Description: in.Description, Content: in.Content})
			}),
		api.Define(api.Operation{ID: "playbooks.update", Method: "PUT", Path: "/playbooks/{id}", Tag: "playbooks", Scope: "playbooks:write", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Modifier un playbook", Description: "Remplace le nom, la description et le YAML."},
			func(ctx context.Context, in *PlaybookInput) (*models.Playbook, error) {
				var pb models.Playbook
				if err := notFoundIfMissing(&pb, in.ID); err != nil {
					return nil, err
				}
				pb.Name, pb.Description, pb.Content = in.Name, in.Description, in.Content
				return a.SavePlaybook(pb)
			}),
		api.WithDryRun(api.Define(api.Operation{ID: "playbooks.delete", Method: "DELETE", Path: "/playbooks/{id}", Tag: "playbooks", Scope: "playbooks:write", Risk: api.RiskDestructive, Idempotent: true,
			Summary: "Supprimer un playbook", Description: "Suppression définitive."},
			func(ctx context.Context, in *IDInput) (DeletedResult, error) {
				if err := notFoundIfMissing(&models.Playbook{}, in.ID); err != nil {
					return DeletedResult{}, err
				}
				return DeletedResult{ID: in.ID, Deleted: true}, a.DeletePlaybook(in.ID)
			}),
			func(ctx context.Context, in *IDInput) (any, error) {
				var pb models.Playbook
				if err := notFoundIfMissing(&pb, in.ID); err != nil {
					return nil, err
				}
				return map[string]any{"would_delete": map[string]string{"id": pb.ID, "name": pb.Name}}, nil
			}),
		api.WithDryRun(api.Define(api.Operation{ID: "playbooks.run", Method: "POST", Path: "/playbooks/{id}/run", Tag: "playbooks", Scope: "config:deploy", Risk: api.RiskDestructive,
			Async: true, Exclusive: "playbook", GroupAware: true, EventPrefixes: []string{"playbook:"}, Timeout: 30 * time.Minute,
			Summary: "Déployer un playbook sur des équipements", Description: "Exécute un playbook (modification de configuration en masse) équipement par équipement, avec suivi par étape. Simulez d'abord avec dry_run=true.",
			ResultHint: "liste PlaybookDeviceResult (statut et sortie de chaque étape)."},
			func(ctx context.Context, in *PlaybookRunInput) ([]PlaybookDeviceResult, error) {
				if err := notFoundIfMissing(&models.Playbook{}, in.ID); err != nil {
					return nil, err
				}
				devices, err := networkTargets(ctx, in.DeviceIDs, in.GroupID)
				if err != nil {
					return nil, err
				}
				raw, err := a.runPlaybook(ctx, PlaybookRunRequest{PlaybookID: in.ID, DeviceIDs: deviceIDs(devices), CredentialID: in.CredentialID})
				out := []PlaybookDeviceResult{}
				for _, r := range raw {
					out = append(out, PlaybookDeviceResult{DeviceID: r.DeviceID, DeviceIP: r.DeviceIP, Status: r.Status, TotalMs: r.TotalMs, Steps: r.Steps})
				}
				return out, err
			}),
			func(ctx context.Context, in *PlaybookRunInput) (any, error) {
				var pb models.Playbook
				if err := notFoundIfMissing(&pb, in.ID); err != nil {
					return nil, err
				}
				def, err := playbook.Parse(pb.Content)
				if err != nil {
					return nil, api.BadRequest("%v", err)
				}
				devices, err := networkTargets(ctx, in.DeviceIDs, in.GroupID)
				if err != nil {
					return nil, err
				}
				return PlaybookRunPreview{Playbook: planOf(def), Devices: a.targets(devices, in.CredentialID),
					Warning: "Aucune commande n'a été envoyée. L'exécution réelle appliquera ces étapes sur chaque équipement listé."}, nil
			}),
		api.Define(api.Operation{ID: "audit.run", Method: "POST", Path: "/audit/run", Tag: "audit", Scope: "audit:run", Risk: api.RiskExecute,
			Async: true, Exclusive: "audit", GroupAware: true, Timeout: 15 * time.Minute,
			Summary: "Lancer un audit de conformité", Description: "Évalue les règles d'audit sur la dernière sauvegarde validée de chaque équipement (aucune connexion aux équipements).",
			ResultHint: "liste AuditReport (score, résultats par règle, preuves masquées)."},
			func(ctx context.Context, in *AuditRunInput) ([]audit.AuditReport, error) {
				devices, err := resolveTargets(ctx, in.DeviceIDs, in.GroupID)
				if err != nil {
					return nil, err
				}
				reports, err := a.runAudits(ctx, deviceIDs(devices), in.RuleIDs)
				if reports == nil {
					reports = []audit.AuditReport{}
				}
				return reports, err
			}),
		api.Define(api.Operation{ID: "diff.compare", Method: "POST", Path: "/diff/compare", Tag: "diff", Scope: "diff:run", Risk: api.RiskRead, Idempotent: true,
			Summary: "Comparer deux textes de configuration", Description: "Moteur du comparateur : options d'exclusion de motifs, casse et espaces."},
			func(ctx context.Context, in *DiffInput) (*diff.DiffResult, error) { return a.CompareDiff(in.req()) }),
		api.Define(api.Operation{ID: "diff.export_html", Method: "POST", Path: "/diff/html", Tag: "diff", Scope: "diff:run", Risk: api.RiskRead, Idempotent: true,
			Summary: "Rapport HTML de comparaison", Description: "Même rapport autonome que l'export HTML de l'application."},
			func(ctx context.Context, in *DiffInput) (FileContent, error) {
				res, err := a.CompareDiff(in.req())
				if err != nil {
					return FileContent{}, err
				}
				return fileContent("diff.html", "text/html", []byte(diff.ExportHTML(res, in.NameA, in.NameB)), false), nil
			}),
	)
}

func scanInScope(in *ScanInput) error {
	if err := checkScopeRange(in.CIDR); err != nil {
		return err
	}
	return checkScopeIPs(in.IPList...)
}

func (a *App) scanPreview(pv ScanPreview, in *ScanInput) (any, error) {
	params, err := a.getSNMPParams(in.CredentialID)
	if err != nil {
		return nil, api.BadRequest("load SNMP credential: %v", err)
	}
	pv.SNMP = params.Version
	pv.Workers, pv.TimeoutSec = in.Workers, in.TimeoutSec
	if pv.Workers == 0 {
		pv.Workers = 50
	}
	if pv.TimeoutSec == 0 {
		pv.TimeoutSec = 3
	}
	return pv, nil
}

func (a *App) backupTargets(ctx context.Context, in *BackupInput) ([]models.Device, error) {
	p := api.PrincipalFrom(ctx)
	if len(in.IPList) > 0 && p.Restricted() {
		return nil, api.Forbidden("ip_list is not available to keys restricted to device groups")
	}
	for _, ip := range in.IPList {
		if !validIP(ip) {
			return nil, api.BadRequest("invalid ip %q", ip)
		}
	}
	if err := checkScopeIPs(in.IPList...); err != nil {
		return nil, err
	}
	if len(in.DeviceIDs) == 0 && in.GroupID == "" {
		if len(in.IPList) == 0 {
			return nil, api.BadRequest("device_ids, group_id or ip_list is required")
		}
		return []models.Device{}, nil
	}
	return networkTargets(ctx, in.DeviceIDs, in.GroupID)
}

// networkTargets resolves the devices of an operation that connects to them
// and enforces the authorized network scope.
func networkTargets(ctx context.Context, ids []string, groupID string) ([]models.Device, error) {
	devices, err := resolveTargets(ctx, ids, groupID)
	if err != nil {
		return nil, err
	}
	return devices, checkScopeDevices(devices)
}

func networkDeviceAllowed(ctx context.Context, id string) error {
	_, err := networkTargets(ctx, []string{id}, "")
	return err
}

// deviceOutput prepares text coming from equipment for API clients: terminal
// control sequences are removed and secrets are masked unless the key holds
// backups:raw.
func deviceOutput(ctx context.Context, s string) string {
	s = api.CleanOutput(s)
	if api.PrincipalFrom(ctx).HasScope("backups:raw") {
		return s
	}
	return redactConfig(s)
}

func commandResults(ctx context.Context, devices []models.Device, raw []ssh.Result) []CommandResult {
	byID := map[string]bool{}
	out := []CommandResult{}
	for _, r := range raw {
		cr := CommandResult{DeviceID: r.DeviceID, IP: r.IP, Outputs: map[string]string{}, DurationMs: r.Duration.Milliseconds()}
		for cmd, out := range r.Outputs {
			cr.Outputs[cmd] = deviceOutput(ctx, out)
		}
		if r.Error != nil {
			cr.Error = r.Error.Error()
		}
		byID[r.DeviceID] = true
		out = append(out, cr)
	}
	// Devices skipped by the engine (missing credentials) are reported too.
	for _, d := range devices {
		if !byID[d.ID] {
			out = append(out, CommandResult{DeviceID: d.ID, IP: d.IP, Outputs: map[string]string{}, Error: "not executed: credentials missing or device unavailable"})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

func (a *App) registerAdminOps(r *api.Registry) {
	r.Add(
		api.Define(api.Operation{ID: "audit.rules.list", Method: "GET", Path: "/audit/rules", Tag: "audit", Scope: "audit:read", Risk: api.RiskRead, Paginated: true, Idempotent: true,
			Summary: "Lister les règles d'audit", Description: "Règles intégrées et personnalisées."},
			func(ctx context.Context, _ *api.NoInput) ([]models.AuditRule, error) { return a.GetAuditRules() }),
		api.Define(api.Operation{ID: "audit.rules.create", Method: "POST", Path: "/audit/rules", Tag: "audit", Scope: "audit:write", Risk: api.RiskWrite,
			Summary: "Créer une règle d'audit", Description: "L'expression régulière est validée."},
			func(ctx context.Context, in *AuditRuleInput) (*models.AuditRule, error) {
				in.ID = ""
				return a.SaveAuditRule(ruleOf(in))
			}),
		api.Define(api.Operation{ID: "audit.rules.update", Method: "PUT", Path: "/audit/rules/{id}", Tag: "audit", Scope: "audit:write", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Modifier une règle d'audit", Description: "Remplace la définition de la règle."},
			func(ctx context.Context, in *AuditRuleInput) (*models.AuditRule, error) {
				var existing models.AuditRule
				if err := notFoundIfMissing(&existing, in.ID); err != nil {
					return nil, err
				}
				rule := ruleOf(in)
				rule.CreatedAt = existing.CreatedAt
				return a.SaveAuditRule(rule)
			}),
		api.Define(api.Operation{ID: "audit.rules.delete", Method: "DELETE", Path: "/audit/rules/{id}", Tag: "audit", Scope: "audit:write", Risk: api.RiskDestructive, Idempotent: true,
			Summary: "Supprimer une règle d'audit", Description: "Suppression définitive."},
			func(ctx context.Context, in *IDInput) (DeletedResult, error) {
				if err := notFoundIfMissing(&models.AuditRule{}, in.ID); err != nil {
					return DeletedResult{}, err
				}
				return DeletedResult{ID: in.ID, Deleted: true}, a.DeleteAuditRule(in.ID)
			}),
		api.Define(api.Operation{ID: "scheduler.jobs.list", Method: "GET", Path: "/scheduler/jobs", Tag: "scheduler", Scope: "scheduler:read", Risk: api.RiskRead, Paginated: true, Idempotent: true,
			Summary: "Lister les tâches planifiées", Description: "Tâches cron (scan, sauvegarde, audit, playbook, commandes) avec dernier statut."},
			func(ctx context.Context, _ *api.NoInput) ([]models.ScheduledJob, error) { return a.GetScheduledJobs() }),
		api.Define(api.Operation{ID: "scheduler.jobs.create", Method: "POST", Path: "/scheduler/jobs", Tag: "scheduler", Scope: "scheduler:write", Risk: api.RiskWrite,
			Summary: "Planifier une tâche", Description: "Expression cron à 6 champs (secondes incluses)."},
			func(ctx context.Context, in *ScheduledJobInput) (*models.ScheduledJob, error) {
				in.ID = ""
				job, err := jobOf(in)
				if err != nil {
					return nil, err
				}
				return a.SaveScheduledJob(job)
			}),
		api.Define(api.Operation{ID: "scheduler.jobs.update", Method: "PUT", Path: "/scheduler/jobs/{id}", Tag: "scheduler", Scope: "scheduler:write", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Modifier une tâche planifiée", Description: "Remplace la définition et la replanifie."},
			func(ctx context.Context, in *ScheduledJobInput) (*models.ScheduledJob, error) {
				var existing models.ScheduledJob
				if err := notFoundIfMissing(&existing, in.ID); err != nil {
					return nil, err
				}
				job, err := jobOf(in)
				if err != nil {
					return nil, err
				}
				job.CreatedAt, job.LastRunAt, job.LastStatus = existing.CreatedAt, existing.LastRunAt, existing.LastStatus
				return a.SaveScheduledJob(job)
			}),
		api.Define(api.Operation{ID: "scheduler.jobs.toggle", Method: "POST", Path: "/scheduler/jobs/{id}/toggle", Tag: "scheduler", Scope: "scheduler:write", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Activer ou désactiver une tâche planifiée", Description: "enabled=true pour activer."},
			func(ctx context.Context, in *ToggleInput) (models.ScheduledJob, error) {
				var job models.ScheduledJob
				if err := notFoundIfMissing(&job, in.ID); err != nil {
					return job, err
				}
				if err := a.ToggleScheduledJob(in.ID, in.Enabled); err != nil {
					return job, err
				}
				err := db.DB.First(&job, "id = ?", in.ID).Error
				return job, err
			}),
		api.Define(api.Operation{ID: "scheduler.jobs.delete", Method: "DELETE", Path: "/scheduler/jobs/{id}", Tag: "scheduler", Scope: "scheduler:write", Risk: api.RiskDestructive, Idempotent: true,
			Summary: "Supprimer une tâche planifiée", Description: "Suppression définitive."},
			func(ctx context.Context, in *IDInput) (DeletedResult, error) {
				if err := notFoundIfMissing(&models.ScheduledJob{}, in.ID); err != nil {
					return DeletedResult{}, err
				}
				return DeletedResult{ID: in.ID, Deleted: true}, a.DeleteScheduledJob(in.ID)
			}),
		api.Define(api.Operation{ID: "scheduler.jobs.run", Method: "POST", Path: "/scheduler/jobs/{id}/run", Tag: "scheduler", Scope: "scheduler:run", Risk: api.RiskExecute,
			Async: true, Exclusive: "scheduled", EventPrefixes: []string{"scan:", "backup:", "playbook:"}, Timeout: 30 * time.Minute,
			Summary: "Exécuter immédiatement une tâche planifiée", Description: "Lance la tâche avec ses paramètres enregistrés.", ResultHint: "statut d'exécution."},
			func(ctx context.Context, in *IDInput) (map[string]string, error) {
				if err := notFoundIfMissing(&models.ScheduledJob{}, in.ID); err != nil {
					return nil, err
				}
				if err := a.RunScheduledJobNow(in.ID); err != nil {
					return nil, err
				}
				return map[string]string{"job_id": in.ID, "status": "success"}, nil
			}),
		api.Define(api.Operation{ID: "logs.audit", Method: "GET", Path: "/logs/audit", Tag: "logs", Scope: "logs:read", Risk: api.RiskRead, Idempotent: true,
			Summary: "Consulter le journal d'audit", Description: "Historique des actions (application et API), les plus récentes d'abord. Les actions API sont préfixées par « api »."},
			func(ctx context.Context, in *AuditLogInput) ([]models.AuditLog, error) {
				limit := in.Limit
				if limit <= 0 {
					limit = 200
				}
				return a.GetAuditLogs(AuditLogQuery{Limit: limit, Offset: in.Offset, Action: in.Action})
			}),
		api.Define(api.Operation{ID: "logs.files.list", Method: "GET", Path: "/logs/files", Tag: "logs", Scope: "logs:read", Risk: api.RiskRead, Idempotent: true,
			Summary: "Lister les fichiers journaux", Description: "Fichiers .log de l'application."},
			func(ctx context.Context, _ *api.NoInput) ([]string, error) {
				files := a.GetLogFiles()
				if files == nil {
					files = []string{}
				}
				return files, nil
			}),
		api.Define(api.Operation{ID: "logs.files.get", Method: "GET", Path: "/logs/files/{name}", Tag: "logs", Scope: "logs:read", Risk: api.RiskRead, UntrustedOutput: true, Idempotent: true,
			Summary: "Lire un fichier journal", Description: "Contenu d'un fichier .log (option tail pour les dernières lignes)."},
			func(ctx context.Context, in *LogFileInput) (map[string]any, error) {
				content, err := a.GetLogFileContent(in.Name)
				if err != nil {
					return nil, api.BadRequest("%v", err)
				}
				if in.Tail > 0 {
					lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
					if len(lines) > in.Tail {
						lines = lines[len(lines)-in.Tail:]
					}
					content = strings.Join(lines, "\n")
				}
				return map[string]any{"name": in.Name, "content": deviceOutput(ctx, content)}, nil
			}),
		api.Define(api.Operation{ID: "settings.get", Method: "GET", Path: "/settings", Tag: "settings", Scope: "settings:read", Risk: api.RiskRead, Idempotent: true,
			Summary: "Lire les paramètres", Description: "Paramètres de l'application (thème, langue, dossier de sauvegarde, rétention...)."},
			func(ctx context.Context, _ *api.NoInput) (*AppSettings, error) { return a.GetSettings() }),
		api.WithDryRun(api.Define(api.Operation{ID: "settings.update", Method: "PATCH", Path: "/settings", Tag: "settings", Scope: "settings:write", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Modifier les paramètres", Description: "Mise à jour partielle ; dry_run=true montre l'avant/après."},
			func(ctx context.Context, in *SettingsInput) (AppSettings, error) {
				ch, err := a.applySettings(ctx, in)
				if err != nil {
					return AppSettings{}, err
				}
				if err := a.SaveSettings(ch.After); err != nil {
					return AppSettings{}, err
				}
				auditAPI(a, "settings_updated", "settings", "app", "")
				return ch.After, nil
			}),
			func(ctx context.Context, in *SettingsInput) (any, error) { return a.applySettings(ctx, in) }),
		api.Define(api.Operation{ID: "tasks.cancel", Method: "POST", Path: "/tasks/{type}/cancel", Tag: "jobs", Scope: "api:admin", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Arrêter une tâche du moteur", Description: "Arrête le scan, la sauvegarde ou le playbook en cours, qu'il ait été lancé depuis l'interface ou l'API."},
			func(ctx context.Context, in *TaskInput) (map[string]bool, error) {
				return map[string]bool{"cancelled": a.CancelTask(in.Type)}, nil
			}),
		api.Define(api.Operation{ID: "tasks.stop_all", Method: "POST", Path: "/tasks/stop-all", Tag: "jobs", Scope: "api:admin", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Arrêter toutes les tâches", Description: "Arrêt d'urgence de toutes les tâches du moteur et des tâches API visibles par la clé."},
			func(ctx context.Context, _ *api.NoInput) (TaskStopResult, error) {
				n := 0
				if a.apiRt != nil {
					for _, j := range a.apiRt.srv.Jobs() {
						if j.Status == api.JobRunning || j.Status == api.JobQueued {
							p := api.PrincipalFrom(ctx)
							if p.HasScope("api:admin") || j.KeyID == p.KeyID {
								if a.apiRt.srv.CancelJob(j.ID) {
									n++
								}
							}
						}
					}
				}
				return TaskStopResult{Engine: a.StopAllTasks(), CancelledJobs: n}, nil
			}),
	)
}

func ruleOf(in *AuditRuleInput) models.AuditRule {
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	return models.AuditRule{ID: in.ID, Name: in.Name, Description: in.Description, Category: in.Category, Risk: in.Risk,
		Pattern: in.Pattern, MustMatch: in.MustMatch, Vendor: strings.ToLower(in.Vendor), Severity: in.Severity, Remediation: in.Remediation, Enabled: enabled}
}

func jobOf(in *ScheduledJobInput) (models.ScheduledJob, error) {
	if len(strings.Fields(in.CronExpression)) != 6 && !strings.HasPrefix(in.CronExpression, "@") {
		return models.ScheduledJob{}, api.BadRequest("cron_expression must have 6 fields (seconds minutes hours day month weekday)")
	}
	payload := in.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return models.ScheduledJob{}, api.BadRequest("invalid payload")
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	return models.ScheduledJob{ID: in.ID, Name: in.Name, JobType: in.JobType, CronExpression: in.CronExpression, Payload: string(data), Enabled: enabled}, nil
}
