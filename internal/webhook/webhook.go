// Package webhook accepts Telegram updates on a public hostname and forwards
// them to the bot's own webhook endpoint.
//
// The relay terminates TLS here because Telegram needs a valid certificate for
// the hostname it posts to. The update body is streamed, never logged, and the
// original secret header is preserved so the bot keeps its own check.
package webhook

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/config"
	"github.com/DebilAnalovich-prog/main-panel/internal/store"
)

// Handler forwards updates.
type Handler struct {
	Cfg    config.Config
	Store  *store.DB
	Log    *slog.Logger
	Client *http.Client
	limit  *rateLimiter
}

// New builds a webhook handler.
func New(cfg config.Config, db *store.DB, log *slog.Logger) *Handler {
	return &Handler{
		Cfg:   cfg,
		Store: db,
		Log:   log,
		limit: newRateLimiter(30, 60),
		Client: &http.Client{
			Timeout: cfg.UpstreamTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
			Transport: &http.Transport{
				Proxy:                 nil,
				ForceAttemptHTTP2:     false,
				MaxIdleConns:          16,
				MaxIdleConnsPerHost:   8,
				IdleConnTimeout:       60 * time.Second,
				TLSHandshakeTimeout:   8 * time.Second,
				ResponseHeaderTimeout: cfg.UpstreamTimeout,
			},
		},
	}
}

// ServeHTTP implements http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := Host(r.Host)
	ctx := r.Context()

	bot, err := h.Store.BotByDomain(ctx, host)
	if err != nil {
		h.fail(w, http.StatusInternalServerError, "internal error")
		h.event(ctx, 0, "lookup failed: "+short(err))
		return
	}
	if bot == nil {
		h.fail(w, http.StatusNotFound, "unknown webhook host")
		return
	}
	if !h.limit.allow(host + "|" + ClientIP(r)) {
		h.fail(w, http.StatusTooManyRequests, "too many requests")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		h.fail(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if bot.UpstreamURL == "" {
		h.fail(w, http.StatusBadGateway, "bot has no upstream")
		h.event(ctx, bot.ID, "webhook received but upstream is empty")
		return
	}
	upstream, err := url.Parse(bot.UpstreamURL)
	if err != nil || upstream.Scheme != "https" || upstream.Host == "" {
		h.fail(w, http.StatusBadGateway, "bot upstream is invalid")
		h.event(ctx, bot.ID, "invalid upstream URL")
		return
	}

	body := http.MaxBytesReader(w, r.Body, h.Cfg.MaxWebhookBody)
	defer body.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, upstream.String(), body)
	if err != nil {
		h.fail(w, http.StatusBadGateway, "cannot build upstream request")
		return
	}
	req.ContentLength = r.ContentLength
	req.Header.Set("Content-Type", firstNonEmpty(r.Header.Get("Content-Type"), "application/json"))
	req.Header.Set("User-Agent", "main-panel-relay/1.0")
	if secret := r.Header.Get("X-Telegram-Bot-Api-Secret-Token"); secret != "" {
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
	}
	if ip := ClientIP(r); ip != "" {
		req.Header.Set("X-Forwarded-For", ip)
	}

	start := time.Now()
	resp, err := h.Client.Do(req)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			h.fail(w, http.StatusRequestEntityTooLarge, "update is too large")
			return
		}
		h.Log.Warn("upstream failed", "bot", bot.ID, "err", short(err), "ms", time.Since(start).Milliseconds())
		h.event(ctx, bot.ID, "upstream error: "+short(err))
		h.fail(w, http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer resp.Body.Close()

	w.Header().Set("Content-Type", firstNonEmpty(resp.Header.Get("Content-Type"), "application/json"))
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 64<<10))

	h.Log.Debug("webhook forwarded", "bot", bot.ID, "status", resp.StatusCode, "ms", time.Since(start).Milliseconds())
}

func (h *Handler) fail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg+"\n")
}

func (h *Handler) event(ctx context.Context, botID int64, msg string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	h.Store.AddEvent(ctx, "warn", "webhook", botID, msg)
}

type rateLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	buckets map[string]*rateBucket
	lastGC  time.Time
}

type rateBucket struct {
	tokens float64
	last   time.Time
}

func newRateLimiter(rate, burst float64) *rateLimiter {
	return &rateLimiter{rate: rate, burst: burst, buckets: make(map[string]*rateBucket), lastGC: time.Now()}
}

func (l *rateLimiter) allow(key string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.lastGC) > time.Minute {
		for k, b := range l.buckets {
			if now.Sub(b.last) > 10*time.Minute {
				delete(l.buckets, k)
			}
		}
		l.lastGC = now
	}
	b := l.buckets[key]
	if b == nil {
		b = &rateBucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * l.rate
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Host returns a lower-case host without a port.
func Host(raw string) string {
	if h, _, err := net.SplitHostPort(raw); err == nil {
		raw = h
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
}

// ClientIP returns the direct peer address without a port.
func ClientIP(r *http.Request) string {
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}

func short(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return fmt.Sprintf("%s", s)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
