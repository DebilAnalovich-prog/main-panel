package admin

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func testServer(t *testing.T) (*Server, *store.DB, *secret.Box) {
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
	return srv, db, box
}

func noRedirectClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       5 * time.Second,
	}
}

func login(t *testing.T, ts *httptest.Server, password string) *http.Response {
	t.Helper()
	res, err := noRedirectClient().PostForm(ts.URL+"/login", url.Values{
		"login": {"admin"}, "password": {password},
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestLoginAndCSRF(t *testing.T) {
	srv, db, _ := testServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	bad := login(t, ts, "wrong password")
	if bad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad login status = %d", bad.StatusCode)
	}
	_ = bad.Body.Close()

	ok := login(t, ts, "correct horse battery")
	if ok.StatusCode != http.StatusSeeOther {
		t.Fatalf("login status = %d", ok.StatusCode)
	}
	var cookie *http.Cookie
	for _, c := range ok.Cookies() {
		if c.Name == cookieName {
			cookie = c
		}
	}
	_ = ok.Body.Close()
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	sess, err := db.SessionByID(context.Background(), auth.HashToken(cookie.Value))
	if err != nil || sess == nil {
		t.Fatalf("session: %v %+v", err, sess)
	}

	form := url.Values{
		"csrf": {sess.CSRF}, "name": {"Support"},
		"token":          {"123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw"},
		"webhook_domain": {"hook.example.com"}, "webhook_path": {"/"},
		"upstream_url": {"https://bot.example.com/"}, "enabled": {"on"},
	}
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/bots/new", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	res, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("create status = %d", res.StatusCode)
	}
	bots, err := db.ListBots(context.Background())
	if err != nil || len(bots) != 1 {
		t.Fatalf("bots: %v %+v", err, bots)
	}
	if bots[0].WebhookDomain != "hook.example.com" || !bots[0].Enabled {
		t.Fatalf("bot = %+v", bots[0])
	}
	if strings.Contains(bots[0].TokenHint, "AAHdq") {
		t.Fatal("token hint leaks the secret")
	}

	// Same POST without CSRF must be rejected.
	noCSRF := url.Values{"name": {"X"}, "token": {"123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw"}}
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/bots/new", strings.NewReader(noCSRF.Encode()))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.AddCookie(cookie)
	res2, err := noRedirectClient().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	_ = res2.Body.Close()
	if res2.StatusCode != http.StatusForbidden {
		t.Fatalf("csrf status = %d", res2.StatusCode)
	}
}

func TestUnauthenticatedRedirect(t *testing.T) {
	srv, _, _ := testServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	res, err := noRedirectClient().Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
		t.Fatalf("status = %d, location = %q", res.StatusCode, res.Header.Get("Location"))
	}
}

func TestAPITokenAuth(t *testing.T) {
	srv, db, _ := testServer(t)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	if err := db.CreateAPIToken(context.Background(), model.APIToken{Name: "mon", Prefix: "rp_", Hash: "h"}); err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(ts.URL + "/api/v1/bots")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token status = %d", res.StatusCode)
	}
}
