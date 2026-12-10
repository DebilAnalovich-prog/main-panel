package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/model"
	"github.com/DebilAnalovich-prog/main-panel/internal/secret"
	"github.com/DebilAnalovich-prog/main-panel/internal/tg"
)

type botInput struct {
	Name          string `json:"name"`
	Token         string `json:"token"`
	WebhookSecret string `json:"webhook_secret"`
	WebhookDomain string `json:"webhook_domain"`
	WebhookPath   string `json:"webhook_path"`
	UpstreamURL   string `json:"upstream_url"`
	Enabled       bool   `json:"enabled"`
}

type botDTO struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	TokenHint     string `json:"token_hint"`
	SecretHint    string `json:"secret_hint"`
	WebhookDomain string `json:"webhook_domain"`
	WebhookPath   string `json:"webhook_path"`
	UpstreamURL   string `json:"upstream_url"`
	Enabled       bool   `json:"enabled"`
	WebhookURL    string `json:"webhook_url"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

func toDTO(bot model.Bot) botDTO {
	dto := botDTO{
		ID: bot.ID, Name: bot.Name, TokenHint: bot.TokenHint, SecretHint: bot.WebhookSecretHint,
		WebhookDomain: bot.WebhookDomain, WebhookPath: bot.WebhookPath, UpstreamURL: bot.UpstreamURL,
		Enabled: bot.Enabled, CreatedAt: bot.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: bot.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if bot.WebhookDomain != "" {
		dto.WebhookURL = "https://" + bot.WebhookDomain + bot.WebhookPath
	}
	return dto
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	bots, err := s.Store.ListBots(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось прочитать ботов")
		return
	}
	out := make([]botDTO, 0, len(bots))
	for _, bot := range bots {
		out = append(out, toDTO(bot))
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	telegram := map[string]any{"ok": false}
	if latency, err := s.TG.Probe(ctx); err != nil {
		telegram["error"] = err.Error()
	} else {
		telegram["ok"] = true
		telegram["ms"] = latency.Milliseconds()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bots": out, "telegram": telegram})
}

func (s *Server) listBots(w http.ResponseWriter, r *http.Request) {
	bots, err := s.Store.ListBots(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось прочитать ботов")
		return
	}
	out := make([]botDTO, 0, len(bots))
	for _, bot := range bots {
		out = append(out, toDTO(bot))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bots": out})
}

func (s *Server) getBot(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bot": toDTO(*bot)})
}

func (s *Server) createBot(w http.ResponseWriter, r *http.Request) {
	var in botInput
	if !decodeJSON(w, r, &in) {
		return
	}
	bot, err := s.botFromInput(in, nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.Store.CreateBot(r.Context(), bot)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeError(w, http.StatusConflict, "такой домен уже занят")
			return
		}
		s.Log.Error("create bot", "err", err)
		writeError(w, http.StatusInternalServerError, "не удалось сохранить бота")
		return
	}
	created, _ := s.Store.BotByID(r.Context(), id)
	s.auditFor(r, "bot.create", fmt.Sprintf("id=%d name=%q", id, bot.Name))
	s.event(r, "info", "admin", id, "бот создан")
	status := http.StatusCreated
	if created == nil {
		status = http.StatusNoContent
		writeJSON(w, status, map[string]any{"ok": true})
		return
	}
	writeJSON(w, status, map[string]any{"ok": true, "bot": toDTO(*created)})
}

func (s *Server) updateBot(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	existing, err := s.Store.BotByID(r.Context(), id)
	if err != nil || existing == nil {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	var in botInput
	if !decodeJSON(w, r, &in) {
		return
	}
	bot, err := s.botFromInput(in, existing)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	bot.ID = id
	if err := s.Store.UpdateBot(r.Context(), bot); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeError(w, http.StatusConflict, "такой домен уже занят")
			return
		}
		s.Log.Error("update bot", "err", err)
		writeError(w, http.StatusInternalServerError, "не удалось сохранить бота")
		return
	}
	updated, err := s.Store.BotByID(r.Context(), id)
	if err != nil || updated == nil {
		writeError(w, http.StatusInternalServerError, "бот сохранён, но не читается")
		return
	}
	s.auditFor(r, "bot.update", fmt.Sprintf("id=%d name=%q", id, bot.Name))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bot": toDTO(*updated)})
}

func (s *Server) deleteBot(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	if err := s.Store.DeleteBot(r.Context(), id); err != nil {
		s.Log.Error("delete bot", "err", err)
		writeError(w, http.StatusInternalServerError, "не удалось удалить бота")
		return
	}
	s.auditFor(r, "bot.delete", fmt.Sprintf("id=%d name=%q", id, bot.Name))
	s.event(r, "warn", "admin", id, "бот удалён")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) toggleBot(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	bot.Enabled = !bot.Enabled
	if err := s.Store.UpdateBot(r.Context(), *bot); err != nil {
		s.Log.Error("toggle bot", "err", err)
		writeError(w, http.StatusInternalServerError, "не удалось изменить статус")
		return
	}
	s.auditFor(r, "bot.toggle", fmt.Sprintf("id=%d enabled=%v", id, bot.Enabled))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bot": toDTO(*bot)})
}

func (s *Server) setWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	if bot.WebhookDomain == "" {
		writeError(w, http.StatusBadRequest, "сначала укажите домен вебхука")
		return
	}
	var in struct {
		DropPending bool `json:"drop_pending"`
	}
	if !decodeOptionalJSON(w, r, &in) {
		return
	}

	token, err := s.Box.Open(bot.TokenEnc)
	if err != nil {
		s.Log.Error("decrypt token", "err", err)
		writeError(w, http.StatusInternalServerError, "не удалось расшифровать токен")
		return
	}
	hookSecret, _ := s.Box.Open(bot.WebhookSecretEnc)
	hookURL := "https://" + bot.WebhookDomain + bot.WebhookPath
	ctx, cancel := context.WithTimeout(r.Context(), s.Cfg.UpstreamTimeout)
	defer cancel()
	if err := s.TG.SetWebhook(ctx, token, hookURL, hookSecret, in.DropPending); err != nil {
		s.Log.Warn("setWebhook", "bot", id, "err", err)
		s.event(r, "error", "telegram", id, "setWebhook: "+err.Error())
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.auditFor(r, "bot.webhook.set", fmt.Sprintf("id=%d url=%s", id, hookURL))
	s.event(r, "info", "telegram", id, "вебхук установлен: "+hookURL)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "url": hookURL})
}

func (s *Server) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	token, err := s.Box.Open(bot.TokenEnc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось расшифровать токен")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.Cfg.UpstreamTimeout)
	defer cancel()
	if err := s.TG.DeleteWebhook(ctx, token, false); err != nil {
		s.Log.Warn("deleteWebhook", "bot", id, "err", err)
		s.event(r, "error", "telegram", id, "deleteWebhook: "+err.Error())
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.auditFor(r, "bot.webhook.delete", fmt.Sprintf("id=%d", id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) botStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		writeError(w, http.StatusNotFound, "бот не найден")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	result := map[string]any{"ok": true}
	if latency, err := s.TG.Probe(ctx); err != nil {
		result["probe"] = "Telegram недоступен: " + err.Error()
		result["probe_ok"] = false
	} else {
		result["probe"] = "Telegram доступен, " + latency.Round(time.Millisecond).String()
		result["probe_ok"] = true
	}

	token, err := s.Box.Open(bot.TokenEnc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось расшифровать токен")
		return
	}
	if user, err := s.TG.GetMe(ctx, token); err != nil {
		result["error"] = err.Error()
	} else {
		result["me"] = user
	}
	if info, err := s.TG.GetWebhookInfo(ctx, token); err != nil {
		if _, ok := result["error"]; !ok {
			result["error"] = err.Error()
		}
	} else {
		result["hook"] = info
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) botFromInput(in botInput, existing *model.Bot) (model.Bot, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 64 {
		return model.Bot{}, errors.New("имя: 1–64 символа")
	}
	bot := model.Bot{Name: name, Enabled: in.Enabled, WebhookPath: "/"}

	if existing != nil {
		bot.ID = existing.ID
		bot.TokenEnc, bot.TokenHint = existing.TokenEnc, existing.TokenHint
		bot.WebhookSecretEnc, bot.WebhookSecretHint = existing.WebhookSecretEnc, existing.WebhookSecretHint
	}

	if raw := strings.TrimSpace(in.Token); raw != "" {
		if !tg.ValidToken(raw) {
			return model.Bot{}, errors.New("токен не похож на телеграмный (<id>:<ключ>)")
		}
		sealed, err := s.Box.Seal(raw)
		if err != nil {
			return model.Bot{}, err
		}
		bot.TokenEnc, bot.TokenHint = sealed, secret.MaskToken(raw)
	} else if existing == nil {
		return model.Bot{}, errors.New("токен обязателен")
	}

	if raw := strings.TrimSpace(in.WebhookSecret); raw != "" {
		value, err := validateSecret(raw)
		if err != nil {
			return model.Bot{}, err
		}
		sealed, err := s.Box.Seal(value)
		if err != nil {
			return model.Bot{}, err
		}
		bot.WebhookSecretEnc, bot.WebhookSecretHint = sealed, secret.MaskSecret(value)
	} else if existing == nil {
		value, err := validateSecret("")
		if err != nil {
			return model.Bot{}, err
		}
		sealed, err := s.Box.Seal(value)
		if err != nil {
			return model.Bot{}, err
		}
		bot.WebhookSecretEnc, bot.WebhookSecretHint = sealed, secret.MaskSecret(value)
	}

	if raw := strings.TrimSpace(in.WebhookDomain); raw != "" {
		domain, err := validateDomain(raw)
		if err != nil {
			return model.Bot{}, err
		}
		if domain == s.Cfg.AdminHost || domain == s.Cfg.TelegramHost {
			return model.Bot{}, errors.New("домен занят панелью или Telegram")
		}
		bot.WebhookDomain = domain
	}

	hookPath, err := validatePath(in.WebhookPath)
	if err != nil {
		return model.Bot{}, err
	}
	bot.WebhookPath = hookPath

	upstream, err := validateUpstream(in.UpstreamURL)
	if err != nil {
		return model.Bot{}, err
	}
	bot.UpstreamURL = upstream
	return bot, nil
}
