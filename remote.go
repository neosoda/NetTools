package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nettools/internal/api"
	"nettools/internal/db"
	"nettools/internal/enginelock"
	"nettools/internal/secret"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"gorm.io/gorm"
)

// The desktop interface can drive an engine that already runs (Windows
// service, --headless) instead of starting a second engine: every interface
// call is forwarded to the engine API (desktop.call) and the engine events are
// relayed to the interface. The standalone desktop mode is unchanged.

// EngineConnection describes how the interface reaches the engine.
type EngineConnection struct {
	Mode          string            `json:"mode"`  // local|remote
	State         string            `json:"state"` // local|connected|needs_key|unreachable
	URL           string            `json:"url"`
	Holder        *enginelock.Info  `json:"holder,omitempty"`
	EngineMode    string            `json:"engine_mode,omitempty"`
	EngineVersion string            `json:"engine_version,omitempty"`
	KeyName       string            `json:"key_name,omitempty"`
	Message       string            `json:"message,omitempty"`
	CanUseLocal   bool              `json:"can_use_local"`
	Detected      map[string]string `json:"detected,omitempty"`
}

// desktopClientConfig is stored in desktop-engine.json (mode 0600); the key is
// encrypted with the user's secret store (DPAPI on Windows).
type desktopClientConfig struct {
	URL    string `json:"url"`
	Key    string `json:"key"`    // encrypted, base64
	Remote bool   `json:"remote"` // always connect to this engine at start
}

func clientConfigPath(dataDir string) string { return filepath.Join(dataDir, "desktop-engine.json") }

func loadClientConfig(dataDir string) desktopClientConfig {
	var c desktopClientConfig
	if data, err := os.ReadFile(clientConfigPath(dataDir)); err == nil {
		_ = json.Unmarshal(data, &c)
	}
	return c
}

func saveClientConfig(dataDir string, c desktopClientConfig) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(clientConfigPath(dataDir), data, 0o600)
}

type remoteEngine struct {
	mu      sync.Mutex
	url     string
	key     string
	client  *http.Client
	conn    EngineConnection
	cancel  context.CancelFunc
	dataDir string
	sm      *secret.Manager
}

func (r *remoteEngine) state() EngineConnection {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.conn
}

func (r *remoteEngine) setState(state, msg string) {
	r.mu.Lock()
	r.conn.State, r.conn.Message = state, msg
	r.mu.Unlock()
}

func (r *remoteEngine) close() {
	r.mu.Lock()
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	r.mu.Unlock()
}

