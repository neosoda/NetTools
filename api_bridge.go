package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nettools/internal/api"
	"nettools/internal/db"
	"nettools/internal/enginelock"
	"nettools/internal/logger"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"gorm.io/gorm"
)

//go:embed wails.json
var wailsConfig []byte

// agentGuide is published as the MCP resource nettools://docs/agent-guide.
//
//go:embed docs/api/AGENTS_IA.md
var agentGuide string

// docsAssets holds the Swagger UI files (set by main from the embedded frontend).
var docsAssets fs.FS

// appVersion is the product version declared in wails.json.
func appVersion() string {
	var cfg struct {
		Info struct {
			ProductVersion string `json:"productVersion"`
		} `json:"info"`
	}
	if json.Unmarshal(wailsConfig, &cfg) == nil && cfg.Info.ProductVersion != "" {
		return cfg.Info.ProductVersion
	}
	return "dev"
}

// apiRuntime holds the API server attached to the application.
type apiRuntime struct {
	mu      sync.Mutex
	srv     *api.Server
	keys    *api.KeyStore
	cfgPath string
	cfg     api.Config
}

// initAPI builds the API server on top of the shared engine. It does not
// start listening: see autoStartAPI and the API settings page.
func (a *App) initAPI() {
	reg := api.NewRegistry()
	a.registerAPIOperations(reg)
	keys := api.NewKeyStore(func() *gorm.DB { return db.DB })
	srv := api.New(api.Options{
		Version:  appVersion(),
		Registry: reg,
		Keys:     keys,
		Audit: func(action, entityID, details, status string, durationMs int64) {
			logger.AuditAction(a.ctx, action, "api", entityID, details, status, durationMs)
		},
		Busy:     a.isTaskRunning,
		StopTask: func(key string) { a.CancelTask(key) },
		DocsFS:   docsAssets,
		Engine:   a.engineInfo,
		Mode:     a.mode,
		Docs:     map[string]string{"agent-guide": agentGuide},
		Fatal: func(err error) {
			logger.Error("serveur API arrêté de manière inattendue", err)
			if a.mode == modeService {
				// Let the service manager restart NetTools (recovery actions).
				a.stopEngine(10 * time.Second)
				os.Exit(1)
			}
		},
	})
	cfgPath := filepath.Join(a.dataDir, "api.json")
	cfg, err := api.LoadConfig(cfgPath)
	if err != nil {
		logger.Error("api config", err)
	}
	srv.SetConfig(cfg)
	a.apiRt = &apiRuntime{srv: srv, keys: keys, cfgPath: cfgPath, cfg: cfg}
	a.events = srv.Hub().Publish
	// Jobs and idempotent requests left unfinished by a previous process are
	// marked interrupted: an uncertain network change is never replayed.
	if jobs, reqs := srv.Recover(); jobs+reqs > 0 {
		logger.Info(fmt.Sprintf("reprise : %d tâche(s) API et %d requête(s) idempotente(s) interrompues par un arrêt précédent (non relancées)", jobs, reqs))
	}
	runCtx, cancel := context.WithCancel(context.Background())
	a.cancelRun = cancel
	go srv.Maintain(runCtx)
}

// autoStartAPI starts the server when enabled in api.json.
func (a *App) autoStartAPI() {
	if a.apiRt == nil || !a.apiRt.cfg.Enabled {
		return
	}
	if err := a.apiRt.srv.Start(a.apiRt.cfg); err != nil {
		logger.Error("api server start", err)
		return
	}
	logger.Info("Serveur API démarré sur " + a.apiRt.cfg.Addr())
	a.publishAPIURL()
}

func (a *App) stopAPI() {
	if a.apiRt == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = a.apiRt.srv.Stop(ctx)
}

// isTaskRunning reports whether an engine task of this kind is running.
func (a *App) isTaskRunning(key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if key == "scan" && a.scanCancel != nil {
		return true
	}
	_, ok := a.taskCancels[key]
	return ok
}

// ─────────────────────────────────────────────
// API ADMINISTRATION (bound to the desktop interface)
// ─────────────────────────────────────────────

// APIOverview gathers the state shown on the API page.
type APIOverview struct {
	Status api.Status `json:"status"`
	Config api.Config `json:"config"`
}

func (a *App) apiReady() error {
	if a.apiRt == nil {
		return fmt.Errorf("API non initialisée")
	}
	return nil
}

