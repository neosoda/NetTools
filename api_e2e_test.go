package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"nettools/internal/api"
	"nettools/internal/db"
	"nettools/internal/simdevice"

	"gorm.io/gorm"
)

// apiClient is a minimal external client using only the HTTP API.
type apiClient struct {
	t    *testing.T
	base string
	key  string
}

type apiResp struct {
	Status int
	Body   map[string]any
	Raw    []byte
	Header http.Header
}

func (c apiClient) do(method, path string, body any, headers ...string) apiResp {
	c.t.Helper()
	var rdr io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		rdr = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, c.base+path, rdr)
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := apiResp{Status: resp.StatusCode, Raw: raw, Header: resp.Header}
	_ = json.Unmarshal(raw, &out.Body)
	return out
}

func (r apiResp) data() map[string]any {
	m, _ := r.Body["data"].(map[string]any)
	return m
}

func (r apiResp) list() []any {
	l, _ := r.Body["data"].([]any)
	return l
}

// confirmToken returns the confirmation token issued by a 428 answer.
func (r apiResp) confirmToken() string {
	e, _ := r.Body["error"].(map[string]any)
	d, _ := e["details"].(map[string]any)
	s, _ := d["confirmation_token"].(string)
	return s
}

func (r apiResp) errCode() string {
	e, _ := r.Body["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func expect(t *testing.T, r apiResp, status int, step string) {
	t.Helper()
	if r.Status != status {
		t.Fatalf("%s: status %d, want %d: %s", step, r.Status, status, r.Raw)
	}
}

// startTestApp boots the shared engine headless with an isolated data dir.
func startTestApp(t *testing.T) (*App, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	app := NewApp()
	ctx, cancel := context.WithCancel(context.Background())
	if err := app.initCore(ctx, dir); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app.apiRt.srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		// Graceful engine stop: database closed and engine lock released, so
		// that the temporary directory can be removed (Windows).
		app.stopEngine(5 * time.Second)
		cancel()
	})
	return app, srv
}

func bootstrapKey(t *testing.T, name string, scopes ...string) string {
	t.Helper()
	created, err := api.NewKeyStore(func() *gorm.DB { return db.DB }).Create(api.CreateKeyRequest{Name: name, Scopes: scopes})
	if err != nil {
		t.Fatal(err)
	}
	return created.Key
}

