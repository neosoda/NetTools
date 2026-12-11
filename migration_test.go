package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"nettools/internal/db"
	"nettools/internal/db/models"
	"nettools/internal/secret"
	"nettools/internal/simdevice"
)

// fixture181 recreates a data folder written by NetTools 1.8.1.
func fixture181(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script, err := os.ReadFile(filepath.Join("testdata", "migration", "v1.8.1.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nettools.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	g, err := db.OpenExisting(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Exec(string(script)).Error; err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// DPAPI secrets belong to the account that wrote them: encrypt the
		// fixture's credentials as the 1.8.1 desktop of this account would.
		sm := secret.New()
		pw, _ := sm.Encrypt("fixture-password")
		comm, _ := sm.Encrypt("fixture-community")
		g.Model(&models.Credential{}).Where("id = ?", "cred-lab").Updates(map[string]any{"password_enc": pw, "snmp_community_enc": comm})
	}
	closeGorm(g)
	settings, err := os.ReadFile(filepath.Join("testdata", "migration", "v1.8.1-settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), settings, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// startEngineOn starts an engine on an existing data folder.
func startEngineOn(t *testing.T, dir string) (*App, apiClient) {
	t.Helper()
	app := NewApp()
	ctx, cancel := context.WithCancel(context.Background())
	if err := app.initCore(ctx, dir); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app.apiRt.srv.Handler())
	t.Cleanup(func() { srv.Close(); app.stopEngine(5 * time.Second); cancel() })
	return app, apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "admin-"+filepath.Base(dir), "admin")}
}

// TestMigrationFrom181: a 1.8.1 data folder opens in place without loss
// (inventory, groups, credentials, schedules, playbooks, rules, journal,
// settings) and can also be imported into the Windows service engine.
func TestMigrationFrom181(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Setenv("NETTOOLS_SECRET_KEY", "fixture")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	sw, err := simdevice.Start("SW-LAB-1", "netops", "fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	defer sw.Close()

	check := func(app *App, admin apiClient) {
		t.Helper()
		r := admin.do("GET", "/api/v1/devices", nil)
		expect(t, r, 200, "devices")
		if len(r.list()) != 2 {
			t.Fatalf("devices after migration: %s", r.Raw)
		}
		r = admin.do("GET", "/api/v1/devices/dev-sw1", nil)
		if d := r.data(); d["group_id"] != "grp-lab" || d["credential_id"] != "cred-lab" || d["host_key_policy"] != "" {
			t.Fatalf("migrated device: %s", r.Raw)
		}
		r = admin.do("GET", "/api/v1/credentials", nil)
		if c := r.list(); len(c) != 1 || c[0].(map[string]any)["has_password"] != true {
			t.Fatalf("migrated credential: %s", r.Raw)
		}
		for path, want := range map[string]int{"/api/v1/scheduler/jobs": 1, "/api/v1/playbooks": 1, "/api/v1/groups": 1} {
			if r := admin.do("GET", path, nil); len(r.list()) != want {
				t.Fatalf("%s after migration: %s", path, r.Raw)
			}
		}
		r = admin.do("GET", "/api/v1/audit/rules", nil)
		found := false
		for _, rule := range r.list() {
			found = found || rule.(map[string]any)["id"] == "rule-custom"
		}
		if !found {
			t.Fatal("custom audit rule lost")
		}
		r = admin.do("GET", "/api/v1/settings", nil)
		if s := r.data(); s["max_workers"] != float64(20) || s["ssh_host_key_policy"] != "tofu" {
			t.Fatalf("migrated settings: %s", r.Raw)
		}
		if st := app.engineInfo(); st["scheduled_jobs"] != 1 {
			t.Fatalf("scheduled job not loaded: %v", st)
		}
		// The credential encrypted by 1.8.1 still works against the device.
		expect(t, admin.do("PATCH", "/api/v1/devices/dev-sw1", map[string]any{"ssh_port": sw.Port()}), 200, "point the device at the simulator")
		r = admin.do("POST", "/api/v1/backups/run?wait=60", map[string]any{"device_ids": []string{"dev-sw1"}})
		res, _ := r.data()["result"].([]any)
		if len(res) != 1 || res[0].(map[string]any)["status"] != "success" {
			t.Fatalf("backup with a migrated credential: %s", r.Raw)
		}
	}

	t.Run("in place", func(t *testing.T) {
		app, admin := startEngineOn(t, fixture181(t))
		check(app, admin)
	})
	t.Run("import into the service engine", func(t *testing.T) {
		to := t.TempDir()
		rep, err := importEngineData(fixture181(t), to)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Devices != 2 || rep.Credentials != 1 {
			t.Fatalf("import report: %+v", rep)
		}
		app, admin := startEngineOn(t, to)
		check(app, admin)
	})
}
