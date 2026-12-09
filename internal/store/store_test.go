package store

import (
	"context"
	"testing"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/model"
)

func openTest(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), t.TempDir()+"/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestAdminAndSession(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	id, err := db.CreateAdmin(ctx, "admin", "hash")
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.AdminByLogin(ctx, "admin")
	if err != nil || a == nil || a.ID != id {
		t.Fatalf("admin lookup: %v %+v", err, a)
	}
	if _, err := db.AdminByLogin(ctx, "missing"); err != nil {
		t.Fatal(err)
	}

	s := model.Session{
		ID: "abc", AdminID: id, CSRF: "csrf", IP: "127.0.0.1",
		CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Hour),
	}
	if err := db.CreateSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	got, err := db.SessionByID(ctx, "abc")
	if err != nil || got == nil || got.AdminID != id || got.CSRF != "csrf" {
		t.Fatalf("session lookup: %v %+v", err, got)
	}
	if err := db.DeleteSession(ctx, "abc"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.SessionByID(ctx, "abc"); got != nil {
		t.Fatal("session should be deleted")
	}
}

func TestBotCRUD(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	bot := model.Bot{
		Name: "Support", TokenEnc: []byte("enc"), TokenHint: "1:***abcd",
		WebhookSecretEnc: []byte("sec"), WebhookSecretHint: "***ef01",
		WebhookDomain: "hook.example.com", WebhookPath: "/", UpstreamURL: "https://bot.example.com/",
		Enabled: true,
	}
	id, err := db.CreateBot(ctx, bot)
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.BotByDomain(ctx, "HOOK.example.com")
	if err != nil || got == nil || got.ID != id {
		t.Fatalf("by domain: %v %+v", err, got)
	}
	got.Name = "Support 2"
	got.Enabled = false
	if err := db.UpdateBot(ctx, *got); err != nil {
		t.Fatal(err)
	}
	if byDomain, _ := db.BotByDomain(ctx, "hook.example.com"); byDomain != nil {
		t.Fatal("disabled bot should not resolve by domain")
	}
	list, err := db.ListBots(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "Support 2" {
		t.Fatalf("list: %v %+v", err, list)
	}
	if err := db.DeleteBot(ctx, id); err != nil {
		t.Fatal(err)
	}
	if list, _ := db.ListBots(ctx); len(list) != 0 {
		t.Fatal("bot should be deleted")
	}
}

func TestUniqueDomain(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	mk := func(name string) error {
		_, err := db.CreateBot(ctx, model.Bot{
			Name: name, TokenEnc: []byte("x"), WebhookSecretEnc: []byte("y"), WebhookDomain: "hook.example.com",
			WebhookPath: "/", Enabled: true,
		})
		return err
	}
	if err := mk("a"); err != nil {
		t.Fatal(err)
	}
	if err := mk("b"); err == nil {
		t.Fatal("expected unique constraint error")
	}
}

func TestEventsAuditTokens(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	db.AddEvent(ctx, "warn", "test", 1, "hello")
	events, err := db.ListEvents(ctx, 10)
	if err != nil || len(events) != 1 || events[0].Message != "hello" {
		t.Fatalf("events: %v %+v", err, events)
	}
	db.AddAudit(ctx, "admin", "test.action", "details")
	audit, err := db.ListAudit(ctx, 10)
	if err != nil || len(audit) != 1 || audit[0].Action != "test.action" {
		t.Fatalf("audit: %v %+v", err, audit)
	}
	if err := db.CreateAPIToken(ctx, model.APIToken{Name: "mon", Prefix: "rp_x", Hash: "h"}); err != nil {
		t.Fatal(err)
	}
	tok, err := db.APITokenByHash(ctx, "h")
	if err != nil || tok == nil || tok.Name != "mon" {
		t.Fatalf("token: %v %+v", err, tok)
	}
	db.TouchAPIToken(ctx, tok.ID)
	tokens, _ := db.ListAPITokens(ctx)
	if len(tokens) != 1 || tokens[0].LastUsedAt.IsZero() {
		t.Fatalf("tokens: %+v", tokens)
	}
}
