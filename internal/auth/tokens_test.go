package auth

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/amqq/SSHCab/internal/config"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/store/sqlite"
)

func TestTokens(t *testing.T) {
	db, err := sqlite.Open(context.Background(), config.SQLiteConfig{Path: filepath.Join(t.TempDir(), "t.db"),
		BusyTimeout: time.Second, JournalMode: "WAL", Synchronous: "NORMAL", MaxReadConnections: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	tk := NewTokens(db.APITokens())

	plain, tok, err := tk.Create(ctx, " deploy ", 7)
	if err != nil || tok.Name != "deploy" || tok.Hash == plain {
		t.Fatalf("create: %v %+v", err, tok)
	}
	got, ok := tk.Check(ctx, plain, "10.0.0.1")
	if !ok || got.ID != tok.ID {
		t.Fatal("valid token rejected")
	}
	list, _ := tk.List(ctx)
	if len(list) != 1 || list[0].LastUsedAt == nil || list[0].LastUsedIP != "10.0.0.1" {
		t.Fatalf("last use not recorded: %+v", list)
	}
	for _, bad := range []string{"", "sshcab_", plain + "x", "Bearer " + plain} {
		if _, ok := tk.Check(ctx, bad, ""); ok {
			t.Fatalf("%q accepted", bad)
		}
	}

	// An expired token is rejected even when it is in the cache.
	expired := store.APIToken{Name: "old", Hash: hashToken(TokenPrefix + "old"), Prefix: "sshcab_old",
		CreatedAt: time.Now().Add(-48 * time.Hour), ExpiresAt: time.Now().Add(-time.Hour)}
	if err := db.APITokens().Create(ctx, &expired); err != nil {
		t.Fatal(err)
	}
	if _, ok := tk.Check(ctx, TokenPrefix+"old", ""); ok {
		t.Fatal("expired token accepted")
	}

	if err := tk.Delete(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := tk.Check(ctx, plain, ""); ok {
		t.Fatal("deleted token still accepted (cache)")
	}
	if _, _, err := tk.Create(ctx, "x", MaxTokenDays+1); err == nil {
		t.Fatal("too long a lifetime accepted")
	}
}
