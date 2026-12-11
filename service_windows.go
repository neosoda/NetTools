//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"nettools/internal/api"
	"nettools/internal/db"
	"nettools/internal/logger"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"gorm.io/gorm"
)

const (
	serviceName        = "NetTools"
	serviceDisplayName = "NetTools — moteur d'administration réseau"
	serviceDescription = "Moteur NetTools sans interface : planificateur, sauvegardes, audits, API REST et MCP."
	localServiceSID    = "S-1-5-19" // NT AUTHORITY\LocalService
)

// ServiceOptions are the --service command options.
type ServiceOptions struct {
	Action     string
	DataDir    string
	Listen     string
	Port       int
	Account    string // empty = NT AUTHORITY\LocalService
	NoKey      bool
	ImportFrom string // desktop data folder to transfer at install
}

func defaultServiceDataDir() string {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "NetTools")
}

func runServiceCommand(o ServiceOptions) int {
	if o.DataDir == "" {
		o.DataDir = defaultServiceDataDir()
	}
	var err error
	switch o.Action {
	case "run":
		return runAsService(o)
	case "install":
		err = installService(o)
	case "uninstall":
		err = uninstallService()
	case "start":
		err = controlService("start")
	case "stop":
		err = controlService("stop")
	case "status":
		err = controlService("status")
	default:
		err = fmt.Errorf("action inconnue %q (install, uninstall, start, stop, status)", o.Action)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "service NetTools :", err)
		return 1
	}
	return 0
}

func installService(o ServiceOptions) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, _ = filepath.Abs(exe)
	if err := prepareServiceDataDir(o.DataDir, o.Account); err != nil {
		return fmt.Errorf("répertoire de données : %w", err)
	}
	if o.ImportFrom != "" {
		rep, err := importEngineData(o.ImportFrom, o.DataDir)
		if err != nil {
			return fmt.Errorf("import de %s : %w", o.ImportFrom, err)
		}
		fmt.Printf("Import de %s : %d équipement(s), %d identifiant(s), %d sauvegarde(s).\n", o.ImportFrom, rep.Devices, rep.Credentials, rep.Backups)
		for _, w := range rep.Warnings {
			fmt.Println("  attention :", w)
		}
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("gestionnaire de services (droits administrateur requis) : %w", err)
	}
	defer m.Disconnect()
	if s, err := m.OpenService(serviceName); err == nil {
		s.Close()
		return errors.New("le service est déjà installé (désinstallez-le d'abord avec --service uninstall)")
	}
	args := []string{"--service", "run", "--data-dir", o.DataDir}
	if o.Listen != "" {
		args = append(args, "--listen", o.Listen)
	}
	if o.Port != 0 {
		args = append(args, "--port", strconv.Itoa(o.Port))
	}
	cfg := mgr.Config{DisplayName: serviceDisplayName, Description: serviceDescription, StartType: mgr.StartAutomatic,
		DelayedAutoStart: true, ServiceStartName: `NT AUTHORITY\LocalService`}
	if o.Account != "" {
		cfg.ServiceStartName = o.Account
		cfg.Password = os.Getenv("NETTOOLS_SERVICE_PASSWORD")
	}
	s, err := m.CreateService(serviceName, exe, cfg, args...)
	if err != nil {
		return err
	}
	defer s.Close()
	// Controlled restart on incident: 3 attempts 30 s apart, counter reset
	// after one day without failure; also when the engine exits with an error.
	actions := []mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second}, {Type: mgr.ServiceRestart, Delay: 30 * time.Second}}
	if err := s.SetRecoveryActions(actions, 86400); err != nil {
		return err
	}
	if err := s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
		return err
	}
	fmt.Printf("Service %q installé (démarrage automatique différé, compte %s).\nDonnées : %s\n", serviceName, cfg.ServiceStartName, o.DataDir)
	if !o.NoKey {
		key, err := serviceAdminKey(o.DataDir)
		if err != nil {
			return fmt.Errorf("clé d'administration : %w", err)
		}
		fmt.Printf("\nClé API d'administration (affichée une seule fois) :\n\n%s\n\nSaisissez-la dans l'interface NetTools (connexion au moteur) ou utilisez-la pour l'API et les clients MCP.\n", key)
	}
	fmt.Println("\nDémarrage : NetTools.exe --service start")
	return nil
}

