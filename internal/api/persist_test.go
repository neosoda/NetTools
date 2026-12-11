package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"nettools/internal/db/models"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func persistentDB(t *testing.T) *gorm.DB {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "p.db")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := database.DB()
	t.Cleanup(func() { sqlDB.Close() })
	if err := database.AutoMigrate(&models.APIKey{}, &models.APIJob{}, &models.APIIdempotency{}, &models.APIConfirmation{}); err != nil {
		t.Fatal(err)
	}
	return database
}

func engineOn(t *testing.T, database *gorm.DB, ops ...*Operation) (*Server, *httptest.Server) {
	t.Helper()
	reg := NewRegistry()
	reg.Add(ops...)
	s := New(Options{Version: "test", Registry: reg, Keys: NewKeyStore(func() *gorm.DB { return database })})
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)
	return s, hs
}

func send(t *testing.T, method, url, key string, headers ...string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	req.Header.Set("Authorization", "Bearer "+key)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	return resp.StatusCode, body
}

func errCodeOf(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

// TestRestartInterruptsWithoutReplay simulates an engine crash while a job and
// an idempotent request are running: after restart, the job is reported as
// interrupted and the request is never executed again.
func TestRestartInterruptsWithoutReplay(t *testing.T) {
	database := persistentDB(t)
	executions := 0
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	ops := func() []*Operation {
		return []*Operation{
			Define(Operation{ID: "test.change", Method: "POST", Path: "/change", Tag: "system", Scope: "commands:run", Risk: RiskExecute, Summary: "sync change"},
				func(ctx context.Context, _ *NoInput) (string, error) {
					executions++
					started <- struct{}{}
					select {
					case <-release:
					case <-ctx.Done():
					}
					return "done", nil
				}),
			Define(Operation{ID: "test.job", Method: "POST", Path: "/job", Tag: "system", Scope: "commands:run", Risk: RiskExecute, Summary: "async", Async: true},
				func(ctx context.Context, _ *NoInput) (string, error) {
					started <- struct{}{}
					<-ctx.Done()
					return "", ctx.Err()
				}),
		}
	}
	first, hs1 := engineOn(t, database, ops()...)
	created, err := NewKeyStore(func() *gorm.DB { return database }).Create(CreateKeyRequest{Name: "agent", Scopes: []string{"operator"}})
	if err != nil {
		t.Fatal(err)
	}
	key := created.Key

	status, body := send(t, "POST", hs1.URL+"/api/v1/job", key)
	if status != 202 {
		t.Fatalf("job start: %d %v", status, body)
	}
	jobID := body["data"].(map[string]any)["id"].(string)
	<-started
	go func() {
		req, _ := http.NewRequest("POST", hs1.URL+"/api/v1/change", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Idempotency-Key", "change-42")
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-started

	// Crash: the first engine disappears without shutdown; a new engine
	// starts on the same database.
	second, hs2 := engineOn(t, database, ops()...)
	jobs, reqs := second.Recover()
	if jobs != 1 || reqs != 1 {
		t.Fatalf("recover: %d jobs, %d requests", jobs, reqs)
	}
	status, body = send(t, "GET", hs2.URL+"/api/v1/jobs/"+jobID, key)
	if status != 200 || body["data"].(map[string]any)["status"] != JobInterrupted {
		t.Fatalf("job after restart: %d %v", status, body)
	}
	before := executions
	status, body = send(t, "POST", hs2.URL+"/api/v1/change", key, "Idempotency-Key", "change-42")
	if status != 409 || errCodeOf(body) != "outcome_unknown" {
		t.Fatalf("retry after crash: %d %v", status, body)
	}
	if executions != before {
		t.Fatal("an interrupted request was executed again")
	}
	close(release)
	first.Shutdown(context.Background())
}

// TestApprovalWorkflow: a key that requires approval cannot run a destructive
// operation until an administrator approves the exact request.
func TestApprovalWorkflow(t *testing.T) {
	database := persistentDB(t)
	runs := 0
	op := WithDryRun(Define(Operation{ID: "test.wipe", Method: "POST", Path: "/wipe/{id}", Tag: "system", Scope: "commands:run", Risk: RiskDestructive, Summary: "wipe"},
		func(_ context.Context, in *IDIn) (string, error) { runs++; return "wiped " + in.ID, nil }),
		func(_ context.Context, in *IDIn) (any, error) { return map[string]string{"would_wipe": in.ID}, nil })
	s, hs := engineOn(t, database, op)
	store := NewKeyStore(func() *gorm.DB { return database })
	agent, _ := store.Create(CreateKeyRequest{Name: "ai", Scopes: []string{"commands:run", "jobs:read"}, RequireApproval: true})
	admin, _ := store.Create(CreateKeyRequest{Name: "admin", Scopes: []string{"admin"}})
	_ = s

	status, body := send(t, "POST", hs.URL+"/api/v1/wipe/sw1", agent.Key)
	details, _ := body["error"].(map[string]any)["details"].(map[string]any)
	token, _ := details["confirmation_token"].(string)
	if status != 428 || details["approval_required"] != true || token == "" {
		t.Fatalf("approval request: %d %v", status, body)
	}
	if status, body = send(t, "POST", hs.URL+"/api/v1/wipe/sw1?confirm="+token, agent.Key); status != 428 || errCodeOf(body) != "approval_pending" || runs != 0 {
		t.Fatalf("pending approval executed: %d %v", status, body)
	}
	// The requester cannot approve its own request, even with api:admin
	// delegated elsewhere: approvals.decide requires api:admin.
	if status, _ = send(t, "POST", hs.URL+"/api/v1/approvals/"+token+"/decide", agent.Key); status != 403 {
		t.Fatalf("self approval: %d", status)
	}
	req, _ := http.NewRequest("POST", hs.URL+"/api/v1/approvals/"+token+"/decide", strings.NewReader(`{"approve":true}`))
	req.Header.Set("Authorization", "Bearer "+admin.Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("approve: %v %v", err, resp)
	}
	resp.Body.Close()
	// Approved for sw1 only.
	if status, body = send(t, "POST", hs.URL+"/api/v1/wipe/sw2?confirm="+token, agent.Key); status != 428 || errCodeOf(body) != "confirmation_mismatch" {
		t.Fatalf("approval reused for another target: %d %v", status, body)
	}
	if status, body = send(t, "POST", hs.URL+"/api/v1/wipe/sw1?confirm="+token, agent.Key); status != 200 || runs != 1 {
		t.Fatalf("approved call: %d %v", status, body)
	}
	if status, body = send(t, "POST", hs.URL+"/api/v1/wipe/sw1?confirm="+token, agent.Key); status != 409 || runs != 1 {
		t.Fatalf("approval replayed: %d %v", status, body)
	}
}

type IDIn struct {
	ID string `json:"id" in:"path" required:"true"`
}

// TestNoScopeEscalation: a key cannot create a key more powerful than itself.
func TestNoScopeEscalation(t *testing.T) {
	database := persistentDB(t)
	_, hs := engineOn(t, database)
	store := NewKeyStore(func() *gorm.DB { return database })
	limited, _ := store.Create(CreateKeyRequest{Name: "keys", Scopes: []string{"api:admin", "inventory:read"}})
	for _, scopes := range []string{`["admin"]`, `["*"]`, `["commands:run"]`, `["credentials:*"]`} {
		req, _ := http.NewRequest("POST", hs.URL+"/api/v1/api/keys", strings.NewReader(`{"name":"x","scopes":`+scopes+`}`))
		req.Header.Set("Authorization", "Bearer "+limited.Key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 403 {
			t.Fatalf("scope escalation %s: %d", scopes, resp.StatusCode)
		}
	}
}

// TestCrossOriginBrowserRequestsRejected: a web page cannot drive the local API.
func TestCrossOriginBrowserRequestsRejected(t *testing.T) {
	database := persistentDB(t)
	_, hs := engineOn(t, database)
	key, _ := NewKeyStore(func() *gorm.DB { return database }).Create(CreateKeyRequest{Name: "k", Scopes: []string{"read"}})
	if status, _ := send(t, "GET", hs.URL+"/api/v1/me", key.Key, "Origin", "https://attacker.example"); status != 403 {
		t.Fatalf("foreign origin accepted: %d", status)
	}
	if status, _ := send(t, "GET", hs.URL+"/api/v1/me", key.Key, "Origin", hs.URL); status != 200 {
		t.Fatalf("same origin refused: %d", status)
	}
}
