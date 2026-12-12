//go:build !windows

package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amqq/SSHCab/internal/config"
	"github.com/amqq/SSHCab/internal/files"
	"github.com/amqq/SSHCab/internal/hostmetrics"
	"github.com/amqq/SSHCab/internal/process"
	"github.com/amqq/SSHCab/internal/scripts"
	"github.com/amqq/SSHCab/internal/servers"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/sshx/sshtest"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/store/sqlite"
	"github.com/amqq/SSHCab/internal/templates"
)

const admin = int64(42)

type env struct {
	t      *testing.T
	tg     *fakeTelegram
	bot    *Bot
	db     *sqlite.DB
	set    *settings.Service
	eng    *process.Engine
	srv    *servers.Service
	sc     *scripts.Service
	srvIDs []int64
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := sqlite.Open(context.Background(), config.SQLiteConfig{Path: filepath.Join(dir, "t.db"),
		BusyTimeout: 5 * time.Second, JournalMode: "WAL", Synchronous: "NORMAL", MaxReadConnections: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	set, err := settings.NewService(context.Background(), db, 100, log)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, tg: newFakeTelegram(t), db: db, set: set}
	e.update(map[string]any{"ip_info_command": "false", "telegram_bot_token": goodToken,
		"telegram_allowed_users": fmt.Sprint(admin), "telegram_notify": "failed"})

	mgr := sshx.NewManager(50)
	e.srv = servers.NewService(db, mgr, set, log)
	for _, d := range []string{"files", "tmp"} {
		_ = os.MkdirAll(filepath.Join(dir, d), 0o750)
	}
	fs := files.NewService(db.Files(), db.Processes(), filepath.Join(dir, "files"), log)
	e.sc = scripts.NewService(db.Scripts())
	tpl := templates.NewService(db)
	e.eng = process.New(process.Deps{Store: db, SSH: mgr, Servers: e.srv, Settings: set, Files: fs, Scripts: e.sc,
		Templates: tpl, TempDir: filepath.Join(dir, "tmp"), Log: log})
	for i := 1; i <= 2; i++ {
		sshd, err := sshtest.Start("127.0.0.1:0", "tester", "pw")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(sshd.Close)
		s, err := e.srv.Add(context.Background(), servers.AddInput{Name: fmt.Sprintf("srv-%d", i),
			Conn: servers.Conn{Host: sshd.Host, Port: sshd.Port, Username: "tester", Password: "pw"}})
		if err != nil {
			t.Fatal(err)
		}
		e.srvIDs = append(e.srvIDs, s.ID)
	}

	e.bot = New(Deps{Store: db, Engine: e.eng, Servers: e.srv, Scripts: e.sc, Templates: tpl, Files: fs, Settings: set,
		SSH: mgr, Metrics: hostmetrics.NewSampler(func() time.Duration { return time.Hour }, log), Log: log,
		API: e.tg.srv.URL, SettingsPoll: 50 * time.Millisecond, ProgressEvery: 100 * time.Millisecond, Version: "test"})
	e.eng.OnFinish = e.bot.ProcessFinished
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		e.eng.Shutdown(5 * time.Second)
	})
	go e.bot.Run(ctx)
	waitUntil(t, "bot connected", func() bool { return e.bot.Status().Running })
	return e
}

func (e *env) update(kv map[string]any) {
	e.t.Helper()
	p := map[string]json.RawMessage{}
	for k, v := range kv {
		b, _ := json.Marshal(v)
		p[k] = b
	}
	if _, err := e.set.Update(context.Background(), p); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) lastProcess() process.ProcessView {
	e.t.Helper()
	var v process.ProcessView
	waitUntil(e.t, "a process", func() bool {
		list, _ := e.eng.List(context.Background(), true)
		done, _ := e.eng.List(context.Background(), false)
		list = append(list, done...)
		if len(list) == 0 {
			return false
		}
		v = list[0]
		return true
	})
	return v
}

func TestStrangerIsToldTheirID(t *testing.T) {
	e := newEnv(t)
	e.tg.say(7, "/start")
	id := e.tg.waitText(7, "private", "<code>7</code>")
	if m := e.tg.msg(id); len(m.keys) != 0 {
		t.Fatal("a stranger got buttons")
	}
	e.tg.say(7, "/run")
	time.Sleep(500 * time.Millisecond)
	if n := e.tg.count(7); n != 1 {
		t.Fatalf("stranger got %d messages, want 1", n)
	}
	if e.eng.ActiveCount() != 0 {
		t.Fatal("a stranger started something")
	}
}

func TestMenuStatusAndSearch(t *testing.T) {
	e := newEnv(t)
	e.tg.say(admin, "/start")
	e.tg.waitText(admin, "What would you like to do?", "2 servers")
	e.tg.press(admin, "Status")
	e.tg.waitText(admin, "SSH connections", "2 servers")

	e.tg.say(admin, "srv-2")
	id := e.tg.waitText(admin, "srv-2", "tester@127.0.0.1")
	if m := e.tg.msg(id); !hasButton(m, "Delete") || !hasButton(m, "Check connection") {
		t.Fatalf("server card buttons: %+v", m.keys)
	}
	e.tg.say(admin, "srv")
	e.tg.waitText(admin, "2 servers match")
	e.tg.say(admin, "nothing-like-this")
	e.tg.waitText(admin, "Nothing found")
}

