// Package admin serves the JSON API and the embedded SPA of the panel.
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/auth"
	"github.com/DebilAnalovich-prog/main-panel/internal/config"
	"github.com/DebilAnalovich-prog/main-panel/internal/model"
	"github.com/DebilAnalovich-prog/main-panel/internal/secret"
	"github.com/DebilAnalovich-prog/main-panel/internal/store"
	"github.com/DebilAnalovich-prog/main-panel/internal/tg"
	"github.com/DebilAnalovich-prog/main-panel/web"
)

const (
	cookieName = "mp_session"
	version    = "0.2.0"
)

var (
	domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	secretPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)
)

type ctxKey int

const sessionKey ctxKey = 1

// Server is the panel API and SPA handler.
type Server struct {
	Cfg   config.Config
	Store *store.DB
	Box   *secret.Box
	TG    *tg.Client
	Log   *slog.Logger

	limiter *auth.LoginLimiter
	mux     *http.ServeMux
	spaFS   fs.FS
	spaFile http.Handler
}

// New builds the panel.
func New(cfg config.Config, db *store.DB, box *secret.Box, client *tg.Client, log *slog.Logger) (*Server, error) {
	spaFS, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return nil, fmt.Errorf("admin: open embedded dist: %w", err)
	}
	if _, err := fs.Stat(spaFS, "index.html"); err != nil {
		return nil, fmt.Errorf("admin: embedded index.html is missing: %w (run `make web`)", err)
	}
	s := &Server{
		Cfg: cfg, Store: db, Box: box, TG: client, Log: log,
		limiter: auth.NewLoginLimiter(), mux: http.NewServeMux(),
		spaFS: spaFS, spaFile: http.FileServer(http.FS(spaFS)),
	}
	s.routes()
	return s, nil
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.healthz)
	s.mux.HandleFunc("POST /api/panel/login", s.login)
	s.mux.HandleFunc("GET /api/panel/me", s.panel(s.me))
	s.mux.HandleFunc("POST /api/panel/logout", s.panel(s.logout))

	s.mux.HandleFunc("GET /api/panel/overview", s.panel(s.overview))
	s.mux.HandleFunc("GET /api/panel/bots", s.panel(s.listBots))
	s.mux.HandleFunc("POST /api/panel/bots", s.panel(s.createBot))
	s.mux.HandleFunc("GET /api/panel/bots/{id}", s.panel(s.getBot))
	s.mux.HandleFunc("PUT /api/panel/bots/{id}", s.panel(s.updateBot))
	s.mux.HandleFunc("DELETE /api/panel/bots/{id}", s.panel(s.deleteBot))
	s.mux.HandleFunc("POST /api/panel/bots/{id}/toggle", s.panel(s.toggleBot))
	s.mux.HandleFunc("POST /api/panel/bots/{id}/webhook", s.panel(s.setWebhook))
	s.mux.HandleFunc("DELETE /api/panel/bots/{id}/webhook", s.panel(s.deleteWebhook))
	s.mux.HandleFunc("GET /api/panel/bots/{id}/status", s.panel(s.botStatus))

	s.mux.HandleFunc("GET /api/panel/events", s.panel(s.events))
	s.mux.HandleFunc("GET /api/panel/audit", s.panel(s.auditLog))
	s.mux.HandleFunc("GET /api/panel/tokens", s.panel(s.listTokens))
	s.mux.HandleFunc("POST /api/panel/tokens", s.panel(s.createToken))
	s.mux.HandleFunc("DELETE /api/panel/tokens/{id}", s.panel(s.deleteToken))

	s.mux.HandleFunc("GET /api/v1/bots", s.machineBots)
	s.mux.HandleFunc("GET /api/v1/health", s.machineHealth)

	s.mux.HandleFunc("GET /", s.serveSPA)
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.securityHeaders(w, r)
	s.mux.ServeHTTP(w, r)
}

func (s *Server) securityHeaders(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'; object-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	if r.TLS != nil {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
}

