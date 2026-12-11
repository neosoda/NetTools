package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"sync"
	"time"

	"nettools/internal/db/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// KeyView is the public description of an API key (never the secret).
type KeyView struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Prefix        string     `json:"prefix" doc:"Non-secret identifier shown in logs, e.g. ntk_ab12cd34."`
	Scopes        []string   `json:"scopes"`
	AllowedGroups []string   `json:"allowed_group_ids" doc:"Device groups the key is limited to; empty means all."`
	CreatedAt     time.Time  `json:"created_at"`
	ExpiresAt     *time.Time `json:"expires_at"`
	RevokedAt     *time.Time `json:"revoked_at"`
	LastUsedAt    *time.Time `json:"last_used_at"`
	LastUsedIP    string     `json:"last_used_ip"`
	Active        bool       `json:"active"`
	// RequireApproval: destructive operations wait for an administrator's approval.
	RequireApproval bool `json:"require_approval"`
}

// CreateKeyRequest describes a new key.
type CreateKeyRequest struct {
	Name          string   `json:"name" required:"true" max:"100" doc:"Label of the key (client, agent, script...)."`
	Scopes        []string `json:"scopes" required:"true" doc:"Scopes or presets: read, operator, admin, or explicit scopes such as inventory:read."`
	AllowedGroups []string `json:"allowed_group_ids" doc:"Optional device group IDs the key is restricted to."`
	ExpiresInDays int      `json:"expires_in_days" min:"1" maxval:"3650" doc:"Optional lifetime in days; 0 means no expiry."`
	// RequireApproval forces a human approval (API page or approvals.decide)
	// before any destructive operation of this key runs. Recommended for AI agents.
	RequireApproval bool `json:"require_approval" doc:"Destructive operations of this key wait for an administrator's approval (recommended for AI agents)."`
}

// CreatedKey is returned once, with the clear secret.
type CreatedKey struct {
	Key  string  `json:"key" doc:"Clear API key. It is displayed only once and cannot be retrieved later."`
	Info KeyView `json:"info"`
}

// KeyStore persists API keys in the NetTools database.
type KeyStore struct {
	db       func() *gorm.DB
	mu       sync.Mutex
	lastSeen map[string]time.Time
}

// NewKeyStore creates a store using the database returned by db.
func NewKeyStore(db func() *gorm.DB) *KeyStore {
	return &KeyStore{db: db, lastSeen: map[string]time.Time{}}
}

const keyAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func randomString(n int) (string, error) {
	var sb strings.Builder
	max := big.NewInt(int64(len(keyAlphabet)))
	for i := 0; i < n; i++ {
		x, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		sb.WriteByte(keyAlphabet[x.Int64()])
	}
	return sb.String(), nil
}

func hashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// Create generates and stores a key. The clear key is returned once.
func (s *KeyStore) Create(req CreateKeyRequest) (*CreatedKey, error) {
	database := s.db()
	if database == nil {
		return nil, errors.New("database not ready")
	}
	if err := validateInput(&req); err != nil {
		return nil, err
	}
	scopes, err := ExpandScopes(req.Scopes)
	if err != nil {
		return nil, err
	}
	prefixPart, err := randomString(8)
	if err != nil {
		return nil, err
	}
	secretPart, err := randomString(40)
	if err != nil {
		return nil, err
	}
	prefix := "ntk_" + prefixPart
	clear := prefix + "_" + secretPart
	scopesJSON, _ := json.Marshal(scopes)
	groups := req.AllowedGroups
	if groups == nil {
		groups = []string{}
	}
	groupsJSON, _ := json.Marshal(groups)
	key := models.APIKey{
		ID:              uuid.NewString(),
		Name:            strings.TrimSpace(req.Name),
		Prefix:          prefix,
		Hash:            hashKey(clear),
		Scopes:          string(scopesJSON),
		AllowedGroups:   string(groupsJSON),
		RequireApproval: req.RequireApproval,
	}
	if req.ExpiresInDays > 0 {
		exp := time.Now().Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour)
		key.ExpiresAt = &exp
	}
	if err := database.Create(&key).Error; err != nil {
		return nil, err
	}
	return &CreatedKey{Key: clear, Info: viewOf(key)}, nil
}

