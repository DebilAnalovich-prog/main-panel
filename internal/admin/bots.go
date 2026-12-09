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

func (s *Server) botNew(w http.ResponseWriter, r *http.Request) {
	d := s.page(r, "Новый бот", "bots")
	d.Bot = &botView{Enabled: true, Path: "/"}
	s.render(w, "bot_form.html", d)
}

func (s *Server) botPage(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	d := s.page(r, "Бот "+bot.Name, "bots")
	view := botViewOf(*bot)
	d.Bot = &view
	s.render(w, "bot_form.html", d)
}

func (s *Server) botCreate(w http.ResponseWriter, r *http.Request) {
	bot, err := s.botFromForm(r, nil)
	if err != nil {
		d := s.page(r, "Новый бот", "bots")
		d.Bot = viewFromForm(r)
		d.Error = err.Error()
		s.renderStatus(w, http.StatusBadRequest, "bot_form.html", d)
		return
	}
	id, err := s.Store.CreateBot(r.Context(), bot)
	if err != nil {
		d := s.page(r, "Новый бот", "bots")
		d.Bot = viewFromForm(r)
		if strings.Contains(err.Error(), "UNIQUE") {
			d.Error = "такой домен уже занят"
		} else {
			d.Error = "не удалось сохранить бота"
			s.Log.Error("create bot", "err", err)
		}
		s.renderStatus(w, http.StatusBadRequest, "bot_form.html", d)
		return
	}
	s.audit(r, "bot.create", fmt.Sprintf("id=%d name=%q", id, bot.Name))
	s.event(r, "info", "admin", id, "бот создан")
	s.redirect(w, r, fmt.Sprintf("/bots/%d?ok=bot_saved", id))
}

func (s *Server) botUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	existing, err := s.Store.BotByID(r.Context(), id)
	if err != nil || existing == nil {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	bot, err := s.botFromForm(r, existing)
	if err != nil {
		d := s.page(r, "Бот "+existing.Name, "bots")
		view := viewFromForm(r)
		view.ID, view.TokenHint, view.SecretHint = existing.ID, existing.TokenHint, existing.WebhookSecretHint
		d.Bot = view
		d.Error = err.Error()
		s.renderStatus(w, http.StatusBadRequest, "bot_form.html", d)
		return
	}
	bot.ID = id
	if err := s.Store.UpdateBot(r.Context(), bot); err != nil {
		d := s.page(r, "Бот "+existing.Name, "bots")
		view := botViewOf(*existing)
		d.Bot = &view
		if strings.Contains(err.Error(), "UNIQUE") {
			d.Error = "такой домен уже занят"
		} else {
			d.Error = "не удалось сохранить бота"
			s.Log.Error("update bot", "err", err)
		}
		s.renderStatus(w, http.StatusBadRequest, "bot_form.html", d)
		return
	}
	s.audit(r, "bot.update", fmt.Sprintf("id=%d name=%q", id, bot.Name))
	s.redirect(w, r, fmt.Sprintf("/bots/%d?ok=bot_saved", id))
}

func (s *Server) botDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	if err := s.Store.DeleteBot(r.Context(), id); err != nil {
		s.Log.Error("delete bot", "err", err)
		s.redirect(w, r, "/?err=internal")
		return
	}
	s.audit(r, "bot.delete", fmt.Sprintf("id=%d name=%q", id, bot.Name))
	s.event(r, "warn", "admin", id, "бот удалён")
	s.redirect(w, r, "/?ok=bot_deleted")
}

func (s *Server) botToggle(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	bot.Enabled = !bot.Enabled
	if err := s.Store.UpdateBot(r.Context(), *bot); err != nil {
		s.Log.Error("toggle bot", "err", err)
		s.redirect(w, r, "/?err=internal")
		return
	}
	s.audit(r, "bot.toggle", fmt.Sprintf("id=%d enabled=%v", id, bot.Enabled))
	s.redirect(w, r, fmt.Sprintf("/bots/%d?ok=bot_toggled", id))
}

func (s *Server) botSetWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	if bot.WebhookDomain == "" {
		s.redirect(w, r, fmt.Sprintf("/bots/%d?err=invalid", id))
		return
	}
	token, err := s.Box.Open(bot.TokenEnc)
	if err != nil {
		s.Log.Error("decrypt token", "err", err)
		s.redirect(w, r, fmt.Sprintf("/bots/%d?err=internal", id))
		return
	}
	webhookSecret, _ := s.Box.Open(bot.WebhookSecretEnc)
	hookURL := "https://" + bot.WebhookDomain + bot.WebhookPath
	drop := r.PostFormValue("drop_pending") == "on"
	ctx, cancel := contextWithTimeout(r, s.Cfg.UpstreamTimeout)
	defer cancel()
	if err := s.TG.SetWebhook(ctx, token, hookURL, webhookSecret, drop); err != nil {
		s.Log.Warn("setWebhook", "bot", id, "err", err)
		s.event(r, "error", "telegram", id, "setWebhook: "+err.Error())
		s.redirect(w, r, fmt.Sprintf("/bots/%d?err=telegram", id))
		return
	}
	s.audit(r, "bot.webhook.set", fmt.Sprintf("id=%d url=%s", id, hookURL))
	s.event(r, "info", "telegram", id, "вебхук установлен: "+hookURL)
	s.redirect(w, r, fmt.Sprintf("/bots/%d?ok=hook_set", id))
}

