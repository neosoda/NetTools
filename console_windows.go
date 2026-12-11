//go:build windows

package main

import (
	"os"
	"syscall"
)

// attachConsole connects the GUI-subsystem executable to the console of the
// command prompt that launched it, so headless and CLI modes can print.
func attachConsole() {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("AttachConsole")
	const attachParentProcess = ^uintptr(0)
	if r, _, _ := proc.Call(attachParentProcess); r == 0 {
		return
	}
	if h, err := syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE); err == nil && h != 0 && h != syscall.InvalidHandle {
		return // output already redirected to a file or pipe
	}
	if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout = f
		os.Stderr = f
	}
}
