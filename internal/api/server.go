package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Options wires the API server to the NetTools application.
type Options struct {
	Version  string
	Registry *Registry
	Keys     *KeyStore
	// Audit records security-relevant API activity in the NetTools audit log.
	Audit func(action, entityID, details, status string, durationMs int64)
	// Busy reports whether a task of a kind is already running in the engine.
	Busy func(key string) bool
	// StopTask cancels an engine task of a kind.
	StopTask func(key string)
	// DocsFS holds swagger-ui-bundle.js and swagger-ui.css (optional).
	DocsFS fs.FS
	// Engine describes the NetTools engine (mode, uptime, scheduler...) for
	// system.engine and the metrics endpoint.
	Engine func() map[string]any
	// Fatal is called when the listener stops unexpectedly (service mode
	// uses it to exit and let the service manager restart NetTools).
	Fatal func(err error)
	// Docs holds embedded documents published as MCP resources (name -> markdown).
	Docs map[string]string
	// Mode is the engine mode published by the health endpoint.
	Mode string
}

// Status describes the server state for the user interface.
type Status struct {
	Running       bool           `json:"running"`
	Enabled       bool           `json:"enabled"`
	Address       string         `json:"address"`
	BaseURL       string         `json:"base_url"`
	DocsURL       string         `json:"docs_url"`
	OpenAPIURL    string         `json:"openapi_url"`
	MCPURL        string         `json:"mcp_url"`
	TLS           bool           `json:"tls"`
	Loopback      bool           `json:"loopback"`
	StartedAt     *time.Time     `json:"started_at"`
	LastError     string         `json:"last_error"`
	InFlight      int64          `json:"in_flight"`
	SSEClients    int            `json:"sse_clients"`
	Jobs          map[string]int `json:"jobs"`
	TotalRequests int64          `json:"total_requests"`
	Operations    int            `json:"operations"`
	Version       string         `json:"version"`
}

