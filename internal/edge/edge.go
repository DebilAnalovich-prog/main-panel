// Package edge terminates or passes through TLS based on SNI.
package edge

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"

	"github.com/DebilAnalovich-prog/main-panel/internal/config"
	"github.com/DebilAnalovich-prog/main-panel/internal/sni"
	"github.com/DebilAnalovich-prog/main-panel/internal/store"
)

// CertManager serves certificates for terminated connections.
type CertManager struct {
	cfg    config.Config
	store  *store.DB
	log    *slog.Logger
	static *tls.Certificate
	acme   *autocert.Manager
}

// NewCertManager loads a static certificate or prepares ACME.
func NewCertManager(cfg config.Config, db *store.DB, log *slog.Logger) (*CertManager, error) {
	m := &CertManager{cfg: cfg, store: db, log: log}
	if cfg.HasStaticTLS() {
		cert, err := tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
		if err != nil {
			return nil, fmt.Errorf("edge: load static certificate: %w", err)
		}
		m.static = &cert
		return m, nil
	}
	m.acme = &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		Cache:      autocert.DirCache(cfg.ACMECache),
		Email:      cfg.ACMEEmail,
		HostPolicy: m.hostPolicy,
	}
	if cfg.ACMEStaging {
		m.acme.Client = &acme.Client{DirectoryURL: "https://acme-staging-v02.api.letsencrypt.org/directory"}
	}
	return m, nil
}

// GetCertificate implements tls.Config.GetCertificate.
func (m *CertManager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if m.static != nil {
		return m.static, nil
	}
	return m.acme.GetCertificate(hello)
}

func (m *CertManager) hostPolicy(ctx context.Context, host string) error {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return fmt.Errorf("edge: empty host")
	}
	if host == m.cfg.AdminHost {
		return nil
	}
	bot, err := m.store.BotByDomain(ctx, host)
	if err != nil {
		return fmt.Errorf("edge: host policy: %w", err)
	}
	if bot == nil {
		return fmt.Errorf("edge: host %q is not configured", host)
	}
	return nil
}

// HTTPHandler serves ACME challenges, falling back to next.
func (m *CertManager) HTTPHandler(next http.Handler) http.Handler {
	if m.acme != nil {
		return m.acme.HTTPHandler(next)
	}
	return next
}

// HTTPRedirect sends plain HTTP requests to HTTPS.
func HTTPRedirect(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if host == "" {
		http.NotFound(w, r)
		return
	}
	if i := strings.IndexByte(host, ':'); i > 0 {
		host = host[:i]
	}
	target := "https://" + host + r.URL.RequestURI()
	http.Redirect(w, r, target, http.StatusPermanentRedirect)
}

// connListener feeds already-terminated TLS connections into http.Server.
type connListener struct {
	addr net.Addr
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
}

func newConnListener(addr net.Addr) *connListener {
	return &connListener{addr: addr, ch: make(chan net.Conn, 128), done: make(chan struct{})}
}

func (l *connListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *connListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *connListener) Addr() net.Addr { return l.addr }

func (l *connListener) push(c net.Conn) bool {
	select {
	case l.ch <- c:
		return true
	case <-l.done:
		return false
	default:
		return false
	}
}

type sniKey struct{}

// sniConn remembers the SNI a terminated connection was accepted for.
type sniConn struct {
	net.Conn
	host string
}

// prefixConn replays bytes already buffered by the SNI peek.
type prefixConn struct {
	net.Conn
	r interface{ Read([]byte) (int, error) }
}

