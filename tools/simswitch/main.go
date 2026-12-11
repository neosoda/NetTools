// simswitch starts simulated Cisco-like SSH switches on loopback addresses so
// the NetTools API can be tried (backups, commands, playbooks) without touching
// real network equipment. Credentials are fixed test values; never expose it.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"nettools/internal/simdevice"
)

func main() {
	count := flag.Int("count", 2, "number of simulated switches (127.0.0.1, 127.0.0.2, ...)")
	port := flag.Int("port", 2222, "SSH port of every switch (0 = random)")
	user := flag.String("user", "netops", "SSH username accepted by the switches")
	pass := flag.String("password", "Sim-Pass-1", "SSH password accepted by the switches")
	flag.Parse()
	if *count < 1 || *count > 20 {
		fmt.Fprintln(os.Stderr, "count must be between 1 and 20")
		os.Exit(2)
	}
	for i := 1; i <= *count; i++ {
		addr := fmt.Sprintf("127.0.0.%d:%d", i, *port)
		d, err := simdevice.StartOn(addr, fmt.Sprintf("SIM-SW%d", i), *user, *pass)
		if err != nil {
			// macOS/Windows only route 127.0.0.1 by default: fall back to other ports.
			d, err = simdevice.StartOn(fmt.Sprintf("127.0.0.1:%d", portOrZero(*port, i)), fmt.Sprintf("SIM-SW%d", i), *user, *pass)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			addr = fmt.Sprintf("127.0.0.1:%d", d.Port())
		} else {
			addr = fmt.Sprintf("127.0.0.%d:%d", i, d.Port())
		}
		defer d.Close()
		fmt.Printf("SIM-SW%d ssh://%s@%s\n", i, *user, addr)
	}
	fmt.Println("Simulated switches ready. Ctrl+C to stop.")
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
}

func portOrZero(port, i int) int {
	if port == 0 {
		return 0
	}
	return port + i - 1
}
