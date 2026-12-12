//go:build !windows

package cluster_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amqq/SSHCab/internal/cluster"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/sshx/sshtest"
)

type backend struct {
	ssh     *sshx.Manager
	servers map[int64]*sshtest.Server
}

func (b *backend) Lookup(_ context.Context, id int64) (cluster.Info, error) {
	srv := b.servers[id]
	if srv == nil {
		return cluster.Info{}, cluster.ErrNotFound
	}
	return cluster.Info{Name: fmt.Sprintf("s%d", id), Host: srv.Host}, nil
}

func (b *backend) Dial(ctx context.Context, id int64) (*sshx.Client, error) {
	srv := b.servers[id]
	return b.ssh.Dial(ctx, sshx.Target{Host: srv.Host, Port: srv.Port, User: "u", Password: "p"},
		sshx.Options{ConnectTimeout: 5 * time.Second})
}

func requireBash(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	return p
}

// setup starts n servers named s1..sn running bash with an empty home.
func setup(t *testing.T, n int, extraEnv ...string) (*cluster.Manager, *backend) {
	t.Helper()
	bash := requireBash(t)
	b := &backend{ssh: sshx.NewManager(20), servers: map[int64]*sshtest.Server{}}
	for i := 1; i <= n; i++ {
		home := t.TempDir()
		env := append([]string{"SHELL=" + bash, "HOME=" + home, "HISTFILE=" + filepath.Join(home, ".hist"),
			fmt.Sprintf("SSHCAB_TEST_NAME=s%d", i)}, extraEnv...)
		srv, err := sshtest.StartWithEnv("127.0.0.1:0", "u", "p", env)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(srv.Close)
		b.servers[int64(i)] = srv
	}
	m := cluster.NewManager(b, cluster.Config{PreviewEvery: 50 * time.Millisecond, HookTimeout: 5 * time.Second})
	t.Cleanup(m.Shutdown)
	return m, b
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func start(t *testing.T, m *cluster.Manager, ids ...int64) *cluster.Session {
	t.Helper()
	s, err := m.Create(context.Background(), "owner", ids, ids[0], 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "hooks on all terminals", func() bool {
		for _, ms := range s.Members() {
			if ms.State != cluster.StateConnected || ms.Compare != cluster.CompareReady {
				return false
			}
		}
		return true
	})
	return s
}

func outputHas(s *cluster.Session, id int64, text string) bool {
	return bytes.Contains(s.Output(id), []byte(text))
}

func waitOutput(t *testing.T, s *cluster.Session, id int64, text string) {
	t.Helper()
	waitFor(t, fmt.Sprintf("%q on s%d", text, id), func() bool { return outputHas(s, id, text) })
}

func member(s *cluster.Session, id int64) cluster.MemberState {
	for _, ms := range s.Members() {
		if ms.ID == id {
			return ms
		}
	}
	return cluster.MemberState{}
}

func warningsFor(s *cluster.Session, id int64, kind string) []cluster.Warning {
	var out []cluster.Warning
	for _, w := range s.Warnings() {
		if w.Server == id && w.Kind == kind {
			out = append(out, w)
		}
	}
	return out
}

func TestInputReachesEveryTerminalAndOutputDiffers(t *testing.T) {
	m, _ := setup(t, 3)
	s := start(t, m, 1, 2, 3)

	s.Input(0, []byte("echo hello-$SSHCAB_TEST_NAME\r"))
	for id := int64(1); id <= 3; id++ {
		waitOutput(t, s, id, fmt.Sprintf("hello-s%d", id))
		if outputHas(s, id, "\x1b]6973;") {
			t.Fatalf("markers not removed from s%d output", id)
		}
	}
	waitFor(t, "output warnings", func() bool {
		return len(warningsFor(s, 2, cluster.WarnOutput)) == 1 && len(warningsFor(s, 3, cluster.WarnOutput)) == 1
	})
	w := warningsFor(s, 2, cluster.WarnOutput)[0]
	if w.Command != "echo hello-$SSHCAB_TEST_NAME" || w.RefOutput != "hello-s1" || w.Output != "hello-s2" || w.RefName != "s1" {
		t.Fatalf("unexpected warning %+v", w)
	}

	// Same output everywhere: no new warning.
	s.Input(0, []byte("echo same\r"))
	time.Sleep(time.Second)
	if n := len(s.Warnings()); n != 2 {
		t.Fatalf("want 2 warnings, got %d: %+v", n, s.Warnings())
	}
}

func TestExitCodeWarnings(t *testing.T) {
	m, _ := setup(t, 3)
	s := start(t, m, 1, 2, 3)

	// Fails only on s2 while the reference succeeds: "error".
	s.Input(0, []byte("[ \"$SSHCAB_TEST_NAME\" != s2 ]\r"))
	waitFor(t, "error warning on s2", func() bool { return len(warningsFor(s, 2, cluster.WarnError)) == 1 })

	// Different non-zero codes: "exit".
	s.Input(0, []byte("sh -c \"exit $(( ${SSHCAB_TEST_NAME#s} + 1 ))\"\r"))
	waitFor(t, "exit warnings", func() bool {
		return len(warningsFor(s, 2, cluster.WarnExit)) == 1 && len(warningsFor(s, 3, cluster.WarnExit)) == 1
	})
	w := warningsFor(s, 3, cluster.WarnExit)[0]
	if w.Exit != 4 || w.RefExit != 2 {
		t.Fatalf("unexpected exit warning %+v", w)
	}
	if len(warningsFor(s, 3, cluster.WarnError)) != 0 || len(warningsFor(s, 1, cluster.WarnError)) != 0 {
		t.Fatalf("unexpected error warnings: %+v", s.Warnings())
	}
	if ms := member(s, 2); ms.Warnings != 2 {
		t.Fatalf("s2 warning count = %d", ms.Warnings)
	}

	s.ClearWarnings()
	if len(s.Warnings()) != 0 || member(s, 2).Warnings != 0 {
		t.Fatal("warnings not cleared")
	}
}

func TestDetachAndAttach(t *testing.T) {
	m, _ := setup(t, 3)
	s := start(t, m, 1, 2, 3)

	if err := s.SetAttached(2, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAttached(1, false); err == nil {
		t.Fatal("detaching the reference must fail")
	}
	s.Input(0, []byte("echo one-$((40+1))\r"))
	waitOutput(t, s, 1, "one-41")
	waitOutput(t, s, 3, "one-41")
	time.Sleep(300 * time.Millisecond)
	if outputHas(s, 2, "one-") {
		t.Fatal("detached terminal received input")
	}

	if err := s.SetAttached(2, true); err != nil {
		t.Fatal(err)
	}
	s.Input(0, []byte("echo two-$((40+2))\r"))
	for id := int64(1); id <= 3; id++ {
		waitOutput(t, s, id, "two-42")
	}
	time.Sleep(300 * time.Millisecond)
	if len(s.Warnings()) != 0 {
		t.Fatalf("unexpected warnings %+v", s.Warnings())
	}
}

func TestInteractiveInputAndCtrlC(t *testing.T) {
	m, _ := setup(t, 2)
	s := start(t, m, 1, 2)

	s.Input(0, []byte("read -r x; echo got-$x-$SSHCAB_TEST_NAME\r"))
	time.Sleep(300 * time.Millisecond)
	s.Input(0, []byte("abc\r"))
	waitOutput(t, s, 1, "got-abc-s1")
	waitOutput(t, s, 2, "got-abc-s2")

	s.Input(0, []byte("sleep 30; echo not-cancelled\r"))
	time.Sleep(500 * time.Millisecond)
	s.Input(0, []byte{3})
	s.Input(0, []byte("echo after-$((1+1))\r"))
	waitOutput(t, s, 1, "after-2")
	waitOutput(t, s, 2, "after-2")
	if outputHas(s, 1, "\nnot-cancelled") || outputHas(s, 2, "\nnot-cancelled") {
		t.Fatal("Ctrl+C did not stop the command")
	}
	// Only the read command differs (by name); Ctrl+C gives 130 everywhere.
	time.Sleep(300 * time.Millisecond)
	for _, w := range s.Warnings() {
		if w.Kind != cluster.WarnOutput || !strings.HasPrefix(w.Command, "read") {
			t.Fatalf("unexpected warning %+v", w)
		}
	}
}

func TestSwitchReference(t *testing.T) {
	m, _ := setup(t, 3)
	s := start(t, m, 1, 2, 3)

	_ = s.SetAttached(3, false)
	if err := s.SetReference(2); err != nil {
		t.Fatal(err)
	}
	if s.Reference() != 2 || !member(s, 1).Attached || member(s, 3).Attached {
		t.Fatalf("after switch: ref=%d members=%+v", s.Reference(), s.Members())
	}
	s.Input(0, []byte("echo sw-$((7*6)); [ \"$SSHCAB_TEST_NAME\" = s2 ]\r"))
	waitOutput(t, s, 1, "sw-42")
	waitOutput(t, s, 2, "sw-42")
	// s1 fails while the new reference s2 succeeds.
	waitFor(t, "error warning on s1", func() bool { return len(warningsFor(s, 1, cluster.WarnError)) == 1 })
	if w := warningsFor(s, 1, cluster.WarnError)[0]; w.RefName != "s2" {
		t.Fatalf("reference name = %q", w.RefName)
	}
	if outputHas(s, 3, "sw-") {
		t.Fatal("detached terminal received input after the switch")
	}
}

func TestTypeOnlyHere(t *testing.T) {
	m, _ := setup(t, 3)
	s := start(t, m, 1, 2, 3)

	s.Input(3, []byte("echo solo-$((5*5)); false\r"))
	waitOutput(t, s, 3, "solo-25")
	time.Sleep(300 * time.Millisecond)
	if outputHas(s, 1, "solo-") || outputHas(s, 2, "solo-") {
		t.Fatal("solo input reached other terminals")
	}

	// Commands typed into the reference are matched again afterwards.
	s.Input(0, []byte("[ \"$SSHCAB_TEST_NAME\" != s3 ]\r"))
	waitFor(t, "error warning on s3", func() bool { return len(warningsFor(s, 3, cluster.WarnError)) == 1 })
	if n := len(s.Warnings()); n != 1 {
		t.Fatalf("want 1 warning, got %+v", s.Warnings())
	}
}

func TestRemoveAndClose(t *testing.T) {
	m, b := setup(t, 3)
	s := start(t, m, 1, 2, 3)
	if b.ssh.Active() != 3 {
		t.Fatalf("active connections = %d", b.ssh.Active())
	}
	if err := s.Remove(1); err != nil {
		t.Fatal(err)
	}
	if len(s.Members()) != 2 || s.Reference() != 2 {
		t.Fatalf("after remove: ref=%d %+v", s.Reference(), s.Members())
	}
	waitFor(t, "connection released", func() bool { return b.ssh.Active() == 2 })

	if err := s.Add(context.Background(), []int64{1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "re-added terminal", func() bool { return member(s, 1).Compare == cluster.CompareReady })
	if _, err := m.Get(s.ID, "someone-else"); err == nil {
		t.Fatal("another owner got the session")
	}

	s.Close("test")
	waitFor(t, "all connections released", func() bool { return b.ssh.Active() == 0 })
	if m.Count() != 0 {
		t.Fatal("session not removed")
	}
}

func TestLimits(t *testing.T) {
	m, b := setup(t, 2)
	m2 := cluster.NewManager(b, cluster.Config{MaxServers: func() int { return 1 }})
	if _, err := m2.Create(context.Background(), "o", []int64{1, 2}, 1, 80, 24); err == nil {
		t.Fatal("limit not enforced")
	}
	if _, err := m.Create(context.Background(), "o", []int64{1, 9}, 1, 80, 24); err == nil {
		t.Fatal("unknown server accepted")
	}
	if _, err := m.Create(context.Background(), "o", []int64{1}, 2, 80, 24); err == nil {
		t.Fatal("reference outside the selection accepted")
	}
}

func TestStreamEvents(t *testing.T) {
	m, _ := setup(t, 2)
	s := start(t, m, 1, 2)
	st := s.Attach()

	got := map[string]bool{}
	var out1, out2 bytes.Buffer
	collect := func(until func() bool) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for !until() {
			select {
			case ev, ok := <-st.C:
				if !ok {
					t.Fatal("stream closed")
				}
				if ev.Data != nil {
					if ev.Server == 1 {
						out1.Write(ev.Data)
					} else {
						out2.Write(ev.Data)
					}
					continue
				}
				got[ev.Msg.(map[string]any)["type"].(string)] = true
			case <-deadline:
				t.Fatalf("timeout; got %v", got)
			}
		}
	}
	collect(func() bool {
		return got["session"] && got["state"] && got["warnings"] && got["reset"] && got["previews"]
	})

	s.Input(0, []byte("echo ev-$((2+3))\r"))
	collect(func() bool { return strings.Contains(out1.String(), "ev-5") })
	if out2.Len() != 0 {
		t.Fatal("output of a terminal that is not watched was streamed")
	}
	if err := s.Watch(2); err != nil {
		t.Fatal(err)
	}
	collect(func() bool { return strings.Contains(out2.String(), "ev-5") }) // replay

	// A new stream replaces the old one.
	st2 := s.Attach()
	select {
	case _, ok := <-st.C:
		for ok {
			_, ok = <-st.C
		}
	case <-time.After(2 * time.Second):
		t.Fatal("old stream not closed")
	}
	s.Close("bye")
	var reason string
	for ev := range st2.C {
		if mm, ok := ev.Msg.(map[string]any); ok && mm["type"] == "closed" {
			reason, _ = mm["reason"].(string)
		}
	}
	if reason != "bye" {
		t.Fatalf("closed reason = %q", reason)
	}
}

func TestNoSupportedShell(t *testing.T) {
	requireBash(t)
	// Only the tools the launcher needs, no bash: no comparison.
	bin := t.TempDir()
	for _, tool := range []string{"sh", "mktemp", "rm", "cat"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skip(tool + " not found")
		}
		if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := setup(t, 1, "PATH="+bin, "SHELL=/bin/sh")
	s, err := m.Create(context.Background(), "o", []int64{1}, 1, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "comparison unavailable", func() bool { return member(s, 1).Compare == cluster.CompareNone })
	s.Input(0, []byte("echo plain-$((3+4))\r"))
	waitOutput(t, s, 1, "plain-7")
}
