package admin

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/auth"
	"github.com/DebilAnalovich-prog/main-panel/internal/model"
)

type loginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ip := clientIP(r)
	if ok, retry := s.limiter.Check(ip); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "слишком много попыток, попробуйте позже")
		return
	}

	loginName := strings.TrimSpace(req.Login)
	admin, err := s.Store.AdminByLogin(r.Context(), loginName)
	if err != nil {
		s.Log.Error("admin lookup", "err", err)
		writeError(w, http.StatusInternalServerError, "внутренняя ошибка")
		return
	}
	if admin == nil || !auth.CheckPassword(admin.PassHash, req.Password) {
		s.limiter.Fail(ip)
		s.Store.AddAudit(r.Context(), loginName, "login.failed", "ip="+ip)
		writeError(w, http.StatusUnauthorized, "неверный логин или пароль")
		return
	}
	s.limiter.Success(ip)

	raw, err := auth.Random(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "внутренняя ошибка")
		return
	}
	csrf, err := auth.Random(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "внутренняя ошибка")
		return
	}
	sess := model.Session{
		ID: auth.HashToken(raw), AdminID: admin.ID, CSRF: csrf,
		IP: ip, UserAgent: truncate(r.UserAgent(), 200),
		CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(s.Cfg.SessionTTL),
	}
	if err := s.Store.CreateSession(r.Context(), sess); err != nil {
		s.Log.Error("create session", "err", err)
		writeError(w, http.StatusInternalServerError, "внутренняя ошибка")
		return
	}
	s.cookie(w, r, raw, int(s.Cfg.SessionTTL.Seconds()))
	s.Store.AddAudit(r.Context(), admin.Login, "login.ok", "ip="+ip)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": admin.Login, "csrf": csrf})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	sess := sessionOf(r)
	admin, err := s.Store.AdminByID(r.Context(), sess.AdminID)
	if err != nil || admin == nil {
		writeError(w, http.StatusUnauthorized, "сессия недействительна")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": admin.Login, "csrf": sess.CSRF})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if sess := sessionOf(r); sess != nil {
		_ = s.Store.DeleteSession(r.Context(), sess.ID)
	}
	s.cookie(w, r, "", -1)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func truncate(value string, n int) string {
	if len(value) <= n {
		return value
	}
	return value[:n]
}