func (s *Server) botDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	token, err := s.Box.Open(bot.TokenEnc)
	if err != nil {
		s.redirect(w, r, fmt.Sprintf("/bots/%d?err=internal", id))
		return
	}
	ctx, cancel := contextWithTimeout(r, s.Cfg.UpstreamTimeout)
	defer cancel()
	if err := s.TG.DeleteWebhook(ctx, token, false); err != nil {
		s.Log.Warn("deleteWebhook", "bot", id, "err", err)
		s.event(r, "error", "telegram", id, "deleteWebhook: "+err.Error())
		s.redirect(w, r, fmt.Sprintf("/bots/%d?err=telegram", id))
		return
	}
	s.audit(r, "bot.webhook.delete", fmt.Sprintf("id=%d", id))
	s.redirect(w, r, fmt.Sprintf("/bots/%d?ok=hook_deleted", id))
}

func (s *Server) botStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	bot, err := s.Store.BotByID(r.Context(), id)
	if err != nil || bot == nil {
		s.redirect(w, r, "/?err=not_found")
		return
	}
	d := s.page(r, "Статус "+bot.Name, "bots")
	view := botViewOf(*bot)
	d.Bot = &view

	ctx, cancel := contextWithTimeout(r, s.Cfg.UpstreamTimeout)
	defer cancel()
	if latency, err := s.TG.Probe(ctx); err != nil {
		d.Probe = "Telegram недоступен: " + err.Error()
	} else {
		d.Probe = "Telegram доступен, " + latency.Round(1).String()
	}

	token, err := s.Box.Open(bot.TokenEnc)
	if err != nil {
		d.Error = "не удалось расшифровать токен"
		s.render(w, "bot_status.html", d)
		return
	}
	me, err := s.TG.GetMe(ctx, token)
	if err != nil {
		d.Error = err.Error()
	} else {
		d.Me = me
	}
	hook, err := s.TG.GetWebhookInfo(ctx, token)
	if err != nil {
		if d.Error == "" {
			d.Error = err.Error()
		}
	} else {
		d.Hook = hook
	}
	s.render(w, "bot_status.html", d)
}

func (s *Server) botFromForm(r *http.Request, existing *model.Bot) (model.Bot, error) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" || len([]rune(name)) > 64 {
		return model.Bot{}, errors.New("имя: 1–64 символа")
	}
	bot := model.Bot{Name: name, Enabled: r.PostFormValue("enabled") == "on", WebhookPath: "/"}

	if existing != nil {
		bot.ID = existing.ID
		bot.TokenEnc, bot.TokenHint = existing.TokenEnc, existing.TokenHint
		bot.WebhookSecretEnc, bot.WebhookSecretHint = existing.WebhookSecretEnc, existing.WebhookSecretHint
	}

	if raw := strings.TrimSpace(r.PostFormValue("token")); raw != "" {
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

	if raw := strings.TrimSpace(r.PostFormValue("webhook_secret")); raw != "" {
		secretValue, err := validateSecret(raw)
		if err != nil {
			return model.Bot{}, err
		}
		sealed, err := s.Box.Seal(secretValue)
		if err != nil {
			return model.Bot{}, err
		}
		bot.WebhookSecretEnc, bot.WebhookSecretHint = sealed, secret.MaskSecret(secretValue)
	} else if existing == nil {
		secretValue, err := validateSecret("")
		if err != nil {
			return model.Bot{}, err
		}
		sealed, err := s.Box.Seal(secretValue)
		if err != nil {
			return model.Bot{}, err
		}
		bot.WebhookSecretEnc, bot.WebhookSecretHint = sealed, secret.MaskSecret(secretValue)
	}

	if raw := strings.TrimSpace(r.PostFormValue("webhook_domain")); raw != "" {
		domain, err := validateDomain(raw)
		if err != nil {
			return model.Bot{}, err
		}
		if domain == s.Cfg.AdminHost || domain == s.Cfg.TelegramHost {
			return model.Bot{}, errors.New("домен занят панелью или Telegram")
		}
		bot.WebhookDomain = domain
	}

	path, err := validatePath(r.PostFormValue("webhook_path"))
	if err != nil {
		return model.Bot{}, err
	}
	bot.WebhookPath = path

	if raw := strings.TrimSpace(r.PostFormValue("upstream_url")); raw != "" {
		upstream, err := validateUpstream(raw)
		if err != nil {
			return model.Bot{}, err
		}
		bot.UpstreamURL = upstream
	}
	return bot, nil
}

func botViewOf(b model.Bot) botView {
	v := botView{
		ID: b.ID, Name: b.Name, TokenHint: b.TokenHint, SecretHint: b.WebhookSecretHint,
		Domain: b.WebhookDomain, Path: b.WebhookPath, Upstream: b.UpstreamURL,
		Enabled: b.Enabled, Updated: b.UpdatedAt,
	}
	if b.WebhookDomain != "" {
		v.Webhook = "https://" + b.WebhookDomain + b.WebhookPath
	}
	return v
}

func viewFromForm(r *http.Request) *botView {
	return &botView{
		Name:     strings.TrimSpace(r.PostFormValue("name")),
		Domain:   strings.TrimSpace(r.PostFormValue("webhook_domain")),
		Path:     strings.TrimSpace(r.PostFormValue("webhook_path")),
		Upstream: strings.TrimSpace(r.PostFormValue("upstream_url")),
		Enabled:  r.PostFormValue("enabled") == "on",
	}
}

func (s *Server) audit(r *http.Request, action, details string) {
	actor := "admin"
	if sess := session(r); sess != nil {
		if a, err := s.Store.AdminByID(r.Context(), sess.AdminID); err == nil && a != nil {
			actor = a.Login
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
