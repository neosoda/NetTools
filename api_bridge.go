package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"sync"
	"time"

	"nettools/internal/api"
	"nettools/internal/db"
	"nettools/internal/logger"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"gorm.io/gorm"
)

//go:embed wails.json
var wailsConfig []byte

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
	})
	cfgPath := filepath.Join(a.dataDir, "api.json")
	cfg, err := api.LoadConfig(cfgPath)
	if err != nil {
		logger.Error("api config", err)
	}
	srv.SetConfig(cfg)
	a.apiRt = &apiRuntime{srv: srv, keys: keys, cfgPath: cfgPath, cfg: cfg}
	a.events = srv.Hub().Publish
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
			return &APIOverview{Status: rt.srv.Status(), Config: cfg}, err
		}
	}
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
