package admin

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/DebilAnalovich-prog/main-panel/internal/auth"
	"github.com/DebilAnalovich-prog/main-panel/internal/model"
)

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	bots, err := s.Store.ListBots(r.Context())
	if err != nil {
		s.Log.Error("list bots", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	d := s.page(r, "Боты", "bots")
	for _, b := range bots {
		d.Bots = append(d.Bots, botViewOf(b))
	}
	ctx, cancel := contextWithTimeout(r, s.Cfg.UpstreamTimeout)
	defer cancel()
	if latency, err := s.TG.Probe(ctx); err != nil {
		d.Probe = "недоступен: " + err.Error()
	} else {
		d.Probe = "доступен, " + latency.Round(1).String()
	}
	s.render(w, "dashboard.html", d)
}

func (s *Server) eventsPage(w http.ResponseWriter, r *http.Request) {
	events, err := s.Store.ListEvents(r.Context(), 150)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	d := s.page(r, "События", "events")
	d.Events = events
	s.render(w, "events.html", d)
}

func (s *Server) auditPage(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.ListAudit(r.Context(), 150)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	d := s.page(r, "Аудит", "audit")
	d.Audit = rows
	s.render(w, "audit.html", d)
}

func (s *Server) tokensPage(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.Store.ListAPITokens(r.Context())
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	d := s.page(r, "API-токены", "tokens")
	d.Tokens = tokens
	s.render(w, "tokens.html", d)
}

func (s *Server) tokenCreate(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" || len([]rune(name)) > 64 {
		s.redirect(w, r, "/tokens?err=invalid")
		return
	}
	raw, err := auth.Random(32)
	if err != nil {
		s.redirect(w, r, "/tokens?err=internal")
		return
	}
	token := "rp_" + raw
	if err := s.Store.CreateAPIToken(r.Context(), model.APIToken{
		Name: name, Prefix: token[:12], Hash: auth.HashToken(token),
	}); err != nil {
		s.Log.Error("create api token", "err", err)
		s.redirect(w, r, "/tokens?err=internal")
		return
	}
	s.audit(r, "token.create", "name="+name)
	tokens, _ := s.Store.ListAPITokens(r.Context())
	d := s.page(r, "API-токены", "tokens")
	d.Tokens = tokens
	d.NewToken = token
	s.render(w, "tokens.html", d)
}

func (s *Server) tokenDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		s.redirect(w, r, "/tokens?err=not_found")
		return
	}
	if err := s.Store.DeleteAPIToken(r.Context(), id); err != nil {
		s.redirect(w, r, "/tokens?err=internal")
		return
	}
	s.audit(r, "token.delete", "id="+r.PathValue("id"))
	s.redirect(w, r, "/tokens?ok=token_deleted")
}

// ---- API ----

func (s *Server) apiToken(r *http.Request) *model.APIToken {
	raw := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if raw == "" || !strings.HasPrefix(raw, "rp_") {
		return nil
	}
	token, err := s.Store.APITokenByHash(r.Context(), auth.HashToken(raw))
	if err != nil || token == nil {
		return nil
	}
	s.Store.TouchAPIToken(r.Context(), token.ID)
	return token
}

func (s *Server) apiBots(w http.ResponseWriter, r *http.Request) {
	if s.apiToken(r) == nil {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	bots, err := s.Store.ListBots(r.Context())
	if err != nil {
		apiError(w, http.StatusInternalServerError, "internal error")
		return
	}
	type row struct {
		ID        int64  `json:"id"`
		Name      string `json:"name"`
		Domain    string `json:"webhook_domain"`
		Path      string `json:"webhook_path"`
		Upstream  string `json:"upstream_url"`
		Enabled   bool   `json:"enabled"`
		TokenHint string `json:"token_hint"`
		Webhook   string `json:"webhook_url"`
	}
	out := make([]row, 0, len(bots))
	for _, b := range bots {
		hook := ""
		if b.WebhookDomain != "" {
			hook = "https://" + b.WebhookDomain + b.WebhookPath
		}
		out = append(out, row{
			ID: b.ID, Name: b.Name, Domain: b.WebhookDomain, Path: b.WebhookPath,
			Upstream: b.UpstreamURL, Enabled: b.Enabled, TokenHint: b.TokenHint, Webhook: hook,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bots": out})
}

func (s *Server) apiHealth(w http.ResponseWriter, r *http.Request) {
	if s.apiToken(r) == nil {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	ctx, cancel := contextWithTimeout(r, s.Cfg.UpstreamTimeout)
	defer cancel()
	latency, err := s.TG.Probe(ctx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "telegram": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "telegram_ms": latency.Milliseconds()})
}

func apiError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
