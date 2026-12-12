package process

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/amqq/SSHCab/internal/scripts"
)

func runFilter(t *testing.T, token string, secrets []string, chunks []string) (string, []string) {
	t.Helper()
	var out bytes.Buffer
	var markers []string
	f := newFilter(token, secrets, func(m string) { markers = append(markers, m) }, nil, func(p []byte) { out.Write(p) })
	for _, c := range chunks {
		_, _ = f.Write([]byte(c))
	}
	f.Close()
	return out.String(), markers
}

func TestFilterStripsMarkersAcrossChunks(t *testing.T) {
	m := "\x1eSSHCAB:tok:STAGE:2\x1e"
	full := "before" + m + "after\n"
	// Every possible split point must give the same result.
	for i := 0; i <= len(full); i++ {
		out, markers := runFilter(t, "tok", nil, []string{full[:i], full[i:]})
		if out != "beforeafter\n" || len(markers) != 1 || markers[0] != "STAGE:2" {
			t.Fatalf("split %d: out=%q markers=%v", i, out, markers)
		}
	}
}

func TestFilterIgnoresForeignMarkers(t *testing.T) {
	out, markers := runFilter(t, "tok", nil, []string{"x\x1eSSHCAB:other:PID:1\x1ey"})
	if len(markers) != 0 || !strings.Contains(out, "other") {
		t.Fatalf("out=%q markers=%v", out, markers)
	}
}

func TestFilterMasksSecretsAcrossChunks(t *testing.T) {
	full := "pw is hunter2!\n"
	for i := 0; i <= len(full); i++ {
		out, _ := runFilter(t, "tok", []string{"hunter2", "ab"}, []string{full[:i], full[i:]})
		if out != "pw is "+maskText+"!\n" {
			t.Fatalf("split %d: %q", i, out)
		}
	}
}

func TestOutBufTruncates(t *testing.T) {
	o := outBuf{limit: 5}
	o.write([]byte("abc"))
	o.write([]byte("defg"))
	if o.String() != "abcde" || !o.truncated {
		t.Fatalf("%q %v", o.String(), o.truncated)
	}
}

func TestLastLine(t *testing.T) {
	cases := map[string]string{
		"a\nb\n\n":                   "b",
		"\x1b[31mred\x1b[0m\n":       "red",
		"progress 10%\rprogress 90%": "progress 90%",
		"":                           "",
	}
	for in, want := range cases {
		if got := lastLine(in); got != want {
			t.Errorf("lastLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUTF8Split(t *testing.T) {
	b := []byte("héllo€")
	c, rest := utf8Split(b[:len(b)-1])
	if string(c) != "héllo" || len(rest) != 2 {
		t.Fatalf("%q %q", c, rest)
	}
	c, rest = utf8Split(b)
	if string(c) != "héllo€" || rest != nil {
		t.Fatalf("%q %q", c, rest)
	}
}

func TestWrapperTokensAvoidContent(t *testing.T) {
	w := commandWrapper("echo hi\n")
	if !strings.Contains(w.Script, "SSHCAB_EOF_"+w.Token) || strings.Count(w.Script, "echo hi") != 1 {
		t.Fatal(w.Script)
	}
	sw := scriptWrapper(ScriptParts{Pre: []string{"A=1"}, Body: "echo body", Post: []string{"echo done"}})
	if len(sw.Stages) != 3 || sw.Stages[1].Label != "installation" || sw.Stages[2].Command != "echo done" {
		t.Fatalf("%+v", sw.Stages)
	}
}

type fakeWriter struct{ bytes.Buffer }

func TestInputDriver(t *testing.T) {
	now := time.Unix(0, 0)
	d := newInputDriver([]scripts.Input{
		{Type: scripts.InputMatch, Pattern: "Name:", Value: "alice"},
		{Type: scripts.InputMatch, Pattern: `Pass\w+:`, Regex: true, Value: "pw"},
		{Type: scripts.InputSequential, Value: "first"},
		{Type: scripts.InputSequential, Value: "second"},
	})
	d.now = func() time.Time { return now }
	w := &fakeWriter{}
	d.attach(w)

	d.output([]byte("ignored before activation Name:"))
	if w.Len() != 0 {
		t.Fatal("answered before activation")
	}
	d.activate()
	d.output([]byte("Your Name: "))
	d.output([]byte("Password: "))
	if w.String() != "alice\npw\n" {
		t.Fatalf("match answers: %q", w.String())
	}
	// Rules fire once.
	d.output([]byte("Name: "))
	if w.String() != "alice\npw\n" {
		t.Fatalf("rule fired twice: %q", w.String())
	}
	// Sequential values wait for quiet output, one per quiet period.
	_ = d.tick()
	if strings.Contains(w.String(), "first") {
		t.Fatal("sent sequential value without quiet period")
	}
	now = now.Add(2 * time.Second)
	_ = d.tick()
	_ = d.tick()
	if !strings.HasSuffix(w.String(), "first\n") {
		t.Fatalf("sequential: %q", w.String())
	}
	d.output([]byte("color? "))
	now = now.Add(2 * time.Second)
	_ = d.tick()
	if !strings.HasSuffix(w.String(), "first\nsecond\n") {
		t.Fatalf("second sequential: %q", w.String())
	}
}

func TestInputDriverTimeout(t *testing.T) {
	now := time.Unix(0, 0)
	d := newInputDriver([]scripts.Input{{Type: scripts.InputMatch, Pattern: "Never:", Value: "x", Timeout: "5s"}})
	d.now = func() time.Time { return now }
	d.activate()
	if err := d.tick(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Second)
	if err := d.tick(); err == nil || !strings.Contains(err.Error(), "prompt timeout") {
		t.Fatalf("want prompt timeout, got %v", err)
	}
}
