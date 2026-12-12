//go:build !windows

package process_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amqq/SSHCab/internal/config"
	"github.com/amqq/SSHCab/internal/files"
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

type env struct {
	t         *testing.T
	db        *sqlite.DB
	eng       *process.Engine
	files     *files.Service
	scripts   *scripts.Service
	templates *templates.Service
	srvIDs    []int64
	tmp       string
}

func newEnv(t *testing.T, nServers int) *env {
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
	if _, err := set.Update(context.Background(), map[string]json.RawMessage{"ip_info_command": json.RawMessage(`"false"`)}); err != nil {
		t.Fatal(err)
	}
	mgr := sshx.NewManager(50)
	srvSvc := servers.NewService(db, mgr, set, log)
	for _, d := range []string{"files", "tmp"} {
		_ = os.MkdirAll(filepath.Join(dir, d), 0o750)
	}
	fs := files.NewService(db.Files(), db.Processes(), filepath.Join(dir, "files"), log)
	sc := scripts.NewService(db.Scripts())
	tpl := templates.NewService(db)
	e := &env{t: t, db: db, files: fs, scripts: sc, templates: tpl, tmp: dir,
		eng: process.New(process.Deps{Store: db, SSH: mgr, Servers: srvSvc, Settings: set, Files: fs, Scripts: sc,
			Templates: tpl, TempDir: filepath.Join(dir, "tmp"), Log: log})}
	for i := 0; i < nServers; i++ {
		sshd, err := sshtest.Start("127.0.0.1:0", "tester", "pw")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(sshd.Close)
		s, err := srvSvc.Add(context.Background(), servers.AddInput{Name: fmt.Sprintf("s%d", i),
			Conn: servers.Conn{Host: sshd.Host, Port: sshd.Port, Username: "tester", Password: "pw"}})
		if err != nil {
			t.Fatal(err)
		}
		e.srvIDs = append(e.srvIDs, s.ID)
	}
	return e
}

