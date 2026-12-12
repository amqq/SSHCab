package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/maypok86/otter/v2"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/store"
)

// API tokens let scripts and tools call the API as the admin, with
// "Authorization: Bearer <token>". Only a SHA-256 hash is stored; the
// token is shown once when it is created.

// TokenPrefix starts every API token, so leaked tokens are easy to find
// (for example by secret scanners).
const TokenPrefix = "sshcab_"

// Token limits.
const (
	MaxTokens        = 100
	MaxTokenDays     = 3650
	maxTokenName     = 64
	tokenCacheTTL    = 30 * time.Second // how long a checked token is trusted without the database
	touchEvery       = time.Minute      // last-used time is written at most this often
	tokenPrefixShown = len(TokenPrefix) + 6
)

// Tokens manages API tokens.
type Tokens struct {
	repo  store.APITokenRepo
	cache *otter.Cache[string, store.APIToken]

	mu      sync.Mutex
	touched map[int64]time.Time
}

// NewTokens creates the token service.
func NewTokens(repo store.APITokenRepo) *Tokens {
	return &Tokens{repo: repo, touched: map[int64]time.Time{},
		cache: otter.Must(&otter.Options[string, store.APIToken]{
			MaximumSize:      1000,
			ExpiryCalculator: otter.ExpiryWriting[string, store.APIToken](tokenCacheTTL),
		})}
}

// List returns all tokens, newest first, including expired ones.
func (t *Tokens) List(ctx context.Context) ([]store.APIToken, error) { return t.repo.List(ctx) }

// Create makes a token valid for days days and returns it in plain text.
// This is the only time the plain token is available.
func (t *Tokens) Create(ctx context.Context, name string, days int) (string, store.APIToken, error) {
	name = strings.TrimSpace(name)
	f := map[string]string{}
	if name == "" || len(name) > maxTokenName {
		f["name"] = fmt.Sprintf("must be 1-%d characters", maxTokenName)
	}
	if days < 1 || days > MaxTokenDays {
		f["days"] = fmt.Sprintf("must be between 1 and %d days", MaxTokenDays)
	}
	if len(f) > 0 {
		return "", store.APIToken{}, &apperr.Validation{Fields: f}
	}
	list, err := t.repo.List(ctx)
	if err != nil {
		return "", store.APIToken{}, err
	}
	if len(list) >= MaxTokens {
		return "", store.APIToken{}, &apperr.Unprocessable{Msg: fmt.Sprintf("at most %d tokens; delete unused ones first", MaxTokens)}
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	plain := TokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	now := time.Now().UTC()
	tok := store.APIToken{Name: name, Hash: hashToken(plain), Prefix: plain[:tokenPrefixShown],
		CreatedAt: now, ExpiresAt: now.Add(time.Duration(days) * 24 * time.Hour)}
	if err := t.repo.Create(ctx, &tok); err != nil {
		return "", store.APIToken{}, err
	}
	return plain, tok, nil
}

// Delete revokes a token at once.
func (t *Tokens) Delete(ctx context.Context, id int64) error {
	if err := t.repo.Delete(ctx, id); err != nil {
		return err
	}
	t.cache.InvalidateAll() // the cache is keyed by hash; revoking is rare
	return nil
}

// Check returns the token if plain is a valid, unexpired token, and
// records its use.
func (t *Tokens) Check(ctx context.Context, plain, ip string) (store.APIToken, bool) {
	if !strings.HasPrefix(plain, TokenPrefix) || len(plain) > 128 {
		return store.APIToken{}, false
	}
	h := hashToken(plain)
	tok, ok := t.cache.GetIfPresent(h)
	if !ok {
		var err error
		tok, err = t.repo.FindByHash(ctx, h)
		if err != nil {
			return store.APIToken{}, false
		}
		t.cache.Set(h, tok)
	}
	now := time.Now()
	if now.After(tok.ExpiresAt) {
		return store.APIToken{}, false
	}
	t.mu.Lock()
	due := now.Sub(t.touched[tok.ID]) >= touchEvery
	if due {
		t.touched[tok.ID] = now
	}
	t.mu.Unlock()
	if due {
		_ = t.repo.TouchUsed(ctx, tok.ID, now.UTC(), ip)
	}
	return tok, true
}

// ErrTokenSession is returned when a token calls an endpoint that needs a
// panel login (tokens, backups, server passwords).
var ErrTokenSession = errors.New("this needs a panel login; API tokens cannot use it")