// panel wraps a handler with session and CSRF checks.
func (s *Server) panel(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := s.session(r)
		if sess == nil {
			writeError(w, http.StatusUnauthorized, "нужен вход")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !auth.Equal(r.Header.Get("X-CSRF-Token"), sess.CSRF) {
				writeError(w, http.StatusForbidden, "csrftoken mismatch")
				return
			}
		}
		next(w, r.WithContext(context.WithValue(r.Context(), sessionKey, sess)))
	}
}

func (s *Server) session(r *http.Request) *model.Session {
	cookie, err := r.Cookie(cookieName)
	if err != nil || cookie.Value == "" {
		return nil
	}
	sess, err := s.Store.SessionByID(r.Context(), auth.HashToken(cookie.Value))
	if err != nil {
		s.Log.Error("session lookup", "err", err)
		return nil
	}
	return sess
}

func sessionOf(r *http.Request) *model.Session {
	sess, _ := r.Context().Value(sessionKey).(*model.Session)
	return sess
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": version})
}

// ---- SPA ----

func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if clean == "" || clean == "." {
		clean = "index.html"
	}
	if strings.Contains(clean, "..") {
		http.NotFound(w, r)
		return
	}
	if clean == "api" || strings.HasPrefix(clean, "api/") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	if st, err := fs.Stat(s.spaFS, clean); err == nil && !st.IsDir() {
		if strings.HasPrefix(clean, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		s.spaFile.ServeHTTP(w, r)
		return
	}

	// A missing file with an extension is a missing asset, not a client route.
	if ext := path.Ext(clean); ext != "" && ext != ".html" {
		http.NotFound(w, r)
		return
	}

	data, err := fs.ReadFile(s.spaFS, "index.html")
	if err != nil {
		http.Error(w, "panel is not built", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": message})
}

func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(out); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "некорректный JSON")
		return false
	}
	return true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(out); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON")
		return false
	}
	return true
}

func parseID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func queryInt(r *http.Request, key string, def, max int) int {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return def
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return def
	}
	if value > max {
		return max
	}
	return value
}

func clientIP(r *http.Request) string {
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}

func (s *Server) cookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) auditFor(r *http.Request, action, details string) {
	actor := "admin"
	if sess := sessionOf(r); sess != nil {
		if admin, err := s.Store.AdminByID(r.Context(), sess.AdminID); err == nil && admin != nil {
			actor = admin.Login
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.Store.AddAudit(ctx, actor, action, details)
}

func (s *Server) event(r *http.Request, level, kind string, botID int64, message string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.Store.AddEvent(ctx, level, kind, botID, message)
}

// ---- validation ----

func validateDomain(raw string) (string, error) {
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if domain == "" {
		return "", errors.New("домен обязателен")
	}
	if !domainPattern.MatchString(domain) || len(domain) > 253 || strings.Contains(domain, "..") {
		return "", errors.New("домен должен быть вида hook.example.com")
	}
	return domain, nil
}

func validatePath(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "/", nil
	}
	if !strings.HasPrefix(value, "/") || strings.Contains(value, "..") || strings.ContainsAny(value, "?#") || len(value) > 128 {
		return "", errors.New("путь должен начинаться с / и не содержать .., ? или #")
	}
	return value, nil
}

func validateUpstream(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	u, err := url.Parse(value)
	if err != nil {
		return "", errors.New("некорректный upstream URL")
	}
	if u.Scheme != "https" {
		return "", errors.New("upstream должен быть https://")
	}
	if u.Host == "" || u.User != nil || u.Fragment != "" || len(value) > 500 {
		return "", errors.New("некорректный upstream URL")
	}
	return u.String(), nil
}

func validateSecret(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		token, err := auth.Random(32)
		if err != nil {
			return "", err
		}
		return token, nil
	}
	if !secretPattern.MatchString(value) {
		return "", errors.New("секрет: только A-Za-z0-9_-, до 256 символов")
	}
	return value, nil
}
