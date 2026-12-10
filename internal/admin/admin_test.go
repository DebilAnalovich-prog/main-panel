package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/auth"
	"github.com/DebilAnalovich-prog/main-panel/internal/config"
	"github.com/DebilAnalovich-prog/main-panel/internal/model"
	"github.com/DebilAnalovich-prog/main-panel/internal/secret"
	"github.com/DebilAnalovich-prog/main-panel/internal/store"
	"github.com/DebilAnalovich-prog/main-panel/internal/tg"
)

func testServer(t *testing.T) (*Server, *store.DB) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, t.TempDir()+"/panel.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	hash, err := auth.HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateAdmin(ctx, "admin", hash); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	box, err := secret.New(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		TelegramHost: "api.telegram.org", SessionTTL: time.Hour,
		UpstreamTimeout: 2 * time.Second, MaxWebhookBody: 1 << 20,
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := New(cfg, db, box, tg.New(cfg), log)
	if err != nil {
		t.Fatal(err)
	}
	return srv, db
}

type client struct {
	t      *testing.T
	base   string
	http   *http.Client
	csrf   string
	cookie *http.Cookie
}

func newClient(t *testing.T, ts *httptest.Server) *client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &client{t: t, base: ts.URL, http: &http.Client{Jar: jar, Timeout: 5 * time.Second}}
}

func (c *client) do(method, path string, body any, csrf bool) *http.Response {
	c.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	return res
}

func (c *client) login() {
	c.t.Helper()
	res := c.do(http.MethodPost, "/api/panel/login", map[string]string{
		"login": "admin", "password": "correct horse battery",
	}, false)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(res.Body)
		c.t.Fatalf("login status = %d: %s", res.StatusCode, raw)
	}
	var out struct {
		CSRF string `json:"csrf"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		c.t.Fatal(err)
	}
	if out.CSRF == "" {
		c.t.Fatal("empty csrf")
	}
	c.csrf = out.CSRF
}

func TestLoginMeAndSPA(t *testing.T) {
	srv, _ := testServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	c := newClient(t, ts)

	res := c.do(http.MethodGet, "/api/panel/bots", nil, false)
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d", res.StatusCode)
	}
	res.Body.Close()

	bad := c.do(http.MethodPost, "/api/panel/login", map[string]string{"login": "admin", "password": "wrong"}, false)
	if bad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad login status = %d", bad.StatusCode)
	}
	bad.Body.Close()

	c.login()

	meRes := c.do(http.MethodGet, "/api/panel/me", nil, false)
	if meRes.StatusCode != http.StatusOK {
		t.Fatalf("me status = %d", meRes.StatusCode)
	}
	var me struct {
		User string `json:"user"`
		CSRF string `json:"csrf"`
	}
	if err := json.NewDecoder(meRes.Body).Decode(&me); err != nil {
		t.Fatal(err)
	}
	meRes.Body.Close()
	if me.User != "admin" || me.CSRF == "" {
		t.Fatalf("me = %+v", me)
	}

	root := c.do(http.MethodGet, "/", nil, false)
	body, _ := io.ReadAll(root.Body)
	root.Body.Close()
	if root.StatusCode != http.StatusOK || !strings.Contains(string(body), `<div id="app">`) {
		t.Fatalf("spa status=%d body=%q", root.StatusCode, string(body[:min(80, len(body))]))
	}
}

func TestBotCRUD(t *testing.T) {
	srv, db := testServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	c := newClient(t, ts)
	c.login()

	payload := map[string]any{
		"name": "Support", "token": "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw",
		"webhook_domain": "hook.example.com", "webhook_path": "/",
		"upstream_url": "https://bot.example.com/", "enabled": true,
	}
	res := c.do(http.MethodPost, "/api/panel/bots", payload, false)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("no-csrf status = %d", res.StatusCode)
	}
	res.Body.Close()

	res = c.do(http.MethodPost, "/api/panel/bots", payload, true)
	if res.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(res.Body)
		t.Fatalf("create status = %d: %s", res.StatusCode, raw)
	}
	var created struct {
		Bot botDTO `json:"bot"`
	}
	if err := json.NewDecoder(res.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if created.Bot.ID == 0 || created.Bot.WebhookURL != "https://hook.example.com/" {
		t.Fatalf("created = %+v", created.Bot)
	}
	if strings.Contains(created.Bot.TokenHint, "AAHdq") {
		t.Fatal("token hint leaks secret")
	}
	if !strings.HasPrefix(created.Bot.SecretHint, "***") {
		t.Fatalf("secret hint = %q", created.Bot.SecretHint)
	}

	list := c.do(http.MethodGet, "/api/panel/bots", nil, false)
	if list.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d", list.StatusCode)
	}
	var listed struct {
		Bots []botDTO `json:"bots"`
	}
	if err := json.NewDecoder(list.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	list.Body.Close()
	if len(listed.Bots) != 1 || listed.Bots[0].Name != "Support" {
		t.Fatalf("bots = %+v", listed.Bots)
	}

	update := map[string]any{
		"name": "Support 2", "token": "", "webhook_domain": "hook2.example.com",
		"webhook_path": "/tg", "upstream_url": "https://bot2.example.com/", "enabled": false,
	}
	res = c.do(http.MethodPut, "/api/panel/bots/"+itoa(created.Bot.ID), update, true)
	if res.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(res.Body)
		t.Fatalf("update status = %d: %s", res.StatusCode, raw)
	}
	var updated struct {
		Bot botDTO `json:"bot"`
	}
	if err := json.NewDecoder(res.Body).Decode(&updated); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if updated.Bot.Name != "Support 2" || updated.Bot.Enabled || updated.Bot.WebhookURL != "https://hook2.example.com/tg" {
		t.Fatalf("updated = %+v", updated.Bot)
	}
	if updated.Bot.TokenHint != created.Bot.TokenHint {
		t.Fatal("token hint changed after update with an empty token")
	}

	del := c.do(http.MethodDelete, "/api/panel/bots/"+itoa(created.Bot.ID), nil, true)
	if del.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d", del.StatusCode)
	}
	del.Body.Close()
	bots, err := db.ListBots(context.Background())
	if err != nil || len(bots) != 0 {
		t.Fatalf("bots after delete: %v %+v", err, bots)
	}
}

func TestDuplicateDomain(t *testing.T) {
	srv, _ := testServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	c := newClient(t, ts)
	c.login()
	payload := map[string]any{
		"name": "A", "token": "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw",
		"webhook_domain": "hook.example.com", "webhook_path": "/", "enabled": true,
	}
	res := c.do(http.MethodPost, "/api/panel/bots", payload, true)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("first status = %d", res.StatusCode)
	}
	res.Body.Close()
	payload["name"] = "B"
	res = c.do(http.MethodPost, "/api/panel/bots", payload, true)
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate status = %d", res.StatusCode)
	}
	res.Body.Close()
}

func TestMachineAPIToken(t *testing.T) {
	srv, db := testServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	if err := db.CreateAPIToken(context.Background(), model.APIToken{Name: "mon", Prefix: "rp_test", Hash: auth.HashToken("rp_secret")}); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/bots", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no bearer status = %d", res.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/v1/bots", nil)
	req.Header.Set("Authorization", "Bearer rp_secret")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("bearer status = %d", res.StatusCode)
	}
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
