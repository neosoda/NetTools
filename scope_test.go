package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"nettools/internal/simdevice"
)

// TestAutomationNetworkScope: once an administrator defines the authorized
// networks, API/MCP and scheduled operations cannot reach other addresses,
// and only api:admin keys may change the scope.
func TestAutomationNetworkScope(t *testing.T) {
	app, srv := startTestApp(t)
	t.Cleanup(func() { _ = setAutomationScope(nil) })
	admin := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "admin", "admin")}
	agent := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "agent", "operator", "settings:read", "settings:write")}
	sw, err := simdevice.Start("SIM-SC", "netops", "Sim-Pass-SC")
	if err != nil {
		t.Fatal(err)
	}
	defer sw.Close()
	id, _ := labDevice(t, admin, sw, "127.0.0.1")

	expect(t, agent.do("PATCH", "/api/v1/settings", map[string]any{"allowed_networks": []string{}}), 403, "agent widens the scope")
	expect(t, admin.do("PATCH", "/api/v1/settings", map[string]any{"allowed_networks": []string{"not-a-network"}}), 400, "invalid network")
	r := admin.do("PATCH", "/api/v1/settings", map[string]any{"allowed_networks": []string{"10.0.0.0/8", "192.0.2.7"}})
	expect(t, r, 200, "admin sets the scope")
	if got := r.data()["allowed_networks"]; len(got.([]any)) != 2 || got.([]any)[1] != "192.0.2.7/32" {
		t.Fatalf("normalized scope: %v", got)
	}

	refused := func(method, path string, body any, what string) {
		t.Helper()
		r := agent.do(method, path, body)
		expect(t, r, 403, what)
		if !strings.Contains(string(r.Raw), "allowed_networks") {
			t.Fatalf("%s: unexplained refusal %s", what, r.Raw)
		}
	}
	refused("POST", "/api/v1/devices/"+id+"/test-connection", nil, "connection outside the scope")
	refused("POST", "/api/v1/commands/run?dry_run=true", map[string]any{"device_ids": []string{id}, "commands": []string{"show version"}}, "commands outside the scope")
	refused("POST", "/api/v1/backups/run?dry_run=true", map[string]any{"ip_list": []string{"198.51.100.1"}}, "backup by address outside the scope")
	// Asynchronous operations fail without contacting anything.
	r = agent.do("POST", "/api/v1/commands/run?wait=20", map[string]any{"device_ids": []string{id}, "commands": []string{"show version"}})
	if d := r.data(); d["status"] != "failed" || !strings.Contains(string(r.Raw), "allowed_networks") {
		t.Fatalf("async run outside the scope: %s", r.Raw)
	}
	refused("POST", "/api/v1/discovery/scan?dry_run=true", map[string]any{"cidr": "10.0.0.0/7"}, "scan wider than the scope")
	refused("POST", "/api/v1/discovery/snmp-test", map[string]any{"ip": "127.0.0.1", "community": "public"}, "SNMP outside the scope")
	expect(t, agent.do("POST", "/api/v1/discovery/scan?dry_run=true", map[string]any{"cidr": "10.20.0.0/16"}), 200, "scan inside the scope")
	if len(sw.Commands()) != 0 {
		t.Fatal("a device outside the scope was contacted")
	}

	// Scheduled jobs obey the same scope.
	err = app.runScheduledJob(app.ctx, "ssh_command", map[string]interface{}{"device_ids": []interface{}{id}, "commands": []interface{}{"show version"}})
	if err == nil || !strings.Contains(err.Error(), "périmètre") || len(sw.Commands()) != 0 {
		t.Fatalf("scheduled job outside the scope: err=%v commands=%v", err, sw.Commands())
	}

	expect(t, admin.do("PATCH", "/api/v1/settings", map[string]any{"allowed_networks": []string{"127.0.0.0/8"}}), 200, "scope covers the lab")
	r = agent.do("POST", "/api/v1/devices/"+id+"/test-connection", nil)
	expect(t, r, 200, "connection inside the scope")
	if r.data()["success"] != true {
		t.Fatalf("connection inside the scope failed: %s", r.Raw)
	}
}

// TestSettingsStoragePathGuard: backup locations chosen through the API are
// restricted to local, non-system folders and to administrators.
func TestSettingsStoragePathGuard(t *testing.T) {
	app, srv := startTestApp(t)
	admin := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "admin", "admin")}
	editor := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "editor", "settings:read", "settings:write")}
	good := filepath.Join(t.TempDir(), "sauvegardes")

	expect(t, editor.do("PATCH", "/api/v1/settings", map[string]any{"backup_dir": good}), 403, "non-admin moves the backups")
	expect(t, editor.do("PATCH", "/api/v1/settings", map[string]any{"theme": "light"}), 200, "harmless setting")
	system := "/etc/nettools"
	if runtime.GOOS == "windows" {
		system = filepath.Join(os.Getenv("SystemRoot"), "Temp", "nettools")
	}
	for _, bad := range []string{`\\198.51.100.10\partage`, "//198.51.100.10/partage", "relative/dir", system, good + string(filepath.Separator) + ".." + string(filepath.Separator) + "x"} {
		expect(t, admin.do("PATCH", "/api/v1/settings?dry_run=true", map[string]any{"backup_dir": bad}), 400, "backup_dir "+bad)
		expect(t, admin.do("PATCH", "/api/v1/settings", map[string]any{"backup_dir": bad}), 400, "backup_dir "+bad)
	}
	expect(t, admin.do("PATCH", "/api/v1/settings", map[string]any{"backup_dir": good}), 200, "local folder")
	expect(t, admin.do("PATCH", "/api/v1/settings", map[string]any{"backup_dir": filepath.Join(app.dataDir, "backups")}), 200, "engine backups folder")
	// The interface (administrator at the keyboard) may choose a network share.
	if err := validateStorageDir(`\\198.51.100.10\partage`, true); err != nil {
		t.Fatalf("interface share refused: %v", err)
	}
}
