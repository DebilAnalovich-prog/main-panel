// Package store owns the SQLite database.
//
// One file, WAL mode, no ORM. The schema is created idempotently at startup so
// an upgrade never needs a migration tool for this size of service.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/DebilAnalovich-prog/main-panel/internal/model"
)

// DB wraps *sql.DB with typed helpers.
type DB struct {
	SQL *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS admins (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	login      TEXT NOT NULL UNIQUE,
	pass_hash  TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
	id         TEXT PRIMARY KEY,
	admin_id   INTEGER NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
	csrf       TEXT NOT NULL,
	ip         TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_expires ON sessions(expires_at);

CREATE TABLE IF NOT EXISTS bots (
	id                  INTEGER PRIMARY KEY AUTOINCREMENT,
	name                TEXT NOT NULL,
	token_enc           BLOB NOT NULL,
	token_hint          TEXT NOT NULL,
	webhook_secret_enc  BLOB NOT NULL,
	webhook_secret_hint TEXT NOT NULL DEFAULT '',
	webhook_domain      TEXT NOT NULL DEFAULT '',
	webhook_path        TEXT NOT NULL DEFAULT '/',
	upstream_url        TEXT NOT NULL DEFAULT '',
	enabled             INTEGER NOT NULL DEFAULT 1,
	created_at          TEXT NOT NULL,
	updated_at          TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS bots_domain ON bots(webhook_domain) WHERE webhook_domain <> '';

CREATE TABLE IF NOT EXISTS events (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	ts      TEXT NOT NULL,
	level   TEXT NOT NULL,
	bot_id  INTEGER NOT NULL DEFAULT 0,
	kind    TEXT NOT NULL,
	message TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS events_ts ON events(ts);

CREATE TABLE IF NOT EXISTS audit (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	ts      TEXT NOT NULL,
	actor   TEXT NOT NULL,
	action  TEXT NOT NULL,
	details TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS audit_ts ON audit(ts);

CREATE TABLE IF NOT EXISTS api_tokens (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	name         TEXT NOT NULL,
	prefix       TEXT NOT NULL,
	hash         TEXT NOT NULL UNIQUE,
	created_at   TEXT NOT NULL,
	last_used_at TEXT NOT NULL DEFAULT ''
);
`

// Open opens (and creates) the database.
func Open(ctx context.Context, path string) (*DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("store: empty database path")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("store: create directory: %w", err)
		}
	}
	dsn := "file:" + path +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: schema: %w", err)
	}
	if path != ":memory:" {
		_ = os.Chmod(path, 0o600)
	}
	return &DB{SQL: db}, nil
}

// Close closes the database.
func (d *DB) Close() error { return d.SQL.Close() }

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

// ---- admins ----

// CountAdmins reports how many panel accounts exist.
func (d *DB) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM admins`).Scan(&n)
	return n, err
}

// CreateAdmin inserts an administrator.
func (d *DB) CreateAdmin(ctx context.Context, login, passHash string) (int64, error) {
	res, err := d.SQL.ExecContext(ctx,
		`INSERT INTO admins (login, pass_hash, created_at) VALUES (?, ?, ?)`,
		login, passHash, now())
	if err != nil {
		return 0, fmt.Errorf("store: create admin: %w", err)
	}
	return res.LastInsertId()
}

// AdminByID loads an administrator by id.
func (d *DB) AdminByID(ctx context.Context, id int64) (*model.Admin, error) {
	row := d.SQL.QueryRowContext(ctx,
		`SELECT id, login, pass_hash, created_at FROM admins WHERE id = ?`, id)
	return scanAdmin(row)
}

// AdminByLogin loads an administrator by login.
func (d *DB) AdminByLogin(ctx context.Context, login string) (*model.Admin, error) {
	row := d.SQL.QueryRowContext(ctx,
		`SELECT id, login, pass_hash, created_at FROM admins WHERE login = ?`, login)
	return scanAdmin(row)
}

func scanAdmin(row *sql.Row) (*model.Admin, error) {
	var a model.Admin
	var created string
	if err := row.Scan(&a.ID, &a.Login, &a.PassHash, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	a.CreatedAt = parseTime(created)
	return &a, nil
}

// ---- sessions ----

// CreateSession stores a session keyed by the hash of the cookie value.
func (d *DB) CreateSession(ctx context.Context, s model.Session) error {
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO sessions (id, admin_id, csrf, ip, user_agent, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.AdminID, s.CSRF, s.IP, s.UserAgent,
		s.CreatedAt.UTC().Format(time.RFC3339Nano), s.ExpiresAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("store: create session: %w", err)
	}
	return nil
}

// SessionByID returns a live session or nil.
func (d *DB) SessionByID(ctx context.Context, id string) (*model.Session, error) {
	row := d.SQL.QueryRowContext(ctx,
		`SELECT id, admin_id, csrf, ip, user_agent, created_at, expires_at
		 FROM sessions WHERE id = ? AND expires_at > ?`, id, now())
	var s model.Session
	var created, expires string
	if err := row.Scan(&s.ID, &s.AdminID, &s.CSRF, &s.IP, &s.UserAgent, &created, &expires); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	s.CreatedAt, s.ExpiresAt = parseTime(created), parseTime(expires)
	return &s, nil
}

// DeleteSession removes a session.
func (d *DB) DeleteSession(ctx context.Context, id string) error {
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	return err
}

// DeleteExpiredSessions prunes old sessions.
func (d *DB) DeleteExpiredSessions(ctx context.Context) error {
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now())
	return err
}

// ---- bots ----

// ListBots returns every bot ordered by id.
func (d *DB) ListBots(ctx context.Context) ([]model.Bot, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT
		id, name, token_enc, token_hint, webhook_secret_enc, webhook_secret_hint,
		webhook_domain, webhook_path, upstream_url, enabled, created_at, updated_at
		FROM bots ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Bot
	for rows.Next() {
		b, err := scanBot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BotByID loads one bot.
func (d *DB) BotByID(ctx context.Context, id int64) (*model.Bot, error) {
	row := d.SQL.QueryRowContext(ctx, `SELECT
		id, name, token_enc, token_hint, webhook_secret_enc, webhook_secret_hint,
		webhook_domain, webhook_path, upstream_url, enabled, created_at, updated_at
		FROM bots WHERE id = ?`, id)
	b, err := scanBotRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// BotByDomain loads an enabled bot by webhook hostname.
func (d *DB) BotByDomain(ctx context.Context, domain string) (*model.Bot, error) {
	row := d.SQL.QueryRowContext(ctx, `SELECT
		id, name, token_enc, token_hint, webhook_secret_enc, webhook_secret_hint,
		webhook_domain, webhook_path, upstream_url, enabled, created_at, updated_at
		FROM bots WHERE lower(webhook_domain) = lower(?) AND enabled = 1`, domain)
	b, err := scanBotRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// CreateBot inserts a bot and returns its id.
func (d *DB) CreateBot(ctx context.Context, b model.Bot) (int64, error) {
	ts := now()
	res, err := d.SQL.ExecContext(ctx, `INSERT INTO bots
		(name, token_enc, token_hint, webhook_secret_enc, webhook_secret_hint,
		 webhook_domain, webhook_path, upstream_url, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.Name, b.TokenEnc, b.TokenHint, b.WebhookSecretEnc, b.WebhookSecretHint,
		b.WebhookDomain, b.WebhookPath, b.UpstreamURL, b.Enabled, ts, ts)
	if err != nil {
		return 0, fmt.Errorf("store: create bot: %w", err)
	}
	return res.LastInsertId()
}

// UpdateBot updates a bot, including empty secrets when the caller keeps them.
func (d *DB) UpdateBot(ctx context.Context, b model.Bot) error {
	_, err := d.SQL.ExecContext(ctx, `UPDATE bots SET
		name = ?, token_enc = ?, token_hint = ?, webhook_secret_enc = ?, webhook_secret_hint = ?,
		webhook_domain = ?, webhook_path = ?, upstream_url = ?, enabled = ?, updated_at = ?
		WHERE id = ?`,
		b.Name, b.TokenEnc, b.TokenHint, b.WebhookSecretEnc, b.WebhookSecretHint,
		b.WebhookDomain, b.WebhookPath, b.UpstreamURL, b.Enabled, now(), b.ID)
	if err != nil {
		return fmt.Errorf("store: update bot: %w", err)
	}
	return nil
}

// DeleteBot removes a bot.
func (d *DB) DeleteBot(ctx context.Context, id int64) error {
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM bots WHERE id = ?`, id)
	return err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanBot(rows *sql.Rows) (model.Bot, error) {
	var b model.Bot
	var created, updated string
	var enabled int
	if err := rows.Scan(&b.ID, &b.Name, &b.TokenEnc, &b.TokenHint, &b.WebhookSecretEnc,
		&b.WebhookSecretHint, &b.WebhookDomain, &b.WebhookPath, &b.UpstreamURL, &enabled, &created, &updated); err != nil {
		return model.Bot{}, err
	}
	b.Enabled = enabled != 0
	b.CreatedAt, b.UpdatedAt = parseTime(created), parseTime(updated)
	return b, nil
}

func scanBotRow(row *sql.Row) (model.Bot, error) {
	var b model.Bot
	var created, updated string
	var enabled int
	if err := row.Scan(&b.ID, &b.Name, &b.TokenEnc, &b.TokenHint, &b.WebhookSecretEnc,
		&b.WebhookSecretHint, &b.WebhookDomain, &b.WebhookPath, &b.UpstreamURL, &enabled, &created, &updated); err != nil {
		return model.Bot{}, err
	}
	b.Enabled = enabled != 0
	b.CreatedAt, b.UpdatedAt = parseTime(created), parseTime(updated)
	return b, nil
}

// ---- events ----

// AddEvent records an operational event.
func (d *DB) AddEvent(ctx context.Context, level, kind string, botID int64, message string) {
	_, _ = d.SQL.ExecContext(ctx,
		`INSERT INTO events (ts, level, bot_id, kind, message) VALUES (?, ?, ?, ?, ?)`,
		now(), level, botID, kind, message)
}

// ListEvents returns the newest events.
func (d *DB) ListEvents(ctx context.Context, limit int) ([]model.Event, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT id, ts, level, bot_id, kind, message FROM events ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Event
	for rows.Next() {
		var e model.Event
		var ts string
		if err := rows.Scan(&e.ID, &ts, &e.Level, &e.BotID, &e.Kind, &e.Message); err != nil {
			return nil, err
		}
		e.Time = parseTime(ts)
		out = append(out, e)
	}
	return out, rows.Err()
}

// PruneEvents keeps at most keep rows.
func (d *DB) PruneEvents(ctx context.Context, keep int) error {
	if keep < 100 {
		keep = 100
	}
	_, err := d.SQL.ExecContext(ctx,
		`DELETE FROM events WHERE id NOT IN (SELECT id FROM events ORDER BY id DESC LIMIT ?)`, keep)
	return err
}

// ---- audit ----

// AddAudit records an admin action.
func (d *DB) AddAudit(ctx context.Context, actor, action, details string) {
	_, _ = d.SQL.ExecContext(ctx,
		`INSERT INTO audit (ts, actor, action, details) VALUES (?, ?, ?, ?)`,
		now(), actor, action, details)
}

// ListAudit returns the newest audit rows.
func (d *DB) ListAudit(ctx context.Context, limit int) ([]model.Audit, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT id, ts, actor, action, details FROM audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Audit
	for rows.Next() {
		var a model.Audit
		var ts string
		if err := rows.Scan(&a.ID, &ts, &a.Actor, &a.Action, &a.Details); err != nil {
			return nil, err
		}
		a.Time = parseTime(ts)
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---- API tokens ----

// CreateAPIToken stores a hashed machine token.
func (d *DB) CreateAPIToken(ctx context.Context, t model.APIToken) error {
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO api_tokens (name, prefix, hash, created_at) VALUES (?, ?, ?, ?)`,
		t.Name, t.Prefix, t.Hash, now())
	return err
}

// APITokenByHash finds a token by its SHA-256 hash.
func (d *DB) APITokenByHash(ctx context.Context, hash string) (*model.APIToken, error) {
	row := d.SQL.QueryRowContext(ctx,
		`SELECT id, name, prefix, hash, created_at, last_used_at FROM api_tokens WHERE hash = ?`, hash)
	var t model.APIToken
	var created, last string
	if err := row.Scan(&t.ID, &t.Name, &t.Prefix, &t.Hash, &created, &last); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	t.CreatedAt = parseTime(created)
	if last != "" {
		t.LastUsedAt = parseTime(last)
	}
	return &t, nil
}

// TouchAPIToken records token use.
func (d *DB) TouchAPIToken(ctx context.Context, id int64) {
	_, _ = d.SQL.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, now(), id)
}

// ListAPITokens returns all machine tokens.
func (d *DB) ListAPITokens(ctx context.Context) ([]model.APIToken, error) {
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT id, name, prefix, hash, created_at, last_used_at FROM api_tokens ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.APIToken
	for rows.Next() {
		var t model.APIToken
		var created, last string
		if err := rows.Scan(&t.ID, &t.Name, &t.Prefix, &t.Hash, &created, &last); err != nil {
			return nil, err
		}
		t.CreatedAt = parseTime(created)
		if last != "" {
			t.LastUsedAt = parseTime(last)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteAPIToken revokes a token.
func (d *DB) DeleteAPIToken(ctx context.Context, id int64) error {
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ?`, id)
	return err
}
