package api

import (
	"context"
	"strings"
)

// Principal is the authenticated caller of an operation.
type Principal struct {
	KeyID         string   `json:"key_id"`
	Name          string   `json:"name"`
	Scopes        []string `json:"scopes"`
	AllowedGroups []string `json:"allowed_group_ids"`
	Source        string   `json:"source"` // rest|mcp|internal
	// RequireApproval: destructive operations need an administrator's approval.
	RequireApproval bool `json:"require_approval"`
}

// CanGrant reports whether the caller may delegate a scope to a new key: a key
// never creates a key more powerful than itself.
func (p *Principal) CanGrant(scope string) bool {
	if p == nil {
		return true // local administrator (interface, command line)
	}
	for _, s := range p.Scopes {
		if s == "*" || s == scope {
			return true
		}
	}
	if scope == "*" {
		return false
	}
	area, rest, _ := strings.Cut(scope, ":")
	if rest == "*" {
		for _, s := range p.Scopes {
			if s == area+":*" {
				return true
			}
		}
		return false
	}
	return p.HasScope(scope)
}

type principalKey struct{}

// WithPrincipal stores a principal in a context.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the caller, or nil for internal calls.
func PrincipalFrom(ctx context.Context) *Principal {
	p, _ := ctx.Value(principalKey{}).(*Principal)
	return p
}

// Restricted reports whether the caller is limited to some device groups.
func (p *Principal) Restricted() bool { return p != nil && len(p.AllowedGroups) > 0 }

// GroupAllowed reports whether a device group is accessible. The empty group
// ("unassigned") is never accessible to restricted keys.
func (p *Principal) GroupAllowed(groupID string) bool {
	if !p.Restricted() {
		return true
	}
	for _, g := range p.AllowedGroups {
		if g == groupID && groupID != "" {
			return true
		}
	}
	return false
}

// HasScope reports whether the caller holds a scope. "*" grants everything and
// "area:*" grants every scope of an area.
func (p *Principal) HasScope(scope string) bool {
	if p == nil {
		return false
	}
	return scopeGranted(p.Scopes, scope)
}

func scopeGranted(granted []string, scope string) bool {
	area, _, _ := strings.Cut(scope, ":")
	for _, s := range granted {
		if s == "*" || s == scope || s == area+":*" {
			return true
		}
	}
	return false
}

// ScopeInfo documents a scope.
type ScopeInfo struct {
	Scope       string `json:"scope"`
	Description string `json:"description"`
}

// ScopeCatalog lists every scope known to NetTools.
var ScopeCatalog = []ScopeInfo{
	{"inventory:read", "Lire les équipements, groupes et résultats de découverte."},
	{"inventory:write", "Créer, modifier, importer, affecter et supprimer des équipements et groupes."},
	{"credentials:read", "Lister les identifiants (jamais les secrets)."},
	{"credentials:write", "Créer, modifier et supprimer des identifiants chiffrés."},
	{"discovery:run", "Lancer des scans SNMP et tests SNMP vers le réseau."},
	{"backups:read", "Lister et comparer les sauvegardes, lire leur contenu masqué."},
	{"backups:run", "Lancer des sauvegardes SSH des configurations."},
	{"backups:raw", "Lire le contenu brut non masqué des sauvegardes."},
	{"commands:run", "Exécuter des commandes SSH et tests de connexion sur les équipements."},
	{"config:deploy", "Exécuter des playbooks (modification de configuration)."},
	{"playbooks:read", "Lire les playbooks."},
	{"playbooks:write", "Créer, modifier et supprimer des playbooks."},
	{"audit:read", "Lire les règles d'audit."},
	{"audit:run", "Lancer des audits de conformité."},
	{"audit:write", "Créer, modifier et supprimer des règles d'audit."},
	{"diff:run", "Comparer des textes de configuration."},
	{"scheduler:read", "Lire les tâches planifiées."},
	{"scheduler:write", "Créer, modifier, activer et supprimer des tâches planifiées."},
	{"scheduler:run", "Déclencher immédiatement une tâche planifiée."},
	{"logs:read", "Lire le journal d'audit et les fichiers journaux."},
	{"settings:read", "Lire les paramètres de NetTools."},
	{"settings:write", "Modifier les paramètres de NetTools."},
	{"jobs:read", "Suivre les tâches API (statut, événements, résultat)."},
	{"jobs:cancel", "Annuler des tâches API et les tâches en cours."},
	{"system:read", "Lire l'état du moteur, la santé et les métriques opérationnelles."},
	{"api:admin", "Administrer l'API : clés, approbations, activité de toutes les clés."},
	{"desktop:control", "Piloter le moteur depuis l'interface NetTools connectée (accès complet, réservé à l'interface)."},
}

// ScopePresets are the predefined permission profiles.
var ScopePresets = map[string][]string{
	"read": {"inventory:read", "credentials:read", "backups:read", "playbooks:read", "audit:read",
		"scheduler:read", "logs:read", "settings:read", "jobs:read", "diff:run", "system:read"},
	"operator": {"inventory:read", "credentials:read", "backups:read", "playbooks:read", "audit:read",
		"scheduler:read", "logs:read", "settings:read", "jobs:read", "diff:run", "system:read",
		"discovery:run", "backups:run", "audit:run", "commands:run", "scheduler:run", "jobs:cancel"},
	"admin": {"*"},
}

// ExpandScopes resolves presets ("read", "operator", "admin") and validates
// scopes. Unknown scopes are rejected.
func ExpandScopes(in []string) ([]string, error) {
	known := map[string]bool{"*": true}
	for _, s := range ScopeCatalog {
		known[s.Scope] = true
		area, _, _ := strings.Cut(s.Scope, ":")
		known[area+":*"] = true
	}
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, raw := range in {
		s := strings.TrimSpace(strings.ToLower(raw))
		if s == "" {
			continue
		}
		if preset, ok := ScopePresets[s]; ok {
			for _, p := range preset {
				add(p)
			}
			continue
		}
		if !known[s] {
			return nil, BadRequest("unknown scope %q", s)
		}
		add(s)
	}
	if len(out) == 0 {
		return nil, BadRequest("at least one scope is required")
	}
	return out, nil
}
