package api

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// Config is the API server configuration, stored in api.json.
type Config struct {
	Enabled       bool     `json:"enabled" doc:"Start the API server with NetTools."`
	ListenAddress string   `json:"listen_address" doc:"Address to bind; 127.0.0.1 (default) keeps the API local."`
	Port          int      `json:"port" min:"1" maxval:"65535"`
	TLSCertFile   string   `json:"tls_cert_file" doc:"PEM certificate, mandatory for a non-loopback address."`
	TLSKeyFile    string   `json:"tls_key_file" doc:"PEM private key, mandatory for a non-loopback address."`
	AllowedCIDRs  []string `json:"allowed_cidrs" doc:"Optional client networks allowed to connect; empty means any (loopback only by default)."`
	// DisableConfirmation removes the confirm=true requirement of destructive
	// operations. Keep it false unless an orchestrator handles approvals.
	DisableConfirmation bool  `json:"disable_confirmation"`
	RateLimitPerMinute  int   `json:"rate_limit_per_minute" doc:"Requests per minute and per key (default 240)."`
	MaxConcurrentJobs   int   `json:"max_concurrent_jobs" doc:"Maximum simultaneous API jobs (default 4)."`
	MaxBodyBytes        int64 `json:"max_body_bytes" doc:"Maximum request body size (default 10 MiB)."`
	// Retention of the persistent job history.
	JobRetentionDays int `json:"job_retention_days" doc:"Days a finished API job is kept (default 30)."`
	JobRetentionMax  int `json:"job_retention_max" doc:"Maximum finished API jobs kept (default 2000)."`
	ResultMaxBytes   int `json:"result_max_bytes" doc:"Largest job result kept in the history (default 1 MiB); larger results stay available until restart only."`
}

// DefaultConfig returns the secure default: disabled, loopback only.
func DefaultConfig() Config {
	return Config{ListenAddress: "127.0.0.1", Port: 8742, RateLimitPerMinute: 240, MaxConcurrentJobs: 4, MaxBodyBytes: 10 << 20,
		JobRetentionDays: 30, JobRetentionMax: 2000, ResultMaxBytes: 1 << 20}
}

// Normalize fills defaults.
func (c *Config) Normalize() {
	d := DefaultConfig()
	if strings.TrimSpace(c.ListenAddress) == "" {
		c.ListenAddress = d.ListenAddress
	}
	c.ListenAddress = strings.TrimSpace(c.ListenAddress)
	if c.Port == 0 {
		c.Port = d.Port
	}
	if c.RateLimitPerMinute <= 0 {
		c.RateLimitPerMinute = d.RateLimitPerMinute
	}
	if c.MaxConcurrentJobs <= 0 {
		c.MaxConcurrentJobs = d.MaxConcurrentJobs
	}
	if c.MaxBodyBytes <= 0 {
		c.MaxBodyBytes = d.MaxBodyBytes
	}
	if c.JobRetentionDays <= 0 {
		c.JobRetentionDays = d.JobRetentionDays
	}
	if c.JobRetentionMax <= 0 {
		c.JobRetentionMax = d.JobRetentionMax
	}
	if c.ResultMaxBytes <= 0 {
		c.ResultMaxBytes = d.ResultMaxBytes
	}
}

// Loopback reports whether the server only listens locally.
func (c Config) Loopback() bool {
	if strings.EqualFold(c.ListenAddress, "localhost") {
		return true
	}
	ip := net.ParseIP(c.ListenAddress)
	return ip != nil && ip.IsLoopback()
}

// TLS reports whether TLS is configured.
func (c Config) TLS() bool { return c.TLSCertFile != "" && c.TLSKeyFile != "" }

// Addr returns host:port.
func (c Config) Addr() string { return net.JoinHostPort(c.ListenAddress, strconv.Itoa(c.Port)) }

// BaseURL returns the URL clients should use.
func (c Config) BaseURL() string {
	scheme := "http"
	if c.TLS() {
		scheme = "https"
	}
	host := c.ListenAddress
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, strconv.Itoa(c.Port)))
}

// Validate enforces the security policy.
func (c Config) Validate() error {
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port invalide: %d", c.Port)
	}
	if !c.Loopback() && net.ParseIP(c.ListenAddress) == nil {
		return fmt.Errorf("adresse d'écoute invalide: %s", c.ListenAddress)
	}
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return fmt.Errorf("le certificat et la clé TLS doivent être fournis ensemble")
	}
	if !c.Loopback() && !c.TLS() {
		return fmt.Errorf("l'écoute sur %s (non locale) exige un certificat et une clé TLS", c.ListenAddress)
	}
	if c.TLS() {
		for _, f := range []string{c.TLSCertFile, c.TLSKeyFile} {
			if _, err := os.Stat(f); err != nil {
				return fmt.Errorf("fichier TLS inaccessible: %s", f)
			}
		}
	}
	for _, cidr := range c.AllowedCIDRs {
		if _, _, err := net.ParseCIDR(strings.TrimSpace(cidr)); err != nil {
			return fmt.Errorf("réseau autorisé invalide: %s", cidr)
		}
	}
	return nil
}

// LoadConfig reads api.json, returning defaults when it does not exist.
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig(), fmt.Errorf("api.json invalide: %w", err)
	}
	cfg.Normalize()
	return cfg, nil
}

// SaveConfig writes api.json with restrictive permissions.
func SaveConfig(path string, cfg Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
