package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"nettools/internal/db/models"
)

const (
	confirmationTTL = 15 * time.Minute
	approvalTTL     = 24 * time.Hour
)

// confirmationFingerprint binds a confirmation to the operation, its exact
// input and its preview (resolved targets, commands, before/after state).
func confirmationFingerprint(opID string, input, preview any) string {
	in, _ := json.Marshal(input)
	pv, _ := json.Marshal(preview)
	h := sha256.New()
	h.Write([]byte(opID))
	h.Write([]byte{0})
	h.Write(in)
	h.Write([]byte{0})
	h.Write(pv)
	return hex.EncodeToString(h.Sum(nil))
}

// checkConfirmation enforces the confirmation of a destructive operation.
// Without a valid token, it issues one bound to the exact request and returns
// 428 with the preview. A token is single-use, tied to the key, the operation,
// the content and the targets; for keys that require approval it only becomes
// usable once an administrator approved it.
func (s *Server) checkConfirmation(ctx context.Context, c call) *Error {
	op, p := c.op, c.principal
	var preview any
	if op.dryRun != nil {
		tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		pv, err := op.dryRun(tctx, c.input)
		cancel()
		if err != nil {
			return asAPIError(err)
		}
		preview = pv
	}
	fp := confirmationFingerprint(op.ID, c.input, preview)
	token := c.confirm
	if b, err := strconv.ParseBool(token); err == nil && b {
		token = "" // legacy confirm=true: a bound token is now required
	}
	if token != "" {
		rec, ok := s.store.getConfirmation(token)
		switch {
		case !ok || rec.KeyID != p.KeyID || rec.Operation != op.ID:
			return s.issueConfirmation(c, fp, preview, "confirmation_invalid",
				"unknown confirmation token for this key and operation; review the new preview and confirm with the new token")
		case rec.Fingerprint != fp:
			return s.issueConfirmation(c, fp, preview, "confirmation_mismatch",
				"the request, its content or its targets changed since the preview: review the new preview and confirm with the new token")
		case rec.Status == "pending" && time.Now().Before(rec.ExpiresAt):
			e := Errorf(http.StatusPreconditionRequired, "approval_pending",
				"an administrator has not approved this operation yet; poll GET /api/v1/approvals/%s", token)
			e.Details = map[string]any{"confirmation_token": token, "status": "pending", "expires_at": rec.ExpiresAt}
			return e
		case rec.Status == "rejected":
			e := Errorf(http.StatusForbidden, "approval_rejected", "an administrator rejected this operation")
			e.Details = map[string]any{"confirmation_token": token, "decided_by": rec.DecidedBy}
			return e
		case rec.Status == "used":
			return Errorf(http.StatusConflict, "confirmation_used", "this confirmation token was already used; a confirmation authorizes a single execution")
		}
		if s.store.transition(token, "ready", "used", "") {
			return nil
		}
		return s.issueConfirmation(c, fp, preview, "confirmation_expired", "the confirmation token expired; confirm again with the new token")
	}
	return s.issueConfirmation(c, fp, preview, "confirmation_required",
		op.ID+" is destructive: review the preview, then repeat the same call with confirm=<confirmation_token>")
}

func (s *Server) issueConfirmation(c call, fp string, preview any, code, msg string) *Error {
	op, p := c.op, c.principal
	approval := p.RequireApproval
	status, ttl := "ready", confirmationTTL
	if approval {
		status, ttl = "pending", approvalTTL
	}
	summary, _ := json.Marshal(map[string]any{"operation": op.ID, "summary": op.Summary, "risk": op.Risk,
		"request": redactFields(c.input), "preview": preview})
	rec, err := s.store.createConfirmation(models.APIConfirmation{KeyID: p.KeyID, KeyName: p.Name, Operation: op.ID,
		Fingerprint: fp, Summary: string(summary), Status: status, ExpiresAt: time.Now().UTC().Add(ttl)})
	if err != nil {
		return Errorf(http.StatusServiceUnavailable, "unavailable", "confirmation store unavailable")
	}
	e := Errorf(http.StatusPreconditionRequired, code, "%s", msg)
	details := map[string]any{
		"operation": op.ID, "confirmation_token": rec.ID, "expires_at": rec.ExpiresAt, "approval_required": approval,
		"how_to_confirm": "repeat the identical call with query parameter confirm=<token>, header X-NetTools-Confirm: <token>, or MCP argument confirm=<token>",
	}
	if approval {
		details["how_to_confirm"] = "wait until an administrator approves it (GET /api/v1/approvals/<token> shows status=ready), then repeat the identical call with confirm=<token>"
		s.hub.Publish("approval:requested", map[string]any{"token_prefix": rec.ID[:12], "operation": op.ID, "key": p.Name})
	}
	if preview != nil {
		details["preview"] = preview
	}
	e.Details = details
	if s.opts.Audit != nil && approval {
		s.audit("api.approval.requested", p.KeyID, map[string]any{"operation": op.ID, "key": p.Name}, "success", 0)
	}
	return e
}

