// Package admin is the panel: authentication, bot registry, health and audit.
package admin

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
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
	version    = "0.1.0"
)

var (
	domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	secretPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)
)

type ctxKey int

const sessionKey ctxKey = 1

// Server is the admin HTTP handler.
type Server struct {
	Cfg     config.Config
	Store   *store.DB
	Box     *secret.Box
	TG      *tg.Client
	Log     *slog.Logger
	tpl     *template.Template
	limiter *auth.LoginLimiter
	mux     *http.ServeMux
}

// New builds the panel.
func New(cfg config.Config, db *store.DB, box *secret.Box, client *tg.Client, log *slog.Logger) (*Server, error) {
	s := &Server{Cfg: cfg, Store: db, Box: box, TG: client, Log: log, limiter: auth.NewLoginLimiter(), mux: http.NewServeMux()}
	tpl, err := template.New("panel").Funcs(template.FuncMap{
		"ts": func(t time.Time) string {
			if t.IsZero() {
				return "—"
			}
			return t.Local().Format("02.01.2006 15:04")
		},
		"short": func(s string, n int) string {
			if len(s) <= n {
				return s
			}
			return s[:n] + "…"
		},
		"eq": func(a, b string) bool { return a == b },
	}).ParseFS(web.FS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("admin: parse templates: %w", err)
	}
	s.tpl = tpl
	s.routes()
	return s, nil
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.healthz)
	s.mux.HandleFunc("GET /login", s.loginPage)
	s.mux.HandleFunc("POST /login", s.loginSubmit)
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", staticHandler()))

	s.mux.HandleFunc("GET /", s.auth(s.dashboard))
	s.mux.HandleFunc("POST /logout", s.auth(s.logout))

	s.mux.HandleFunc("GET /bots/new", s.auth(s.botNew))
	s.mux.HandleFunc("POST /bots/new", s.auth(s.botCreate))
	s.mux.HandleFunc("GET /bots/{id}", s.auth(s.botPage))
	s.mux.HandleFunc("POST /bots/{id}", s.auth(s.botUpdate))
	s.mux.HandleFunc("POST /bots/{id}/delete", s.auth(s.botDelete))
	s.mux.HandleFunc("POST /bots/{id}/toggle", s.auth(s.botToggle))
	s.mux.HandleFunc("POST /bots/{id}/webhook", s.auth(s.botSetWebhook))
	s.mux.HandleFunc("POST /bots/{id}/webhook/delete", s.auth(s.botDeleteWebhook))
	s.mux.HandleFunc("GET /bots/{id}/status", s.auth(s.botStatus))

	s.mux.HandleFunc("GET /events", s.auth(s.eventsPage))
	s.mux.HandleFunc("GET /audit", s.auth(s.auditPage))
	s.mux.HandleFunc("GET /tokens", s.auth(s.tokensPage))
	s.mux.HandleFunc("POST /tokens", s.auth(s.tokenCreate))
	s.mux.HandleFunc("POST /tokens/{id}/delete", s.auth(s.tokenDelete))

	s.mux.HandleFunc("GET /api/v1/bots", s.apiBots)
	s.mux.HandleFunc("GET /api/v1/health", s.apiHealth)
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.securityHeaders(w, r)
	s.mux.ServeHTTP(w, r)
}

func (s *Server) securityHeaders(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self' data:; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	if r.TLS != nil {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
}

func staticHandler() http.Handler {
	sub, err := fs.Sub(web.FS, "static")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		fileServer.ServeHTTP(w, r)
	})
}

// auth wraps a handler with session and CSRF checks.
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(cookieName)
		if err != nil || cookie.Value == "" {
			s.redirectLogin(w, r)
			return
		}
		sess, err := s.Store.SessionByID(r.Context(), auth.HashToken(cookie.Value))
		if err != nil {
			s.Log.Error("session lookup", "err", err)
			s.redirectLogin(w, r)
			return
		}
		if sess == nil {
			s.clearCookie(w, r)
			s.redirectLogin(w, r)
			return
		}
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if !auth.Equal(r.PostFormValue("csrf"), sess.CSRF) {
				s.Log.Warn("csrf mismatch", "ip", clientIP(r), "path", r.URL.Path)
				http.Error(w, "csrf token mismatch", http.StatusForbidden)
				return
			}
		}
		next(w, r.WithContext(context.WithValue(r.Context(), sessionKey, sess)))
	}
}

func (s *Server) redirectLogin(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode,
	})
}

func session(r *http.Request) *model.Session {
	s, _ := r.Context().Value(sessionKey).(*model.Session)
	return s
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	fmt.Fprintf(w, `{"ok":true,"version":%q}`, version)
}

