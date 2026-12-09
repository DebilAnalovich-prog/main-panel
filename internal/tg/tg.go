// Package tg is a minimal Telegram Bot API client.
//
// It is used by the panel for getMe, setWebhook and getWebhookInfo, and by the
// health probe. The data plane never calls this package: bot traffic is relayed
// as opaque TLS.
package tg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/config"
)

// User is the subset of getMe we display.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

// WebhookInfo is the subset of getWebhookInfo we display.
type WebhookInfo struct {
	URL                  string   `json:"url"`
	HasCustomCertificate bool     `json:"has_custom_certificate"`
	PendingUpdateCount   int      `json:"pending_update_count"`
	LastErrorDate        int64    `json:"last_error_date"`
	LastErrorMessage     string   `json:"last_error_message"`
	IPAddress            string   `json:"ip_address"`
	AllowedUpdates       []string `json:"allowed_updates"`
}

// APIError is a Telegram-level error.
type APIError struct {
	Code        int
	Description string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram: %d %s", e.Code, e.Description)
}

// Client talks to api.telegram.org through pinned or resolved addresses.
type Client struct {
	HTTP   *http.Client
	Base   string
	host   string
	pinned []string

	mu       sync.Mutex
	resolved []string
	at       time.Time
}

// New builds a client from the relay configuration.
func New(cfg config.Config) *Client {
	c := &Client{
		Base:   "https://" + cfg.TelegramHost,
		host:   cfg.TelegramHost,
		pinned: append([]string(nil), cfg.TelegramIPs...),
	}
	tr := &http.Transport{
		Proxy:                 nil,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		DialContext:           c.dialContext,
	}
	c.HTTP = &http.Client{Transport: tr, Timeout: 30 * time.Second}
	return c
}

// Resolve returns the upstream addresses, refreshing DNS at most every 5 min.
func (c *Client) Resolve(ctx context.Context) ([]string, error) {
	if len(c.pinned) > 0 {
		return c.pinned, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.resolved) > 0 && time.Since(c.at) < 5*time.Minute {
		return append([]string(nil), c.resolved...), nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupHost(lookupCtx, c.host)
	if err != nil {
		if len(c.resolved) > 0 {
			return append([]string(nil), c.resolved...), nil
		}
		return nil, err
	}
	c.resolved, c.at = addrs, time.Now()
	return append([]string(nil), addrs...), nil
}

func (c *Client) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if host != c.host {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
	}
	addrs, err := c.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, ip := range addrs {
		d := &net.Dialer{Timeout: 4 * time.Second, KeepAlive: 30 * time.Second}
		conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no upstream addresses")
	}
	return nil, lastErr
}

// Probe checks that Telegram is reachable and returns the handshake time.
func (c *Client) Probe(ctx context.Context) (time.Duration, error) {
	addrs, err := c.Resolve(ctx)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	var lastErr error
	for _, ip := range addrs {
		d := &net.Dialer{Timeout: 4 * time.Second}
		conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, "443"))
		if err != nil {
			lastErr = err
			continue
		}
		_ = conn.Close()
		return time.Since(start), nil
	}
	if lastErr == nil {
		lastErr = errors.New("no upstream addresses")
	}
	return 0, lastErr
}

type envelope struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
	ErrorCode   int             `json:"error_code"`
}

func (c *Client) call(ctx context.Context, token, method string, params url.Values, out any) error {
	if !ValidToken(token) {
		return errors.New("telegram: malformed bot token")
	}
	endpoint := c.Base + "/bot" + token + "/" + method
	var body io.Reader
	if params != nil {
		body = strings.NewReader(params.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return redact(fmt.Errorf("telegram: build request: %w", err), token)
	}
	if params != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return redact(fmt.Errorf("telegram: %s: %w", method, err), token)
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, 4<<20)
	var env envelope
	if err := json.NewDecoder(limited).Decode(&env); err != nil {
		return redact(fmt.Errorf("telegram: %s: decode response: %w", method, err), token)
	}
	if !env.OK {
		desc := env.Description
		if desc == "" {
			desc = resp.Status
		}
		return &APIError{Code: env.ErrorCode, Description: redactString(strings.TrimSpace(desc), token)}
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return redact(fmt.Errorf("telegram: %s: decode result: %w", method, err), token)
		}
	}
	return nil
}

// GetMe calls getMe.
func (c *Client) GetMe(ctx context.Context, token string) (*User, error) {
	var u User
	if err := c.call(ctx, token, "getMe", nil, &u); err != nil {
		return nil, err
	}
	return &u, nil
}

// SetWebhook registers a webhook URL with a secret token.
func (c *Client) SetWebhook(ctx context.Context, token, webhookURL, secret string, dropPending bool) error {
	params := url.Values{"url": {webhookURL}}
	if secret != "" {
		params.Set("secret_token", secret)
	}
	if dropPending {
		params.Set("drop_pending_updates", "true")
	}
	return c.call(ctx, token, "setWebhook", params, nil)
}

// DeleteWebhook removes the webhook.
func (c *Client) DeleteWebhook(ctx context.Context, token string, dropPending bool) error {
	params := url.Values{}
	if dropPending {
		params.Set("drop_pending_updates", "true")
	}
	return c.call(ctx, token, "deleteWebhook", params, nil)
}

// GetWebhookInfo calls getWebhookInfo.
func (c *Client) GetWebhookInfo(ctx context.Context, token string) (*WebhookInfo, error) {
	var info WebhookInfo
	if err := c.call(ctx, token, "getWebhookInfo", nil, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

var tokenPattern = regexp.MustCompile(`^\d{5,}:[A-Za-z0-9_-]{20,}$`)

// ValidToken performs a cheap shape check before a token reaches the network.
func ValidToken(token string) bool { return tokenPattern.MatchString(strings.TrimSpace(token)) }

func redactString(s, token string) string {
	if token != "" {
		s = strings.ReplaceAll(s, token, "<redacted>")
	}
	return s
}

func redact(err error, token string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if token != "" {
		msg = strings.ReplaceAll(msg, token, "<redacted>")
	}
	return errors.New(msg)
}