// TestAPIEndToEndWithSimulatedSwitches demonstrates that an external client
// can drive NetTools exclusively through the API, against simulated devices.
func TestAPIEndToEndWithSimulatedSwitches(t *testing.T) {
	app, srv := startTestApp(t)
	_ = app

	sw1, err := simdevice.StartOn("127.0.0.1:0", "SIM-SW1", "netops", "Sim-Pass-1")
	if err != nil {
		t.Fatal(err)
	}
	defer sw1.Close()
	sw2, err := simdevice.StartOn("127.0.0.2:0", "SIM-SW2", "netops", "Sim-Pass-1")
	if err != nil {
		t.Skipf("127.0.0.2 unavailable on this host: %v", err)
	}
	defer sw2.Close()

	// 1. Authentication: an administrator provisions a dedicated automation key.
	admin := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "bootstrap-admin", "admin")}
	anon := apiClient{t: t, base: srv.URL}
	if r := anon.do("GET", "/api/v1/devices", nil); r.Status != 401 || r.errCode() != "unauthorized" {
		t.Fatalf("anonymous access: %d %s", r.Status, r.Raw)
	}
	r := admin.do("POST", "/api/v1/api/keys", map[string]any{"name": "agent-ia", "scopes": []string{"operator", "inventory:write", "credentials:write", "playbooks:write", "config:deploy"}})
	expect(t, r, 200, "create automation key")
	agent := apiClient{t: t, base: srv.URL, key: r.data()["key"].(string)}
	expect(t, agent.do("GET", "/api/v1/me", nil), 200, "whoami")

	caps := agent.do("GET", "/api/v1/capabilities?allowed_only=true", nil)
	expect(t, caps, 200, "capabilities")
	if ops := caps.data()["operations"].([]any); len(ops) < 40 {
		t.Fatalf("capabilities lists %d operations", len(ops))
	}

	// Inventory setup through the API (credential, group, devices).
	r = agent.do("POST", "/api/v1/credentials", map[string]any{"name": "sim", "username": "netops", "password": "Sim-Pass-1"})
	expect(t, r, 200, "create credential")
	if strings.Contains(string(r.Raw), "Sim-Pass-1") {
		t.Fatal("credential secret echoed in API response")
	}
	credID := r.data()["id"].(string)
	r = agent.do("POST", "/api/v1/groups", map[string]any{"name": "Lab"})
	expect(t, r, 200, "create group")
	groupID := r.data()["id"].(string)
	var sw1ID string
	for _, sw := range []*simdevice.Device{sw1, sw2} {
		ip := "127.0.0.1"
		if sw == sw2 {
			ip = "127.0.0.2"
		}
		r = agent.do("POST", "/api/v1/devices", map[string]any{"ip": ip, "hostname": sw.Hostname, "vendor": "cisco", "ssh_port": sw.Port(), "credential_id": credID, "group_id": groupID})
		expect(t, r, 200, "create device "+sw.Hostname)
		if sw == sw1 {
			sw1ID = r.data()["id"].(string)
		}
	}

	// 2. Retrieve the inventory.
	r = agent.do("GET", "/api/v1/devices?vendor=cisco&limit=10", nil)
	expect(t, r, 200, "list devices")
	if len(r.list()) != 2 {
		t.Fatalf("inventory size %d", len(r.list()))
	}

	// 3. Select a group of devices.
	r = agent.do("GET", "/api/v1/groups/"+groupID, nil)
	expect(t, r, 200, "group detail")
	if devs := r.data()["devices"].([]any); len(devs) != 2 {
		t.Fatalf("group has %d devices", len(devs))
	}

	// 4. Launch a network operation (read-only commands need no confirmation).
	r = agent.do("POST", "/api/v1/commands/run", map[string]any{"group_id": groupID, "commands": []string{"show version"}})
	expect(t, r, 202, "run commands")
	jobID := r.data()["id"].(string)

	// 5. Follow the progress in real time (SSE) until the job ends.
	events := readSSE(t, srv.URL+"/api/v1/jobs/"+jobID+"/events", agent.key)
	if !containsEvent(events, "job:succeeded") {
		t.Fatalf("SSE did not report success: %v", events)
	}

	// 6. Retrieve the results.
	r = agent.do("GET", "/api/v1/jobs/"+jobID+"?wait_seconds=5", nil)
	expect(t, r, 200, "job result")
	if r.data()["status"] != "succeeded" || !strings.Contains(string(r.Raw), "Simulated Switch") {
		t.Fatalf("unexpected job result: %s", r.Raw)
	}

	// 7. Back up the configurations.
	r = agent.do("POST", "/api/v1/backups/run?wait=60", map[string]any{"group_id": groupID})
	expect(t, r, 200, "backup")
	results := r.data()["result"].([]any)
	if len(results) != 2 {
		t.Fatalf("backup results: %s", r.Raw)
	}
	for _, b := range results {
		if b.(map[string]any)["status"] != "success" {
			t.Fatalf("backup failed: %s", r.Raw)
		}
	}
	backupID := results[0].(map[string]any)["id"].(string)
	r = agent.do("GET", "/api/v1/backups/"+backupID+"/content", nil)
	expect(t, r, 200, "backup content")
	content := r.data()["content"].(string)
	if !strings.Contains(content, "hostname SIM-SW") || strings.Contains(content, "s3cr3t") {
		t.Fatalf("backup content not redacted or incomplete: %s", content)
	}
	expect(t, agent.do("GET", "/api/v1/backups/"+backupID+"/content?raw=true", nil), 403, "raw content needs backups:raw")

	// 8. Simulate a modification.
	pbYAML := "name: NTP\nsteps:\n  - name: config\n    command: configure terminal\n  - name: ntp\n    command: ntp server 192.0.2.123\n  - name: end\n    command: end\n  - name: save\n    command: write memory\n    expect: OK\n"
	r = agent.do("POST", "/api/v1/playbooks", map[string]any{"name": "NTP", "content": pbYAML})
	expect(t, r, 200, "create playbook")
	pbID := r.data()["id"].(string)
	r = agent.do("POST", "/api/v1/playbooks/"+pbID+"/run?dry_run=true", map[string]any{"group_id": groupID})
	expect(t, r, 200, "dry-run playbook")
	if r.data()["dry_run"] != true || strings.Contains(sw1.RunningConfig(), "192.0.2.123") {
		t.Fatalf("dry run changed something: %s", r.Raw)
	}
	r = agent.do("POST", "/api/v1/playbooks/"+pbID+"/run", map[string]any{"group_id": groupID})
	if r.Status != 428 || r.errCode() != "confirmation_required" || !strings.HasPrefix(r.confirmToken(), "ntc_") {
		t.Fatalf("unconfirmed deployment: %d %s", r.Status, r.Raw)
	}
	token := r.confirmToken()
	// The token is bound to the exact call: other targets are refused.
	r = agent.do("POST", "/api/v1/playbooks/"+pbID+"/run?confirm="+token, map[string]any{"device_ids": []string{sw1ID}})
	if r.Status != 428 || r.errCode() != "confirmation_mismatch" {
		t.Fatalf("token reused for other targets: %d %s", r.Status, r.Raw)
	}
	if strings.Contains(sw1.RunningConfig(), "192.0.2.123") {
		t.Fatal("mismatched confirmation changed the device")
	}

	// 9. Execute the authorized modification.
	r = agent.do("POST", "/api/v1/playbooks/"+pbID+"/run?wait=60", map[string]any{"group_id": groupID}, "Idempotency-Key", "deploy-ntp-1", "X-NetTools-Confirm", token)
	expect(t, r, 200, "deploy playbook")
	if r.data()["status"] != "succeeded" || !strings.Contains(sw1.RunningConfig(), "ntp server 192.0.2.123") || !strings.Contains(sw2.RunningConfig(), "ntp server 192.0.2.123") {
		t.Fatalf("deployment not applied: %s\n%s", r.Raw, sw1.RunningConfig())
	}
	replay := agent.do("POST", "/api/v1/playbooks/"+pbID+"/run?wait=60", map[string]any{"group_id": groupID}, "Idempotency-Key", "deploy-ntp-1", "X-NetTools-Confirm", token)
	if replay.Header.Get("Idempotent-Replay") != "true" {
		t.Fatalf("idempotent retry re-executed the deployment: %s", replay.Raw)
	}
	// A confirmation token is single-use: replaying it is refused.
	r = agent.do("POST", "/api/v1/playbooks/"+pbID+"/run?wait=60&confirm="+token, map[string]any{"group_id": groupID})
	if r.Status != 409 || r.errCode() != "confirmation_used" {
		t.Fatalf("confirmation token replayed: %d %s", r.Status, r.Raw)
	}

	// 10. History and audit trail.
	r = agent.do("GET", "/api/v1/jobs", nil)
	expect(t, r, 200, "jobs history")
	if len(r.list()) < 3 {
		t.Fatalf("job history: %s", r.Raw)
	}
	r = admin.do("GET", "/api/v1/logs/audit?action=api.playbooks.run", nil)
	expect(t, r, 200, "audit log")
	if len(r.list()) == 0 {
		t.Fatalf("no audit entry for the deployment")
	}
	if strings.Contains(string(admin.do("GET", "/api/v1/logs/audit?limit=1000", nil).Raw), "Sim-Pass-1") {
		t.Fatal("secret leaked into audit log")
	}
}

