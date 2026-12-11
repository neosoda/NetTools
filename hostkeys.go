package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"nettools/internal/api"
	"nettools/internal/db"
	"nettools/internal/db/models"
	"nettools/internal/logger"
	nssh "nettools/internal/ssh"

	"golang.org/x/crypto/ssh"
	"gorm.io/gorm/clause"
)

// SSH host key verification (trust on first use, persistent).
//
// Policies (settings.ssh_host_key_policy):
//   - tofu (default): the first key seen for host:port is recorded; a
//     different key later is refused until an administrator trusts it.
//   - strict: unknown keys are refused until an administrator trusts them.
//   - off: no verification (legacy behaviour, not recommended).
//
// A device can opt out explicitly with host_key_policy="legacy" for historic
// equipment whose key changes or cannot be pinned.

// HostKeyError is returned when a host key is unknown (strict) or changed.
type HostKeyError struct {
	Endpoint, Fingerprint, Expected string
	Changed                         bool
}

func (e *HostKeyError) Error() string {
	if e.Changed {
		return fmt.Sprintf("clé d'hôte SSH modifiée pour %s (reçue %s, attendue %s) : connexion refusée (possible interception ou équipement remplacé). Vérifiez puis approuvez la nouvelle clé (page API, Clés d'hôte SSH)", e.Endpoint, e.Fingerprint, e.Expected)
	}
	return fmt.Sprintf("clé d'hôte SSH inconnue pour %s (%s) : la politique « strict » exige son approbation préalable", e.Endpoint, e.Fingerprint)
}

func (a *App) currentHostKeyPolicy() string {
	if v, ok := a.hostKeyPolicy.Load().(string); ok && v != "" {
		return v
	}
	return "tofu"
}

func (a *App) installHostKeyVerifier() {
	if s, err := a.GetSettings(); err == nil {
		a.hostKeyPolicy.Store(s.SSHHostKeyPolicy)
		if err := setAutomationScope(s.AllowedNetworks); err != nil {
			logger.Error("périmètre réseau autorisé invalide", err)
		}
	}
	nssh.HostKeyVerifier = a.verifyHostKey
}

func (a *App) verifyHostKey(endpoint string, key ssh.PublicKey) error {
	policy := a.currentHostKeyPolicy()
	if policy == "off" || !db.Ready() {
		return nil
	}
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil {
		host = endpoint
	}
	var dev models.Device
	if db.DB.Select("host_key_policy").First(&dev, "ip = ?", host).Error == nil && dev.HostKeyPolicy == "legacy" {
		return nil
	}
	fp, typ := ssh.FingerprintSHA256(key), key.Type()
	now := time.Now().UTC()
	status := "trusted"
	rec := models.SSHHostKey{Endpoint: endpoint, KeyType: typ, Fingerprint: fp, Status: status, FirstSeenAt: now, LastSeenAt: now}
	if policy == "strict" {
		rec = models.SSHHostKey{Endpoint: endpoint, Status: "pending", PendingType: typ, PendingFingerprint: fp, FirstSeenAt: now, LastSeenAt: now}
	}
	res := db.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&rec)
	if res.Error == nil && res.RowsAffected == 1 {
		if policy == "strict" {
			logger.AuditAction(a.ctx, "ssh_hostkey_unknown", "ssh_host_key", endpoint, fp, "failure", 0)
			return &HostKeyError{Endpoint: endpoint, Fingerprint: fp}
		}
		logger.AuditAction(a.ctx, "ssh_hostkey_learned", "ssh_host_key", endpoint, fp, "success", 0)
		return nil
	}
	var known models.SSHHostKey
	if err := db.DB.First(&known, "endpoint = ?", endpoint).Error; err != nil {
		return fmt.Errorf("vérification de la clé d'hôte SSH impossible : %w", err)
	}
	if known.Fingerprint == fp && known.Fingerprint != "" {
		db.DB.Model(&known).Updates(map[string]any{"last_seen_at": now})
		return nil
	}
	db.DB.Model(&known).Updates(map[string]any{"pending_type": typ, "pending_fingerprint": fp, "last_seen_at": now,
		"status": map[bool]string{true: "mismatch", false: "pending"}[known.Fingerprint != ""]})
	logger.AuditAction(a.ctx, "ssh_hostkey_rejected", "ssh_host_key", endpoint, fp, "failure", 0)
	return &HostKeyError{Endpoint: endpoint, Fingerprint: fp, Expected: known.Fingerprint, Changed: known.Fingerprint != ""}
}

// SSHHostKeyView describes a known SSH endpoint.
type SSHHostKeyView struct {
	Endpoint           string    `json:"endpoint"`
	KeyType            string    `json:"key_type"`
	Fingerprint        string    `json:"fingerprint"`
	Status             string    `json:"status" enum:"trusted,mismatch,pending"`
	PendingType        string    `json:"pending_type,omitempty"`
	PendingFingerprint string    `json:"pending_fingerprint,omitempty"`
	FirstSeenAt        time.Time `json:"first_seen_at"`
	LastSeenAt         time.Time `json:"last_seen_at"`
}

func hostKeyView(r models.SSHHostKey) SSHHostKeyView {
	return SSHHostKeyView{Endpoint: r.Endpoint, KeyType: r.KeyType, Fingerprint: r.Fingerprint, Status: r.Status,
		PendingType: r.PendingType, PendingFingerprint: r.PendingFingerprint, FirstSeenAt: r.FirstSeenAt, LastSeenAt: r.LastSeenAt}
}