// GetAPIOverview returns the server status and configuration.
func (a *App) GetAPIOverview() (*APIOverview, error) {
	if err := a.apiReady(); err != nil {
		return nil, err
	}
	a.apiRt.mu.Lock()
	cfg := a.apiRt.cfg
	a.apiRt.mu.Unlock()
	return &APIOverview{Status: a.apiRt.srv.Status(), Config: cfg}, nil
}

// SaveAPIConfig validates, stores and applies the API configuration
// (restarting the listener when needed).
func (a *App) SaveAPIConfig(cfg api.Config) (*APIOverview, error) {
	if err := a.apiReady(); err != nil {
		return nil, err
	}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if !cfg.Enabled && (a.mode == modeService || a.mode == modeHeadless) {
		return nil, fmt.Errorf("le moteur %s est piloté par son API : elle ne peut pas être désactivée (arrêtez le service à la place)", a.mode)
	}
	rt := a.apiRt
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if err := api.SaveConfig(rt.cfgPath, cfg); err != nil {
		return nil, err
	}
	rt.cfg = cfg
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = rt.srv.Stop(ctx)
	cancel()
	rt.srv.SetConfig(cfg)
	details, _ := json.Marshal(map[string]any{"enabled": cfg.Enabled, "address": cfg.Addr(), "tls": cfg.TLS(), "allowed_cidrs": cfg.AllowedCIDRs, "confirmation": !cfg.DisableConfirmation})
	logger.AuditAction(a.ctx, "api_config_updated", "api", "config", string(details), "success", 0)
	if cfg.Enabled {
		if err := rt.srv.Start(cfg); err != nil {
			a.publishAPIURL()
			return &APIOverview{Status: rt.srv.Status(), Config: cfg}, err
		}
	}
	a.publishAPIURL()
	return &APIOverview{Status: rt.srv.Status(), Config: cfg}, nil
}

// ListAPIKeys lists API keys (without secrets).
func (a *App) ListAPIKeys() ([]api.KeyView, error) {
	if err := a.apiReady(); err != nil {
		return nil, err
	}
	return a.apiRt.keys.List()
}

// CreateAPIKey creates a key; the clear key is returned once.
func (a *App) CreateAPIKey(req api.CreateKeyRequest) (*api.CreatedKey, error) {
	if err := a.apiReady(); err != nil {
		return nil, err
	}
	created, err := a.apiRt.keys.Create(req)
	if err != nil {
		return nil, err
	}
	details, _ := json.Marshal(map[string]any{"name": created.Info.Name, "prefix": created.Info.Prefix, "scopes": created.Info.Scopes, "groups": created.Info.AllowedGroups})
	logger.AuditAction(a.ctx, "api_key_created", "api", created.Info.ID, string(details), "success", 0)
	return created, nil
}

// RevokeAPIKey revokes a key immediately.
func (a *App) RevokeAPIKey(id string) error {
	if err := a.apiReady(); err != nil {
		return err
	}
	v, err := a.apiRt.keys.Revoke(id)
	if err != nil {
		return err
	}
	logger.AuditAction(a.ctx, "api_key_revoked", "api", id, v.Prefix, "success", 0)
	return nil
}

// APIScopeCatalog describes scopes and presets for the key editor.
type APIScopeCatalog struct {
	Scopes  []api.ScopeInfo     `json:"scopes"`
	Presets map[string][]string `json:"presets"`
}

// GetAPIScopes returns the scope catalog.
func (a *App) GetAPIScopes() APIScopeCatalog {
	return APIScopeCatalog{Scopes: api.ScopeCatalog, Presets: api.ScopePresets}
}

// GetAPIRequests returns recent API requests.
func (a *App) GetAPIRequests(limit int) []api.RequestLog {
	if a.apiRt == nil {
		return []api.RequestLog{}
	}
	return a.apiRt.srv.Requests(limit)
}

// GetAPIJobs lists API jobs.
func (a *App) GetAPIJobs() []api.JobView {
	if a.apiRt == nil {
		return []api.JobView{}
	}
	return a.apiRt.srv.Jobs()
}

// CancelAPIJob cancels an API job.
func (a *App) CancelAPIJob(id string) bool {
	if a.apiRt == nil {
		return false
	}
	return a.apiRt.srv.CancelJob(id)
}

// OpenAPIDocs opens the Swagger documentation in the default browser.
func (a *App) OpenAPIDocs() error {
	if a.remote != nil {
		if a.gui {
			runtime.BrowserOpenURL(a.ctx, strings.TrimRight(a.remote.state().URL, "/")+"/api/docs/")
		}
		return nil
	}
	if err := a.apiReady(); err != nil {
		return err
	}
	st := a.apiRt.srv.Status()
	if !st.Running {
		return fmt.Errorf("le serveur API n'est pas démarré")
	}
	if a.gui {
		runtime.BrowserOpenURL(a.ctx, st.DocsURL)
	}
	return nil
}