// RequestLog is one entry of the recent requests list.
type RequestLog struct {
	Time       time.Time `json:"time"`
	RequestID  string    `json:"request_id"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	Operation  string    `json:"operation"`
	Status     int       `json:"status"`
	DurationMs int64     `json:"duration_ms"`
	KeyID      string    `json:"key_id"`
	KeyName    string    `json:"key_name"`
	Remote     string    `json:"remote"`
	Source     string    `json:"source"`
	DryRun     bool      `json:"dry_run,omitempty"`
}

// Server is the NetTools API server.
type Server struct {
	opts    Options
	reg     *Registry
	cfgMu   sync.RWMutex
	cfg     Config
	hub     *Hub
	jobs    *JobManager
	limiter *rateLimiter
	store   *persistence
	handler http.Handler

	logMu    sync.Mutex
	logs     []RequestLog
	total    atomic.Int64
	inFlight atomic.Int64

	runMu     sync.Mutex
	httpSrv   *http.Server
	startedAt *time.Time
	lastErr   string
}

// New creates a server. Built-in operations (capabilities, jobs, events,
// API administration) are added to the registry.
func New(opts Options) *Server {
	var dbf func() *gorm.DB
	if opts.Keys != nil {
		dbf = opts.Keys.db
	}
	s := &Server{opts: opts, reg: opts.Registry, cfg: DefaultConfig(), hub: newHub(), limiter: newRateLimiter(), store: newPersistence(dbf)}
	s.jobs = newJobManager(s.hub, func() int { return s.config().MaxConcurrentJobs })
	s.jobs.store = s.store
	s.jobs.resultMax = func() int { return s.config().ResultMaxBytes }
	s.jobs.busy = opts.Busy
	s.jobs.stopTask = opts.StopTask
	s.hub.jobs = s.jobs
	s.registerBuiltins()
	s.registerApprovals()
	s.handler = s.routes()
	return s
}

// Recover must be called once at engine start, before accepting requests:
// jobs and idempotent requests left unfinished by a previous process are
// marked interrupted (never re-executed) and the retention policy is applied.
func (s *Server) Recover() (jobs, requests int64) {
	jobs, requests = s.store.recover()
	s.store.prune(s.config())
	return jobs, requests
}

// Maintain applies the retention policy every hour until ctx ends.
func (s *Server) Maintain(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.store.prune(s.config())
		}
	}
}

// Shutdown stops accepting jobs, cancels running jobs, waits for them up to
// the context deadline, then closes the listener. It returns the number of
// jobs that did not stop in time (they will be marked interrupted).
func (s *Server) Shutdown(ctx context.Context) int {
	wait := 20 * time.Second
	if dl, ok := ctx.Deadline(); ok {
		wait = time.Until(dl)
	}
	left := s.jobs.shutdown(wait)
	_ = s.Stop(ctx)
	return left
}

// Hub returns the event hub fed by the application.
func (s *Server) Hub() *Hub { return s.hub }

// Handler returns the HTTP handler (useful for tests and embedding).
func (s *Server) Handler() http.Handler { return s.handler }

// SetConfig updates the configuration used by the handler.
func (s *Server) SetConfig(cfg Config) {
	cfg.Normalize()
	s.cfgMu.Lock()
	s.cfg = cfg
	s.cfgMu.Unlock()
}

func (s *Server) config() Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}

// Start validates the configuration and starts listening.
func (s *Server) Start(cfg Config) error {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		s.setErr(err.Error())
		return err
	}
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if s.httpSrv != nil {
		return errors.New("le serveur API est déjà démarré")
	}
	s.SetConfig(cfg)
	ln, err := net.Listen("tcp", cfg.Addr())
	if err != nil {
		s.lastErr = err.Error()
		return fmt.Errorf("écoute %s: %w", cfg.Addr(), err)
	}
	srv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	now := time.Now().UTC()
	s.httpSrv, s.startedAt, s.lastErr = srv, &now, ""
	go func() {
		var err error
		if cfg.TLS() {
			err = srv.ServeTLS(ln, cfg.TLSCertFile, cfg.TLSKeyFile)
		} else {
			err = srv.Serve(ln)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.setErr(err.Error())
			s.runMu.Lock()
			if s.httpSrv == srv {
				s.httpSrv, s.startedAt = nil, nil
			}
			s.runMu.Unlock()
			if s.opts.Fatal != nil {
				s.opts.Fatal(err)
			}
		}
	}()
	return nil
}

// Stop shuts the listener down. Running jobs continue until they finish.
func (s *Server) Stop(ctx context.Context) error {
	s.runMu.Lock()
	srv := s.httpSrv
	s.httpSrv, s.startedAt = nil, nil
	s.runMu.Unlock()
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

func (s *Server) setErr(msg string) {
	s.runMu.Lock()
	s.lastErr = msg
	s.runMu.Unlock()
}

// Status reports the server state.
func (s *Server) Status() Status {
	cfg := s.config()
	s.runMu.Lock()
	running, started, lastErr := s.httpSrv != nil, s.startedAt, s.lastErr
	s.runMu.Unlock()
	base := cfg.BaseURL()
	return Status{
		Running: running, Enabled: cfg.Enabled, Address: cfg.Addr(), BaseURL: base,
		DocsURL: base + "/api/docs/", OpenAPIURL: base + "/api/v1/openapi.json", MCPURL: base + "/mcp",
		TLS: cfg.TLS(), Loopback: cfg.Loopback(), StartedAt: started, LastError: lastErr,
		InFlight: s.inFlight.Load(), SSEClients: s.hub.subscribers(), Jobs: s.jobs.stats(),
		TotalRequests: s.total.Load(), Operations: len(s.reg.Operations()), Version: s.opts.Version,
	}
}

// Requests returns the most recent requests, newest first.
func (s *Server) Requests(limit int) []RequestLog {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if limit <= 0 || limit > len(s.logs) {
		limit = len(s.logs)
	}
	out := make([]RequestLog, 0, limit)
	for i := len(s.logs) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, s.logs[i])
	}
	return out
}

// Jobs lists API jobs (all of them, for the local administrator).
func (s *Server) Jobs() []JobView { return s.jobs.list(nil, "") }

// CancelJob cancels a job from the local interface.
func (s *Server) CancelJob(id string) bool { return s.jobs.cancelJob(id) }

func (s *Server) logRequest(l RequestLog) {
	s.total.Add(1)
	s.logMu.Lock()
	s.logs = append(s.logs, l)
	if len(s.logs) > 500 {
		s.logs = s.logs[len(s.logs)-500:]
	}
	s.logMu.Unlock()
}

func (s *Server) audit(action, entityID string, details map[string]any, status string, d time.Duration) {
	if s.opts.Audit == nil {
		return
	}
	data, _ := json.Marshal(details)
	s.opts.Audit(action, entityID, string(data), status, d.Milliseconds())
}

// ─── HTTP plumbing ───────────────────────────────────────────

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	for _, op := range s.reg.Operations() {
		mux.HandleFunc(op.Method+" /api/v1"+op.Path, s.opHandler(op))
	}
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/openapi.json", s.openAPIHandler)
	mux.HandleFunc("GET /api/docs/", s.docsHandler)
	mux.HandleFunc("GET /api/docs", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/api/docs/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("POST /mcp", s.mcpHandler)
	mux.HandleFunc("POST /api/v1/mcp", s.mcpHandler)
	mux.HandleFunc("GET /mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", "POST")
		writeError(w, "", Errorf(http.StatusMethodNotAllowed, "method_not_allowed", "MCP uses POST (streamable HTTP, JSON responses)"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/api/docs/", http.StatusFound)
			return
		}
		writeError(w, "", NotFound("unknown route %s %s; see /api/v1/openapi.json", r.Method, r.URL.Path))
	})
	return s.guard(mux)
}

// guard applies transport-level protections to every request.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		cfg := s.config()
		remote := remoteIP(r)
		if !s.sourceAllowed(cfg, remote) {
			s.audit("api_access_denied", remote, map[string]any{"reason": "source_not_allowed", "path": r.URL.Path}, "failure", 0)
			writeError(w, "", Forbidden("source address not allowed"))
			return
		}
		// DNS-rebinding protection: a local-only API answers local host names only.
		if cfg.Loopback() && !loopbackHost(r.Host) {
			writeError(w, "", Forbidden("invalid Host header for a local API"))
			return
		}
		// Browsers send Origin on cross-site requests: only the API's own
		// pages (Swagger UI) may call it from a browser (MCP transport rule).
		if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(origin, r.Host) {
			writeError(w, "", Forbidden("cross-origin requests are not allowed"))
			return
		}
		if s.limiter.blocked(remote) {
			w.Header().Set("Retry-After", "60")
			writeError(w, "", Errorf(http.StatusTooManyRequests, "rate_limited", "too many failed authentications from this address"))
			return
		}
		defer func() {
			if rec := recover(); rec != nil {
				writeError(w, "", Errorf(http.StatusInternalServerError, "internal_error", "unexpected server error"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) sourceAllowed(cfg Config, ip string) bool {
	if len(cfg.AllowedCIDRs) == 0 {
		return true
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	if parsed.IsLoopback() {
		return true
	}
	for _, c := range cfg.AllowedCIDRs {
		if _, n, err := net.ParseCIDR(strings.TrimSpace(c)); err == nil && n.Contains(parsed) {
			return true
		}
	}
	return false
}

func sameOrigin(origin, host string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, host)
}

func loopbackHost(host string) bool {
	h := host
	if hp, _, err := net.SplitHostPort(host); err == nil {
		h = hp
	}
	h = strings.Trim(h, "[]")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// authenticate reads "Authorization: Bearer <key>" or "X-API-Key: <key>".
func (s *Server) authenticate(r *http.Request) (*Principal, *Error) {
	key := ""
	if auth := r.Header.Get("Authorization"); auth != "" {
		scheme, value, ok := strings.Cut(auth, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") {
			return nil, Errorf(401, "unauthorized", "use 'Authorization: Bearer <api key>'")
		}
		key = strings.TrimSpace(value)
	} else {
		key = strings.TrimSpace(r.Header.Get("X-API-Key"))
	}
	remote := remoteIP(r)
	if key == "" {
		return nil, Errorf(401, "unauthorized", "API key required (Authorization: Bearer <key> or X-API-Key)")
	}
	p, err := s.opts.Keys.Authenticate(key, remote)
	if err != nil {
		s.limiter.fail(remote)
		s.audit("api_auth_failed", remote, map[string]any{"path": r.URL.Path}, "failure", 0)
		return nil, asAPIError(err)
	}
	if !s.limiter.allow(p.KeyID, s.config().RateLimitPerMinute) {
		return nil, Errorf(http.StatusTooManyRequests, "rate_limited", "rate limit exceeded for this key")
	}
	return p, nil
}

type envelope struct {
	Data any            `json:"data"`
	Meta map[string]any `json:"meta"`
}

func writeJSON(w http.ResponseWriter, status int, v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		data = []byte(`{"error":{"code":"internal_error","message":"response encoding failed"}}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
	return data
}

