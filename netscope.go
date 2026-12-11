package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"

	"nettools/internal/api"
	"nettools/internal/db/models"
)

// Authorized network scope for automated operations (API, MCP, scheduler).
// An empty list keeps the historical behaviour: no restriction. Actions
// started by a person in the interface are not limited.
var automationScope atomic.Pointer[[]*net.IPNet]

// parseNetworks accepts CIDR blocks and single addresses.
func parseNetworks(list []string) ([]*net.IPNet, []string, error) {
	var nets []*net.IPNet
	var clean []string
	for _, raw := range list {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			ip := net.ParseIP(s)
			if ip == nil {
				return nil, nil, fmt.Errorf("réseau autorisé invalide : %q (CIDR ou adresse IP attendu)", s)
			}
			if ip.To4() != nil {
				s += "/32"
			} else {
				s += "/128"
			}
		}
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			return nil, nil, fmt.Errorf("réseau autorisé invalide : %q (CIDR ou adresse IP attendu)", raw)
		}
		nets = append(nets, n)
		clean = append(clean, n.String())
	}
	return nets, clean, nil
}

func setAutomationScope(list []string) error {
	nets, _, err := parseNetworks(list)
	if err != nil {
		automationScope.Store(&[]*net.IPNet{}) // fail closed: nothing allowed
		return err
	}
	if len(nets) == 0 {
		automationScope.Store(nil)
		return nil
	}
	automationScope.Store(&nets)
	return nil
}

func scopeContains(ip net.IP) bool {
	p := automationScope.Load()
	if p == nil {
		return true
	}
	for _, n := range *p {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func scopeError(target string) error {
	return api.Forbidden("%s est hors du périmètre réseau autorisé pour les opérations automatisées (paramètre allowed_networks)", target)
}

// checkScopeIPs refuses addresses outside the authorized scope.
func checkScopeIPs(ips ...string) error {
	if automationScope.Load() == nil {
		return nil
	}
	for _, s := range ips {
		ip := net.ParseIP(strings.TrimSpace(s))
		if ip == nil || !scopeContains(ip) {
			return scopeError(s)
		}
	}
	return nil
}

// checkScopeDevices refuses devices whose address is outside the scope.
func checkScopeDevices(devices []models.Device) error {
	for _, d := range devices {
		if err := checkScopeIPs(d.IP); err != nil {
			return err
		}
	}
	return nil
}

// checkScopeRange accepts a CIDR (or a single address) only when it lies
// entirely inside one authorized network.
func checkScopeRange(cidr string) error {
	if automationScope.Load() == nil || cidr == "" {
		return nil
	}
	if !strings.Contains(cidr, "/") {
		return checkScopeIPs(cidr)
	}
	_, n, err := net.ParseCIDR(cidr)
	if err != nil {
		return api.BadRequest("invalid cidr: %v", err)
	}
	ones, bits := n.Mask.Size()
	for _, a := range *automationScope.Load() {
		aOnes, aBits := a.Mask.Size()
		if aBits == bits && aOnes <= ones && a.Contains(n.IP) {
			return nil
		}
	}
	return scopeError(cidr)
}

// validateStorageDir checks a storage directory chosen for NetTools data
// (backups). Network shares are refused unless allowNetwork is set (an
// administrator in the interface); system locations are always refused.
func validateStorageDir(dir string, allowNetwork bool) error {
	if strings.TrimSpace(dir) == "" {
		return nil // default location
	}
	unc := strings.HasPrefix(dir, `\\`) || strings.HasPrefix(dir, "//")
	if unc && !allowNetwork {
		return fmt.Errorf("dossier %q refusé : les partages réseau (UNC) ne sont pas autorisés par l'API ; configurez-les depuis l'interface", dir)
	}
	if !filepath.IsAbs(dir) && !unc {
		return fmt.Errorf("dossier %q refusé : chemin absolu attendu", dir)
	}
	if strings.Contains(filepath.ToSlash(dir), "/../") || strings.HasSuffix(filepath.ToSlash(dir), "/..") {
		return fmt.Errorf("dossier %q refusé : « .. » n'est pas autorisé", dir)
	}
	clean := filepath.Clean(dir)
	if clean == filepath.VolumeName(clean)+string(filepath.Separator) {
		return fmt.Errorf("dossier %q refusé : racine d'un volume", dir)
	}
	for _, sys := range systemDirs() {
		if sameOrInside(clean, sys) {
			return fmt.Errorf("dossier %q refusé : emplacement système", dir)
		}
	}
	return nil
}

// sameOrInside reports whether path equals root or lies inside it.
func sameOrInside(path, root string) bool {
	if root == "" {
		return false
	}
	if runtime.GOOS == "windows" {
		path, root = strings.ToLower(path), strings.ToLower(root)
	}
	if path == root {
		return true
	}
	return strings.HasPrefix(path, strings.TrimRight(root, `\/`)+string(filepath.Separator))
}

func systemDirs() []string {
	if runtime.GOOS == "windows" {
		var dirs []string
		for _, env := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
			if v := os.Getenv(env); v != "" {
				dirs = append(dirs, filepath.Clean(v))
			}
		}
		return dirs
	}
	return []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/proc", "/sbin", "/sys", "/usr"}
}

// scheduledJobInScope checks the targets of a scheduled job against the
// authorized network scope before it runs.
func scheduledJobInScope(jobType string, payload map[string]interface{}) error {
	if automationScope.Load() == nil {
		return nil
	}
	switch jobType {
	case "scan":
		return checkScopeRange(extractString(payload, "cidr", ""))
	case "backup", "playbook", "ssh_command":
		ids := extractStringSlice(payload, "device_ids")
		if len(ids) == 0 {
			return nil
		}
		devices, err := loadDevices(ids)
		if err != nil {
			return err
		}
		return checkScopeDevices(devices)
	}
	return nil
}
