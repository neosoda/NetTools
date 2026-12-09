package main

import (
	"path/filepath"
	"testing"

	"github.com/xuri/excelize/v2"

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
