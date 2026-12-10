package main

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"

	"nettools/internal/db/models"
)

// TestWriteDevicesXLSXRoundTrip guards the Excel export against regressions
// introduced by dependency updates: the workbook must be written, reopened and
// contain one header row plus one row per device.
func TestWriteDevicesXLSXRoundTrip(t *testing.T) {
	devices := []models.Device{
		{IP: "192.0.2.10", Hostname: "sw-a"},
		{IP: "192.0.2.11", Hostname: "sw-b"},
	}
	path := filepath.Join(t.TempDir(), "inventaire.xlsx")
	if err := writeDevicesXLSX(path, devices); err != nil {
		t.Fatalf("writeDevicesXLSX: %v", err)
	}
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatalf("reopen workbook: %v", err)
	}
	defer f.Close()
	rows, err := f.GetRows("Équipements")
	if err != nil {
		t.Fatalf("read rows: %v", err)
	}
	if len(rows) != len(devices)+1 {
		t.Fatalf("rows = %d, want %d", len(rows), len(devices)+1)
	}
	found := false
	for _, cell := range rows[1] {
		if cell == "192.0.2.10" {
			found = true
		}
	}
	if !found {
		t.Fatalf("first data row %v does not contain the device IP", rows[1])
	}
}

func TestInventoryExportDevicesSelection(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "export.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := database.AutoMigrate(&models.Device{}); err != nil {
		t.Fatal(err)
	}
	devices := []models.Device{
		{ID: "a", IP: "192.0.2.10", Hostname: "sw-a"},
		{ID: "b", IP: "192.0.2.11", Hostname: "sw-b"},
		{ID: "c", IP: "192.0.2.12", Hostname: "sw-c"},
	}
	if err := database.Create(&devices).Error; err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		ids  []string
		want []string
	}{
		{name: "all", want: []string{"a", "b", "c"}},
		{name: "empty selection", ids: []string{}, want: []string{"a", "b", "c"}},
		{name: "one device", ids: []string{"b"}, want: []string{"b"}},
		{name: "multiple devices", ids: []string{"c", "a"}, want: []string{"a", "c"}},
		{name: "duplicates", ids: []string{"a", "a"}, want: []string{"a"}},
		{name: "unknown selection", ids: []string{"missing"}, want: []string{}},
		{name: "partially stale selection", ids: []string{"missing", "b"}, want: []string{"b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := inventoryExportDevices(database, tt.ids)
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]string, 0, len(got))
			for _, device := range got {
				ids = append(ids, device.ID)
			}
			if !reflect.DeepEqual(ids, tt.want) {
				t.Fatalf("export IDs = %v, want %v", ids, tt.want)
			}
		})
	}
}
