//go:build !windows

package sshx_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/sshx/sshtest"
)

var opts = sshx.Options{ConnectTimeout: 5 * time.Second, VerifyHostKey: true}

func startServer(t *testing.T) *sshtest.Server {
	t.Helper()
	srv, err := sshtest.Start("127.0.0.1:0", "tester", "pw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv
}

func TestRunCommandAndExitCode(t *testing.T) {
	srv := startServer(t)
	m := sshx.NewManager(4)
	c, err := m.Dial(context.Background(), sshx.Target{Host: srv.Host, Port: srv.Port, User: "tester", Password: "pw"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if m.Active() != 1 {
		t.Fatalf("active = %d", m.Active())
	}
	if c.HostKey == "" {
		t.Fatal("host key not recorded")
	}

	res, err := c.Run(context.Background(), "echo out; echo err >&2; exit 3", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "out\n" || res.Stderr != "err\n" || res.ExitCode != 3 {
		t.Fatalf("unexpected result %+v", res)
	}

	res, err = c.Run(context.Background(), "head -c 5000 /dev/zero", 100)
	if err != nil || !res.Truncated || len(res.Stdout) != 100 {
		t.Fatalf("truncation: %v %+v", err, len(res.Stdout))
	}

	_ = c.Close()
	if m.Active() != 0 {
		t.Fatalf("slot not released: %d", m.Active())
	}
}

func TestRunCancel(t *testing.T) {
	srv := startServer(t)
	m := sshx.NewManager(1)
	c, err := m.Dial(context.Background(), sshx.Target{Host: srv.Host, Port: srv.Port, User: "tester", Password: "pw"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = c.Run(ctx, "sleep 30", 1024)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want deadline error, got %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("cancel took too long")
	}
}

func TestAuthFailure(t *testing.T) {
	srv := startServer(t)
	m := sshx.NewManager(1)
	_, err := m.Dial(context.Background(), sshx.Target{Host: srv.Host, Port: srv.Port, User: "tester", Password: "wrong"}, opts)
	if err == nil {
		t.Fatal("expected auth failure")
	}
	if m.Active() != 0 {
		t.Fatal("slot leaked after failure")
	}
}

func TestHostKeyTOFU(t *testing.T) {
	srv := startServer(t)
	m := sshx.NewManager(2)
	tgt := sshx.Target{Host: srv.Host, Port: srv.Port, User: "tester", Password: "pw"}
	c, err := m.Dial(context.Background(), tgt, opts)
	if err != nil {
		t.Fatal(err)
	}
	stored := c.HostKey
	_ = c.Close()

	tgt.KnownHostKey = stored
	c, err = m.Dial(context.Background(), tgt, opts)
	if err != nil {
		t.Fatalf("known key rejected: %v", err)
	}
	_ = c.Close()

	// Another server (different host key) on the same address must fail.
	other := startServer(t)
	tgt.Port = other.Port
	_, err = m.Dial(context.Background(), tgt, opts)
	var mm *sshx.HostKeyMismatchError
	if !errors.As(err, &mm) {
		t.Fatalf("want mismatch, got %v", err)
	}

	// With checking disabled the changed key is accepted.
	c, err = m.Dial(context.Background(), tgt, sshx.Options{ConnectTimeout: 5 * time.Second, VerifyHostKey: false})
	if err != nil {
		t.Fatalf("disabled checking: %v", err)
	}
	_ = c.Close()
}

func TestConnectionLimitWaits(t *testing.T) {
	srv := startServer(t)
	m := sshx.NewManager(1)
	tgt := sshx.Target{Host: srv.Host, Port: srv.Port, User: "tester", Password: "pw"}
	c, err := m.Dial(context.Background(), tgt, opts)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := m.Dial(ctx, tgt, opts); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second dial should wait for a slot, got %v", err)
	}
	_ = c.Close()
	c2, err := m.Dial(context.Background(), tgt, opts)
	if err != nil {
		t.Fatal(err)
	}
	_ = c2.Close()
}

func TestPrivateKeyWithPassphrase(t *testing.T) {
	srv := startServer(t)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := string(pem.EncodeToMemory(block))
	sshPub, _ := ssh.NewPublicKey(pub)
	srv.AuthorizedKey = sshPub

	if _, err := sshx.ParseSigner(keyPEM, ""); !errors.Is(err, sshx.ErrPassphraseRequired) {
		t.Fatalf("want passphrase required, got %v", err)
	}
	if _, err := sshx.ParseSigner(keyPEM, "wrong"); err == nil {
		t.Fatal("wrong passphrase accepted")
	}

	m := sshx.NewManager(1)
	c, err := m.Dial(context.Background(), sshx.Target{Host: srv.Host, Port: srv.Port, User: "tester",
		PrivateKey: keyPEM, Passphrase: "secret"}, opts)
	if err != nil {
		t.Fatalf("key auth: %v", err)
	}
	_ = c.Close()
	if fp := sshx.KeyFingerprint(keyPEM, "secret"); fp != ssh.FingerprintSHA256(sshPub) {
		t.Fatalf("fingerprint %s", fp)
	}
}

func TestUnencryptedKeyIgnoresPassphrase(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(priv, "") // OpenSSH format, not encrypted
	if err != nil {
		t.Fatal(err)
	}
	key := string(pem.EncodeToMemory(block))
	if _, err := sshx.ParseSigner(key, "not-needed"); err != nil {
		t.Fatalf("a passphrase for an unencrypted key must be ignored: %v", err)
	}
}
