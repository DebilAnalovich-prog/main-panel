// Package model contains the small set of types the relay stores.
package model

import "time"

// Bot is one Telegram bot known to the relay.
//
// The token and webhook secret are stored encrypted; Hint fields are the masked
// values shown in the panel.
type Bot struct {
	ID                int64
	Name              string
	TokenEnc          []byte
	TokenHint         string
	WebhookSecretEnc  []byte
	WebhookSecretHint string
	WebhookDomain     string // hostname Telegram posts to, without scheme
	WebhookPath       string // path on the relay, default "/"
	UpstreamURL       string // bot endpoint that receives the forwarded POST
	Enabled           bool
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// Admin is a panel account.
type Admin struct {
	ID        int64
	Login     string
	PassHash  string
	CreatedAt time.Time
}

// Session is a server-side login session. ID is the SHA-256 of the cookie.
type Session struct {
	ID        string
	AdminID   int64
	CSRF      string
	IP        string
	UserAgent string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Event is an operational log line. It never contains tokens or message bodies.
type Event struct {
	ID      int64
	Time    time.Time
	Level   string
	BotID   int64
	Kind    string
	Message string
}

// Audit is a security-relevant admin action.
type Audit struct {
	ID      int64
	Time    time.Time
	Actor   string
	Action  string
	Details string
}

// APIToken is a machine credential for the panel API.
type APIToken struct {
	ID         int64
	Name       string
	Prefix     string
	Hash       string
	CreatedAt  time.Time
	LastUsedAt time.Time
}
