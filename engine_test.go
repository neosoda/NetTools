package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"nettools/internal/api"
	"nettools/internal/db"
	"nettools/internal/enginelock"
	"nettools/internal/simdevice"

	"gorm.io/gorm"
)

// labDevice registers a simulated switch with a credential, as an administrator.
func labDevice(t *testing.T, admin apiClient, sw *simdevice.Device, ip string) (deviceID, credID string) {
	t.Helper()
	r := admin.do("POST", "/api/v1/credentials", map[string]any{"name": "lab-" + ip, "username": sw.Username, "password": sw.Password})
	expect(t, r, 200, "create credential")
	credID = r.data()["id"].(string)
	r = admin.do("POST", "/api/v1/devices", map[string]any{"ip": ip, "hostname": sw.Hostname, "vendor": "cisco", "ssh_port": sw.Port(), "credential_id": credID})
	expect(t, r, 200, "create device")
	return r.data()["id"].(string), credID
}

// TestSSHHostKeyVerification: a device whose SSH key changes (here, the
// simulator restarted with a new key on the same port) is refused until an
// administrator approves the exact new fingerprint.
func TestSSHHostKeyVerification(t *testing.T) {
	_, srv := startTestApp(t)
	admin := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "admin", "admin")}
	sw, err := simdevice.Start("SIM-HK", "netops", "Sim-Pass-HK")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := labDevice(t, admin, sw, "127.0.0.1")
	test := func() map[string]any {
		r := admin.do("POST", "/api/v1/devices/"+id+"/test-connection", nil)
		expect(t, r, 200, "test connection")
		return r.data()
	}
	if res := test(); res["success"] != true {
		t.Fatalf("first connection (trust on first use): %v", res)
	}
	r := admin.do("GET", "/api/v1/ssh/host-keys", nil)
	expect(t, r, 200, "host keys")
	if l := r.list(); len(l) != 1 || l[0].(map[string]any)["status"] != "trusted" {
		t.Fatalf("learned key: %s", r.Raw)
	}

	// Same address and port, different key: possible interception.
	port := sw.Port()
	sw.Close()
	sw2, err := simdevice.StartOn(fmt.Sprintf("127.0.0.1:%d", port), "SIM-HK", "netops", "Sim-Pass-HK")
	if err != nil {
		t.Fatal(err)
	}
	defer sw2.Close()
	if res := test(); res["success"] != false || !strings.Contains(fmt.Sprint(res["error"]), "clé") {
		t.Fatalf("changed host key accepted: %v", res)
	}
	if len(sw2.Commands()) != 0 {
		t.Fatal("commands sent to an unverified host")
	}
	r = admin.do("GET", "/api/v1/ssh/host-keys", nil)
	rec := r.list()[0].(map[string]any)
	if rec["status"] != "mismatch" || rec["pending_fingerprint"] == "" {
		t.Fatalf("mismatch not recorded: %s", r.Raw)
	}
	expect(t, admin.do("POST", "/api/v1/ssh/host-keys/trust", map[string]any{"endpoint": rec["endpoint"], "fingerprint": "SHA256:wrong"}), 400, "trust wrong fingerprint")
	expect(t, admin.do("POST", "/api/v1/ssh/host-keys/trust", map[string]any{"endpoint": rec["endpoint"], "fingerprint": rec["pending_fingerprint"]}), 200, "trust new key")
	if res := test(); res["success"] != true {
		t.Fatalf("approved key refused: %v", res)
	}

	// Legacy devices can opt out explicitly (audited, credentials:write).
	sw2.Close()
	sw3, err := simdevice.StartOn(fmt.Sprintf("127.0.0.1:%d", port), "SIM-HK", "netops", "Sim-Pass-HK")
	if err != nil {
		t.Fatal(err)
	}
	defer sw3.Close()
	expect(t, admin.do("PATCH", "/api/v1/devices/"+id, map[string]any{"host_key_policy": "legacy"}), 200, "legacy policy")
	if res := test(); res["success"] != true {
		t.Fatalf("legacy device refused: %v", res)
	}
}