func writeError(w http.ResponseWriter, requestID string, e *Error) []byte {
	if e.Status == http.StatusTooManyRequests && w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", "5")
	}
	body := map[string]any{"code": e.Code, "message": e.Message}
	if e.Details != nil {
		body["details"] = e.Details
	}
	if requestID != "" {
		body["request_id"] = requestID
	}
	status := e.Status
	if status == 0 {
		status = http.StatusInternalServerError
	}
	return writeJSON(w, status, map[string]any{"error": body})
}

// health is public: it reveals no inventory data, only liveness.
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	status, code := "ok", http.StatusOK
	if d := s.store.gdb(); d != nil {
		if sqlDB, err := d.DB(); err != nil || sqlDB.Ping() != nil {
			status, code = "degraded", http.StatusServiceUnavailable
		}
	}
	writeJSON(w, code, map[string]any{"status": status, "service": "nettools", "version": s.opts.Version, "api": "v1", "mode": s.opts.Mode})
}

// ─── Invocation core (shared by REST and MCP) ───────────────

type call struct {
	op        *Operation
	principal *Principal
	input     any
	dryRun    bool
	confirm   string // confirmation token (legacy "true" asks for a token)
	wait      time.Duration
	limit     int
	offset    int
	q         string
	requestID string
}

type outcome struct {
	status int
	data   any
	meta   map[string]any
}

