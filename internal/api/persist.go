package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"nettools/internal/db/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// persistence stores jobs, idempotency records and confirmations in the
// NetTools database so that they survive restarts. Without a database (unit
// tests of the registry only), it falls back to memory.
type persistence struct {
	db  func() *gorm.DB
	mu  sync.Mutex
	idm map[string]*models.APIIdempotency
	cfm map[string]*models.APIConfirmation
}

func newPersistence(db func() *gorm.DB) *persistence {
	return &persistence{db: db, idm: map[string]*models.APIIdempotency{}, cfm: map[string]*models.APIConfirmation{}}
}

func (p *persistence) gdb() *gorm.DB {
	if p == nil || p.db == nil {
		return nil
	}
	return p.db()
}

// ─── Jobs ───────────────────────────────────────────────────

const jobInterruptedMessage = "NetTools s'est arrêté pendant l'exécution : le résultat est inconnu et la tâche n'a pas été relancée. Vérifiez l'état des équipements avant toute nouvelle tentative."

func (p *persistence) insertJob(v JobView, input any) {
	d := p.gdb()
	if d == nil {
		return
	}
	raw, _ := json.Marshal(redactFields(input))
	row := models.APIJob{ID: v.ID, Operation: v.Operation, Status: v.Status, KeyID: v.KeyID, KeyName: v.KeyName,
		Source: v.Source, Input: string(raw), CreatedAt: v.CreatedAt}
	_ = d.Create(&row).Error
}

func (p *persistence) updateJob(v JobView, maxResult int) {
	d := p.gdb()
	if d == nil {
		return
	}
	updates := map[string]any{"status": v.Status, "percent": v.Percent, "message": v.Message,
		"started_at": v.StartedAt, "finished_at": v.FinishedAt}
	if v.FinishedAt != nil {
		if v.Result != nil {
			raw, err := json.Marshal(v.Result)
			switch {
			case err != nil:
			case maxResult > 0 && len(raw) > maxResult:
				updates["truncated"] = true
				updates["result"] = ""
			default:
				updates["result"] = string(raw)
			}
		}
		if v.Error != nil {
			raw, _ := json.Marshal(v.Error)
			updates["error"] = string(raw)
		}
	}
	_ = d.Model(&models.APIJob{}).Where("id = ?", v.ID).Updates(updates).Error
}

func jobViewOf(r models.APIJob, withResult bool) JobView {
	v := JobView{ID: r.ID, Operation: r.Operation, Status: r.Status, Percent: r.Percent, Message: r.Message,
		KeyID: r.KeyID, KeyName: r.KeyName, Source: r.Source, CreatedAt: r.CreatedAt.UTC(),
		StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, ResultTruncated: r.Truncated, Persisted: true,
		Links: JobLinks{Self: "/api/v1/jobs/" + r.ID, Events: "/api/v1/jobs/" + r.ID + "/events", Cancel: "/api/v1/jobs/" + r.ID + "/cancel"}}
	if withResult && r.Result != "" {
		v.Result = json.RawMessage(r.Result)
	}
	if r.Error != "" {
		var e Error
		if json.Unmarshal([]byte(r.Error), &e) == nil {
			v.Error = &e
		}
	}
	return v
}

func (p *persistence) loadJob(id string) (JobView, bool) {
	d := p.gdb()
	if d == nil {
		return JobView{}, false
	}
	var r models.APIJob
	if d.First(&r, "id = ?", id).Error != nil {
		return JobView{}, false
	}
	return jobViewOf(r, true), true
}