// prepareServiceDataDir creates the data directory readable only by
// administrators, SYSTEM and the service account (no inherited Users access).
func prepareServiceDataDir(dir, account string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	grant := "*" + localServiceSID + ":(OI)(CI)M"
	if account != "" {
		grant = account + ":(OI)(CI)M"
	}
	out, err := exec.Command("icacls", dir, "/inheritance:r",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F", "/grant:r", "*S-1-5-18:(OI)(CI)F", "/grant:r", grant).CombinedOutput()
	if err != nil {
		return fmt.Errorf("icacls : %v : %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func serviceAdminKey(dataDir string) (string, error) {
	if err := db.Init(dataDir); err != nil {
		return "", err
	}
	defer db.Close()
	host, _ := os.Hostname()
	created, err := api.NewKeyStore(func() *gorm.DB { return db.DB }).Create(api.CreateKeyRequest{
		Name: "Administrateur du service (" + host + ")", Scopes: []string{"admin"}})
	if err != nil {
		return "", err
	}
	return created.Key, nil
}

func uninstallService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return errors.New("le service n'est pas installé")
	}
	defer s.Close()
	if st, err := s.Query(); err == nil && st.State != svc.Stopped {
		_, _ = s.Control(svc.Stop)
		waitServiceState(s, svc.Stopped, 60*time.Second)
	}
	if err := s.Delete(); err != nil {
		return err
	}
	fmt.Println("Service NetTools désinstallé (les données sont conservées).")
	return nil
}

func controlService(action string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return errors.New("le service n'est pas installé")
	}
	defer s.Close()
	switch action {
	case "start":
		if err := s.Start(); err != nil {
			return err
		}
		if !waitServiceState(s, svc.Running, 60*time.Second) {
			return errors.New("le service n'a pas démarré (voir le journal NetTools dans le répertoire de données)")
		}
	case "stop":
		if _, err := s.Control(svc.Stop); err != nil {
			return err
		}
		if !waitServiceState(s, svc.Stopped, 60*time.Second) {
			return errors.New("le service ne s'est pas arrêté dans le délai")
		}
	}
	st, err := s.Query()
	if err != nil {
		return err
	}
	names := map[svc.State]string{svc.Stopped: "arrêté", svc.StartPending: "démarrage", svc.StopPending: "arrêt en cours", svc.Running: "en cours d'exécution"}
	fmt.Printf("Service NetTools : %s\n", names[st.State])
	return nil
}

func waitServiceState(s *mgr.Service, want svc.State, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if st, err := s.Query(); err == nil && st.State == want {
			return true
		}
		time.Sleep(300 * time.Millisecond)
	}
	return false
}

type serviceHandler struct{ o ServiceOptions }

func (h serviceHandler) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending, WaitHint: 60000}
	app, err := startHeadlessEngine(h.o.DataDir, modeService, h.o.Listen, h.o.Port)
	if err != nil {
		logServiceError(h.o.DataDir, err)
		return true, 1 // service-specific error: the recovery actions apply
	}
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for c := range req {
		switch c.Cmd {
		case svc.Interrogate:
			status <- c.CurrentStatus
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending, WaitHint: 30000}
			app.stopEngine(25 * time.Second)
			return false, 0
		}
	}
	return false, 0
}

func logServiceError(dataDir string, err error) {
	logger.Error("démarrage du service NetTools", err)
	_ = os.MkdirAll(filepath.Join(dataDir, "logs"), 0o700)
	f, ferr := os.OpenFile(filepath.Join(dataDir, "logs", "service-errors.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if ferr == nil {
		fmt.Fprintf(f, "%s %v\n", time.Now().Format(time.RFC3339), err)
		f.Close()
	}
}

func runAsService(o ServiceOptions) int {
	isService, err := svc.IsWindowsService()
	if err != nil || !isService {
		fmt.Fprintln(os.Stderr, "--service run est lancé par le gestionnaire de services Windows ; utilisez --headless pour une console.")
		return 2
	}
	// Relative helper paths (tools/) resolve from the installation directory.
	if exe, err := os.Executable(); err == nil {
		_ = os.Chdir(filepath.Dir(exe))
	}
	_ = windows.SetErrorMode(windows.SEM_FAILCRITICALERRORS | windows.SEM_NOGPFAULTERRORBOX)
	if err := svc.Run(serviceName, serviceHandler{o: o}); err != nil {
		logServiceError(o.DataDir, err)
		return 1
	}
	return 0
}
