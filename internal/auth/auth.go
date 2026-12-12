// Package auth implements admin login sessions and failed-request rate
// limiting. Both are kept in the Otter in-memory cache, so a restart logs
// everyone out and clears rate-limit counters.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"time"

	"github.com/maypok86/otter/v2"
)

// Session is a logged-in admin session.
type Session struct {
	Username  string
	CreatedAt time.Time
	ExpiresAt time.Time
	ClientIP  string
	ttl       time.Duration
}

// Sessions stores sessions keyed by the SHA-256 of their token, so a memory
// dump does not reveal usable cookies.
type Sessions struct {
	cache *otter.Cache[string, Session]
}

// NewSessions creates a session store holding at most maxEntries sessions.
func NewSessions(maxEntries int) *Sessions {
	c := otter.Must(&otter.Options[string, Session]{
		MaximumSize: maxEntries,
		ExpiryCalculator: otter.ExpiryCreatingFunc(func(e otter.Entry[string, Session]) time.Duration {
			return e.Value.ttl
		}),
	})
	return &Sessions{cache: c}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Create starts a session and returns its token.
func (s *Sessions) Create(username, clientIP string, lifetime time.Duration) (string, Session) {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never fails on supported platforms
	token := base64.RawURLEncoding.EncodeToString(b)
	now := time.Now()
	sess := Session{Username: username, CreatedAt: now, ExpiresAt: now.Add(lifetime), ClientIP: clientIP, ttl: lifetime}
	s.cache.Set(hashToken(token), sess)
	return token, sess
}

// Get returns the session for token if it exists and has not expired.
func (s *Sessions) Get(token string) (Session, bool) {
	if token == "" {
		return Session{}, false
	}
	sess, ok := s.cache.GetIfPresent(hashToken(token))
	if !ok || time.Now().After(sess.ExpiresAt) {
		return Session{}, false
	}
	return sess, true
}

// Delete ends a session.
func (s *Sessions) Delete(token string) {
	if token != "" {
		s.cache.Invalidate(hashToken(token))
	}
}

// CheckCredentials compares username and password in constant time.
func CheckCredentials(gotUser, gotPass, wantUser, wantPass string) bool {
	u := sha256.Sum256([]byte(gotUser))
	wu := sha256.Sum256([]byte(wantUser))
	p := sha256.Sum256([]byte(gotPass))
	wp := sha256.Sum256([]byte(wantPass))
	okUser := subtle.ConstantTimeCompare(u[:], wu[:])
	okPass := subtle.ConstantTimeCompare(p[:], wp[:])
	return okUser&okPass == 1
}