func hasButton(m fakeMsg, label string) bool {
	for _, row := range m.keys {
		for _, b := range row {
			if strings.Contains(b.Text, label) {
				return true
			}
		}
	}
	return false
}

func TestCommandRunsAndShowsOutput(t *testing.T) {
	e := newEnv(t)
	e.tg.say(admin, "/cmd default echo hi-$((6*7))")
	e.tg.waitText(admin, "Ready to run", "2 servers", "echo hi-$((6*7))")
	e.tg.press(admin, "Run on 2 servers")
	id := e.tg.waitText(admin, "Finished", "#1")
	if got := e.lastProcess(); got.Status != store.ProcessSucceeded || got.Name != "echo hi-$((6*7))" {
		t.Fatalf("process %+v", got)
	}
	_ = id
	e.tg.press(admin, "Servers")
	e.tg.waitText(admin, "Tap a server")
	e.tg.press(admin, "srv-1")
	e.tg.waitText(admin, "srv-1", "hi-42", "exit code 0")
	e.tg.press(admin, "Full output")
	waitUntil(t, "output file", func() bool {
		e.tg.mu.Lock()
		defer e.tg.mu.Unlock()
		return len(e.tg.docs) == 1 && strings.Contains(string(e.tg.docs[0].data), "hi-42")
	})
	// Only failures are notified by default.
	time.Sleep(300 * time.Millisecond)
	if e.tg.find(admin, "Finished:") != 0 {
		t.Fatal("a successful process was notified with notify=failed")
	}
}

func TestScriptWizardCancelAndNotification(t *testing.T) {
	e := newEnv(t)
	if _, err := e.sc.Create(context.Background(), scripts.Script{Name: "Slow job", SourceType: store.SourceCommand,
		InstallCommand: "sleep 30"}); err != nil {
		t.Fatal(err)
	}
	e.tg.say(admin, "/run")
	e.tg.waitText(admin, "What should run?")
	e.tg.press(admin, "Script")
	e.tg.waitText(admin, "Choose a script")
	e.tg.press(admin, "Slow job")
	e.tg.waitText(admin, "Where should it run?", "Nothing selected")
	e.tg.press(admin, "Next")
	waitUntil(t, "alert for no targets", func() bool {
		e.tg.mu.Lock()
		defer e.tg.mu.Unlock()
		return len(e.tg.answers) > 0 && strings.Contains(e.tg.answers[len(e.tg.answers)-1], "Select at least one")
	})
	e.tg.press(admin, "default")
	e.tg.waitText(admin, "Where should it run?", "2 servers")
	e.tg.press(admin, "Next")
	e.tg.waitText(admin, "Ready to run", "Slow job")
	e.tg.press(admin, "If a server fails")
	e.tg.waitText(admin, "Ready to run", "stop the process")
	e.tg.press(admin, "Run on 2 servers")
	live := e.tg.waitText(admin, "Slow job", "Updates live")
	e.tg.press(admin, "Cancel")
	e.tg.waitText(admin, "Cancel <b>Slow job</b>?", "expires")
	e.tg.press(admin, "Cancel process")
	e.tg.waitText(admin, "<b>Cancelled</b>", "Slow job")
	if v := e.lastProcess(); v.Status != store.ProcessCancelled || v.OnError != settings.OnErrorStop {
		t.Fatalf("process %+v", v)
	}
	// The notification replies to the live message.
	note := e.tg.waitText(admin, "<b>Cancelled:</b> Slow job")
	if m := e.tg.msg(note); m.reply != live {
		t.Fatalf("notification replies to %d, want %d", m.reply, live)
	}
}

func TestUploadCaptionSetsFolder(t *testing.T) {
	e := newEnv(t)
	dest := t.TempDir()
	e.tg.sendFile(admin, "app.conf", []byte("x"), dest)
	e.tg.waitText(admin, "app.conf", "saved to the Library")
	e.tg.waitText(admin, "Where should it run?")
	if e.tg.find(admin, "Where should app.conf go?") != 0 {
		t.Fatal("asked for the folder although the caption set it")
	}
}

func TestUploadFlow(t *testing.T) {
	e := newEnv(t)
	dest := t.TempDir()
	e.tg.sendFile(admin, "app.conf", []byte("listen 8080\n"), "")
	e.tg.waitText(admin, "app.conf", "saved to the Library")
	e.tg.waitText(admin, "Where should app.conf go?")
	e.tg.say(admin, "relative/path")
	e.tg.waitText(admin, "is not an absolute path")
	e.tg.say(admin, dest)
	e.tg.waitText(admin, "Where should it run?")
	e.tg.press(admin, "Pick single servers")
	e.tg.waitText(admin, "Pick servers")
	e.tg.say(admin, "srv-1") // filters the list
	e.tg.waitText(admin, "Filter", "1 found")
	e.tg.press(admin, "srv-1")
	e.tg.waitText(admin, "Pick servers", "<b>1 server</b>")
	e.tg.press(admin, "Done")
	e.tg.press(admin, "Next")
	e.tg.waitText(admin, "Ready to run", "app.conf", dest+"/app.conf")
	e.tg.press(admin, "Run on 1 server")
	e.tg.waitText(admin, "Finished", "Upload app.conf")
	b, err := os.ReadFile(filepath.Join(dest, "app.conf"))
	if err != nil || string(b) != "listen 8080\n" {
		t.Fatalf("uploaded file: %q %v", b, err)
	}
}

