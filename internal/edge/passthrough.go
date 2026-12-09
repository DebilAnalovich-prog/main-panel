package edge

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/config"
	"github.com/DebilAnalovich-prog/main-panel/internal/store"
	"github.com/DebilAnalovich-prog/main-panel/internal/tg"
)

// Passthrough relays opaque TLS to Telegram.
//
// The relay never sees plaintext: the client's handshake and certificate
// validation are done end to end with Telegram. The only decision here is
// whether the source address is allowed and where to dial.
type Passthrough struct {
	cfg    config.Config
	log    *slog.Logger
	store  *store.DB
	tg     *tg.Client
	allow  []netip.Prefix
	sem    chan struct{}
	limit  *connLimiter
	denied *logGate

	dialUp func(context.Context) (net.Conn, error)
}

// NewPassthrough builds the passthrough handler.
func NewPassthrough(cfg config.Config, db *store.DB, log *slog.Logger) *Passthrough {
	p := &Passthrough{
		cfg: cfg, log: log, store: db, tg: tg.New(cfg),
		allow:  append([]netip.Prefix(nil), cfg.AllowCIDRs...),
		sem:    make(chan struct{}, 2048),
		limit:  newConnLimiter(2, 40),
		denied: newLogGate(10 * time.Second),
	}
	p.dialUp = p.dial
	return p
}

// Serve proxies one connection after the SNI peek. The reader already holds
// the ClientHello bytes, so copying from it replays them upstream exactly once.
func (p *Passthrough) Serve(conn net.Conn, br *bufio.Reader) {
	defer conn.Close()

	addr, ok := remoteAddr(conn)
	if !ok {
		p.log.Debug("passthrough: unparsable remote address", "remote", conn.RemoteAddr().String())
		return
	}
	if !allowed(p.allow, addr) {
		if p.denied.allow(addr.String()) {
			p.log.Warn("passthrough: source not allowed", "ip", addr.String())
			p.store.AddEvent(context.Background(), "warn", "passthrough", 0, "denied source "+addr.String())
		}
		return
	}
	if !p.limit.allow(addr.String()) {
		p.log.Warn("passthrough: rate limit", "ip", addr.String())
		return
	}
	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
	default:
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	upstream, err := p.dialUp(ctx)
	if err != nil {
		p.log.Warn("passthrough: dial upstream", "err", err)
		p.store.AddEvent(context.Background(), "error", "passthrough", 0, "dial upstream: "+shortErr(err))
		return
	}
	defer upstream.Close()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		copyAndHalfClose(upstream, br)
	}()
	go func() {
		defer wg.Done()
		copyAndHalfClose(conn, upstream)
	}()
	wg.Wait()
}

func (p *Passthrough) dial(ctx context.Context) (net.Conn, error) {
	addrs, err := p.tg.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, ip := range addrs {
		d := &net.Dialer{Timeout: 4 * time.Second, KeepAlive: 30 * time.Second}
		conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, "443"))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no Telegram addresses")
	}
	return nil, lastErr
}

func copyAndHalfClose(dst net.Conn, src io.Reader) {
	_, _ = io.Copy(dst, src)
	if tc, ok := dst.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
		return
	}
	_ = dst.Close()
}

func remoteAddr(c net.Conn) (netip.Addr, bool) {
	raw := c.RemoteAddr().String()
	if ap, err := netip.ParseAddrPort(raw); err == nil {
		return ap.Addr().Unmap(), true
	}
	host, _, err := net.SplitHostPort(raw)
	if err != nil {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func allowed(prefixes []netip.Prefix, addr netip.Addr) bool {
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

type bucket struct {
	tokens float64
	last   time.Time
}

type connLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	buckets map[string]*bucket
	lastGC  time.Time
}

func newConnLimiter(ratePerSecond, burst float64) *connLimiter {
	return &connLimiter{rate: ratePerSecond, burst: burst, buckets: make(map[string]*bucket), lastGC: time.Now()}
}

func (l *connLimiter) allow(key string) bool {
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
		b = &bucket{tokens: l.burst, last: now}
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

type logGate struct {
	mu   sync.Mutex
	gap  time.Duration
	last map[string]time.Time
}

func newLogGate(gap time.Duration) *logGate {
	return &logGate{gap: gap, last: make(map[string]time.Time)}
}

func (g *logGate) allow(key string) bool {
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if t, ok := g.last[key]; ok && now.Sub(t) < g.gap {
		return false
	}
	g.last[key] = now
	if len(g.last) > 1024 {
		for k, t := range g.last {
			if now.Sub(t) > g.gap {
				delete(g.last, k)
			}
		}
	}
	return true
}

func shortErr(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 160 {
		s = s[:160] + "..."
	}
	return s
}
