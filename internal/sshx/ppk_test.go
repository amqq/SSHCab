//go:build !windows

package sshx_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/kayrus/putty"
	"golang.org/x/crypto/ssh"

	"github.com/amqq/SSHCab/internal/sshx"
)

func readKey(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ppkPublic is the public key stored in the .ppk file itself.
func ppkPublic(t *testing.T, key string) ssh.PublicKey {
	t.Helper()
	k, err := putty.New([]byte(key))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.ParseRawPublicKey()
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := raw.(*ed25519.PublicKey); ok {
		raw = *p
	}
	pub, err := ssh.NewPublicKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

func TestPuTTYKeysAreConverted(t *testing.T) {
	for _, c := range []struct{ file, pass string }{
		{"rsa-v2.ppk", ""},
		{"rsa-v3.ppk", ""},
		{"rsa-v3-pass.ppk", "testkey"},
		{"ed25519-v2-pass.ppk", "testkey"},
		{"ecdsa-v2-pass.ppk", "testkey"},
	} {
		t.Run(c.file, func(t *testing.T) {
			key := readKey(t, c.file)
			want := ssh.FingerprintSHA256(ppkPublic(t, key))
			if fp := sshx.KeyFingerprint(key, c.pass); fp != want {
				t.Fatalf("fingerprint of the .ppk %q, want %q", fp, want)
			}
			conv, err := sshx.NormalizeKey(key, c.pass)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(conv, "-----BEGIN OPENSSH PRIVATE KEY-----") {
				t.Fatalf("not converted to OpenSSH: %.60q", conv)
			}
			// Same key, same passphrase rule as the original.
			if fp := sshx.KeyFingerprint(conv, c.pass); fp != want {
				t.Fatalf("converted key fingerprint %q, want %q", fp, want)
			}
			_, err = ssh.ParsePrivateKey([]byte(conv))
			var missing *ssh.PassphraseMissingError
			if encrypted := errors.As(err, &missing); encrypted != (c.pass != "") {
				t.Fatalf("encrypted = %v after conversion, want %v (%v)", encrypted, c.pass != "", err)
			}
			if again, err := sshx.NormalizeKey(conv, c.pass); err != nil || again != conv {
				t.Fatal("an OpenSSH key must be stored unchanged")
			}
		})
	}
}

func TestPuTTYKeyErrors(t *testing.T) {
	enc := readKey(t, "rsa-v3-pass.ppk")
	if _, err := sshx.NormalizeKey(enc, ""); !errors.Is(err, sshx.ErrPassphraseRequired) {
		t.Fatalf("missing passphrase: %v", err)
	}
	if _, err := sshx.NormalizeKey(enc, "wrong"); err == nil || !strings.Contains(err.Error(), "wrong passphrase") {
		t.Fatalf("wrong passphrase: %v", err)
	}
	if _, err := sshx.NormalizeKey(readKey(t, "dsa-v2-pass.ppk"), "testkey"); err == nil || !strings.Contains(err.Error(), "DSA") {
		t.Fatalf("DSA: %v", err)
	}
	if _, err := sshx.NormalizeKey("PuTTY-User-Key-File-3: ssh-rsa\nbroken\n", ""); err == nil {
		t.Fatal("broken key accepted")
	}
	// A passphrase for an unencrypted key is ignored, as for OpenSSH keys.
	if _, err := sshx.NormalizeKey(readKey(t, "rsa-v3.ppk"), "unused"); err != nil {
		t.Fatal(err)
	}
}

func TestLoginWithConvertedPuTTYKey(t *testing.T) {
	srv := startServer(t)
	key := readKey(t, "rsa-v3-pass.ppk")
	srv.AuthorizedKey = ppkPublic(t, key)
	conv, err := sshx.NormalizeKey(key, "testkey")
	if err != nil {
		t.Fatal(err)
	}
	m := sshx.NewManager(1)
	c, err := m.Dial(context.Background(), sshx.Target{Host: srv.Host, Port: srv.Port, User: "tester",
		PrivateKey: conv, Passphrase: "testkey"}, opts)
	if err != nil {
		t.Fatalf("login with the converted key: %v", err)
	}
	_ = c.Close()
}
