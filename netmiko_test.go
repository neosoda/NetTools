package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"nettools/internal/db/models"
	"nettools/internal/playbook"
	nssh "nettools/internal/ssh"
	"nettools/internal/simdevice"

	gossh "golang.org/x/crypto/ssh"
)

// TestNetmikoHostKeyPinning: the Netmiko gateway only talks to the host key
// NetTools verified, so a changed key is refused before any command.
func TestNetmikoHostKeyPinning(t *testing.T) {
	if exec.Command("python3", "-c", "import netmiko").Run() != nil {
		t.Skip("python3 with netmiko is not installed")
	}
	startTestApp(t) // installs the persistent host-key verifier
	sw, err := simdevice.Start("SIM-NM", "netops", "Sim-Pass-NM")
	if err != nil {
		t.Fatal(err)
	}
	port := sw.Port()
	dev := models.Device{ID: "nm-1", IP: "127.0.0.1", SSHPort: port, Vendor: "cisco"}
	pb, err := playbook.Parse("name: nm\nexecutor: netmiko\nnetmiko_device_type: cisco_ios\ntimeout: 20s\nsteps:\n  - name: version\n    command: show version\n")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := playbook.Run(ctx, pb, dev, sw.Username, sw.Password, nil)
	if err != nil || res.Status != "success" {
		t.Fatalf("netmiko run on a trusted host: %v %+v", err, res)
	}
	firstKey, err := nssh.ProbeHostKey(ctx, "127.0.0.1", port, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	sw.Close()

	// Same address, new key: refused natively, Netmiko never connects.
	sw2, err := simdevice.StartOn(fmt.Sprintf("127.0.0.1:%d", port), "SIM-NM", "netops", "Sim-Pass-NM")
	if err != nil {
		t.Fatal(err)
	}
	defer sw2.Close()
	if _, err := playbook.Run(ctx, pb, dev, sw2.Username, sw2.Password, nil); err == nil || !strings.Contains(err.Error(), "clé") {
		t.Fatalf("changed host key accepted by the Netmiko gateway: %v", err)
	}

	// The gateway itself refuses a key other than the pinned one (a swap
	// between the native check and Netmiko's own connection).
	payload, _ := json.Marshal(map[string]any{
		"device": map[string]any{"device_type": "cisco_ios", "host": "127.0.0.1", "port": port,
			"username": sw2.Username, "password": sw2.Password,
			"host_key": strings.TrimSpace(string(gossh.MarshalAuthorizedKey(firstKey)))},
		"timeout_seconds": 15,
		"steps":           []map[string]any{{"name": "v", "commands": []string{"show version"}}},
	})
	cmd := exec.CommandContext(ctx, "python3", "tools/netmiko_runner.py")
	cmd.Stdin = bytes.NewReader(payload)
	out, _ := cmd.CombinedOutput()
	var nm struct {
		Error  string `json:"error"`
		Status string `json:"status"`
	}
	if json.Unmarshal(out, &nm) != nil || nm.Error == "" || nm.Status == "success" {
		t.Fatalf("pinned gateway accepted another host key: %s", out)
	}
	if len(sw2.Commands()) != 0 {
		t.Fatalf("commands sent to an unverified host: %v", sw2.Commands())
	}
}
