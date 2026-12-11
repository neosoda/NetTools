package main

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"nettools/internal/db"
	"nettools/internal/db/models"
	"nettools/internal/secret"
	"nettools/internal/simdevice"
)

// TestImportDesktopDataIntoEngine: the data of a desktop installation is
// transferred to an engine folder (Windows service install --import-from);
// credentials, backups and SSH host keys keep working there.
func TestImportDesktopDataIntoEngine(t *testing.T) {
	desk, srv := startTestApp(t)
	admin := apiClient{t: t, base: srv.URL, key: bootstrapKey(t, "admin", "admin")}
	sw, err := simdevice.Start("SIM-IMP", "netops", "Sim-Pass-IMP")
	if err != nil {
		t.Fatal(err)
	}
	defer sw.Close()
	id, _ := labDevice(t, admin, sw, "127.0.0.1")
	backup := func(c apiClient) {
		t.Helper()
		r := c.do("POST", "/api/v1/backups/run?wait=60", map[string]any{"device_ids": []string{id}})
		res, _ := r.data()["result"].([]any)
		if r.data()["status"] != "succeeded" || len(res) != 1 || res[0].(map[string]any)["status"] != "success" {
			t.Fatalf("backup: %s", r.Raw)
		}
	}
	backup(admin)

	from := desk.dataDir
	if _, err := importEngineData(from, t.TempDir()); err == nil {
		t.Fatal("import while the desktop engine runs")
	}
	srv.Close()
	desk.stopEngine(5 * time.Second)

	to := t.TempDir()
	rep, err := importEngineData(from, to)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Devices != 1 || rep.Credentials != 1 || rep.Backups != 1 || len(rep.Warnings) != 0 {
		t.Fatalf("report: %+v", rep)
	}
	sm := secret.New()
	g, err := db.OpenExisting(to)
	if err != nil {
		t.Fatal(err)
	}
	var c models.Credential
	g.First(&c)
	closeGorm(g)
	if !sm.NeedsRewrap(c.PasswordEnc) {
		t.Fatal("imported credential not in the transfer format")
	}
	if _, err := importEngineData(from, to); err == nil {
		t.Fatal("import into a folder that already has an inventory")
	}

	// The engine of the target folder re-encrypts the credentials for its
	// account and works with the imported data.
	eng := NewApp()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := eng.initCore(ctx, to); err != nil {
		t.Fatal(err)
	}
	srv2 := httptest.NewServer(eng.apiRt.srv.Handler())
	defer func() { srv2.Close(); eng.stopEngine(5 * time.Second) }()
	db.DB.First(&c)
	if sm.NeedsRewrap(c.PasswordEnc) {
		t.Fatal("credential not re-encrypted at engine start")
	}
	admin2 := apiClient{t: t, base: srv2.URL, key: bootstrapKey(t, "admin2", "admin")}
	backup(admin2)
	r := admin2.do("GET", "/api/v1/backups?device_id="+id, nil)
	expect(t, r, 200, "backups")
	if n := len(r.list()); n != 2 {
		t.Fatalf("backups after import: %d (%s)", n, r.Raw)
	}
	for _, b := range r.list() {
		expect(t, admin2.do("GET", "/api/v1/backups/"+b.(map[string]any)["id"].(string)+"/content", nil), 200, "backup content")
	}
	r = admin2.do("GET", "/api/v1/ssh/host-keys", nil)
	if l := r.list(); len(l) != 1 || l[0].(map[string]any)["status"] != "trusted" {
		t.Fatalf("host keys after import: %s", r.Raw)
	}
}
