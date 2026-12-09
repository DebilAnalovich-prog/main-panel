package webhook

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/config"
	"github.com/DebilAnalovich-prog/main-panel/internal/model"
	"github.com/DebilAnalovich-prog/main-panel/internal/store"
)

func testHandler(t *testing.T, upstream string) (*Handler, *store.DB) {
	t.Helper()
	db, err := store.Open(context.Background(), t.TempDir()+"/wh.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.CreateBot(context.Background(), model.Bot{
		Name: "bot", TokenEnc: []byte("t"), WebhookSecretEnc: []byte("s"),
		WebhookDomain: "hook.example.com", WebhookPath: "/", UpstreamURL: upstream, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{UpstreamTimeout: 5 * time.Second, MaxWebhookBody: 1 << 20}
	h := New(cfg, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return h, db
}

func TestForwardPreservesBodyAndSecret(t *testing.T) {
	var gotBody string
	var gotSecret string
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		gotSecret = r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	h, _ := testHandler(t, upstream.URL+"/")
	h.Client = upstream.Client()

	req := httptest.NewRequest(http.MethodPost, "https://hook.example.com/", strings.NewReader(`{"update_id":1}`))
	req.Host = "hook.example.com"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "s3cret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if gotBody != `{"update_id":1}` {
		t.Fatalf("upstream body = %q", gotBody)
	}
	if gotSecret != "s3cret" {
		t.Fatalf("secret header = %q", gotSecret)
	}
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("response body = %q", rec.Body.String())
	}
}

func TestUnknownHost(t *testing.T) {
	h, _ := testHandler(t, "https://bot.example.com/")
	req := httptest.NewRequest(http.MethodPost, "https://unknown.example.com/", strings.NewReader("{}"))
	req.Host = "unknown.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	h, _ := testHandler(t, "https://bot.example.com/")
	req := httptest.NewRequest(http.MethodGet, "https://hook.example.com/", nil)
	req.Host = "hook.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestUpstreamFailure(t *testing.T) {
	h, _ := testHandler(t, "https://127.0.0.1:1/")
	req := httptest.NewRequest(http.MethodPost, "https://hook.example.com/", strings.NewReader("{}"))
	req.Host = "hook.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d", rec.Code)
	}
}