// GetEngineStatus returns the engine state shown on the API page.
func (a *App) GetEngineStatus() (*api.EngineStatus, error) {
	if err := a.apiReady(); err != nil {
		return nil, err
	}
	st := a.apiRt.srv.EngineStatus()
	return &st, nil
}

// GetAPIApprovals lists approval requests (status: pending, ready, used,
// rejected, expired; empty = all).
func (a *App) GetAPIApprovals(status string) []api.Confirmation {
	if a.apiRt == nil {
		return []api.Confirmation{}
	}
	return a.apiRt.srv.Approvals(status)
}

// DecideAPIApproval approves or rejects a pending request from the interface.
func (a *App) DecideAPIApproval(token string, approve bool) (api.Confirmation, error) {
	if err := a.apiReady(); err != nil {
		return api.Confirmation{}, err
	}
	return a.apiRt.srv.DecideConfirmation(token, approve, "interface", "")
}

// SelfTestCheck is one result of RunEngineSelfTest.
type SelfTestCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Level  string `json:"level"` // ok|warning|error
	Detail string `json:"detail"`
}

// RunEngineSelfTest checks the engine as an external client would see it.
func (a *App) RunEngineSelfTest() []SelfTestCheck {
	out := []SelfTestCheck{}
	add := func(name string, ok bool, warnOnly bool, detail string) {
		level := "ok"
		if !ok {
			level = "error"
			if warnOnly {
				level = "warning"
			}
		}
		out = append(out, SelfTestCheck{Name: name, OK: ok, Level: level, Detail: detail})
	}
	info := a.engineInfo()
	add("Base de données", info["database"] == "ok", false, fmt.Sprintf("SQLite (WAL) dans %s", a.dataDir))
	add("Moteur unique", a.engineLock != nil, false, fmt.Sprintf("mode %s, verrou %s", a.mode, enginelock.Path(a.dataDir)))
	add("Planificateur", info["scheduler"] == "running", false, fmt.Sprintf("%v tâche(s) planifiée(s) active(s)", info["scheduled_jobs"]))
	n, _ := info["ssh_host_keys_to_review"].(int)
	add("Clés d'hôte SSH", n == 0, true, fmt.Sprintf("politique %s ; %d clé(s) à examiner", a.currentHostKeyPolicy(), n))
	if p := automationScope.Load(); p == nil {
		add("Périmètre réseau autorisé", false, true, "non défini : l'API, MCP et les tâches planifiées peuvent viser n'importe quelle adresse (Paramètres)")
	} else {
		add("Périmètre réseau autorisé", true, true, fmt.Sprintf("%d réseau(x) autorisé(s) pour les opérations automatisées", len(*p)))
	}
	if a.apiRt == nil {
		add("API", false, true, "API non initialisée")
		return out
	}
	st := a.apiRt.srv.Status()
	if !st.Running {
		add("API REST", false, true, "API arrêtée : les applications et agents IA ne peuvent pas se connecter")
		return out
	}
	client := &http.Client{Timeout: 5 * time.Second}
	if resp, err := client.Get(st.BaseURL + "/api/v1/health"); err != nil {
		add("API REST", false, false, err.Error())
	} else {
		resp.Body.Close()
		add("API REST", resp.StatusCode == 200, false, fmt.Sprintf("%s/api/v1/health → HTTP %d", st.BaseURL, resp.StatusCode))
	}
	if resp, err := client.Post(st.BaseURL+"/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)); err != nil {
		add("Serveur MCP", false, false, err.Error())
	} else {
		resp.Body.Close()
		add("Serveur MCP", resp.StatusCode == http.StatusUnauthorized, false, fmt.Sprintf("%s/mcp répond et exige une clé (HTTP %d)", st.BaseURL, resp.StatusCode))
	}
	a.apiRt.mu.Lock()
	cfg := a.apiRt.cfg
	a.apiRt.mu.Unlock()
	add("Confirmation des opérations destructrices", !cfg.DisableConfirmation, true, map[bool]string{true: "désactivée : un client peut modifier sans aperçu ni jeton", false: "active (jeton à usage unique lié à la requête)"}[cfg.DisableConfirmation])
	add("Exposition réseau", cfg.Loopback() || cfg.TLS(), false, fmt.Sprintf("écoute sur %s, TLS %v", cfg.Addr(), cfg.TLS()))
	return out
}