func (p *persistence) listJobs(keyID, status string, limit int) ([]JobView, bool) {
	d := p.gdb()
	if d == nil {
		return nil, false
	}
	q := d.Model(&models.APIJob{}).Order("created_at desc").Limit(limit)
	if keyID != "" {
		q = q.Where("key_id = ?", keyID)
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var rows []models.APIJob
	if q.Find(&rows).Error != nil {
		return nil, false
	}
	out := make([]JobView, 0, len(rows))
	for _, r := range rows {
		out = append(out, jobViewOf(r, false))
	}
	return out, true
}

// recover marks jobs left queued/running by a previous process as
// interrupted. They are never re-executed automatically.
func (p *persistence) recover() (jobs int64, idem int64) {
	d := p.gdb()
	if d == nil {
		return 0, 0
	}
	now := time.Now().UTC()
	errJSON, _ := json.Marshal(Errorf(http.StatusConflict, "interrupted", "%s", jobInterruptedMessage))
	res := d.Model(&models.APIJob{}).Where("status IN ?", []string{JobQueued, JobRunning}).
		Updates(map[string]any{"status": JobInterrupted, "finished_at": now, "error": string(errJSON)})
	jobs = res.RowsAffected
	res = d.Model(&models.APIIdempotency{}).Where("state = ?", "pending").Update("state", "interrupted")
	idem = res.RowsAffected
	d.Model(&models.APIConfirmation{}).Where("status IN ? AND expires_at < ?", []string{"pending", "ready"}, now).Update("status", "expired")
	return jobs, idem
}

// prune applies the retention policy.
func (p *persistence) prune(cfg Config) {
	d := p.gdb()
	now := time.Now().UTC()
	if d == nil {
		p.mu.Lock()
		for k, r := range p.idm {
			if now.Sub(r.CreatedAt) > idemTTL {
				delete(p.idm, k)
			}
		}
		p.mu.Unlock()
		return
	}
	finished := []string{JobSucceeded, JobFailed, JobCancelled, JobInterrupted}
	if cfg.JobRetentionDays > 0 {
		d.Where("status IN ? AND created_at < ?", finished, now.AddDate(0, 0, -cfg.JobRetentionDays)).Delete(&models.APIJob{})
	}
	if cfg.JobRetentionMax > 0 {
		var cutoff models.APIJob
		if d.Where("status IN ?", finished).Order("created_at desc").Offset(cfg.JobRetentionMax).First(&cutoff).Error == nil {
			d.Where("status IN ? AND created_at <= ?", finished, cutoff.CreatedAt).Delete(&models.APIJob{})
		}
	}
	d.Where("created_at < ?", now.Add(-idemTTL)).Delete(&models.APIIdempotency{})
	d.Where("created_at < ?", now.AddDate(0, 0, -7)).Delete(&models.APIConfirmation{})
}

// ─── Idempotency ────────────────────────────────────────────

const idemTTL = 24 * time.Hour

func idemID(keyID, opID, clientKey string) string {
	sum := sha256.Sum256([]byte(keyID + "|" + opID + "|" + clientKey))
	return hex.EncodeToString(sum[:])
}

// idemReserve atomically records a pending request. It returns the existing
// record when the key was already used (created=false).
func (p *persistence) idemReserve(id, fingerprint string) (models.APIIdempotency, bool, error) {
	rec := models.APIIdempotency{ID: id, Fingerprint: fingerprint, State: "pending", CreatedAt: time.Now().UTC()}
	d := p.gdb()
	if d == nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		if prev, ok := p.idm[id]; ok && time.Since(prev.CreatedAt) < idemTTL {
			return *prev, false, nil
		}
		p.idm[id] = &rec
		return rec, true, nil
	}
	res := d.Clauses(clause.OnConflict{DoNothing: true}).Create(&rec)
	if res.Error != nil {
		return rec, false, res.Error
	}
	if res.RowsAffected == 1 {
		return rec, true, nil
	}
	var prev models.APIIdempotency
	if err := d.First(&prev, "id = ?", id).Error; err != nil {
		return rec, false, err
	}
	if time.Since(prev.CreatedAt) >= idemTTL {
		// Expired: replace it.
		d.Delete(&prev)
		return p.idemReserve(id, fingerprint)
	}
	return prev, false, nil
}

func (p *persistence) idemComplete(id string, status int, body []byte, jobID string) {
	d := p.gdb()
	if d == nil {
		p.mu.Lock()
		if r, ok := p.idm[id]; ok {
			r.State, r.Status, r.Body, r.JobID = "done", status, body, jobID
		}
		p.mu.Unlock()
		return
	}
	d.Model(&models.APIIdempotency{}).Where("id = ?", id).
		Updates(map[string]any{"state": "done", "status": status, "body": body, "job_id": jobID})
}

func (p *persistence) idemRelease(id string) {
	d := p.gdb()
	if d == nil {
		p.mu.Lock()
		delete(p.idm, id)
		p.mu.Unlock()
		return
	}
	d.Delete(&models.APIIdempotency{}, "id = ?", id)
}

// ─── Confirmations ──────────────────────────────────────────