func readSSE(t *testing.T, url, key string) []string {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+key)
	client := &http.Client{Timeout: 90 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content type %q", ct)
	}
	var names []string
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if name, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
			names = append(names, name)
		}
	}
	return names
}

func containsEvent(events []string, name string) bool {
	for _, e := range events {
		if e == name {
			return true
		}
	}
	return false
}

func TestAPISecurityGuards(t *testing.T) {
	_, srv := startTestApp(t)
	admin := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "admin", "admin")}
	reader := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "reader", "read")}

	if r := reader.do("POST", "/api/v1/commands/run", map[string]any{"device_ids": []string{"x"}, "commands": []string{"show version"}}); r.Status != 403 || r.errCode() != "insufficient_scope" {
		t.Fatalf("reader executed commands: %d %s", r.Status, r.Raw)
	}
	if r := admin.do("POST", "/api/v1/devices", map[string]any{"ip": "192.0.2.10", "unknown_field": 1}); r.Status != 400 {
		t.Fatalf("unknown field accepted: %s", r.Raw)
	}
	if r := admin.do("POST", "/api/v1/devices", map[string]any{"ip": "not-an-ip"}); r.Status != 400 {
		t.Fatalf("invalid ip accepted: %s", r.Raw)
	}
	r := admin.do("POST", "/api/v1/commands/run?dry_run=true", map[string]any{"device_ids": []string{"missing"}, "commands": []string{"conf t\nreload"}})
	if r.Status != 400 {
		t.Fatalf("multi-line command accepted: %s", r.Raw)
	}

	// Group restriction: a key limited to group A cannot see or act on group B.
	ga := admin.do("POST", "/api/v1/groups", map[string]any{"name": "A"}).data()["id"].(string)
	gb := admin.do("POST", "/api/v1/groups", map[string]any{"name": "B"}).data()["id"].(string)
	da := admin.do("POST", "/api/v1/devices", map[string]any{"ip": "192.0.2.1", "group_id": ga}).data()["id"].(string)
	db2 := admin.do("POST", "/api/v1/devices", map[string]any{"ip": "192.0.2.2", "group_id": gb}).data()["id"].(string)
	created, err := api.NewKeyStore(func() *gorm.DB { return db.DB }).Create(api.CreateKeyRequest{Name: "site-a", Scopes: []string{"operator"}, AllowedGroups: []string{ga}})
	if err != nil {
		t.Fatal(err)
	}
	siteA := apiClient{t: t, base: srv.URL, key: created.Key}
	if l := siteA.do("GET", "/api/v1/devices", nil).list(); len(l) != 1 {
		t.Fatalf("restricted key sees %d devices", len(l))
	}
	expect(t, siteA.do("GET", "/api/v1/devices/"+da, nil), 200, "own group device")
	expect(t, siteA.do("GET", "/api/v1/devices/"+db2, nil), 403, "other group device")
	expect(t, siteA.do("GET", "/api/v1/credentials", nil), 403, "non group-aware op")

	// Destructive operations require confirmation, with a preview.
	r = admin.do("DELETE", "/api/v1/devices/"+da, nil)
	if r.Status != 428 {
		t.Fatalf("delete without confirm: %d %s", r.Status, r.Raw)
	}
	if !strings.Contains(string(r.Raw), "would_delete") {
		t.Fatalf("missing preview: %s", r.Raw)
	}
	expect(t, admin.do("DELETE", "/api/v1/devices/"+db2+"?confirm="+r.confirmToken(), nil), 428, "token of another device")
	r = admin.do("DELETE", "/api/v1/devices/"+da+"?confirm=true", nil) // legacy confirm=true issues a token
	if r.Status != 428 || r.confirmToken() == "" {
		t.Fatalf("confirm=true: %d %s", r.Status, r.Raw)
	}
	expect(t, admin.do("DELETE", "/api/v1/devices/"+da+"?confirm="+r.confirmToken(), nil), 200, "confirmed delete")

	// Revoked keys stop working immediately.
	keys := admin.do("GET", "/api/v1/api/keys", nil).list()
	for _, k := range keys {
		km := k.(map[string]any)
		if km["name"] == "reader" {
			r := admin.do("POST", "/api/v1/api/keys/"+km["id"].(string)+"/revoke", nil)
			expect(t, admin.do("POST", "/api/v1/api/keys/"+km["id"].(string)+"/revoke?confirm="+r.confirmToken(), nil), 200, "revoke")
		}
		if _, leaked := km["hash"]; leaked {
			t.Fatal("key hash exposed")
		}
	}
	expect(t, reader.do("GET", "/api/v1/me", nil), 401, "revoked key")

	// DNS-rebinding protection on the local API.
	req, _ := http.NewRequest("GET", srv.URL+"/api/v1/health", nil)
	req.Host = "evil.example"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("foreign Host accepted: %d", resp.StatusCode)
	}
}