func TestDeleteServerNeedsConfirmation(t *testing.T) {
	e := newEnv(t)
	e.tg.say(admin, "srv-2")
	e.tg.waitText(admin, "srv-2", "tester@")
	e.tg.press(admin, "Delete")
	e.tg.waitText(admin, "Delete <b>srv-2</b>", "expires")
	e.tg.press(admin, "Cancel")
	e.tg.waitText(admin, "What would you like to do?")
	if _, err := e.db.Servers().Get(context.Background(), e.srvIDs[1]); err != nil {
		t.Fatal("server deleted without confirmation")
	}
	e.tg.say(admin, "srv-2")
	e.tg.waitText(admin, "srv-2", "tester@")
	e.tg.press(admin, "Delete")
	e.tg.press(admin, "Delete server")
	e.tg.waitText(admin, "<b>srv-2</b> deleted")
	if _, err := e.db.Servers().Get(context.Background(), e.srvIDs[1]); err == nil {
		t.Fatal("server still exists")
	}
}

func TestRunAgainAndFailureNotification(t *testing.T) {
	e := newEnv(t)
	e.tg.say(admin, "/cmd srv-1 false")
	e.tg.press(admin, "Run on 1 server")
	e.tg.waitText(admin, "Failed", "srv-1")
	e.tg.waitText(admin, "<b>Failed:</b> false", "srv-1")
	e.tg.press(admin, "Errors")
	e.tg.waitText(admin, "Unique errors", "1 server")
	e.tg.press(admin, "Process")
	e.tg.press(admin, "Run again")
	e.tg.waitText(admin, "Ready to run", "1 server</b>: srv-1", "false")
}

func TestTokenChangesAreFollowed(t *testing.T) {
	e := newEnv(t)
	if s := e.bot.Status(); s.Username != "sshcab_test_bot" || s.Users != 1 {
		t.Fatalf("status %+v", s)
	}
	e.update(map[string]any{"telegram_bot_token": "999999:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"})
	waitUntil(t, "rejected token", func() bool { return strings.Contains(e.bot.Status().Error, "rejected") })
	e.update(map[string]any{"telegram_bot_token": ""})
	waitUntil(t, "stopped", func() bool { s := e.bot.Status(); return !s.Running && !s.Configured && s.Error == "" })
	e.update(map[string]any{"telegram_bot_token": goodToken})
	waitUntil(t, "connected again", func() bool { return e.bot.Status().Running })
}

func TestSecurityNotifications(t *testing.T) {
	e := newEnv(t)
	e.bot.LoginSucceeded("203.0.113.9")
	e.tg.waitText(admin, "Panel login", "203.0.113.9")
	e.update(map[string]any{"telegram_notify_security": false})
	e.bot.ClientBlocked("198.51.100.1")
	time.Sleep(300 * time.Millisecond)
	if e.tg.find(admin, "198.51.100.1") != 0 {
		t.Fatal("security alert sent although turned off")
	}
	var nilBot *Bot
	nilBot.LoginSucceeded("x") // the API calls these without a bot
	nilBot.ProcessFinished(process.ProcessView{})
	_ = nilBot.Status()
}

func TestHelpers(t *testing.T) {
	if c, a := splitCommand("/cmd@sshcab_bot web uptime\nhostname"); c != "cmd" || a != "web uptime\nhostname" {
		t.Fatalf("split %q %q", c, a)
	}
	if c, a := splitCommand("/cmd\nweb uptime"); c != "cmd" || a != "web uptime" {
		t.Fatalf("split newline %q %q", c, a)
	}
	if got := stepConcurrency(10, true, 100); got != 20 {
		t.Fatalf("up from 10: %d", got)
	}
	if got := stepConcurrency(10, false, 100); got != 5 {
		t.Fatalf("down from 10: %d", got)
	}
	if got := stepConcurrency(7, true, 100); got != 10 {
		t.Fatalf("up from 7: %d", got)
	}
	if got := stepConcurrency(50, true, 60); got != 60 {
		t.Fatalf("capped: %d", got)
	}
	if got := stepConcurrency(1, false, 100); got != 1 {
		t.Fatalf("floor: %d", got)
	}
	if esc("<a&b>") != "&lt;a&amp;b&gt;" {
		t.Fatal("escape")
	}
	if bar(55) != "▰▰▰▰▰▰▱▱▱▱" {
		t.Fatalf("bar %s", bar(55))
	}
}