// Confirmation is the public view of a confirmation token.
type Confirmation struct {
	Token     string          `json:"token" doc:"Single-use token to send as confirm=<token>."`
	KeyID     string          `json:"key_id"`
	KeyName   string          `json:"key_name"`
	Operation string          `json:"operation"`
	Status    string          `json:"status" enum:"pending,ready,used,rejected,expired" doc:"pending = waiting for an administrator's approval."`
	Summary   json.RawMessage `json:"summary,omitempty" doc:"Exact request and preview bound to the token."`
	DecidedBy string          `json:"decided_by,omitempty"`
	DecidedAt *time.Time      `json:"decided_at,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	ExpiresAt time.Time       `json:"expires_at"`
}

func confirmationOf(r models.APIConfirmation) Confirmation {
	c := Confirmation{Token: r.ID, KeyID: r.KeyID, KeyName: r.KeyName, Operation: r.Operation, Status: r.Status,
		DecidedBy: r.DecidedBy, DecidedAt: r.DecidedAt, CreatedAt: r.CreatedAt.UTC(), ExpiresAt: r.ExpiresAt.UTC()}
	if r.Summary != "" {
		c.Summary = json.RawMessage(r.Summary)
	}
	if (c.Status == "pending" || c.Status == "ready") && time.Now().After(r.ExpiresAt) {
		c.Status = "expired"
	}
	return c
}

func newToken(prefix string) string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func (p *persistence) createConfirmation(r models.APIConfirmation) (models.APIConfirmation, error) {
	r.ID = newToken("ntc_")
	r.CreatedAt = time.Now().UTC()
	d := p.gdb()
	if d == nil {
		p.mu.Lock()
		p.cfm[r.ID] = &r
		p.mu.Unlock()
		return r, nil
	}
	return r, d.Create(&r).Error
}

func (p *persistence) getConfirmation(token string) (models.APIConfirmation, bool) {
	d := p.gdb()
	if d == nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		r, ok := p.cfm[token]
		if !ok {
			return models.APIConfirmation{}, false
		}
		return *r, true
	}
	var r models.APIConfirmation
	if d.First(&r, "id = ?", token).Error != nil {
		return r, false
	}
	return r, true
}

func (p *persistence) listConfirmations(keyID, status string) []Confirmation {
	var rows []models.APIConfirmation
	if d := p.gdb(); d != nil {
		q := d.Order("created_at desc").Limit(500)
		if keyID != "" {
			q = q.Where("key_id = ?", keyID)
		}
		if status != "" {
			q = q.Where("status = ?", status)
		}
		q.Find(&rows)
	} else {
		p.mu.Lock()
		for _, r := range p.cfm {
			if (keyID == "" || r.KeyID == keyID) && (status == "" || r.Status == status) {
				rows = append(rows, *r)
			}
		}
		p.mu.Unlock()
	}
	out := make([]Confirmation, 0, len(rows))
	for _, r := range rows {
		out = append(out, confirmationOf(r))
	}
	return out
}

// transition changes a confirmation status atomically (compare-and-set).
func (p *persistence) transition(token, from, to, by string) bool {
	now := time.Now().UTC()
	d := p.gdb()
	if d == nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		r, ok := p.cfm[token]
		if !ok || r.Status != from || now.After(r.ExpiresAt) {
			return false
		}
		r.Status = to
		if by != "" {
			r.DecidedBy, r.DecidedAt = by, &now
		}
		return true
	}
	updates := map[string]any{"status": to}
	if by != "" {
		updates["decided_by"], updates["decided_at"] = by, now
	}
	res := d.Model(&models.APIConfirmation{}).Where("id = ? AND status = ? AND expires_at > ?", token, from, now).Updates(updates)
	return res.Error == nil && res.RowsAffected == 1
}

var errNoDB = errors.New("database not ready")

// ─── Secret-safe summaries ──────────────────────────────────

var sensitiveField = []string{"password", "secret", "community", "passphrase", "private_key", "auth_pass", "priv_pass", "token"}

// redactFields returns a JSON-compatible copy of v where values of fields
// whose name looks sensitive are replaced.
func redactFields(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var generic any
	if json.Unmarshal(raw, &generic) != nil {
		return nil
	}
	return redactValue(generic)
}

func redactValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			lk := strings.ToLower(k)
			hidden := false
			for _, s := range sensitiveField {
				if strings.Contains(lk, s) {
					hidden = true
					break
				}
			}
			if hidden {
				if s, ok := val.(string); ok && s == "" {
					continue
				}
				t[k] = "<masqué>"
			} else {
				t[k] = redactValue(val)
			}
		}
	case []any:
		for i := range t {
			t[i] = redactValue(t[i])
		}
	}
	return v
}
