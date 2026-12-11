package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nettools/internal/db/models"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type pingIn struct {
	ID    string   `json:"id" in:"path" required:"true"`
	Mode  string   `json:"mode" enum:"a,b"`
	Count int      `json:"count" maxval:"5"`
	Tags  []string `json:"tags"`
}

func testServer(t *testing.T, ops ...*Operation) (*Server, *httptest.Server, string) {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	// Close SQLite before TempDir cleanup, particularly on Windows.
	// HTTP server cleanup is registered later and runs first (LIFO).
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})
	if err := database.AutoMigrate(&models.APIKey{}); err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry()
	reg.Add(ops...)
	keys := NewKeyStore(func() *gorm.DB { return database })
	s := New(Options{Version: "test", Registry: reg, Keys: keys})
	created, err := keys.Create(CreateKeyRequest{Name: "t", Scopes: []string{"admin"}})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)
	return s, hs, created.Key
}

func get(t *testing.T, url, key string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp, body
}

func TestBindingValidationAndPagination(t *testing.T) {
	op := Define(Operation{ID: "test.items", Method: "GET", Path: "/items/{id}", Tag: "system", Scope: "inventory:read", Risk: RiskRead, Summary: "items", Paginated: true},
		func(_ context.Context, in *pingIn) ([]map[string]string, error) {
			var out []map[string]string
			for i := 0; i < 5; i++ {
				out = append(out, map[string]string{"id": in.ID, "mode": in.Mode, "name": "item" + string(rune('a'+i))})
			}
			return out, nil
		})
	_, hs, key := testServer(t, op)
	resp, body := get(t, hs.URL+"/api/v1/items/x?mode=a&tags=p,q&limit=2&offset=1", key)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d %v", resp.StatusCode, body)
	}
	meta := body["meta"].(map[string]any)["pagination"].(map[string]any)
	if meta["total"].(float64) != 5 || meta["returned"].(float64) != 2 || meta["has_more"] != true {
		t.Fatalf("pagination %v", meta)
	}
	if resp, _ := get(t, hs.URL+"/api/v1/items/x?mode=z", key); resp.StatusCode != 400 {
		t.Fatalf("enum not enforced: %d", resp.StatusCode)
	}
	if resp, _ := get(t, hs.URL+"/api/v1/items/x?count=9", key); resp.StatusCode != 400 {
		t.Fatalf("maximum not enforced: %d", resp.StatusCode)
	}
	if resp, _ := get(t, hs.URL+"/api/v1/items/x?bogus=1", key); resp.StatusCode != 400 {
		t.Fatalf("unknown parameter accepted: %d", resp.StatusCode)
	}
	if _, body := get(t, hs.URL+"/api/v1/items/x?q=itemc", key); len(body["data"].([]any)) != 1 {
		t.Fatalf("search: %v", body)
	}
}

