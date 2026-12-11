//go:build !windows

package main

import (
	"fmt"
	"os"
)

// ServiceOptions are the --service command options.
type ServiceOptions struct {
	Action     string
	DataDir    string
	Listen     string
	Port       int
	Account    string
	NoKey      bool
	ImportFrom string // desktop data folder to transfer at install
}

// runServiceCommand: the Windows service mode does not exist on other
// systems; use --headless under systemd or launchd.
func runServiceCommand(o ServiceOptions) int {
	fmt.Fprintln(os.Stderr, "--service est disponible uniquement sous Windows ; utilisez --headless (systemd, launchd...).")
	return 2
}