// ---- login ----

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		if sess, _ := s.Store.SessionByID(r.Context(), auth.HashToken(c.Value)); sess != nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
	}
	s.render(w, "login.html", pageData{Title: "Вход"})
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	if ok, retry := s.limiter.Check(ip); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
		http.Error(w, "слишком много попыток, попробуйте позже", http.StatusTooManyRequests)
		return
	}
	login := strings.TrimSpace(r.PostFormValue("login"))
	password := r.PostFormValue("password")
	admin, err := s.Store.AdminByLogin(r.Context(), login)
	if err != nil {
		s.Log.Error("admin lookup", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if admin == nil || !auth.CheckPassword(admin.PassHash, password) {
		s.limiter.Fail(ip)
		s.Store.AddAudit(r.Context(), login, "login.failed", "ip="+ip)
		s.renderStatus(w, http.StatusUnauthorized, "login.html", pageData{
			Title: "Вход", Error: "неверный логин или пароль",
		})
		return
	}
	s.limiter.Success(ip)
	raw, err := auth.Random(32)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	csrf, err := auth.Random(32)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	sess := model.Session{
		ID: auth.HashToken(raw), AdminID: admin.ID, CSRF: csrf,
		IP: ip, UserAgent: truncate(r.UserAgent(), 200),
		CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(s.Cfg.SessionTTL),
	}
	if err := s.Store.CreateSession(r.Context(), sess); err != nil {
		s.Log.Error("create session", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: raw, Path: "/", MaxAge: int(s.Cfg.SessionTTL.Seconds()),
		HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode,
	})
	s.Store.AddAudit(r.Context(), admin.Login, "login.ok", "ip="+ip)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	sess := session(r)
	if sess != nil {
		_ = s.Store.DeleteSession(r.Context(), sess.ID)
	}
	s.clearCookie(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// ---- helpers ----

type pageData struct {
	Title    string
	User     string
	CSRF     string
	Active   string
	Flash    string
	Error    string
	Bots     []botView
	Bot      *botView
	Events   []model.Event
	Audit    []model.Audit
	Tokens   []model.APIToken
	NewToken string
	Probe    string
	Me       *tg.User
	Hook     *tg.WebhookInfo
	Version  string
}

type botView struct {
	ID         int64
	Name       string
	TokenHint  string
	SecretHint string
	Domain     string
	Path       string
	Upstream   string
	Enabled    bool
	Webhook    string
	Updated    time.Time
}

func (s *Server) page(r *http.Request, title, active string) pageData {
	d := pageData{Title: title, Active: active, Version: version}
	if sess := session(r); sess != nil {
		d.CSRF = sess.CSRF
		if a, err := s.Store.AdminByID(r.Context(), sess.AdminID); err == nil && a != nil {
			d.User = a.Login
		}
	}
	d.Flash, d.Error = flash(r)
	return d
}

func (s *Server) render(w http.ResponseWriter, name string, data pageData) {
	s.renderStatus(w, http.StatusOK, name, data)
}

func (s *Server) renderStatus(w http.ResponseWriter, status int, name string, data pageData) {
	if data.Version == "" {
		data.Version = version
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := s.tpl.ExecuteTemplate(w, name, data); err != nil {
		s.Log.Error("render template", "name", name, "err", err)
	}
}

func (s *Server) redirect(w http.ResponseWriter, r *http.Request, path string) {
	http.Redirect(w, r, path, http.StatusSeeOther)
}

var flashMessages = map[string]string{
	"bot_saved":     "бот сохранён",
	"bot_deleted":   "бот удалён",
	"bot_toggled":   "статус изменён",
	"hook_set":      "вебхук установлен",
	"hook_deleted":  "вебхук удалён",
	"token_created": "токен создан",
	"token_deleted": "токен отозван",
}

func flash(r *http.Request) (string, string) {
	ok := r.URL.Query().Get("ok")
	errCode := r.URL.Query().Get("err")
	msg := flashMessages[ok]
	switch errCode {
	case "not_found":
		return msg, "не найдено"
	case "invalid":
		return msg, "проверьте поля формы"
	case "duplicate":
		return msg, "такой домен уже занят"
	case "telegram":
		return msg, "Telegram отклонил запрос, смотрите события"
	case "internal":
		return msg, "внутренняя ошибка"
	}
	return msg, ""
}

func clientIP(r *http.Request) string {
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func parseID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

// ---- validation ----

func validateDomain(raw string) (string, error) {
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if domain == "" {
		return "", errors.New("домен обязателен")
	}
	if !domainPattern.MatchString(domain) || len(domain) > 253 {
		return "", errors.New("домен должен быть вида hook.example.com")
	}
	if strings.Contains(domain, "..") {
		return "", errors.New("домен содержит ..")
	}
	return domain, nil
}

func validatePath(raw string) (string, error) {
	path := strings.TrimSpace(raw)
	if path == "" {
		return "/", nil
	}
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "..") || strings.ContainsAny(path, "?#") || len(path) > 128 {
		return "", errors.New("путь должен начинаться с / и не содержать .., ? или #")
	}
	return path, nil
}

func validateUpstream(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", errors.New("некорректный upstream URL")
	}
	if u.Scheme != "https" {
		return "", errors.New("upstream должен быть https://")
	}
	if u.Host == "" || u.User != nil || u.Fragment != "" || len(raw) > 500 {
		return "", errors.New("некорректный upstream URL")
	}
	return u.String(), nil
}

func validateSecret(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		token, err := auth.Random(32)
		if err != nil {
			return "", err
		}
		return token, nil
	}
	if !secretPattern.MatchString(raw) {
		return "", errors.New("секрет: только A-Za-z0-9_-, до 256 символов")
	}
	return raw, nil
}

func contextWithTimeout(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}