func viewOf(k models.APIKey) KeyView {
	v := KeyView{
		ID: k.ID, Name: k.Name, Prefix: k.Prefix, CreatedAt: k.CreatedAt,
		ExpiresAt: k.ExpiresAt, RevokedAt: k.RevokedAt, LastUsedAt: k.LastUsedAt, LastUsedIP: k.LastUsedIP,
		Scopes: []string{}, AllowedGroups: []string{}, RequireApproval: k.RequireApproval,
	}
	_ = json.Unmarshal([]byte(k.Scopes), &v.Scopes)
	_ = json.Unmarshal([]byte(k.AllowedGroups), &v.AllowedGroups)
	v.Active = k.RevokedAt == nil && (k.ExpiresAt == nil || time.Now().Before(*k.ExpiresAt))
	return v
}

// List returns every key, newest first.
func (s *KeyStore) List() ([]KeyView, error) {
	database := s.db()
	if database == nil {
		return []KeyView{}, nil
	}
	var keys []models.APIKey
	if err := database.Order("created_at DESC").Find(&keys).Error; err != nil {
		return nil, err
	}
	out := make([]KeyView, 0, len(keys))
	for _, k := range keys {
		out = append(out, viewOf(k))
	}
	return out, nil
}

// Revoke disables a key permanently.
func (s *KeyStore) Revoke(id string) (*KeyView, error) {
	database := s.db()
	if database == nil {
		return nil, errors.New("database not ready")
	}
	var k models.APIKey
	if err := database.First(&k, "id = ?", id).Error; err != nil {
		return nil, err
	}
	if k.RevokedAt == nil {
		now := time.Now()
		k.RevokedAt = &now
		if err := database.Model(&k).Update("revoked_at", now).Error; err != nil {
			return nil, err
		}
	}
	v := viewOf(k)
	return &v, nil
}

// Authenticate validates a clear key and returns the caller.
func (s *KeyStore) Authenticate(clear, remoteIP string) (*Principal, error) {
	errInvalid := Errorf(401, "unauthorized", "invalid, expired or revoked API key")
	database := s.db()
	if database == nil {
		return nil, errInvalid
	}
	parts := strings.Split(clear, "_")
	if len(parts) != 3 || parts[0] != "ntk" || len(parts[1]) != 8 || len(parts[2]) != 40 {
		return nil, errInvalid
	}
	var k models.APIKey
	if err := database.First(&k, "prefix = ?", parts[0]+"_"+parts[1]).Error; err != nil {
		return nil, errInvalid
	}
	if subtle.ConstantTimeCompare([]byte(k.Hash), []byte(hashKey(clear))) != 1 {
		return nil, errInvalid
	}
	v := viewOf(k)
	if !v.Active {
		return nil, errInvalid
	}
	s.touch(k.ID, remoteIP)
	return &Principal{KeyID: k.ID, Name: k.Name, Scopes: v.Scopes, AllowedGroups: v.AllowedGroups, RequireApproval: k.RequireApproval}, nil
}

// touch records the last use at most once per minute per key.
func (s *KeyStore) touch(id, ip string) {
	s.mu.Lock()
	last := s.lastSeen[id]
	now := time.Now()
	if now.Sub(last) < time.Minute {
		s.mu.Unlock()
		return
	}
	s.lastSeen[id] = now
	s.mu.Unlock()
	if database := s.db(); database != nil {
		database.Model(&models.APIKey{}).Where("id = ?", id).Updates(map[string]any{"last_used_at": now, "last_used_ip": ip})
	}
}
