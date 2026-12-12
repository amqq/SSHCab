package settings_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amqq/SSHCab/internal/config"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/store/sqlite"
)

func openDB(t *testing.T) *sqlite.DB {
	t.Helper()
	db, err := sqlite.Open(context.Background(), config.SQLiteConfig{
		Path: filepath.Join(t.TempDir(), "t.db"), BusyTimeout: time.Second, JournalMode: "WAL",
		Synchronous: "NORMAL", MaxReadConnections: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func patch(kv map[string]any) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for k, v := range kv {
		b, _ := json.Marshal(v)
		out[k] = b
	}
	return out
}

func TestDefaultsAreValid(t *testing.T) {
	d := settings.Defaults()
	if err := d.Validate(500); err != nil {
		t.Fatal(err)
	}
}

func TestUpdatePersistsAndApplies(t *testing.T) {
	db := openDB(t)
	svc, err := settings.NewService(context.Background(), db, 500, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if svc.Get().DefaultGroupName != "default" {
		t.Fatalf("default group name = %q", svc.Get().DefaultGroupName)
	}
	_, err = svc.Update(context.Background(), patch(map[string]any{
		"default_ssh_port":   2222,
		"connect_timeout":    "20s",
		"output_limit":       "2MiB",
		"default_group_name": "Main",
	}))
	if err != nil {
		t.Fatal(err)
	}
	got := svc.Get()
	if got.DefaultSSHPort != 2222 || got.ConnectTimeout.D() != 20*time.Second || got.OutputLimit != 2<<20 {
		t.Fatalf("not applied: %+v", got)
	}

	// A new service instance (restart) reads the stored values.
	svc2, err := settings.NewService(context.Background(), db, 500, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if g := svc2.Get(); g.DefaultSSHPort != 2222 || g.DefaultGroupName != "Main" || g.OutputLimit != 2<<20 {
		t.Fatalf("not persisted: %+v", g)
	}
}

func TestUpdateRejectsInvalid(t *testing.T) {
	db := openDB(t)
	svc, _ := settings.NewService(context.Background(), db, 50, quiet)
	cases := []map[string]any{
		{"default_ssh_port": 0},
		{"max_concurrency": 51},      // above ssh.max_connections
		{"default_concurrency": 200}, // above max concurrency
		{"connect_timeout": "500ms"}, // below 1s
		{"connect_timeout": "soon"},  // not a duration
		{"host_key_checking": "maybe"},
		{"unknown_setting": 1},
		{"default_private_key": "not a key"},
		{"output_limit": "1KiB"},
	}
	for _, c := range cases {
		_, err := svc.Update(context.Background(), patch(c))
		var ve *settings.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%v: want validation error, got %v", c, err)
			continue
		}
		for k := range c {
			if _, ok := ve.Fields[k]; !ok {
				t.Errorf("%v: error not reported on %s: %v", c, k, ve.Fields)
			}
		}
	}
	if svc.Get().DefaultSSHPort != 22 {
		t.Fatal("invalid update changed settings")
	}
}

func TestInvalidStoredValueFallsBackToDefault(t *testing.T) {
	db := openDB(t)
	svc, _ := settings.NewService(context.Background(), db, 500, quiet)
	if _, err := svc.Update(context.Background(), patch(map[string]any{"max_concurrency": 400, "default_concurrency": 300})); err != nil {
		t.Fatal(err)
	}
	// Restart with a lower ssh.max_connections.
	svc2, err := settings.NewService(context.Background(), db, 100, quiet)
	if err != nil {
		t.Fatal(err)
	}
	g := svc2.Get()
	if g.MaxConcurrency > 100 || g.DefaultConcurrency > g.MaxConcurrency {
		t.Fatalf("not clamped: max=%d default=%d", g.MaxConcurrency, g.DefaultConcurrency)
	}
}

func TestTelegramSettings(t *testing.T) {
	db := openDB(t)
	svc, err := settings.NewService(context.Background(), db, 500, quiet)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]any{
		{"telegram_bot_token": "not-a-token"},
		{"telegram_allowed_users": "42, ann"},
		{"telegram_allowed_users": "-5"},
		{"telegram_notify": "sometimes"},
		{"telegram_panel_url": "ftp://x"},
	} {
		var ve *settings.ValidationError
		if _, err := svc.Update(context.Background(), patch(bad)); !errors.As(err, &ve) {
			t.Fatalf("%v accepted: %v", bad, err)
		}
	}
	got, err := svc.Update(context.Background(), patch(map[string]any{
		"telegram_bot_token":     " 123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA ",
		"telegram_allowed_users": "42, 7 42;9",
		"telegram_panel_url":     "https://sshcab.example.com/",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got.TelegramBotToken != "123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" || got.TelegramPanelURL != "https://sshcab.example.com" {
		t.Fatalf("not normalised: %+v", got)
	}
	if ids := got.TelegramUsers(); len(ids) != 3 || ids[0] != 42 || ids[1] != 7 || ids[2] != 9 {
		t.Fatalf("users %v", ids)
	}
}

func TestDefaultPuTTYKeyIsStoredAsOpenSSH(t *testing.T) {
	db := openDB(t)
	svc, err := settings.NewService(context.Background(), db, 500, quiet)
	if err != nil {
		t.Fatal(err)
	}
	ppk, err := os.ReadFile("../sshx/testdata/ed25519-v2-pass.ppk")
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.Update(context.Background(), patch(map[string]any{"default_private_key": string(ppk), "default_key_passphrase": "testkey"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.DefaultPrivateKey, "-----BEGIN OPENSSH PRIVATE KEY-----") || got.DefaultKeyPassphrase != "testkey" {
		t.Fatalf("stored %.40q / %q", got.DefaultPrivateKey, got.DefaultKeyPassphrase)
	}
	if _, err := svc.Update(context.Background(), patch(map[string]any{"default_private_key": string(ppk), "default_key_passphrase": "bad"})); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
}