func (s *Server) invoke(ctx context.Context, c call) (outcome, *Error) {
	op, p := c.op, c.principal
	meta := map[string]any{"request_id": c.requestID, "operation": op.ID}
	if op.Scope != "authenticated" && !p.HasScope(op.Scope) {
		e := Errorf(http.StatusForbidden, "insufficient_scope", "scope %q required", op.Scope)
		e.Details = map[string]any{"required_scope": op.Scope, "granted_scopes": p.Scopes}
		return outcome{}, e
	}
	if p.Restricted() && !op.GroupAware {
		return outcome{}, Forbidden("operation %s is not available to keys restricted to device groups", op.ID)
	}
	ctx = WithPrincipal(ctx, p)
	if c.dryRun {
		if op.dryRun == nil {
			return outcome{}, Errorf(http.StatusBadRequest, "dry_run_unsupported", "operation %s has no simulation mode", op.ID)
		}
		tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		preview, err := op.dryRun(tctx, c.input)
		if err != nil {
			return outcome{}, asAPIError(err)
		}
		meta["dry_run"] = true
		return outcome{status: http.StatusOK, data: map[string]any{"dry_run": true, "operation": op.ID, "preview": preview}, meta: meta}, nil
	}
	if op.Risk == RiskDestructive && !s.config().DisableConfirmation && (op.confirmIf == nil || op.confirmIf(c.input)) {
		if e := s.checkConfirmation(ctx, c); e != nil {
			return outcome{}, e
		}
	}
	if op.Async {
		in := c.input
		j, err := s.jobs.start(op, p, in, func(jctx context.Context) (any, error) { return op.call(jctx, in) })
		if err != nil {
			return outcome{}, err
		}
		if c.wait > 0 {
			select {
			case <-j.done:
			case <-time.After(c.wait):
			case <-ctx.Done():
			}
		}
		view := j.snapshot(true)
		status := http.StatusAccepted
		if view.FinishedAt != nil {
			status = http.StatusOK
		}
		meta["job_id"] = view.ID
		return outcome{status: status, data: view, meta: meta}, nil
	}
	tctx, cancel := context.WithTimeout(ctx, op.timeout())
	defer cancel()
	data, err := op.call(tctx, c.input)
	if err != nil {
		return outcome{}, asAPIError(err)
	}
	if op.Paginated {
		var page map[string]any
		data, page = paginate(data, c.limit, c.offset, c.q)
		meta["pagination"] = page
	}
	return outcome{status: http.StatusOK, data: data, meta: meta}, nil
}

