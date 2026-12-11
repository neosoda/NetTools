package api

import (
	"fmt"
	"runtime"
	"sort"
	"strings"
	"time"
)

// ClientActivity summarizes a recent API or MCP client.
type ClientActivity struct {
	KeyName  string    `json:"key_name"`
	KeyID    string    `json:"key_id"`
	Source   string    `json:"source" doc:"rest or mcp"`
	Remote   string    `json:"remote"`
	Requests int       `json:"requests"`
	Errors   int       `json:"errors"`
	LastSeen time.Time `json:"last_seen"`
}

// EngineStatus is the operational state of the NetTools engine.
type EngineStatus struct {
	Version          string           `json:"version"`
	Engine           map[string]any   `json:"engine" doc:"Mode (desktop, headless, service), start time, scheduler, database."`
	API              Status           `json:"api"`
	Jobs             map[string]int   `json:"jobs" doc:"Live API jobs by status."`
	PendingApprovals int              `json:"pending_approvals"`
	Clients          []ClientActivity `json:"clients" doc:"API and MCP clients seen during the last 15 minutes."`
	Goroutines       int              `json:"goroutines"`
	MemoryMB         float64          `json:"memory_mb"`
}

// EngineStatus reports the engine state (system.engine).
func (s *Server) EngineStatus() EngineStatus {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	st := EngineStatus{
		Version: s.opts.Version, Engine: map[string]any{}, API: s.Status(), Jobs: s.jobs.stats(),
		Clients: s.clients(15 * time.Minute), Goroutines: runtime.NumGoroutine(),
		MemoryMB: float64(mem.Alloc) / (1 << 20),
	}
	if s.opts.Engine != nil {
		st.Engine = s.opts.Engine()
	}
	for _, c := range s.store.listConfirmations("", "pending") {
		if c.Status == "pending" {
			st.PendingApprovals++
		}
	}
	return st
}

func (s *Server) clients(window time.Duration) []ClientActivity {
	cutoff := time.Now().Add(-window)
	s.logMu.Lock()
	byKey := map[string]*ClientActivity{}
	for _, l := range s.logs {
		if l.Time.Before(cutoff) || l.KeyID == "" {
			continue
		}
		k := l.KeyID + "|" + l.Source
		c := byKey[k]
		if c == nil {
			c = &ClientActivity{KeyName: l.KeyName, KeyID: l.KeyID, Source: l.Source}
			byKey[k] = c
		}
		c.Requests++
		if l.Status >= 400 {
			c.Errors++
		}
		if l.Time.After(c.LastSeen) {
			c.LastSeen, c.Remote = l.Time, l.Remote
		}
	}
	s.logMu.Unlock()
	out := make([]ClientActivity, 0, len(byKey))
	for _, c := range byKey {
		out = append(out, *c)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].LastSeen.After(out[b].LastSeen) })
	return out
}

// metrics renders the Prometheus text exposition format.
func (s *Server) metrics() string {
	st := s.EngineStatus()
	var b strings.Builder
	gauge := func(name, help string, v any, labels string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n%s%s %v\n", name, help, name, name, labels, v)
	}
	gauge("nettools_up", "1 when the engine answers.", 1, "")
	if t, ok := st.Engine["started_at"].(time.Time); ok {
		gauge("nettools_uptime_seconds", "Engine uptime.", int64(time.Since(t).Seconds()), "")
	}
	fmt.Fprintf(&b, "# HELP nettools_api_requests_total API and MCP requests served.\n# TYPE nettools_api_requests_total counter\nnettools_api_requests_total %d\n", st.API.TotalRequests)
	gauge("nettools_api_requests_in_flight", "Requests being processed.", st.API.InFlight, "")
	gauge("nettools_api_sse_clients", "Connected event-stream clients.", st.API.SSEClients, "")
	gauge("nettools_api_pending_approvals", "Destructive operations waiting for approval.", st.PendingApprovals, "")
	b.WriteString("# HELP nettools_api_jobs Live API jobs by status.\n# TYPE nettools_api_jobs gauge\n")
	for _, status := range []string{JobQueued, JobRunning, JobSucceeded, JobFailed, JobCancelled} {
		fmt.Fprintf(&b, "nettools_api_jobs{status=%q} %d\n", status, st.Jobs[status])
	}
	gauge("nettools_goroutines", "Go routines.", st.Goroutines, "")
	gauge("nettools_memory_bytes", "Allocated heap memory.", int64(st.MemoryMB*(1<<20)), "")
	if v, ok := st.Engine["scheduled_jobs"].(int); ok {
		gauge("nettools_scheduled_jobs_enabled", "Enabled scheduled jobs.", v, "")
	}
	return b.String()
}
