package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const minimal = `
server:
  listen: "127.0.0.1:8080"
auth:
  username: admin
  password: secret
`

func TestParseMinimalAppliesDefaults(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Parse([]byte(minimal), dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.BodyLimit != 2<<30 {
		t.Errorf("body_limit = %d", cfg.Server.BodyLimit)
	}
	if cfg.Database.SQLite.Path != filepath.Join(dir, "data/sshcab.db") {
		t.Errorf("sqlite path not resolved: %s", cfg.Database.SQLite.Path)
	}
	if cfg.Auth.Session.SecureCookie != SecureAuto {
		t.Errorf("secure_cookie = %q", cfg.Auth.Session.SecureCookie)
	}
	if fi, err := os.Stat(cfg.Storage.FilesDir); err != nil || !fi.IsDir() {
		t.Errorf("files_dir not created: %v", err)
	}
}

func TestReferenceConfigIsValid(t *testing.T) {
	data, err := os.ReadFile("../../docs/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(data, t.TempDir())
	if err != nil {
		t.Fatalf("docs/config.yaml does not parse: %v", err)
	}
	if cfg.Server.ReadTimeout != 60*time.Second || cfg.SSH.MaxConnections != 500 {
		t.Errorf("unexpected values: %+v", cfg.Server)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]struct {
		yaml string
		want string
	}{
		"unknown key": {minimal + "\nbogus: 1\n", "bogus"},
		"missing password": {`
server: {listen: ":8080"}
auth: {username: admin}`, "auth.password is required"},
		"bad listen": {`
server: {listen: "8080"}
auth: {username: a, password: b}`, "server.listen"},
		"bad cidr": {minimal + `
cdn:
  enabled: true
  trusted_ranges: ["10.0.0.0/33"]`, "not a valid CIDR"},
		"cdn without ranges": {minimal + `
cdn:
  enabled: true`, "trusted_ranges must not be empty"},
		"bad size": {`
server:
  listen: ":1"
  body_limit: 2GB
auth: {username: a, password: b}`, "invalid size"},
		"bad secure cookie": {minimal + `
  session:
    secure_cookie: maybe`, "auto, true or false"},
		"tls half": {`
server:
  listen: ":1"
  tls: {cert_file: a.pem}
auth: {username: a, password: b}`, "must both be set"},
		"bad driver": {minimal + `
database: {driver: mysql}`, "not supported"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml), t.TempDir())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestSecureCookieAcceptsBooleans(t *testing.T) {
	cfg, err := Parse([]byte(minimal+"\n  session:\n    secure_cookie: true\n"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.Session.SecureCookie != SecureAlways {
		t.Fatalf("got %q", cfg.Auth.Session.SecureCookie)
	}
}

func TestByteSize(t *testing.T) {
	for in, want := range map[string]ByteSize{"1024": 1024, "2GiB": 2 << 30, "512 MiB": 512 << 20, "1KiB": 1024} {
		got, err := ParseByteSize(in)
		if err != nil || got != want {
			t.Errorf("ParseByteSize(%q) = %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "-1", "1GB", "abc"} {
		if _, err := ParseByteSize(in); err == nil {
			t.Errorf("ParseByteSize(%q) should fail", in)
		}
	}
	if s := ByteSize(1 << 20).String(); s != "1MiB" {
		t.Errorf("String = %s", s)
	}
}