func (c *prefixConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// Server is the data plane.
type Server struct {
	cfg     config.Config
	store   *store.DB
	log     *slog.Logger
	certs   *CertManager
	admin   http.Handler
	webhook http.Handler
	pass    *Passthrough

	httpLn  *connListener
	httpSrv *http.Server
	acmeSrv *http.Server

	sem chan struct{}
}

// New builds the data plane.
func New(cfg config.Config, db *store.DB, log *slog.Logger, certs *CertManager, admin, webhookHandler http.Handler) *Server {
	return &Server{
		cfg: cfg, store: db, log: log, certs: certs, admin: admin, webhook: webhookHandler,
		pass: NewPassthrough(cfg, db, log),
		sem:  make(chan struct{}, 4096),
	}
}

// Run listens until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Listen)
	if err != nil {
		return fmt.Errorf("edge: listen %s: %w", s.cfg.Listen, err)
	}
	s.httpLn = newConnListener(ln.Addr())
	s.httpSrv = &http.Server{
		Handler:           http.HandlerFunc(s.dispatch),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			if sc, ok := c.(*sniConn); ok {
				return context.WithValue(ctx, sniKey{}, sc.host)
			}
			return ctx
		},
	}
	go func() {
		if err := s.httpSrv.Serve(s.httpLn); err != nil && err != http.ErrServerClosed {
			s.log.Error("edge: http server", "err", err)
		}
	}()

	if s.cfg.HTTPListen != "" {
		s.acmeSrv = &http.Server{
			Addr:              s.cfg.HTTPListen,
			Handler:           s.certs.HTTPHandler(http.HandlerFunc(s.httpRedirect)),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      10 * time.Second,
		}
		go func() {
			if err := s.acmeSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				s.log.Error("edge: http listener", "err", err)
			}
		}()
	}

	acceptErr := make(chan error, 1)
	go func() { acceptErr <- s.acceptLoop(ctx, ln) }()

	s.log.Info("edge listening", "addr", ln.Addr().String(), "telegram", s.cfg.TelegramHost)
	select {
	case <-ctx.Done():
	case err := <-acceptErr:
		if err != nil {
			return err
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = ln.Close()
	_ = s.httpLn.Close()
	_ = s.httpSrv.Shutdown(shutdownCtx)
	if s.acmeSrv != nil {
		_ = s.acmeSrv.Shutdown(shutdownCtx)
	}
	return nil
}

func (s *Server) acceptLoop(ctx context.Context, ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case s.sem <- struct{}{}:
			go func() {
				defer func() { <-s.sem }()
				s.handle(conn)
			}()
		default:
			_ = conn.Close()
		}
	}
}

func (s *Server) handle(conn net.Conn) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("edge: panic", "panic", fmt.Sprint(r))
			_ = conn.Close()
		}
	}()

	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReaderSize(conn, 32*1024)
	host, _, err := sni.ReadHello(br)
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		s.log.Debug("edge: bad client hello", "remote", remoteIP(conn), "err", err)
		_ = conn.Close()
		return
	}

	switch {
	case host == s.cfg.TelegramHost:
		s.pass.Serve(conn, br)
	case s.cfg.AdminHost != "" && host == s.cfg.AdminHost:
		s.terminate(conn, br, host)
	default:
		if bot, err := s.store.BotByDomain(context.Background(), host); err == nil && bot != nil {
			s.terminate(conn, br, host)
			return
		}
		s.log.Debug("edge: unknown SNI", "host", host, "remote", remoteIP(conn))
		_ = conn.Close()
	}
}

func (s *Server) terminate(conn net.Conn, br *bufio.Reader, host string) {
	tlsConn := tls.Server(&prefixConn{Conn: conn, r: br}, &tls.Config{
		GetCertificate: s.certs.GetCertificate,
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"http/1.1"},
	})
	if !s.httpLn.push(&sniConn{Conn: tlsConn, host: host}) {
		_ = tlsConn.Close()
	}
}

func (s *Server) httpRedirect(w http.ResponseWriter, r *http.Request) {
	host := hostOnly(r.Host)
	if host == "" {
		http.NotFound(w, r)
		return
	}
	if host == s.cfg.AdminHost {
		HTTPRedirect(w, r)
		return
	}
	if bot, err := s.store.BotByDomain(r.Context(), host); err == nil && bot != nil {
		HTTPRedirect(w, r)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) dispatch(w http.ResponseWriter, r *http.Request) {
	host := hostOnly(r.Host)
	if sniHost, _ := r.Context().Value(sniKey{}).(string); sniHost != "" && sniHost != host {
		http.Error(w, "misdirected request", http.StatusMisdirectedRequest)
		return
	}
	if s.cfg.AdminHost != "" && host == s.cfg.AdminHost && s.admin != nil {
		s.admin.ServeHTTP(w, r)
		return
	}
	s.webhook.ServeHTTP(w, r)
}

func hostOnly(raw string) string {
	if h, _, err := net.SplitHostPort(raw); err == nil {
		raw = h
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
}

func remoteIP(c net.Conn) string {
	if h, _, err := net.SplitHostPort(c.RemoteAddr().String()); err == nil {
		return h
	}
	return c.RemoteAddr().String()
}
