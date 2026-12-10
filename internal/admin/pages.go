package admin

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/auth"
	"github.com/DebilAnalovich-prog/main-panel/internal/model"
)

type eventDTO struct {
	ID      int64  `json:"id"`
	Time    string `json:"time"`
	Level   string `json:"level"`
	BotID   int64  `json:"bot_id"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

type auditDTO struct {
	ID      int64  `json:"id"`
	Time    string `json:"time"`
	Actor   string `json:"actor"`
	Action  string `json:"action"`
	Details string `json:"details"`
}

type tokenDTO struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	CreatedAt  string `json:"created_at"`
	LastUsedAt string `json:"last_used_at,omitempty"`
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 150, 500)
	rows, err := s.Store.ListEvents(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось прочитать события")
		return
	}
	out := make([]eventDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, eventDTO{
			ID: row.ID, Time: row.Time.UTC().Format(time.RFC3339), Level: row.Level,
			BotID: row.BotID, Kind: row.Kind, Message: row.Message,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "events": out})
}

func (s *Server) auditLog(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 150, 500)
	rows, err := s.Store.ListAudit(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось прочитать аудит")
		return
	}
	out := make([]auditDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, auditDTO{
			ID: row.ID, Time: row.Time.UTC().Format(time.RFC3339), Actor: row.Actor,
			Action: row.Action, Details: row.Details,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "audit": out})
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.ListAPITokens(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось прочитать токены")
		return
	}
	out := make([]tokenDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, tokenToDTO(row))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tokens": out})
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 64 {
		writeError(w, http.StatusBadRequest, "название: 1–64 символа")
		return
	}
	raw, err := auth.Random(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось создать токен")
		return
	}
	token := "rp_" + raw
	item := model.APIToken{Name: name, Prefix: token[:12], Hash: auth.HashToken(token)}
	if err := s.Store.CreateAPIToken(r.Context(), item); err != nil {
		s.Log.Error("create api token", "err", err)
		writeError(w, http.StatusInternalServerError, "не удалось создать токен")
		return
	}
	s.auditFor(r, "token.create", "name="+name)
	rows, _ := s.Store.ListAPITokens(r.Context())
	var created tokenDTO
	for _, row := range rows {
		if row.Name == name && row.Prefix == item.Prefix {
			created = tokenToDTO(row)
			break
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "token": token, "item": created})
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "токен не найден")
		return
	}
	if err := s.Store.DeleteAPIToken(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось отозвать токен")
		return
	}
	s.auditFor(r, "token.delete", fmt.Sprintf("id=%d", id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func tokenToDTO(row model.APIToken) tokenDTO {
	dto := tokenDTO{ID: row.ID, Name: row.Name, Prefix: row.Prefix, CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339)}
	if !row.LastUsedAt.IsZero() {
		dto.LastUsedAt = row.LastUsedAt.UTC().Format(time.RFC3339)
	}
	return dto
}

// ---- machine API ----

func (s *Server) machineToken(r *http.Request) *model.APIToken {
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

func (s *Server) machineBots(w http.ResponseWriter, r *http.Request) {
	if s.machineToken(r) == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	bots, err := s.Store.ListBots(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось прочитать ботов")
		return
	}
	out := make([]botDTO, 0, len(bots))
	for _, bot := range bots {
		dto := toDTO(bot)
		out = append(out, dto)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bots": out})
}

func (s *Server) machineHealth(w http.ResponseWriter, r *http.Request) {
	if s.machineToken(r) == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	latency, err := s.TG.Probe(ctx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "telegram": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "telegram_ms": latency.Milliseconds()})
}