// do performs an authenticated API call and decodes the "data" envelope.
func (r *remoteEngine) do(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	r.mu.Lock()
	base, key := r.url, r.key
	r.mu.Unlock()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	u := strings.TrimRight(base, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return fmt.Errorf("moteur NetTools injoignable : %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
			return errors.New(e.Error.Message)
		}
		return fmt.Errorf("moteur NetTools : HTTP %d", resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	return json.Unmarshal(env.Data, out)
}

// verify checks the key and that it may drive the engine from the interface.
func (r *remoteEngine) verify(ctx context.Context) error {
	var me api.Principal
	if err := r.do(ctx, http.MethodGet, "/api/v1/me", nil, nil, &me); err != nil {
		return err
	}
	if !me.HasScope("desktop:control") {
		return errors.New("cette clé n'a pas le droit desktop:control (profil Administrateur requis)")
	}
	var st api.EngineStatus
	if err := r.do(ctx, http.MethodGet, "/api/v1/engine", nil, nil, &st); err == nil {
		r.mu.Lock()
		r.conn.EngineVersion = st.Version
		if m, ok := st.Engine["mode"].(string); ok {
			r.conn.EngineMode = m
		}
		r.mu.Unlock()
	}
	r.mu.Lock()
	r.conn.KeyName = me.Name
	r.mu.Unlock()
	return nil
}

// probeEngine returns the mode of a NetTools engine answering at baseURL.
func probeEngine(baseURL string) (string, bool) {
	c := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := c.Get(strings.TrimRight(baseURL, "/") + "/api/v1/health")
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	var h struct{ Service, Mode string }
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&h) != nil || h.Service != "nettools" {
		return "", false
	}
	return h.Mode, true
}

const defaultEngineURL = "http://127.0.0.1:8742"

// startRemoteIfNeeded connects the interface to a configured remote engine, or
// to a NetTools service/headless engine detected on the default local port.
func (a *App) startRemoteIfNeeded(ctx context.Context, dataDir string) bool {
	cfg := loadClientConfig(dataDir)
	if cfg.Remote && cfg.URL != "" {
		a.startRemote(ctx, dataDir, enginelock.Info{APIURL: cfg.URL})
		return true
	}
	if _, err := enginelock.Read(dataDir); err == nil {
		return false // same data directory: the lock decides (see startup)
	}
	if mode, ok := probeEngine(defaultEngineURL); ok && (mode == modeService || mode == modeHeadless) {
		a.startRemote(ctx, dataDir, enginelock.Info{APIURL: defaultEngineURL, Mode: mode})
		return true
	}
	return false
}

// startRemote puts the interface in client mode.
func (a *App) startRemote(ctx context.Context, dataDir string, holder enginelock.Info) {
	a.ctx, a.dataDir = ctx, dataDir
	r := &remoteEngine{client: &http.Client{}, dataDir: dataDir, sm: secret.New()}
	h := holder
	r.conn = EngineConnection{Mode: "remote", State: "needs_key", URL: holder.APIURL, Holder: &h}
	a.remote = r
	cfg := loadClientConfig(dataDir)
	if r.conn.URL == "" {
		r.conn.URL = cfg.URL
	}
	r.conn.CanUseLocal = holder.PID == 0 // another data directory: local engine possible
	if r.conn.URL == "" {
		r.setState("unreachable", fmt.Sprintf("Un moteur NetTools (%s, PID %d) utilise déjà ces données mais son API n'est pas active. Fermez-le ou activez son API.", holder.Mode, holder.PID))
		return
	}
	r.url = r.conn.URL
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Stored key for this engine.
	if cfg.URL == r.url && cfg.Key != "" {
		if enc, err := base64.StdEncoding.DecodeString(cfg.Key); err == nil {
			if clear, err := r.sm.Decrypt(enc); err == nil {
				r.key = clear
				if r.verify(tctx) == nil {
					a.remoteConnected()
					return
				}
			}
		}
	}
	// Same data directory as the engine: the user owns its database and can
	// provision a key for the interface without typing it.
	if holder.PID != 0 {
		if key, err := provisionDesktopKey(dataDir); err == nil {
			r.key = key
			if r.verify(tctx) == nil {
				_ = a.storeRemoteKey(r.url, key, false)
				a.remoteConnected()
				return
			}
		}
	}
	r.key = ""
	r.setState("needs_key", "Ce moteur NetTools exige une clé API (profil Administrateur) pour être piloté depuis l'interface.")
}

func provisionDesktopKey(dataDir string) (string, error) {
	gdb, err := db.OpenExisting(dataDir)
	if err != nil {
		return "", err
	}
	defer func() {
		if sqlDB, err := gdb.DB(); err == nil {
			sqlDB.Close()
		}
	}()
	host, _ := os.Hostname()
	created, err := api.NewKeyStore(func() *gorm.DB { return gdb }).Create(api.CreateKeyRequest{Name: "Interface NetTools (" + host + ")", Scopes: []string{"*"}})
	if err != nil {
		return "", err
	}
	return created.Key, nil
}

func (a *App) storeRemoteKey(u, key string, remote bool) error {
	enc, err := a.remote.sm.Encrypt(key)
	if err != nil {
		return err
	}
	return saveClientConfig(a.remote.dataDir, desktopClientConfig{URL: u, Key: base64.StdEncoding.EncodeToString(enc), Remote: remote})
}

func (a *App) remoteConnected() {
	r := a.remote
	r.setState("connected", "")
	ctx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.cancel = cancel
	r.mu.Unlock()
	go r.relayEvents(ctx, func(name string, data any) {
		if a.gui && a.ctx != nil {
			runtime.EventsEmit(a.ctx, name, data)
		}
	})
}

// relayEvents forwards the engine events (SSE) to the interface and reports
// connection changes as "engine:connection".
func (r *remoteEngine) relayEvents(ctx context.Context, emit func(string, any)) {
	lastID := ""
	for ctx.Err() == nil {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(r.url, "/")+"/api/v1/events", nil)
		req.Header.Set("Authorization", "Bearer "+r.key)
		if lastID != "" {
			req.Header.Set("Last-Event-ID", lastID)
		}
		resp, err := r.client.Do(req)
		if err == nil && resp.StatusCode == http.StatusOK {
			if r.state().State != "connected" {
				r.setState("connected", "")
				emit("engine:connection", r.state())
			}
			sc := bufio.NewScanner(resp.Body)
			sc.Buffer(make([]byte, 64<<10), 8<<20)
			var event, data string
			for sc.Scan() {
				line := sc.Text()
				switch {
				case strings.HasPrefix(line, "id: "):
					lastID = strings.TrimPrefix(line, "id: ")
				case strings.HasPrefix(line, "event: "):
					event = strings.TrimPrefix(line, "event: ")
				case strings.HasPrefix(line, "data: "):
					data = strings.TrimPrefix(line, "data: ")
				case line == "" && event != "":
					var ev api.Event
					if json.Unmarshal([]byte(data), &ev) == nil {
						emit(ev.Type, ev.Data)
					}
					event, data = "", ""
				}
			}
			resp.Body.Close()
		} else if resp != nil {
			resp.Body.Close()
		}
		if ctx.Err() != nil {
			return
		}
		r.setState("unreachable", "Connexion au moteur NetTools perdue, nouvelle tentative…")
		emit("engine:connection", r.state())
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

// ─── Methods bound to the interface ──────────────────────────

// GetEngineConnection tells the interface whether it drives a local engine
// or a remote one (service, headless).
func (a *App) GetEngineConnection() EngineConnection {
	if a.remote == nil {
		return EngineConnection{Mode: "local", State: "local", EngineMode: a.mode, EngineVersion: appVersion()}
	}
	return a.remote.state()
}

// ConnectEngine connects the interface to an engine with an API key holding
// desktop:control. The key is stored encrypted for the next starts.
func (a *App) ConnectEngine(engineURL, key string) (EngineConnection, error) {
	engineURL = strings.TrimRight(strings.TrimSpace(engineURL), "/")
	if u, err := url.Parse(engineURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return EngineConnection{}, errors.New("adresse du moteur invalide (ex. http://127.0.0.1:8742)")
	}
	if a.remote == nil {
		// Local engine running: store the choice, it applies at next start.
		probe := &remoteEngine{client: &http.Client{}, url: engineURL, key: strings.TrimSpace(key), sm: secret.New(), dataDir: a.dataDir}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := probe.verify(ctx); err != nil {
			return EngineConnection{}, err
		}
		enc, err := probe.sm.Encrypt(probe.key)
		if err != nil {
			return EngineConnection{}, err
		}
		if err := saveClientConfig(a.dataDir, desktopClientConfig{URL: engineURL, Key: base64.StdEncoding.EncodeToString(enc), Remote: true}); err != nil {
			return EngineConnection{}, err
		}
		c := a.GetEngineConnection()
		c.Message = "Connexion enregistrée : redémarrez NetTools pour piloter ce moteur."
		return c, nil
	}
	r := a.remote
	r.close()
	r.mu.Lock()
	r.url, r.key, r.conn.URL = engineURL, strings.TrimSpace(key), engineURL
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.verify(ctx); err != nil {
		r.setState("needs_key", err.Error())
		return r.state(), err
	}
	if err := a.storeRemoteKey(engineURL, r.key, true); err != nil {
		return r.state(), err
	}
	a.remoteConnected()
	return r.state(), nil
}

// ForgetEngineConnection removes the stored engine connection: the next start
// uses the local engine (unless another engine holds the same data).
func (a *App) ForgetEngineConnection() error {
	err := os.Remove(clientConfigPath(a.dataDir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// UseLocalEngine leaves client mode and starts the standalone engine, when no
// other engine uses the same data directory.
func (a *App) UseLocalEngine() (EngineConnection, error) {
	if a.remote == nil {
		return a.GetEngineConnection(), nil
	}
	cfg := loadClientConfig(a.dataDir)
	if cfg.Remote {
		cfg.Remote = false
		_ = saveClientConfig(a.dataDir, cfg)
	}
	r := a.remote
	if err := a.initCore(a.ctx, a.dataDir); err != nil {
		return r.state(), err
	}
	r.close()
	a.remote = nil
	a.autoStartAPI()
	return a.GetEngineConnection(), nil
}

// EngineCall forwards an interface call to the connected engine.
func (a *App) EngineCall(method string, args []interface{}) (interface{}, error) {
	if a.remote == nil {
		return nil, errors.New("l'interface n'est pas connectée à un moteur distant")
	}
	if args == nil {
		args = []interface{}{}
	}
	var out interface{}
	err := a.remote.do(context.Background(), http.MethodPost, "/api/v1/desktop/call", nil,
		map[string]any{"method": method, "args": args}, &out)
	return out, err
}

// ─── File dialogs in client mode ─────────────────────────────
// Dialogs run in the interface; the engine produces or receives the content.

func (a *App) remoteFile(method, path string, query url.Values, body any, title, defaultName, pattern string) (string, error) {
	var fc FileContent
	if err := a.remote.do(context.Background(), method, path, query, body, &fc); err != nil {
		return "", err
	}
	name := fc.Filename
	if defaultName != "" {
		name = defaultName
	}
	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{Title: title, DefaultFilename: name,
		Filters: []runtime.FileFilter{{DisplayName: pattern, Pattern: pattern}}})
	if err != nil || dest == "" {
		return "", err
	}
	data := []byte(fc.Content)
	if fc.Encoding == "base64" {
		if data, err = base64.StdEncoding.DecodeString(fc.Content); err != nil {
			return "", err
		}
	}
	return dest, os.WriteFile(dest, data, 0o600)
}

func idsQuery(format string, ids []string) url.Values {
	q := url.Values{}
	if format != "" {
		q.Set("format", format)
	}
	if len(ids) > 0 {
		q.Set("device_ids", strings.Join(ids, ","))
	}
	return q
}

func (a *App) remoteImportInventory() (int, error) {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: "Importer un inventaire",
		Filters: []runtime.FileFilter{{DisplayName: "JSON", Pattern: "*.json"}}})
	if err != nil || path == "" {
		return 0, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	var devices []json.RawMessage
	if err := json.Unmarshal(data, &devices); err != nil {
		return 0, fmt.Errorf("format JSON invalide: %w", err)
	}
	var res struct {
		Imported int `json:"imported"`
	}
	err = a.remote.do(context.Background(), http.MethodPost, "/api/v1/inventory/import", nil, map[string]any{"devices": devices}, &res)
	return res.Imported, err
}
