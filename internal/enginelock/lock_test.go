package enginelock

import (
	"errors"
	"os"
	"os/exec"
	"testing"
)

// TestHelperProcess holds the lock in a child process.
func TestHelperProcess(t *testing.T) {
	dir := os.Getenv("ENGINELOCK_HELPER_DIR")
	if dir == "" {
		return
	}
	l, err := Acquire(dir, Info{PID: os.Getpid(), Mode: "headless"})
	if err != nil {
		os.Exit(3)
	}
	os.Stdout.WriteString("locked\n")
	buf := make([]byte, 1)
	_, _ = os.Stdin.Read(buf) // hold until the parent closes stdin
	l.Release()
	os.Exit(0)
}

func TestExclusiveAcrossProcesses(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
	cmd.Env = append(os.Environ(), "ENGINELOCK_HELPER_DIR="+dir)
	stdin, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 7)
	if _, err := out.Read(buf); err != nil || string(buf) != "locked\n" {
		t.Fatalf("helper did not lock: %q %v", buf, err)
	}
	_, err := Acquire(dir, Info{PID: os.Getpid(), Mode: "desktop"})
	var busy *BusyError
	if !errors.As(err, &busy) || busy.Holder.Mode != "headless" || busy.Holder.PID != cmd.Process.Pid {
		t.Fatalf("expected busy error from helper, got %v (%+v)", err, busy)
	}
	stdin.Close()
	_ = cmd.Wait()
	l, err := Acquire(dir, Info{PID: os.Getpid(), Mode: "desktop"})
	if err != nil {
		t.Fatalf("lock not released after the holder exited: %v", err)
	}
	l.SetAPIURL("http://127.0.0.1:8742")
	if info, _ := Read(dir); info.APIURL != "http://127.0.0.1:8742" || info.Mode != "desktop" {
		t.Fatalf("lock info %+v", info)
	}
	l.Release()
}
