package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Event is a progress or lifecycle notification, streamed over SSE.
type Event struct {
	Seq   int64     `json:"seq" doc:"Monotonic sequence number, usable as SSE Last-Event-ID."`
	Type  string    `json:"type" doc:"Event name, e.g. scan:progress, backup:progress, job:succeeded."`
	JobID string    `json:"job_id,omitempty"`
	Time  time.Time `json:"time"`
	Data  any       `json:"data,omitempty"`
}

// Job statuses.
const (
	JobQueued    = "queued"
	JobRunning   = "running"
	JobSucceeded = "succeeded"
	JobFailed    = "failed"
	JobCancelled = "cancelled"
	// JobInterrupted marks a job whose process stopped while it ran: its
	// outcome is unknown and it is never re-executed automatically.
	JobInterrupted = "interrupted"
)

// JobView is the public state of a job.
type JobView struct {
	ID         string     `json:"id"`
	Operation  string     `json:"operation"`
	Status     string     `json:"status" enum:"queued,running,succeeded,failed,cancelled,interrupted"`
	Percent    int        `json:"percent" doc:"Best-effort progress 0-100."`
	Message    string     `json:"message,omitempty"`
	Done       int        `json:"done,omitempty"`
	Total      int        `json:"total,omitempty"`
	KeyID      string     `json:"key_id,omitempty"`
	KeyName    string     `json:"key_name,omitempty"`
	Source     string     `json:"source,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	EventCount int        `json:"event_count"`
	Result     any        `json:"result,omitempty" doc:"Operation result once succeeded."`
	// ResultTruncated reports a result too large to be kept in the history.
	ResultTruncated bool `json:"result_truncated,omitempty"`
	// Persisted is true when the job comes from the history (no live events).
	Persisted bool `json:"persisted,omitempty"`
	Error      *Error     `json:"error,omitempty"`
	Links      JobLinks   `json:"links"`
}

// JobLinks helps clients navigate without building URLs.
type JobLinks struct {
	Self   string `json:"self"`
	Events string `json:"events"`
	Cancel string `json:"cancel"`
}

type job struct {
	mu     sync.Mutex
	view   JobView
	op     *Operation
	cancel context.CancelFunc
	done   chan struct{}
	events []Event
}

func (j *job) snapshot(withResult bool) JobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := j.view
	v.EventCount = len(j.events)
	if !withResult {
		v.Result = nil
	}
	return v
}

// JobManager runs asynchronous operations.
type JobManager struct {
	mu        sync.Mutex
	jobs      map[string]*job
	order     []string
	maxActive func() int
	busy      func(key string) bool // reports tasks started outside the API (GUI, scheduler)
	stopTask  func(key string)      // cancels tasks registered by the engine
	hub       *Hub
	retention int
	store     *persistence
	resultMax func() int
	closing   bool
}

func newJobManager(hub *Hub, maxActive func() int) *JobManager {
	return &JobManager{jobs: map[string]*job{}, hub: hub, maxActive: maxActive, retention: 300, resultMax: func() int { return 0 }}
}

func (m *JobManager) active() []*job {
	var out []*job
	for _, j := range m.jobs {
		st := j.view.Status
		if st == JobQueued || st == JobRunning {
			out = append(out, j)
		}
	}
	return out
}

// start launches fn in the background.
func (m *JobManager) start(op *Operation, p *Principal, input any, fn func(ctx context.Context) (any, error)) (*job, *Error) {
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return nil, Errorf(http.StatusServiceUnavailable, "shutting_down", "NetTools is stopping; no new job is accepted")
	}
	active := m.active()
	if max := m.maxActive(); max > 0 && len(active) >= max {
		m.mu.Unlock()
		return nil, Errorf(http.StatusTooManyRequests, "rate_limited", "too many concurrent jobs (%d), retry later", max)
	}
	if op.Exclusive != "" {
		for _, j := range active {
			if j.op.Exclusive == op.Exclusive {
				m.mu.Unlock()
				e := Conflict("a %s job is already running", op.Exclusive)
				e.Details = map[string]string{"job_id": j.view.ID}
				return nil, e
			}
		}
		if m.busy != nil && m.busy(op.Exclusive) {
			m.mu.Unlock()
			return nil, Conflict("a %s task started from the NetTools interface is already running", op.Exclusive)
		}
	}
	id := uuid.NewString()
	ctx, cancel := context.WithTimeout(context.Background(), op.timeout())
	if p != nil {
		ctx = WithPrincipal(ctx, p)
	}
	j := &job{
		op:     op,
		cancel: cancel,
		done:   make(chan struct{}),
		view: JobView{
			ID: id, Operation: op.ID, Status: JobQueued, CreatedAt: time.Now().UTC(),
			Links: JobLinks{Self: "/api/v1/jobs/" + id, Events: "/api/v1/jobs/" + id + "/events", Cancel: "/api/v1/jobs/" + id + "/cancel"},
		},
	}
	if p != nil {
		j.view.KeyID, j.view.KeyName, j.view.Source = p.KeyID, p.Name, p.Source
	}
	m.jobs[id] = j
	m.order = append(m.order, id)
	m.prune()
	m.mu.Unlock()
	m.store.insertJob(j.view, input)

	go m.run(ctx, j, fn)
	return j, nil
}

func (m *JobManager) run(ctx context.Context, j *job, fn func(ctx context.Context) (any, error)) {
	defer j.cancel()
	now := time.Now().UTC()
	j.mu.Lock()
	j.view.Status = JobRunning
	j.view.StartedAt = &now
	started := j.view
	j.mu.Unlock()
	m.store.updateJob(started, 0)
	m.hub.publish("job:started", j.view.ID, map[string]any{"operation": j.op.ID})

	var (
		result any
		err    error
	)
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = Errorf(500, "internal_error", "job panicked")
			}
		}()
		result, err = fn(ctx)
	}()

	end := time.Now().UTC()
	j.mu.Lock()
	j.view.FinishedAt = &end
	switch {
	case err == nil && ctx.Err() == context.Canceled:
		j.view.Status = JobCancelled
		j.view.Result = result
	case err == nil:
		j.view.Status = JobSucceeded
		j.view.Result = result
		j.view.Percent = 100
	case ctx.Err() == context.Canceled:
		j.view.Status = JobCancelled
		j.view.Error = Errorf(499, "cancelled", "job cancelled")
	default:
		j.view.Status = JobFailed
		j.view.Error = asAPIError(err)
	}
	status := j.view.Status
	final := j.view
	j.mu.Unlock()
	m.store.updateJob(final, m.resultMax())
	m.hub.publish("job:"+status, j.view.ID, map[string]any{"operation": j.op.ID})
	close(j.done)
}

// attach associates an engine event with the running job of the same kind.
func (m *JobManager) attach(evt *Event) {
	if evt.JobID != "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.active() {
		for _, prefix := range j.op.EventPrefixes {
			if strings.HasPrefix(evt.Type, prefix) {
				evt.JobID = j.view.ID
				return
			}
		}
	}
}

// record stores an event in its job and updates progress.
func (m *JobManager) record(evt Event) {
	if evt.JobID == "" {
		return
	}
	m.mu.Lock()
	j := m.jobs[evt.JobID]
	m.mu.Unlock()
	if j == nil {
		return
	}
	j.mu.Lock()
	if len(j.events) < 5000 {
		j.events = append(j.events, evt)
	}
	if data, ok := evt.Data.(map[string]interface{}); ok {
		if p, ok := asInt(data["percent"]); ok && j.view.Status == JobRunning {
			j.view.Percent = p
		}
		if d, ok := asInt(data["done"]); ok {
			j.view.Done = d
		} else if d, ok := asInt(data["processed"]); ok {
			j.view.Done = d
		}
		if t, ok := asInt(data["total"]); ok {
			j.view.Total = t
		}
		if msg, ok := data["message"].(string); ok {
			j.view.Message = msg
		}
	}
	j.mu.Unlock()
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	}
	return 0, false
}

func (m *JobManager) get(id string) *job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.jobs[id]
}

func (m *JobManager) list(p *Principal, status string) []JobView {
	keyFilter := ""
	if p != nil && !p.HasScope("api:admin") {
		keyFilter = p.KeyID
	}
	m.mu.Lock()
	ids := append([]string(nil), m.order...)
	m.mu.Unlock()
	out := []JobView{}
	seen := map[string]bool{}
	for i := len(ids) - 1; i >= 0; i-- {
		j := m.get(ids[i])
		if j == nil || !canSeeJob(p, j) {
			continue
		}
		v := j.snapshot(false)
		seen[v.ID] = true
		if status == "" || v.Status == status {
			out = append(out, v)
		}
	}
	// Jobs of previous runs (or pruned from memory) come from the history.
	if hist, ok := m.store.listJobs(keyFilter, status, 1000); ok {
		for _, v := range hist {
			if !seen[v.ID] {
				out = append(out, v)
			}
		}
		sort.SliceStable(out, func(a, b int) bool { return out[a].CreatedAt.After(out[b].CreatedAt) })
	}
	return out
}

// view returns a job from memory or from the history.
func (m *JobManager) view(id string, p *Principal) (JobView, *job, bool) {
	if j := m.get(id); j != nil {
		if !canSeeJob(p, j) {
			return JobView{}, nil, false
		}
		return j.snapshot(true), j, true
	}
	v, ok := m.store.loadJob(id)
	if !ok || (p != nil && !p.HasScope("api:admin") && v.KeyID != p.KeyID) {
		return JobView{}, nil, false
	}
	return v, nil, true
}

// shutdown refuses new jobs, cancels running ones and waits for them to end
// (or for the context to expire). Jobs still running are recorded as
// interrupted by the next start.
func (m *JobManager) shutdown(wait time.Duration) int {
	m.mu.Lock()
	m.closing = true
	active := m.active()
	m.mu.Unlock()
	for _, j := range active {
		j.cancel()
	}
	deadline := time.After(wait)
	left := 0
	for _, j := range active {
		select {
		case <-j.done:
		case <-deadline:
			left++
		}
	}
	return left
}

func canSeeJob(p *Principal, j *job) bool {
	if p == nil || p.HasScope("api:admin") {
		return true
	}
	return j.view.KeyID == p.KeyID
}

func (m *JobManager) cancelJob(id string) bool {
	j := m.get(id)
	if j == nil {
		return false
	}
	j.mu.Lock()
	st := j.view.Status
	j.mu.Unlock()
	if st != JobQueued && st != JobRunning {
		return false
	}
	j.cancel()
	if j.op.Exclusive != "" && m.stopTask != nil {
		m.stopTask(j.op.Exclusive)
	}
	return true
}

// prune drops the oldest finished jobs beyond retention. Caller holds m.mu.
func (m *JobManager) prune() {
	if len(m.order) <= m.retention {
		return
	}
	var keep []string
	excess := len(m.order) - m.retention
	for _, id := range m.order {
		j := m.jobs[id]
		finished := j.view.Status != JobQueued && j.view.Status != JobRunning
		if excess > 0 && finished {
			delete(m.jobs, id)
			excess--
			continue
		}
		keep = append(keep, id)
	}
	m.order = keep
}

// stats summarizes jobs for the activity view.
func (m *JobManager) stats() map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]int{}
	for _, j := range m.jobs {
		out[j.view.Status]++
	}
	return out
}

// Hub fans out events to SSE subscribers and keeps a replay buffer.
type Hub struct {
	mu     sync.Mutex
	seq    int64
	buffer []Event
	subs   map[chan Event]struct{}
	jobs   *JobManager
}

func newHub() *Hub { return &Hub{subs: map[chan Event]struct{}{}} }

// Publish broadcasts an engine event (called by the NetTools application).
func (h *Hub) Publish(name string, data any) { h.publish(name, "", data) }

func (h *Hub) publish(name, jobID string, data any) {
	evt := Event{Type: name, JobID: jobID, Time: time.Now().UTC(), Data: data}
	if h.jobs != nil {
		h.jobs.attach(&evt)
	}
	h.mu.Lock()
	h.seq++
	evt.Seq = h.seq
	h.buffer = append(h.buffer, evt)
	if len(h.buffer) > 2000 {
		h.buffer = h.buffer[len(h.buffer)-2000:]
	}
	subs := make([]chan Event, 0, len(h.subs))
	for c := range h.subs {
		subs = append(subs, c)
	}
	h.mu.Unlock()
	if h.jobs != nil {
		h.jobs.record(evt)
	}
	for _, c := range subs {
		select {
		case c <- evt:
		default: // slow subscriber: drop rather than block the engine
		}
	}
}

func (h *Hub) subscribe(after int64) (chan Event, []Event) {
	c := make(chan Event, 512)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subs[c] = struct{}{}
	var replay []Event
	if after > 0 {
		for _, e := range h.buffer {
			if e.Seq > after {
				replay = append(replay, e)
			}
		}
	}
	return c, replay
}

func (h *Hub) unsubscribe(c chan Event) {
	h.mu.Lock()
	delete(h.subs, c)
	h.mu.Unlock()
}

func (h *Hub) subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

func (h *Hub) jobEvents(id string) []Event {
	j := h.jobs.get(id)
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	out := append([]Event(nil), j.events...)
	sort.Slice(out, func(a, b int) bool { return out[a].Seq < out[b].Seq })
	return out
}