// paginate applies q (case-insensitive search), offset and limit to a slice.
func paginate(data any, limit, offset int, q string) (any, map[string]any) {
	v := reflect.ValueOf(data)
	if v.Kind() != reflect.Slice {
		return data, nil
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	if offset < 0 {
		offset = 0
	}
	items := make([]any, 0, v.Len())
	needle := strings.ToLower(strings.TrimSpace(q))
	for i := 0; i < v.Len(); i++ {
		item := v.Index(i).Interface()
		if needle != "" {
			raw, _ := json.Marshal(item)
			if !strings.Contains(strings.ToLower(string(raw)), needle) {
				continue
			}
		}
		items = append(items, item)
	}
	total := len(items)
	end := offset + limit
	if offset > total {
		offset = total
	}
	if end > total {
		end = total
	}
	page := map[string]any{"total": total, "limit": limit, "offset": offset, "returned": end - offset, "has_more": end < total}
	if needle != "" {
		page["q"] = q
	}
	return items[offset:end], page
}

func (s *Server) opHandler(op *Operation) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := uuid.NewString()
		w.Header().Set("X-Request-ID", reqID)
		s.inFlight.Add(1)
		defer s.inFlight.Add(-1)

		entry := RequestLog{Time: start.UTC(), RequestID: reqID, Method: r.Method, Path: r.URL.Path, Operation: op.ID, Remote: remoteIP(r), Source: "rest"}
		status := 0
		var principal *Principal
		dryRun := false
		defer func() {
			entry.Status, entry.DurationMs, entry.DryRun = status, time.Since(start).Milliseconds(), dryRun
			if principal != nil {
				entry.KeyID, entry.KeyName = principal.KeyID, principal.Name
			}
			s.logRequest(entry)
			if principal != nil && (op.Risk != RiskRead || status >= 400) {
				result := "success"
				if status >= 400 {
					result = "failure"
				}
				s.audit("api."+op.ID, principal.KeyID, map[string]any{
					"key": principal.Name, "method": r.Method, "path": r.URL.Path, "status": status,
					"request_id": reqID, "remote": entry.Remote, "dry_run": dryRun, "risk": op.Risk,
				}, result, time.Since(start))
			}
		}()
		fail := func(e *Error) {
			status = e.Status
			writeError(w, reqID, e)
		}

		p, aerr := s.authenticate(r)
		if aerr != nil {
			fail(aerr)
			return
		}
		principal = p
		principal.Source = "rest"
		if op.raw {
			if op.Scope != "authenticated" && !p.HasScope(op.Scope) {
				fail(Errorf(http.StatusForbidden, "insufficient_scope", "scope %q required", op.Scope))
				return
			}
			status = http.StatusOK
			s.rawHandler(op, w, r, p)
			return
		}

		in := op.newInput()
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.config().MaxBodyBytes))
		if err != nil {
			fail(Errorf(http.StatusRequestEntityTooLarge, "payload_too_large", "request body too large"))
			return
		}
		if len(bytes.TrimSpace(body)) > 0 {
			if op.Method == "GET" {
				fail(BadRequest("GET requests take query parameters, not a body"))
				return
			}
			if err := decodeStrict(body, in); err != nil {
				fail(BadRequest("invalid JSON body: %v", err))
				return
			}
		}
		pathVals := map[string]string{}
		for _, name := range op.pathParams() {
			pathVals[name] = r.PathValue(name)
		}
		if e := bindParams(in, op, pathVals, r.URL.Query()); e != nil {
			fail(e)
			return
		}
		if e := validateInput(in); e != nil {
			fail(e)
			return
		}
		qv := r.URL.Query()
		dryRun = boolParam(qv.Get("dry_run")) || boolParam(r.Header.Get("X-NetTools-Dry-Run"))
		confirm := strings.TrimSpace(qv.Get("confirm"))
		if confirm == "" {
			confirm = strings.TrimSpace(r.Header.Get("X-NetTools-Confirm"))
		}
		c := call{op: op, principal: p, input: in, dryRun: dryRun, requestID: reqID, confirm: confirm, q: qv.Get("q")}
		c.limit, _ = strconv.Atoi(qv.Get("limit"))
		c.offset, _ = strconv.Atoi(qv.Get("offset"))
		if wsec, err := strconv.Atoi(qv.Get("wait")); err == nil && wsec > 0 {
			if wsec > 120 {
				wsec = 120
			}
			c.wait = time.Duration(wsec) * time.Second
		}

		idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if idemKey != "" && op.Method != "GET" {
			if len(idemKey) > 200 {
				fail(BadRequest("Idempotency-Key is too long (max 200)"))
				return
			}
			sum := sha256.Sum256(append(append([]byte(r.URL.RawQuery), 0), body...))
			fingerprint := hex.EncodeToString(sum[:])
			id := idemID(p.KeyID, op.ID, idemKey)
			prev, created, err := s.store.idemReserve(id, fingerprint)
			if err != nil {
				fail(Errorf(http.StatusServiceUnavailable, "unavailable", "idempotency store unavailable, retry later"))
				return
			}
			if !created {
				switch {
				case prev.Fingerprint != fingerprint:
					fail(Conflict("Idempotency-Key reused with a different request"))
				case prev.State == "pending":
					fail(Conflict("a request with this Idempotency-Key is still being processed"))
				case prev.State == "interrupted":
					e := Errorf(http.StatusConflict, "outcome_unknown",
						"a previous attempt with this Idempotency-Key was interrupted by a restart: its outcome is unknown and it was not re-executed; check the devices and the job history, then use a new key")
					fail(e)
				default:
					w.Header().Set("Idempotent-Replay", "true")
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					status = prev.Status
					w.WriteHeader(prev.Status)
					_, _ = w.Write(prev.Body)
				}
				return
			}
			out, e := s.invoke(r.Context(), c)
			var written []byte
			jobID := ""
			if e != nil {
				status = e.Status
				written = writeError(w, reqID, e)
			} else {
				status = out.status
				jobID, _ = out.meta["job_id"].(string)
				s.setLocation(w, out)
				written = writeJSON(w, out.status, envelope{Data: out.data, Meta: out.meta})
			}
			// Server errors and confirmation requests can be retried with the same key.
			if status >= 500 || status == http.StatusPreconditionRequired {
				s.store.idemRelease(id)
			} else {
				s.store.idemComplete(id, status, written, jobID)
			}
			return
		}

		out, e := s.invoke(r.Context(), c)
		if e != nil {
			fail(e)
			return
		}
		status = out.status
		s.setLocation(w, out)
		writeJSON(w, out.status, envelope{Data: out.data, Meta: out.meta})
	}
}

