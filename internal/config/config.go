// Package config reads the relay settings from the environment.
//
// The service deliberately has no config file: everything is an environment
// variable with an MP_ prefix, so systemd, Docker and a shell run behave the
// same way. Validation happens once at startup and fails closed.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the fully validated runtime configuration.
type Config struct {
	// Listen accepts the data plane: TLS passthrough and terminated webhooks.
	Listen string

	// HTTPListen serves ACME HTTP-01 challenges and redirects to HTTPS.
	HTTPListen string

	// AdminListen is an optional loopback-only plain HTTP listener for the
	// panel (useful through an SSH tunnel). Empty disables it.
	AdminListen string

	// DBPath is the SQLite database file.
	DBPath string

	// SecretKey encrypts bot tokens and webhook secrets at rest.
	SecretKey []byte

	// AdminPassword is only used to bootstrap the first administrator.
	// After that the hash lives in the database and this value is ignored.
	AdminPassword string

	// AdminHost is the public hostname of the panel. Empty means the panel is
	// available only on AdminListen.
	AdminHost string

	// TelegramHost is the hostname that bots believe they are talking to.
	TelegramHost string

	// TelegramIPs pins the upstream addresses. Empty means resolve DNS.
	TelegramIPs []string

	// AllowCIDRs is the global passthrough allowlist. Empty and no per-bot
	// allowlist means passthrough is denied.
	AllowCIDRs []netip.Prefix

	// ACME settings for terminated TLS (panel and webhook domains).
	ACMEEmail   string
	ACMEStaging bool
	ACMECache   string

	// TLSCert/TLSKey optionally replace ACME with a static certificate,
	// which is handy for local runs and tests.
	TLSCert string
	TLSKey  string

	UpstreamTimeout time.Duration
	MaxWebhookBody  int64
	SessionTTL      time.Duration
	LogLevel        string
}

// Load reads and validates the configuration.
func Load() (Config, error) {
	c := Config{
		Listen:          env("MP_LISTEN", ":443"),
		HTTPListen:      envHTTPListen("MP_HTTP_LISTEN", ":80"),
		AdminListen:     env("MP_ADMIN_LISTEN", "127.0.0.1:8443"),
		DBPath:          env("MP_DB", "data/main-panel.db"),
		AdminHost:       strings.ToLower(strings.TrimSpace(os.Getenv("MP_ADMIN_HOST"))),
		TelegramHost:    strings.ToLower(env("MP_TELEGRAM_HOST", "api.telegram.org")),
		ACMEEmail:       strings.TrimSpace(os.Getenv("MP_ACME_EMAIL")),
		ACMEStaging:     envBool("MP_ACME_STAGING", false),
		ACMECache:       env("MP_ACME_CACHE", "data/acme"),
		TLSCert:         os.Getenv("MP_TLS_CERT"),
		TLSKey:          os.Getenv("MP_TLS_KEY"),
		UpstreamTimeout: envDuration("MP_UPSTREAM_TIMEOUT", 25*time.Second),
		MaxWebhookBody:  int64(envInt("MP_MAX_WEBHOOK_BODY", 1<<20)),
		SessionTTL:      envDuration("MP_SESSION_TTL", 12*time.Hour),
		LogLevel:        strings.ToLower(env("MP_LOG_LEVEL", "info")),
	}

	key, err := decodeKey(os.Getenv("MP_SECRET_KEY"))
	if err != nil {
		return Config{}, err
	}
	c.SecretKey = key
	c.AdminPassword = os.Getenv("MP_ADMIN_PASSWORD")

	for _, raw := range splitList(os.Getenv("MP_TELEGRAM_IPS")) {
		addr, err := netip.ParseAddr(raw)
		if err != nil {
			return Config{}, fmt.Errorf("MP_TELEGRAM_IPS: %q is not an IP address: %w", raw, err)
		}
		c.TelegramIPs = append(c.TelegramIPs, addr.String())
	}

	for _, raw := range splitList(os.Getenv("MP_ALLOW_CIDRS")) {
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			return Config{}, fmt.Errorf("MP_ALLOW_CIDRS: %q is not a CIDR: %w", raw, err)
		}
		c.AllowCIDRs = append(c.AllowCIDRs, p.Masked())
	}

	if err := c.validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

func (c Config) validate() error {
	var problems []string
	if c.Listen == "" {
		problems = append(problems, "MP_LISTEN is empty")
	}
	if c.DBPath == "" {
		problems = append(problems, "MP_DB is empty")
	}
	if c.TelegramHost == "" || !strings.Contains(c.TelegramHost, ".") {
		problems = append(problems, "MP_TELEGRAM_HOST must be a DNS name")
	}
	if len(c.SecretKey) != 32 {
		problems = append(problems, "MP_SECRET_KEY must decode to exactly 32 bytes")
	}
	if c.MaxWebhookBody < 1024 || c.MaxWebhookBody > 16<<20 {
		problems = append(problems, "MP_MAX_WEBHOOK_BODY must be between 1 KiB and 16 MiB")
	}
	if c.UpstreamTimeout < time.Second || c.UpstreamTimeout > 2*time.Minute {
		problems = append(problems, "MP_UPSTREAM_TIMEOUT must be between 1s and 2m")
	}
	if c.SessionTTL < 15*time.Minute || c.SessionTTL > 7*24*time.Hour {
		problems = append(problems, "MP_SESSION_TTL must be between 15m and 168h")
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		problems = append(problems, "MP_TLS_CERT and MP_TLS_KEY must be set together")
	}
	if c.AdminHost == "" && c.AdminListen == "" {
		problems = append(problems, "set MP_ADMIN_HOST or MP_ADMIN_LISTEN")
	}
	if len(problems) > 0 {
		return errors.New("invalid configuration: " + strings.Join(problems, "; "))
	}
	return nil
}

// HasStaticTLS reports whether a static certificate was configured.
func (c Config) HasStaticTLS() bool { return c.TLSCert != "" && c.TLSKey != "" }

func decodeKey(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("MP_SECRET_KEY is required: generate one with `openssl rand -base64 32`")
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		// Accept raw 32-byte values too, for people who paste a password.
		if len(raw) == 32 {
			return []byte(raw), nil
		}
		return nil, fmt.Errorf("MP_SECRET_KEY must be base64 (openssl rand -base64 32): %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("MP_SECRET_KEY must decode to 32 bytes, got %d", len(key))
	}
	return key, nil
}

func envHTTPListen(key, def string) string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	if raw == "off" || raw == "-" || raw == "none" {
		return ""
	}
	return raw
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if raw == "" {
		return def
	}
	switch raw {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}

func envInt(key string, def int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}

func envDuration(key string, def time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	v, err := time.ParseDuration(raw)
	if err != nil {
		return def
	}
	return v
}

func splitList(raw string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
