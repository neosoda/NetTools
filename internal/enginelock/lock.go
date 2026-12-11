// Package enginelock guarantees that a single NetTools engine (desktop,
// headless or Windows service) works on a data directory at a time, so that
// the scheduler and tasks never run twice on the same database.
package enginelock

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Info describes the engine holding the lock.
type Info struct {
	PID       int       `json:"pid"`
	Mode      string    `json:"mode"` // desktop|headless|service
	Version   string    `json:"version"`
	StartedAt time.Time `json:"started_at"`
	APIURL    string    `json:"api_url,omitempty"` // set when the API listens
}

// BusyError reports a data directory already used by another engine.
type BusyError struct{ Holder Info }

func (e *BusyError) Error() string {
	if e.Holder.PID == 0 {
		return "un autre moteur NetTools utilise déjà ce dossier de données"
	}
	return fmt.Sprintf("un moteur NetTools (%s, PID %d) utilise déjà ce dossier de données", e.Holder.Mode, e.Holder.PID)
}

// Lock is an acquired engine lock.
type Lock struct {
	f    *os.File
	path string
	info Info
}

// Path returns the lock file of a data directory.
func Path(dataDir string) string { return filepath.Join(dataDir, "engine.lock") }

// Acquire takes the lock or returns a *BusyError describing the holder.
// The operating system releases the lock if the process dies.
func Acquire(dataDir string, info Info) (*Lock, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	p := Path(dataDir)
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		holder, _ := Read(dataDir)
		return nil, &BusyError{Holder: holder}
	}
	l := &Lock{f: f, path: p, info: info}
	if err := l.write(); err != nil {
		l.Release()
		return nil, err
	}
	return l, nil
}

// Read returns the description written by the current holder.
func Read(dataDir string) (Info, error) {
	var info Info
	data, err := os.ReadFile(Path(dataDir))
	if err != nil {
		return info, err
	}
	if len(data) == 0 {
		return info, errors.New("empty lock file")
	}
	return info, json.Unmarshal(trimNUL(data), &info)
}

func trimNUL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == 0 || b[len(b)-1] == '\n' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}

// SetAPIURL records the address of the engine API for clients (desktop UI).
func (l *Lock) SetAPIURL(url string) {
	if l == nil {
		return
	}
	l.info.APIURL = url
	_ = l.write()
}

func (l *Lock) write() error {
	data, _ := json.Marshal(l.info)
	if err := l.f.Truncate(0); err != nil {
		return err
	}
	if _, err := l.f.WriteAt(append(data, '\n'), 0); err != nil {
		return err
	}
	return l.f.Sync()
}

// Release frees the lock.
func (l *Lock) Release() {
	if l == nil || l.f == nil {
		return
	}
	_ = l.f.Truncate(0)
	unlockFile(l.f)
	l.f.Close()
	l.f = nil
}