func TestAPIOpenAPIAndMCP(t *testing.T) {
	app, srv := startTestApp(t)
	key := bootstrapKey(t, "agent", "admin")
	c := apiClient{t: t, base: srv.URL, key: key}

	r := apiClient{t: t, base: srv.URL}.do("GET", "/api/v1/openapi.json", nil)
	expect(t, r, 200, "openapi")
	if r.Body["openapi"] != "3.1.0" {
		t.Fatalf("openapi version %v", r.Body["openapi"])
	}
	paths := r.Body["paths"].(map[string]any)
	ids := map[string]bool{}
	for _, item := range paths {
		for _, op := range item.(map[string]any) {
			ids[op.(map[string]any)["operationId"].(string)] = true
		}
	}
	if len(ids) != app.apiRt.srv.Status().Operations {
		t.Fatalf("openapi documents %d operations, registry has %d", len(ids), app.apiRt.srv.Status().Operations)
	}

	rpc := func(method string, params any) map[string]any {
		r := c.do("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		expect(t, r, 200, "mcp "+method)
		res, _ := r.Body["result"].(map[string]any)
		if res == nil {
			t.Fatalf("mcp %s: %s", method, r.Raw)
		}
		return res
	}
	init := rpc("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}})
	if init["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize: %v", init)
	}
	if r := c.do("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); r.Status != 202 {
		t.Fatalf("notification status %d", r.Status)
	}
	tools := rpc("tools/list", map[string]any{})["tools"].([]any)
	if len(tools) < 40 {
		t.Fatalf("only %d MCP tools", len(tools))
	}
	res := rpc("tools/call", map[string]any{"name": "groups_create", "arguments": map[string]any{"name": "via-mcp"}})
	if res["isError"] != false {
		t.Fatalf("tool call failed: %v", res)
	}
	res = rpc("tools/call", map[string]any{"name": "inventory_clear", "arguments": map[string]any{}})
	if res["isError"] != true || !strings.Contains(fmt.Sprint(res["content"]), "confirmation_required") {
		t.Fatalf("destructive MCP call not guarded: %v", res)
	}
	res = rpc("tools/call", map[string]any{"name": "inventory_clear", "arguments": map[string]any{"dry_run": true}})
	if res["isError"] != false {
		t.Fatalf("dry run via MCP: %v", res)
	}

	// stdio bridge relays JSON-RPC to the HTTP endpoint.
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"ping"}` + "\n" + `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n")
	if code := runMCPStdio(srv.URL, key, in, &out); code != 0 {
		t.Fatalf("stdio bridge exit %d", code)
	}
	if strings.Count(out.String(), "\n") != 1 || !strings.Contains(out.String(), `"id":7`) {
		t.Fatalf("stdio bridge output: %q", out.String())
	}
}

// TestAPIOpenAPISnapshot keeps docs/api/openapi.json in step with the registry.
// Regenerate with: NETTOOLS_UPDATE_OPENAPI=1 go test -run TestAPIOpenAPISnapshot .
func TestAPIOpenAPISnapshot(t *testing.T) {
	app, _ := startTestApp(t)
	const path = "docs/api/openapi.json"
	spec, err := json.MarshalIndent(app.apiRt.srv.OpenAPI(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("NETTOOLS_UPDATE_OPENAPI") == "1" {
		if err := os.WriteFile(path, append(spec, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var want, got map[string]any
	if err := json.Unmarshal(stored, &want); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(spec, &got)
	// The product version changes at each release without changing the contract.
	want["info"].(map[string]any)["version"] = nil
	got["info"].(map[string]any)["version"] = nil
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("%s is stale: regenerate it with NETTOOLS_UPDATE_OPENAPI=1 go test -run TestAPIOpenAPISnapshot .", path)
	}
}