func TestAsyncJobCancellationAndConflict(t *testing.T) {
	started := make(chan struct{}, 2)
	op := Define(Operation{ID: "test.slow", Method: "POST", Path: "/slow", Tag: "system", Scope: "commands:run", Risk: RiskExecute, Summary: "slow", Async: true, Exclusive: "slow"},
		func(ctx context.Context, _ *NoInput) (string, error) {
			started <- struct{}{}
			<-ctx.Done()
			return "", ctx.Err()
		})
	s, hs, key := testServer(t, op)
	post := func() (*http.Response, map[string]any) {
		req, _ := http.NewRequest("POST", hs.URL+"/api/v1/slow", nil)
		req.Header.Set("X-API-Key", key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp, body
	}
	resp, body := post()
	if resp.StatusCode != 202 || resp.Header.Get("Location") == "" {
		t.Fatalf("async start: %d %v", resp.StatusCode, body)
	}
	id := body["data"].(map[string]any)["id"].(string)
	<-started
	if resp, _ := post(); resp.StatusCode != 409 {
		t.Fatalf("exclusive job not enforced: %d", resp.StatusCode)
	}
	if !s.CancelJob(id) {
		t.Fatal("cancel failed")
	}
	_, body = get(t, hs.URL+"/api/v1/jobs/"+id+"?wait_seconds=5", key)
	if st := body["data"].(map[string]any)["status"]; st != JobCancelled {
		t.Fatalf("status after cancel: %v", st)
	}
}

func TestEngineEventsAttachToJobs(t *testing.T) {
	release := make(chan struct{})
	var srv *Server
	op := Define(Operation{ID: "test.scan", Method: "POST", Path: "/scan", Tag: "system", Scope: "discovery:run", Risk: RiskExecute, Summary: "scan", Async: true, EventPrefixes: []string{"scan:"}},
		func(ctx context.Context, _ *NoInput) (string, error) {
			srv.Hub().Publish("scan:progress", map[string]interface{}{"percent": 50, "done": 1, "total": 2})
			<-release
			return "ok", nil
		})
	s, _, _ := testServer(t, op)
	srv = s
	j, err := s.jobs.start(op, &Principal{KeyID: "k"}, nil, func(ctx context.Context) (any, error) { return op.call(ctx, &NoInput{}) })
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for j.snapshot(false).Percent != 50 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if v := j.snapshot(false); v.Percent != 50 || v.Total != 2 {
		t.Fatalf("progress not attached: %+v", v)
	}
	close(release)
	<-j.done
	if v := j.snapshot(true); v.Status != JobSucceeded || v.Result != "ok" {
		t.Fatalf("final job: %+v", v)
	}
}

func TestRateLimitAndAuthFailures(t *testing.T) {
	l := newRateLimiter()
	for i := 0; i < 3; i++ {
		if !l.allow("k", 3) {
			t.Fatalf("request %d rejected", i)
		}
	}
	if l.allow("k", 3) {
		t.Fatal("bucket not exhausted")
	}
	for i := 0; i < maxAuthFailuresPerMinute; i++ {
		l.fail("10.0.0.1")
	}
	if !l.blocked("10.0.0.1") || l.blocked("10.0.0.2") {
		t.Fatal("auth failure blocking incorrect")
	}
}

func TestScopesAndKeys(t *testing.T) {
	if _, err := ExpandScopes([]string{"bogus:scope"}); err == nil {
		t.Fatal("unknown scope accepted")
	}
	got, _ := ExpandScopes([]string{"read", "commands:run"})
	p := &Principal{Scopes: got}
	if !p.HasScope("inventory:read") || !p.HasScope("commands:run") || p.HasScope("config:deploy") {
		t.Fatalf("scope resolution: %v", got)
	}
	if !(&Principal{Scopes: []string{"backups:*"}}).HasScope("backups:raw") {
		t.Fatal("area wildcard not honoured")
	}
	_, _, key := testServer(t)
	if !strings.HasPrefix(key, "ntk_") || len(key) != 4+8+1+40 {
		t.Fatalf("key format %q", key)
	}
}

func TestConfigSecurityPolicy(t *testing.T) {
	c := DefaultConfig()
	if c.Enabled || !c.Loopback() {
		t.Fatal("default must be disabled and local")
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.ListenAddress = "0.0.0.0"
	if err := c.Validate(); err == nil {
		t.Fatal("remote listening without TLS accepted")
	}
	c = DefaultConfig()
	c.AllowedCIDRs = []string{"nonsense"}
	if err := c.Validate(); err == nil {
		t.Fatal("invalid CIDR accepted")
	}
}

func TestRegistryRejectsBrokenOperations(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("missing path field not detected")
		}
	}()
	NewRegistry().Add(Define(Operation{ID: "x.y", Method: "GET", Path: "/x/{nope}", Tag: "system", Scope: "inventory:read", Risk: RiskRead, Summary: "x"},
		func(context.Context, *NoInput) (string, error) { return "", nil }))
}

func TestErrorMapping(t *testing.T) {
	if e := asAPIError(gorm.ErrRecordNotFound); e.Status != 404 {
		t.Fatalf("not found mapped to %d", e.Status)
	}
	if e := asAPIError(errors.New("boom")); e.Status != 422 || e.Code != "operation_failed" {
		t.Fatalf("business error mapped to %d %s", e.Status, e.Code)
	}
}