// GetSSHHostKeys lists the recorded SSH host keys (mismatches first).
func (a *App) GetSSHHostKeys() ([]SSHHostKeyView, error) {
	var rows []models.SSHHostKey
	if err := db.DB.Order("CASE status WHEN 'mismatch' THEN 0 WHEN 'pending' THEN 1 ELSE 2 END, endpoint").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]SSHHostKeyView, 0, len(rows))
	for _, r := range rows {
		out = append(out, hostKeyView(r))
	}
	return out, nil
}

// TrustSSHHostKey accepts the key currently presented by an endpoint. The
// expected fingerprint must be given, so that the administrator approves the
// exact key that was reviewed.
func (a *App) TrustSSHHostKey(endpoint, fingerprint string) (*SSHHostKeyView, error) {
	var rec models.SSHHostKey
	if err := db.DB.First(&rec, "endpoint = ?", strings.TrimSpace(endpoint)).Error; err != nil {
		return nil, err
	}
	if rec.PendingFingerprint == "" {
		return nil, errors.New("aucune nouvelle clé en attente pour cet équipement")
	}
	if rec.PendingFingerprint != strings.TrimSpace(fingerprint) {
		return nil, errors.New("l'empreinte fournie ne correspond pas à la clé en attente : vérifiez-la à nouveau")
	}
	old := rec.Fingerprint
	rec.KeyType, rec.Fingerprint, rec.Status = rec.PendingType, rec.PendingFingerprint, "trusted"
	rec.PendingType, rec.PendingFingerprint = "", ""
	if err := db.DB.Save(&rec).Error; err != nil {
		return nil, err
	}
	logger.AuditAction(a.ctx, "ssh_hostkey_trusted", "ssh_host_key", rec.Endpoint, fmt.Sprintf(`{"old":%q,"new":%q}`, old, rec.Fingerprint), "success", 0)
	v := hostKeyView(rec)
	return &v, nil
}

// ForgetSSHHostKey deletes a recorded key: the next connection learns it again
// (tofu) or requires an approval (strict).
func (a *App) ForgetSSHHostKey(endpoint string) error {
	res := db.DB.Delete(&models.SSHHostKey{}, "endpoint = ?", strings.TrimSpace(endpoint))
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("clé d'hôte inconnue")
	}
	logger.AuditAction(a.ctx, "ssh_hostkey_forgotten", "ssh_host_key", endpoint, "", "success", 0)
	return nil
}

// HostKeyTrustInput accepts the key presented by an endpoint.
type HostKeyTrustInput struct {
	Endpoint    string `json:"endpoint" required:"true" max:"300" doc:"host:port, as listed by ssh.hostkeys.list."`
	Fingerprint string `json:"fingerprint" required:"true" max:"200" doc:"SHA256 fingerprint of the presented key, checked out of band."`
}

// HostKeyEndpointInput designates an endpoint.
type HostKeyEndpointInput struct {
	Endpoint string `json:"endpoint" required:"true" max:"300" doc:"host:port."`
}

func (a *App) registerHostKeyOps(r *api.Registry) {
	r.Add(
		api.Define(api.Operation{ID: "ssh.hostkeys.list", Method: "GET", Path: "/ssh/host-keys", Tag: "commands", Scope: "inventory:read", Risk: api.RiskRead, Paginated: true, Idempotent: true,
			Summary: "Lister les clés d'hôte SSH", Description: "Empreintes des clés d'hôte SSH connues ; status mismatch = clé différente de celle enregistrée (connexion refusée), pending = clé inconnue en politique strict."},
			func(ctx context.Context, _ *api.NoInput) ([]SSHHostKeyView, error) { return a.GetSSHHostKeys() }),
		api.Define(api.Operation{ID: "ssh.hostkeys.trust", Method: "POST", Path: "/ssh/host-keys/trust", Tag: "commands", Scope: "credentials:write", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Approuver une clé d'hôte SSH", Description: "Accepte la clé présentée par un équipement (après remplacement légitime). L'empreinte fournie doit correspondre à la clé présentée."},
			func(ctx context.Context, in *HostKeyTrustInput) (*SSHHostKeyView, error) {
				v, err := a.TrustSSHHostKey(in.Endpoint, in.Fingerprint)
				if err != nil {
					return nil, api.BadRequest("%v", err)
				}
				return v, nil
			}),
		api.Define(api.Operation{ID: "ssh.hostkeys.forget", Method: "POST", Path: "/ssh/host-keys/forget", Tag: "commands", Scope: "credentials:write", Risk: api.RiskWrite, Idempotent: true,
			Summary: "Oublier une clé d'hôte SSH", Description: "Supprime l'empreinte enregistrée : la prochaine connexion l'apprendra (politique tofu) ou la mettra en attente (strict)."},
			func(ctx context.Context, in *HostKeyEndpointInput) (DeletedResult, error) {
				if err := a.ForgetSSHHostKey(in.Endpoint); err != nil {
					return DeletedResult{}, api.Errorf(404, "not_found", "%v", err)
				}
				return DeletedResult{ID: in.Endpoint, Deleted: true}, nil
			}),
	)
}
