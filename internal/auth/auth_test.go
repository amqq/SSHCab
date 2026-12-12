package auth

import (
	"testing"
	"time"
)

func TestFailureLimiterBlocksAfterLimit(t *testing.T) {
	l := NewFailureLimiter(1000)
	now := time.Unix(1_000_000, 0)
	l.now = func() time.Time { return now }
	lim := Limits{MaxFailures: 3, Window: time.Minute, Block: 15 * time.Minute}

	for i := 0; i < 2; i++ {
		if l.Fail("1.2.3.4", lim) {
			t.Fatalf("blocked too early at failure %d", i+1)
		}
	}
	if blocked, _ := l.Blocked("1.2.3.4"); blocked {
		t.Fatal("blocked before limit")
	}
	if !l.Fail("1.2.3.4", lim) {
		t.Fatal("third failure should block")
	}
	blocked, left := l.Blocked("1.2.3.4")
	if !blocked || left != 15*time.Minute {
		t.Fatalf("blocked=%v left=%v", blocked, left)
	}
	if b, _ := l.Blocked("5.6.7.8"); b {
		t.Fatal("other IPs must not be blocked")
	}
	now = now.Add(16 * time.Minute)
	if b, _ := l.Blocked("1.2.3.4"); b {
		t.Fatal("block should have expired")
	}
}

func TestFailureLimiterWindowResets(t *testing.T) {
	l := NewFailureLimiter(1000)
	now := time.Unix(1_000_000, 0)
	l.now = func() time.Time { return now }
	lim := Limits{MaxFailures: 2, Window: time.Minute, Block: time.Minute}

	l.Fail("ip", lim)
	now = now.Add(2 * time.Minute)
	if l.Fail("ip", lim) {
		t.Fatal("failures from an old window must not count")
	}
	l.Reset("ip")
	if l.Fail("ip", lim) {
		t.Fatal("reset should clear the counter")
	}
}

func TestSessions(t *testing.T) {
	s := NewSessions(1000)
	token, sess := s.Create("admin", "1.1.1.1", time.Hour)
	if len(token) < 40 {
		t.Fatalf("token too short: %q", token)
	}
	got, ok := s.Get(token)
	if !ok || got.Username != "admin" || !got.ExpiresAt.Equal(sess.ExpiresAt) {
		t.Fatalf("get: %+v %v", got, ok)
	}
	if _, ok := s.Get(token + "x"); ok {
		t.Fatal("wrong token accepted")
	}
	s.Delete(token)
	if _, ok := s.Get(token); ok {
		t.Fatal("deleted session still valid")
	}
}

func TestCheckCredentials(t *testing.T) {
	if !CheckCredentials("admin", "pw", "admin", "pw") {
		t.Fatal("valid credentials rejected")
	}
	for _, c := range [][2]string{{"admin", "PW"}, {"Admin", "pw"}, {"", ""}} {
		if CheckCredentials(c[0], c[1], "admin", "pw") {
			t.Fatalf("accepted %v", c)
		}
	}
}