// DecideConfirmation approves or rejects a pending confirmation. by names the
// approver (key name, or "interface" for the local administrator).
func (s *Server) DecideConfirmation(token string, approve bool, by string, approverKeyID string) (Confirmation, error) {
	rec, ok := s.store.getConfirmation(token)
	if !ok {
		return Confirmation{}, NotFound("approval %s not found", token)
	}
	if approverKeyID != "" && approverKeyID == rec.KeyID {
		return Confirmation{}, Forbidden("a key cannot approve its own operations")
	}
	to := "rejected"
	if approve {
		to = "ready"
	}
	if !s.store.transition(token, "pending", to, by) {
		return Confirmation{}, Conflict("approval %s is not pending (already decided or expired)", token)
	}
	if approve {
		// The agent must execute within the normal confirmation window.
		s.extendConfirmation(token)
	}
	s.audit("api.approval."+map[bool]string{true: "approved", false: "rejected"}[approve], rec.KeyID,
		map[string]any{"operation": rec.Operation, "key": rec.KeyName, "by": by}, "success", 0)
	s.hub.Publish("approval:decided", map[string]any{"token_prefix": token[:12], "operation": rec.Operation, "status": to})
	updated, _ := s.store.getConfirmation(token)
	return confirmationOf(updated), nil
}

func (s *Server) extendConfirmation(token string) {
	if d := s.store.gdb(); d != nil {
		d.Model(&models.APIConfirmation{}).Where("id = ?", token).Update("expires_at", time.Now().UTC().Add(confirmationTTL))
		return
	}
	s.store.mu.Lock()
	if r, ok := s.store.cfm[token]; ok {
		r.ExpiresAt = time.Now().UTC().Add(confirmationTTL)
	}
	s.store.mu.Unlock()
}

// Approvals lists confirmations (all of them, for the local administrator).
func (s *Server) Approvals(status string) []Confirmation {
	return s.store.listConfirmations("", status)
}

// ApprovalInput identifies a confirmation token.
type ApprovalInput struct {
	Token string `json:"token" in:"path" required:"true"`
}

// ApprovalListInput filters approvals.
type ApprovalListInput struct {
	Status string `json:"status" enum:"pending,ready,used,rejected,expired"`
}

// ApprovalDecision approves or rejects a pending operation.
type ApprovalDecision struct {
	Token   string `json:"token" in:"path" required:"true"`
	Approve bool   `json:"approve" doc:"true approves, false rejects."`
}

func (s *Server) registerApprovals() {
	s.reg.Add(
		Define(Operation{ID: "approvals.list", Method: "GET", Path: "/approvals", Tag: "approvals", Scope: "authenticated", Risk: RiskRead, GroupAware: true, Paginated: true, Idempotent: true,
			Summary: "Lister les confirmations et approbations", Description: "Jetons de confirmation des opérations destructives. Une clé non administratrice ne voit que les siens."},
			func(ctx context.Context, in *ApprovalListInput) ([]Confirmation, error) {
				p := PrincipalFrom(ctx)
				key := p.KeyID
				if p.HasScope("api:admin") {
					key = ""
				}
				out := s.store.listConfirmations(key, "")
				if in.Status == "" {
					return out, nil
				}
				filtered := []Confirmation{}
				for _, c := range out {
					if c.Status == in.Status {
						filtered = append(filtered, c)
					}
				}
				return filtered, nil
			}),
		Define(Operation{ID: "approvals.get", Method: "GET", Path: "/approvals/{token}", Tag: "approvals", Scope: "authenticated", Risk: RiskRead, GroupAware: true, Idempotent: true,
			Summary: "Consulter une approbation", Description: "Statut d'un jeton de confirmation : pending (en attente d'un administrateur), ready (utilisable une fois), used, rejected, expired."},
			func(ctx context.Context, in *ApprovalInput) (Confirmation, error) {
				p := PrincipalFrom(ctx)
				rec, ok := s.store.getConfirmation(in.Token)
				if !ok || (rec.KeyID != p.KeyID && !p.HasScope("api:admin")) {
					return Confirmation{}, NotFound("approval not found")
				}
				return confirmationOf(rec), nil
			}),
		Define(Operation{ID: "approvals.decide", Method: "POST", Path: "/approvals/{token}/decide", Tag: "approvals", Scope: "api:admin", Risk: RiskWrite,
			Summary: "Approuver ou refuser une opération", Description: "Décision humaine sur une opération destructive en attente. Une clé ne peut pas approuver ses propres demandes."},
			func(ctx context.Context, in *ApprovalDecision) (Confirmation, error) {
				p := PrincipalFrom(ctx)
				return s.DecideConfirmation(strings.TrimSpace(in.Token), in.Approve, "clé "+p.Name, p.KeyID)
			}),
	)
}