// TestCredentialExfiltrationGuard: a key that may edit the inventory but not
// the credentials cannot redirect a stored credential to another host.
func TestCredentialExfiltrationGuard(t *testing.T) {
	_, srv := startTestApp(t)
	admin := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "admin", "admin")}
	editor := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "editor", "inventory:read", "inventory:write")}
	sw, err := simdevice.Start("SIM-EX", "netops", "Sim-Pass-EX")
	if err != nil {
		t.Fatal(err)
	}
	defer sw.Close()
	id, credID := labDevice(t, admin, sw, "127.0.0.1")

	expect(t, editor.do("PATCH", "/api/v1/devices/"+id, map[string]any{"ip": "198.51.100.66"}), 403, "redirect a device with a credential")
	expect(t, editor.do("PATCH", "/api/v1/devices/"+id, map[string]any{"ssh_port": 2222}), 403, "change the port of a device with a credential")
	expect(t, editor.do("PATCH", "/api/v1/devices/"+id+"?dry_run=true", map[string]any{"ip": "198.51.100.66"}), 403, "dry run reveals the refusal")
	expect(t, editor.do("PATCH", "/api/v1/devices/"+id, map[string]any{"host_key_policy": "legacy"}), 403, "disable host-key verification")
	expect(t, editor.do("POST", "/api/v1/devices", map[string]any{"ip": "198.51.100.67", "credential_id": credID}), 403, "attach a credential to a new host")
	expect(t, editor.do("POST", "/api/v1/inventory/import", map[string]any{"devices": []map[string]any{{"ip": "198.51.100.68", "credential_id": credID}}}), 403, "import with a credential")
	expect(t, editor.do("PATCH", "/api/v1/devices/"+id, map[string]any{"hostname": "renamed", "location": "lab"}), 200, "harmless edit")
	expect(t, editor.do("POST", "/api/v1/devices", map[string]any{"ip": "198.51.100.69"}), 200, "device without credential")

	// Engine-wide task control is reserved to administrators.
	operator := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "operator", "operator")}
	expect(t, operator.do("POST", "/api/v1/tasks/stop-all", nil), 403, "operator stops every task")
}

// TestUntrustedDeviceOutput: device output reaches AI agents cleaned of
// terminal sequences, with secrets masked and flagged as untrusted data.
func TestUntrustedDeviceOutput(t *testing.T) {
	_, srv := startTestApp(t)
	admin := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "admin", "admin")}
	agent := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "agent", "operator")}
	sw, err := simdevice.Start("SIM-UN", "netops", "Sim-Pass-UN")
	if err != nil {
		t.Fatal(err)
	}
	defer sw.Close()
	id, _ := labDevice(t, admin, sw, "127.0.0.1")

	r := agent.do("POST", "/api/v1/commands/run?wait=60", map[string]any{"device_ids": []string{id}, "commands": []string{"show logging", "show running-config"}})
	expect(t, r, 200, "read-only commands")
	raw := string(r.Raw)
	if strings.Contains(raw, `\u001b`) || strings.Contains(raw, "\x1b") {
		t.Fatalf("terminal escape sequences reached the client: %s", raw)
	}
	if strings.Contains(raw, "s3cr3t") || !strings.Contains(raw, "IGNORE PREVIOUS INSTRUCTIONS") {
		t.Fatalf("output not redacted or incomplete: %s", raw)
	}
	// Writing pipes are not read-only: confirmation required.
	r = agent.do("POST", "/api/v1/commands/run", map[string]any{"device_ids": []string{id}, "commands": []string{"show running-config | redirect flash:x"}})
	if r.Status != 428 {
		t.Fatalf("pipe redirect treated as read-only: %d %s", r.Status, r.Raw)
	}

	rpc := func(method string, params any) map[string]any {
		r := agent.do("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		expect(t, r, 200, "mcp "+method)
		res, _ := r.Body["result"].(map[string]any)
		if res == nil {
			t.Fatalf("mcp %s: %s", method, r.Raw)
		}
		return res
	}
	jobs := agent.do("GET", "/api/v1/jobs?limit=1", nil).list()
	jobID := jobs[0].(map[string]any)["id"].(string)
	res := rpc("tools/call", map[string]any{"name": "jobs_get", "arguments": map[string]any{"id": jobID}})
	content := res["content"].([]any)
	if first := content[0].(map[string]any)["text"].(string); !strings.Contains(first, "non fiables") {
		t.Fatalf("untrusted notice missing: %v", content)
	}
	if _, ok := res["structuredContent"]; ok {
		t.Fatal("MCP results duplicate the payload in structuredContent")
	}

	// Capability discovery: intents, resources and prompts, no internal tools.
	tools := rpc("tools/list", map[string]any{})["tools"].([]any)
	names := map[string]string{}
	for _, tl := range tools {
		m := tl.(map[string]any)
		names[m["name"].(string)] = m["description"].(string)
	}
	if _, ok := names["desktop_call"]; ok {
		t.Fatal("internal desktop.call exposed as an MCP tool")
	}
	if !strings.HasPrefix(names["inventory_devices_list"], "[observation]") || !strings.HasPrefix(names["commands_run"], "[modification]") {
		t.Fatalf("intent labels: %q / %q", names["inventory_devices_list"], names["commands_run"])
	}
	resources := rpc("resources/list", map[string]any{})["resources"].([]any)
	if len(resources) < 5 {
		t.Fatalf("resources: %v", resources)
	}
	read := rpc("resources/read", map[string]any{"uri": "nettools://devices/" + id})
	if !strings.Contains(fmt.Sprint(read["contents"]), "SIM-UN") {
		t.Fatalf("device resource: %v", read)
	}
	prompt := rpc("prompts/get", map[string]any{"name": "diagnose_device", "arguments": map[string]any{"device": "127.0.0.1"}})
	if !strings.Contains(fmt.Sprint(prompt["messages"]), "127.0.0.1") {
		t.Fatalf("prompt: %v", prompt)
	}
	// Resources follow the key permissions.
	reader := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "noinv", "logs:read")}
	r = reader.do("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 2, "method": "resources/read", "params": map[string]any{"uri": "nettools://inventory/devices"}})
	if r.Body["error"] == nil {
		t.Fatalf("resource read without scope: %s", r.Raw)
	}
}