// wait blocks until the process finishes and returns its final view.
func (e *env) wait(id int64) process.ProcessView {
	e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		v, err := e.eng.Get(context.Background(), id)
		if err != nil {
			e.t.Fatal(err)
		}
		if v.Status != store.ProcessRunning {
			return v
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.t.Fatal("process did not finish")
	return process.ProcessView{}
}

func (e *env) targets(id int64) []process.TargetView {
	e.t.Helper()
	ts, err := e.eng.Targets(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return ts
}

func (e *env) full(pid, tid int64) process.TargetView {
	e.t.Helper()
	v, err := e.eng.Target(context.Background(), pid, tid)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *env) start(spec process.Spec) process.ProcessView {
	e.t.Helper()
	if spec.Name == "" {
		spec.Name = "test"
	}
	if spec.ServerIDs == nil {
		spec.ServerIDs = e.srvIDs
	}
	v, err := e.eng.Start(context.Background(), spec)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func TestCommandRunnerSuccess(t *testing.T) {
	e := newEnv(t, 3)
	p := e.start(process.Spec{Type: process.TypeCommand, Concurrency: 3,
		Command: &process.CommandConfig{Commands: "cd /\nX=hello\necho \"$X from $(pwd)\"\necho warn >&2"}})
	v := e.wait(p.ID)
	if v.Status != store.ProcessSucceeded || v.HasErrors || v.Done != 3 || v.Percent != 100 {
		t.Fatalf("process: %+v", v)
	}
	// The final live event must carry the final counters too.
	sub, initial, _ := e.eng.Subscribe(context.Background(), p.ID, 0)
	if sub != nil || initial[0].Process.Done != 3 || initial[0].Process.Succeeded != 3 {
		t.Fatalf("final snapshot: %+v", initial[0].Process)
	}
	for _, tv := range e.targets(p.ID) {
		f := e.full(p.ID, tv.ID)
		if f.Status != store.TargetSucceeded || *f.Stdout != "hello from /\n" || *f.Stderr != "warn\n" || *f.ExitCode != 0 {
			t.Fatalf("target: %+v stdout=%q stderr=%q", f, *f.Stdout, *f.Stderr)
		}
	}
	groups, _ := e.eng.Groups(context.Background(), p.ID, false)
	if len(groups) != 1 || groups[0].Count != 3 {
		t.Fatalf("unique outputs: %+v", groups)
	}
}

func TestCommandRunnerFailureReportsLine(t *testing.T) {
	e := newEnv(t, 1)
	p := e.start(process.Spec{Type: process.TypeCommand,
		Command: &process.CommandConfig{Commands: "echo one\nls /definitely-missing\necho never"}})
	v := e.wait(p.ID)
	if v.Status != store.ProcessFailed || !v.HasErrors {
		t.Fatalf("process: %+v", v)
	}
	tv := e.full(p.ID, e.targets(p.ID)[0].ID)
	if tv.Status != store.TargetFailed || !strings.Contains(tv.Error, "at line 2: ls /definitely-missing") {
		t.Fatalf("error: %q", tv.Error)
	}
	if *tv.Stdout != "one\n" || !strings.Contains(*tv.Stderr, "definitely-missing") {
		t.Fatalf("output: %q %q", *tv.Stdout, *tv.Stderr)
	}
	errs, _ := e.eng.Groups(context.Background(), p.ID, true)
	if len(errs) != 1 || !strings.Contains(errs[0].Text, "Exit code") {
		t.Fatalf("unique errors: %+v", errs)
	}
}

func TestStopOnErrorSkipsRemaining(t *testing.T) {
	e := newEnv(t, 3)
	p := e.start(process.Spec{Type: process.TypeCommand, Concurrency: 1, OnError: settings.OnErrorStop,
		Command: &process.CommandConfig{Commands: "exit 3"}})
	v := e.wait(p.ID)
	if v.Status != store.ProcessFailed || v.Failed != 1 || v.Skipped != 2 {
		t.Fatalf("process: %+v", v)
	}
	if !strings.HasPrefix(v.Error, "Stopped after a failure on") {
		t.Fatalf("error: %q", v.Error)
	}
}

func TestContinueOnErrorPartial(t *testing.T) {
	e := newEnv(t, 2)
	flag := filepath.Join(e.tmp, "first")
	// The first server to run fails, the other succeeds.
	p := e.start(process.Spec{Type: process.TypeCommand, Concurrency: 1, OnError: settings.OnErrorContinue,
		Command: &process.CommandConfig{Commands: fmt.Sprintf("if mkdir %s 2>/dev/null; then exit 1; fi\necho ok", flag)}})
	v := e.wait(p.ID)
	if v.Status != store.ProcessSucceeded || !v.HasErrors || v.Failed != 1 || v.Succeeded != 1 {
		t.Fatalf("process: %+v", v)
	}
}

func TestCancelKillsRemoteCommands(t *testing.T) {
	e := newEnv(t, 2)
	flag := filepath.Join(e.tmp, "should-not-exist")
	p := e.start(process.Spec{Type: process.TypeCommand, Concurrency: 2,
		Command: &process.CommandConfig{Commands: "sleep 2; touch " + flag}})
	time.Sleep(700 * time.Millisecond)
	if err := e.eng.Cancel(p.ID); err != nil {
		t.Fatal(err)
	}
	v := e.wait(p.ID)
	if v.Status != store.ProcessCancelled || v.Error != "Cancelled by admin" {
		t.Fatalf("process: %+v", v)
	}
	for _, tv := range e.targets(p.ID) {
		if tv.Status != store.TargetFailed || tv.Error != "Cancelled by admin" {
			t.Fatalf("target: %+v", tv)
		}
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(flag); err == nil {
		t.Fatal("the remote command kept running after cancellation")
	}
	if err := e.eng.Cancel(p.ID); err == nil {
		t.Fatal("cancelling a finished process should fail")
	}
}

func TestScriptWithInputs(t *testing.T) {
	e := newEnv(t, 1)
	result := filepath.Join(e.tmp, "result")
	sc, err := e.scripts.Create(context.Background(), scripts.Script{
		Name:       "interactive",
		PreInstall: []string{"GREETING=hello", "cd /tmp"},
		SourceType: store.SourceBody,
		Body: fmt.Sprintf(`#!/bin/bash
read -p "Name: " name
read -s -p "Password: " pw
echo
read color
echo "$GREETING $name $pw $color $(pwd)" > %s
echo "done for $name"
`, result),
		PostInstall: []string{"echo post"},
		Inputs: []scripts.Input{
			{Type: scripts.InputMatch, Pattern: "Name:", Value: "alice"},
			{Type: scripts.InputMatch, Pattern: `Pass\w+:`, Regex: true, Value: "s3cretpw"},
			{Type: scripts.InputSequential, Value: "blue"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := e.start(process.Spec{Type: process.TypeScript, Script: &process.ScriptRef{ScriptID: sc.ID}})
	v := e.wait(p.ID)
	tv := e.full(p.ID, e.targets(p.ID)[0].ID)
	if v.Status != store.ProcessSucceeded {
		t.Fatalf("process: %+v target error=%q output=%q", v, tv.Error, *tv.Stdout)
	}
	got, _ := os.ReadFile(result)
	if strings.TrimSpace(string(got)) != "hello alice s3cretpw blue /tmp" {
		t.Fatalf("script saw %q", got)
	}
	if !tv.Combined || strings.Contains(*tv.Stdout, "s3cretpw") || !strings.Contains(*tv.Stdout, "post") {
		t.Fatalf("output not masked/combined: %q", *tv.Stdout)
	}
	if strings.Contains(*tv.Stdout, "SSHCAB:") {
		t.Fatalf("markers leaked: %q", *tv.Stdout)
	}
	// The process stores a snapshot without exposing input values.
	if strings.Contains(string(v.Config), "s3cretpw") {
		t.Fatal("input value exposed in config")
	}
}

func TestScriptCommandSourceAndStageError(t *testing.T) {
	e := newEnv(t, 1)
	sc, err := e.scripts.Create(context.Background(), scripts.Script{
		Name: "cmd", SourceType: store.SourceCommand, InstallCommand: "echo installing",
		PostInstall: []string{"true", "false"},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := e.start(process.Spec{Type: process.TypeScript, Script: &process.ScriptRef{ScriptID: sc.ID}})
	e.wait(p.ID)
	tv := e.full(p.ID, e.targets(p.ID)[0].ID)
	if tv.Error != "Exit code 1 in post-install command 2: false" || *tv.Stdout != "installing\n" {
		t.Fatalf("error=%q stdout=%q", tv.Error, *tv.Stdout)
	}
}

func TestScriptPromptTimeout(t *testing.T) {
	e := newEnv(t, 1)
	sc, _ := e.scripts.Create(context.Background(), scripts.Script{
		Name: "timeout", SourceType: store.SourceBody, Body: "read -p 'Something else: ' x\n",
		Inputs: []scripts.Input{{Type: scripts.InputMatch, Pattern: "Never:", Value: "x", Timeout: "1s"}},
	})
	p := e.start(process.Spec{Type: process.TypeScript, Script: &process.ScriptRef{ScriptID: sc.ID}})
	e.wait(p.ID)
	tv := e.targets(p.ID)[0]
	if !strings.Contains(tv.Error, "prompt timeout") {
		t.Fatalf("error: %q", tv.Error)
	}
}

func TestUploadLibraryFile(t *testing.T) {
	e := newEnv(t, 2)
	f, err := e.files.Upload(context.Background(), "nginx.conf", strings.NewReader("worker_processes 4;\n"))
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(e.tmp, "remote", "etc")
	spec := process.Spec{Type: process.TypeUpload, Concurrency: 1, Upload: &process.UploadConfig{
		Source: process.SourceLibrary, FileID: f.ID, DestDir: dest, CreateDir: true}}

	// Both test servers share this machine's disk: the first creates the
	// file, the second finds it and fails because overwrite is off.
	v := e.wait(e.start(spec).ID)
	if v.Failed != 1 || v.Succeeded != 1 {
		t.Fatalf("first run: %+v", v)
	}
	got, _ := os.ReadFile(filepath.Join(dest, "nginx.conf"))
	if string(got) != "worker_processes 4;\n" {
		t.Fatalf("content %q", got)
	}
	spec.Upload.Overwrite = true
	v = e.wait(e.start(spec).ID)
	if v.Status != store.ProcessSucceeded || v.HasErrors {
		t.Fatalf("overwrite run: %+v", v)
	}
	ts := e.targets(v.ID)
	if ts[0].BytesDone != f.Size || ts[0].BytesTotal != f.Size {
		t.Fatalf("progress %+v", ts[0])
	}
	leftovers, _ := filepath.Glob(filepath.Join(dest, "*.part"))
	if len(leftovers) != 0 {
		t.Fatalf("temporary files left: %v", leftovers)
	}

	missing := process.Spec{Type: process.TypeUpload, ServerIDs: e.srvIDs[:1], Upload: &process.UploadConfig{
		Source: process.SourceLibrary, FileID: f.ID, DestDir: filepath.Join(e.tmp, "nope")}}
	v = e.wait(e.start(missing).ID)
	if v.Status != store.ProcessFailed || !strings.Contains(e.targets(v.ID)[0].Error, "does not exist") {
		t.Fatalf("missing dir: %+v %q", v, e.targets(v.ID)[0].Error)
	}
}

func TestUploadFromURL(t *testing.T) {
	e := newEnv(t, 1)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, "downloaded body")
	}))
	defer hs.Close()
	dest := filepath.Join(e.tmp, "dl")
	_ = os.MkdirAll(dest, 0o750)

	v := e.wait(e.start(process.Spec{Type: process.TypeUpload, Upload: &process.UploadConfig{
		Source: process.SourceURL, URL: hs.URL + "/files/app.tar.gz", DestDir: dest}}).ID)
	if v.Status != store.ProcessSucceeded {
		t.Fatalf("%+v %q", v, e.targets(v.ID)[0].Error)
	}
	got, _ := os.ReadFile(filepath.Join(dest, "app.tar.gz"))
	if string(got) != "downloaded body" {
		t.Fatalf("content %q", got)
	}
	if left, _ := os.ReadDir(filepath.Join(e.tmp, "tmp")); len(left) != 0 {
		t.Fatalf("download not cleaned up: %v", left)
	}

	v = e.wait(e.start(process.Spec{Type: process.TypeUpload, Upload: &process.UploadConfig{
		Source: process.SourceURL, URL: hs.URL + "/missing", DestDir: dest, FileName: "x"}}).ID)
	if v.Status != store.ProcessFailed || !strings.Contains(v.Error, "Download failed") || v.Skipped != 1 {
		t.Fatalf("failed download: %+v", v)
	}
}

func TestValidation(t *testing.T) {
	e := newEnv(t, 1)
	cases := []process.Spec{
		{Name: strings.Repeat("n", 200), Type: process.TypeCommand, ServerIDs: e.srvIDs, Command: &process.CommandConfig{Commands: "x"}},
		{Name: "x", Type: process.TypeCommand, ServerIDs: e.srvIDs, Command: &process.CommandConfig{Commands: " "}},
		{Name: "x", Type: process.TypeCommand, Command: &process.CommandConfig{Commands: "x"}}, // no targets
		{Name: "x", Type: process.TypeCommand, ServerIDs: e.srvIDs, Concurrency: 1000, Command: &process.CommandConfig{Commands: "x"}},
		{Name: "x", Type: process.TypeTemplate, ServerIDs: e.srvIDs},
		{Name: "x", Type: process.TypeTemplate, ServerIDs: e.srvIDs, Template: &process.TemplateRef{TemplateID: 999}},
		{Name: "x", Type: process.TypeUpload, ServerIDs: e.srvIDs, Upload: &process.UploadConfig{Source: process.SourceURL, URL: "ftp://x", DestDir: "/tmp"}},
		{Name: "x", Type: process.TypeUpload, ServerIDs: e.srvIDs, Upload: &process.UploadConfig{Source: process.SourceLibrary, FileID: 1, DestDir: "/tmp", FileName: "../etc/passwd"}},
	}
	for i, c := range cases {
		if _, err := e.eng.Start(context.Background(), c); err == nil {
			t.Errorf("case %d should fail", i)
		}
	}
}

func TestRecoverMarksInterrupted(t *testing.T) {
	e := newEnv(t, 1)
	p := store.Process{Name: "old", Type: "command", Status: store.ProcessRunning, Concurrency: 1, OnError: "continue",
		TargetLabel: "x", Targets: "{}", Config: "{}", StartedAt: time.Now()}
	if err := e.db.Processes().Create(context.Background(), &p, []store.Target{
		{ServerID: 1, ServerName: "a", Host: "h", Status: store.TargetRunning},
		{ServerID: 1, ServerName: "b", Host: "h", Status: store.TargetPending}}); err != nil {
		t.Fatal(err)
	}
	// Create stores targets as given; mark the first as running explicitly.
	if _, err := e.eng.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	v, _ := e.eng.Get(context.Background(), p.ID)
	if v.Status != store.ProcessFailed || v.Error != process.RestartReason {
		t.Fatalf("%+v", v)
	}
	ts := e.targets(p.ID)
	if ts[0].Status != store.TargetFailed || ts[1].Status != store.TargetSkipped {
		t.Fatalf("%+v", ts)
	}
}

func TestChecks(t *testing.T) {
	e := newEnv(t, 2)
	res, err := e.eng.CheckCommand(context.Background(), e.srvIDs[0], "echo sample\ngrep -q x /dev/null")
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "sample\n" || res.ExitCode == nil || *res.ExitCode != 1 || !strings.Contains(res.Error, "line 2: grep") {
		t.Fatalf("%+v", res)
	}
	// An explicit exit has no failing line, only the code.
	res, _ = e.eng.CheckCommand(context.Background(), e.srvIDs[0], "exit 4")
	if *res.ExitCode != 4 || res.Error != "Exit code 4" {
		t.Fatalf("%+v", res)
	}
	dir := filepath.Join(e.tmp, "chk")
	checks, err := e.eng.CheckUpload(context.Background(), e.srvIDs, nil, dir, "f.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 2 || checks[0].DirExists || checks[0].Error != "" {
		t.Fatalf("%+v", checks)
	}
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x"), 0o600)
	checks, _ = e.eng.CheckUpload(context.Background(), e.srvIDs, nil, dir, "f.txt")
	if !checks[1].DirExists || !checks[1].FileExists {
		t.Fatalf("%+v", checks)
	}
}

func TestSubscribeReceivesLiveOutput(t *testing.T) {
	e := newEnv(t, 1)
	p := e.start(process.Spec{Type: process.TypeCommand,
		Command: &process.CommandConfig{Commands: "echo first; sleep 1; echo second"}})
	time.Sleep(300 * time.Millisecond)
	tid := e.targets(p.ID)[0].ID
	sub, initial, err := e.eng.Subscribe(context.Background(), p.ID, tid)
	if err != nil || sub == nil {
		t.Fatalf("subscribe: %v", err)
	}
	var out strings.Builder
	for _, ev := range initial {
		if ev.Type == "output" {
			out.WriteString(ev.Data)
		}
	}
	finished := false
	for ev := range sub.C { // closed when the process ends
		if ev.Type == "output" {
			out.WriteString(ev.Data)
		}
		if ev.Type == "process" && ev.Process.Status != store.ProcessRunning {
			finished = true
		}
	}
	if !finished || out.String() != "first\nsecond\n" {
		t.Fatalf("finished=%v output=%q", finished, out.String())
	}
}

func tcmd(id, c string) templates.Step {
	return templates.Step{ID: id, Type: templates.StepCommand, Command: &templates.CommandStep{Commands: c}}
}

func TestTemplateRunnerBranches(t *testing.T) {
	e := newEnv(t, 1)
	ctx := context.Background()
	dest := filepath.Join(e.tmp, "nginx")
	_ = os.MkdirAll(dest, 0o750)
	f, _ := e.files.Upload(ctx, "nginx.conf", strings.NewReader("events {}\n"))
	sc, _ := e.scripts.Create(ctx, scripts.Script{Name: "ubuntu-nginx", SourceType: store.SourceCommand,
		InstallCommand: "echo installing nginx for ubuntu"})

	tpl, err := e.templates.Create(ctx, templates.Template{Name: "nginx", Steps: []templates.Step{
		tcmd("os", "echo 'NAME=\"Ubuntu\"'"),
		{ID: "c1", Type: templates.StepCondition, Condition: &templates.ConditionStep{
			Branches: []templates.Branch{
				{ID: "centos", When: templates.Check{StepID: "os", Check: templates.CheckContains, Value: "CentOS"},
					Steps: []templates.Step{tcmd("never", "touch "+filepath.Join(e.tmp, "wrong-branch"))}},
				{ID: "ubuntu", Label: "Ubuntu", When: templates.Check{StepID: "os", Check: templates.CheckRegex, Value: `(?i)ubuntu`},
					Steps: []templates.Step{
						{ID: "inst", Type: templates.StepScript, Script: &templates.ScriptStep{ScriptID: sc.ID}},
						{ID: "conf", Type: templates.StepUpload, Upload: &templates.UploadStep{Source: "library", FileID: f.ID,
							DestDir: dest, FileName: "nginx.conf", Overwrite: true}},
						tcmd("restart", "echo restarted"),
					}},
			},
			Else: []templates.Step{tcmd("other", "exit 9")},
		}},
		tcmd("after", "echo after the condition"),
	}})
	if err != nil {
		t.Fatal(err)
	}

	p := e.start(process.Spec{Type: process.TypeTemplate, Template: &process.TemplateRef{TemplateID: tpl.ID}})
	v := e.wait(p.ID)
	tv := e.full(p.ID, e.targets(p.ID)[0].ID)
	if v.Status != store.ProcessSucceeded {
		t.Fatalf("process %+v error=%q out=%q", v, tv.Error, *tv.Stdout)
	}
	if _, err := os.Stat(filepath.Join(e.tmp, "wrong-branch")); err == nil {
		t.Fatal("the CentOS branch ran")
	}
	got, _ := os.ReadFile(filepath.Join(dest, "nginx.conf"))
	if string(got) != "events {}\n" {
		t.Fatalf("upload step: %q", got)
	}
	out := *tv.Stdout
	for _, want := range []string{"installing nginx for ubuntu", "restarted", "after the condition", "→ Ubuntu"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
	var ids []string
	for _, s := range tv.Steps {
		ids = append(ids, s.ID+":"+s.Status)
	}
	if strings.Join(ids, ",") != "os:succeeded,c1:succeeded,inst:succeeded,conf:succeeded,restart:succeeded,after:succeeded" {
		t.Fatalf("steps: %v", ids)
	}

	// The template, its script and its file cannot be deleted while used.
	used, _ := e.templates.UsingFile(ctx, f.ID)
	usedScript, _ := e.templates.UsingScript(ctx, sc.ID)
	if len(used) != 1 || len(usedScript) != 1 {
		t.Fatalf("usage: %v %v", used, usedScript)
	}
}

func TestTemplateStopsAtFailingStep(t *testing.T) {
	e := newEnv(t, 1)
	ctx := context.Background()
	tpl, err := e.templates.Create(ctx, templates.Template{Name: "fail", Steps: []templates.Step{
		tcmd("check", "exit 3"),
		{ID: "c", Type: templates.StepCondition, Condition: &templates.ConditionStep{Branches: []templates.Branch{
			{ID: "b", When: templates.Check{StepID: "check", Check: templates.CheckExitEquals, Value: "3"}, Steps: []templates.Step{tcmd("x", "echo x")}},
		}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	// A failing step fails the server; later steps do not run.
	p := e.start(process.Spec{Type: process.TypeTemplate, Template: &process.TemplateRef{TemplateID: tpl.ID}})
	e.wait(p.ID)
	tv := e.targets(p.ID)[0]
	if tv.Error != "Step 1 (exit 3) failed: Exit code 3" || len(tv.Steps) != 1 || tv.Steps[0].Status != store.TargetFailed {
		t.Fatalf("error=%q steps=%+v", tv.Error, tv.Steps)
	}
}

func TestPruneHistory(t *testing.T) {
	e := newEnv(t, 1)
	ctx := context.Background()
	p := e.start(process.Spec{Type: process.TypeCommand, Command: &process.CommandConfig{Commands: "true"}})
	e.wait(p.ID)

	// Retention off: nothing is removed.
	if n, _ := e.eng.PruneHistory(ctx, time.Now().Add(1000*24*time.Hour)); n != 0 {
		t.Fatalf("pruned with retention off: %d", n)
	}
	if _, err := e.eng.Settings.Update(ctx, map[string]json.RawMessage{"history_retention_days": json.RawMessage(`30`)}); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.eng.PruneHistory(ctx, time.Now()); n != 0 {
		t.Fatalf("pruned a recent process: %d", n)
	}
	n, err := e.eng.PruneHistory(ctx, time.Now().Add(31*24*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	if _, err := e.eng.Get(ctx, p.ID); err == nil {
		t.Fatal("process still exists")
	}
}
