// Package secret encrypts bot tokens and webhook secrets at rest.
//
// The key lives in the environment (MP_SECRET_KEY) and never touches the
// database. Values are sealed with AES-256-GCM, with a random nonce prefixed
// to the ciphertext. The admin UI only ever shows a mask.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
)

// Box seals and opens short secrets.
type Box struct {
	aead cipher.AEAD
}

// New builds a Box from a 32-byte key.
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("secret: key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secret: cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secret: gcm: %w", err)
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plaintext and returns nonce||ciphertext.
func (b *Box) Seal(plaintext string) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("secret: nonce: %w", err)
	}
	return b.aead.Seal(nonce, nonce, []byte(plaintext), nil), nil
}

// Open decrypts a value produced by Seal.
func (b *Box) Open(sealed []byte) (string, error) {
	if len(sealed) < b.aead.NonceSize() {
		return "", errors.New("secret: ciphertext is too short")
	}
	nonce, body := sealed[:b.aead.NonceSize()], sealed[b.aead.NonceSize():]
	out, err := b.aead.Open(nil, nonce, body, nil)
	if err != nil {
		return "", errors.New("secret: cannot decrypt, MP_SECRET_KEY changed?")
	}
	return string(out), nil
}

// MaskToken returns a display-safe hint for a Telegram bot token.
// "123456789:AAH..." becomes "123456789:***AbCd".
func MaskToken(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	id, rest, ok := strings.Cut(token, ":")
	if !ok {
		return tailMask(token)
	}
	if len(rest) <= 4 {
		return id + ":***"
	}
	return id + ":***" + rest[len(rest)-4:]
}

// MaskSecret returns a display-safe hint for an arbitrary secret.
func MaskSecret(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if len(v) <= 4 {
		return "***"
	}
	return "***" + v[len(v)-4:]
}

func tailMask(v string) string {
	if len(v) <= 4 {
		return "***"
	}
	return "***" + v[len(v)-4:]
}