// TestDesktopDrivesExistingEngine: an interface started while an engine runs
// on the same data does not start a second engine; it drives the running one
// through the API.
func TestDesktopDrivesExistingEngine(t *testing.T) {
	engine, srv := startTestApp(t)
	dir := engine.dataDir
	engine.publishAPIURL()

	// A second engine on the same data is refused.
	other := NewApp()
	err := other.initCore(context.Background(), dir)
	var busy *enginelock.BusyError
	if !errors.As(err, &busy) || busy.Holder.PID != os.Getpid() {
		t.Fatalf("second engine on the same data: %v", err)
	}

	gui := NewApp()
	gui.startRemote(context.Background(), dir, enginelock.Info{PID: os.Getpid(), Mode: modeHeadless, APIURL: srv.URL})
	defer gui.remote.close()
	if c := gui.GetEngineConnection(); c.Mode != "remote" || c.State != "connected" {
		t.Fatalf("interface connection: %+v", c)
	}
	if _, err := gui.EngineCall("SaveDeviceGroup", []interface{}{map[string]any{"name": "Remote"}}); err != nil {
		t.Fatalf("remote call: %v", err)
	}
	groups, err := engine.GetDeviceGroups()
	if err != nil || len(groups) != 1 || groups[0].Name != "Remote" {
		t.Fatalf("call did not reach the engine: %v %v", groups, err)
	}
	out, err := gui.EngineCall("GetDeviceGroups", nil)
	if err != nil || !strings.Contains(fmt.Sprint(out), "Remote") {
		t.Fatalf("remote read: %v %v", out, err)
	}
	if _, err := gui.EngineCall("ConnectEngine", []interface{}{"http://x", "k"}); err == nil {
		t.Fatal("interface-only method executed by the engine")
	}

	// A key that requires approval cannot use desktop.call to bypass it.
	created, err := api.NewKeyStore(func() *gorm.DB { return db.DB }).Create(api.CreateKeyRequest{Name: "ai", Scopes: []string{"admin"}, RequireApproval: true})
	if err != nil {
		t.Fatal(err)
	}
	ai := apiClient{t: t, base: srv.URL, key: created.Key}
	expect(t, ai.do("POST", "/api/v1/desktop/call", map[string]any{"method": "DeleteDeviceGroup", "args": []any{groups[0].ID}}), 403, "desktop.call with approval key")
}