func (s *Server) setLocation(w http.ResponseWriter, out outcome) {
	if id, ok := out.meta["job_id"].(string); ok {
		w.Header().Set("Location", "/api/v1/jobs/"+id)
	}
}

func boolParam(v string) bool {
	b, _ := strconv.ParseBool(strings.TrimSpace(v))
	return b
}

// ─── Rate limiting and idempotency ──────────────────────────

type bucket struct {
	tokens float64
	last   time.Time
}

type rateLimiter struct {
	mu       sync.Mutex
	buckets  map[string]*bucket
	failures map[string][]time.Time
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{buckets: map[string]*bucket{}, failures: map[string][]time.Time{}}
}

func (l *rateLimiter) allow(key string, perMinute int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b := l.buckets[key]
	if b == nil {
		b = &bucket{tokens: float64(perMinute), last: now}
		l.buckets[key] = b
	}
	b.tokens += now.Sub(b.last).Minutes() * float64(perMinute)
	if b.tokens > float64(perMinute) {
		b.tokens = float64(perMinute)
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

const maxAuthFailuresPerMinute = 20

func (l *rateLimiter) recent(ip string) []time.Time {
	cutoff := time.Now().Add(-time.Minute)
	var keep []time.Time
	for _, t := range l.failures[ip] {
		if t.After(cutoff) {
			keep = append(keep, t)
		}
	}
	l.failures[ip] = keep
	return keep
}

func (l *rateLimiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures[ip] = append(l.recent(ip), time.Now())
}

func (l *rateLimiter) blocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(ip)) >= maxAuthFailuresPerMinute
}
