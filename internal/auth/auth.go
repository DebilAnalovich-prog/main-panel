// Package auth contains password, session and CSRF primitives.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// MinPasswordLength is enforced when bootstrapping or changing a password.
const MinPasswordLength = 12

// HashPassword returns a bcrypt hash.
func HashPassword(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return "", fmt.Errorf("auth: hash password: %w", err)
	}
	return string(hash), nil
}

// CheckPassword compares a password with a bcrypt hash in constant time.
func CheckPassword(hash, password string) bool {
	if hash == "" || password == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// ValidatePassword enforces a minimal policy.
func ValidatePassword(password string) error {
	if len([]rune(password)) < MinPasswordLength {
		return fmt.Errorf("пароль должен быть не короче %d символов", MinPasswordLength)
	}
	if strings.TrimSpace(password) != password {
		return errors.New("пароль не должен начинаться или заканчиваться пробелом")
	}
	return nil
}

// Random returns n random bytes encoded as base64url without padding.
func Random(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashToken returns the hex SHA-256 of a session or API token.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// Equal compares two strings without leaking timing information.
func Equal(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// LoginLimiter throttles failed logins per source address.
type LoginLimiter struct {
	mu       sync.Mutex
	attempts map[string]*attempt
}

type attempt struct {
	fails        int
	windowStart  time.Time
	blockedUntil time.Time
}

// NewLoginLimiter returns a limiter.
func NewLoginLimiter() *LoginLimiter {
	return &LoginLimiter{attempts: make(map[string]*attempt)}
}

// Check reports whether a login from ip may proceed.
func (l *LoginLimiter) Check(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.attempts[ip]
	if a == nil {
		return true, 0
	}
	now := time.Now()
	if now.Before(a.blockedUntil) {
		return false, a.blockedUntil.Sub(now)
	}
	if now.Sub(a.windowStart) > 15*time.Minute {
		delete(l.attempts, ip)
		return true, 0
	}
	return true, 0
}

// Fail records a failed attempt and blocks after five failures in 15 minutes.
func (l *LoginLimiter) Fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	a := l.attempts[ip]
	if a == nil || now.Sub(a.windowStart) > 15*time.Minute {
		a = &attempt{windowStart: now}
		l.attempts[ip] = a
	}
	a.fails++
	if a.fails >= 5 {
		a.blockedUntil = now.Add(15 * time.Minute)
	}
	if len(l.attempts) > 4096 {
		for k, v := range l.attempts {
			if now.Sub(v.windowStart) > 15*time.Minute && now.After(v.blockedUntil) {
				delete(l.attempts, k)
			}
		}
	}
}

// Success clears the failures for ip.
func (l *LoginLimiter) Success(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, ip)
}
