package telegram

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/amqq/SSHCab/internal/process"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/store"
)

// The run flow ("wizard") lives in one message that changes step by step:
//
//	kind → content (script, template, commands or file) → targets → summary
//
// The summary is the confirmation: nothing starts before "Run" is pressed.
// Typed answers (commands, a folder) move the flow to a new message below
// them so the chat reads top to bottom.

const (
	kindScript   = process.TypeScript
	kindTemplate = process.TypeTemplate
	kindCommand  = process.TypeCommand
	kindUpload   = process.TypeUpload
)

// Wizard steps.
const (
	stepKind    = "kind"
	stepPick    = "pick"    // choose a script, template or library file
	stepFile    = "file"    // waiting for a document
	stepTargets = "targets" // groups
	stepServers = "servers" // single servers
	stepSummary = "summary"
)

var concurrencySteps = []int{1, 2, 3, 5, 10, 20, 30, 50, 100, 200, 500}

type wizard struct {
	id      int
	kind    string
	step    string
	touched time.Time
	msgID   int64
	page    int
	filter  string // servers step: name filter

	scriptID, templateID int64
	commands             string
	fileID               int64
	fileName             string
	fileSize             int64
	url                  string // only from "Run again" of a URL upload
	destDir              string
	createDir, overwrite bool

	groups  map[int64]bool
	servers map[int64]bool

	onError     string
	concurrency int
	err         string // shown once on the next render
}

func (b *Bot) newWizard(r *req) *wizard {
	cur := b.d.Settings.Get()
	r.c.nextID++
	w := &wizard{id: r.c.nextID, step: stepKind, touched: time.Now(), groups: map[int64]bool{}, servers: map[int64]bool{},
		onError: cur.DefaultOnError, concurrency: cur.DefaultConcurrency}
	r.c.wiz, r.c.ask = w, nil
	return w
}

func (b *Bot) dropWizard(r *req) {
	r.c.wiz, r.c.ask = nil, nil
}

// ---- entry points ----

// startRun begins the flow. arg may name a script or template.
func (b *Bot) startRun(r *req, arg string) {
	w := b.newWizard(r)
	if arg != "" {
		if !b.pickByName(r, w, arg) {
			return
		}
	}
	b.renderWizard(r, w, true)
}

// pickByName selects the script or template called name. It reports
// whether the wizard should be shown (false when a list was sent instead).
func (b *Bot) pickByName(r *req, w *wizard, name string) bool {
	type hit struct {
		kind string
		id   int64
		name string
	}
	var exact, partial []hit
	q := strings.ToLower(strings.TrimSpace(name))
	if list, err := b.d.Scripts.List(r.ctx); err == nil {
		for _, s := range list {
			h := hit{kindScript, s.ID, s.Name}
			if strings.ToLower(s.Name) == q {
				exact = append(exact, h)
			} else if strings.Contains(strings.ToLower(s.Name), q) {
				partial = append(partial, h)
			}
		}
	}
	if list, err := b.d.Templates.List(r.ctx); err == nil {
		for _, t := range list {
			h := hit{kindTemplate, t.ID, t.Name}
			if strings.ToLower(t.Name) == q {
				exact = append(exact, h)
			} else if strings.Contains(strings.ToLower(t.Name), q) {
				partial = append(partial, h)
			}
		}
	}
	hits := exact
	if len(hits) == 0 {
		hits = partial
	}
	switch len(hits) {
	case 0:
		w.err = "No script or template matches “" + name + "”. Choose what to run:"
		return true
	case 1:
		b.choose(w, hits[0].kind, hits[0].id)
		return true
	}
	keys := keyboard{}
	for _, h := range hits[:min(len(hits), 12)] {
		keys = append(keys, []button{{Text: typeInfo[h.kind].icon + " " + label(h.name), Data: fmt.Sprintf("w:%d:pk:%s:%d", w.id, h.kind, h.id)}})
	}
	keys = append(keys, []button{{Text: "✖ Cancel", Data: fmt.Sprintf("w:%d:cancel", w.id)}})
	w.msgID = r.send(outMessage{Text: "🔎 Several scripts and templates match " + bold(name) + ". Which one?", Keys: keys})
	return false
}

func (b *Bot) choose(w *wizard, kind string, id int64) {
	w.kind = kind
	if kind == kindScript {
		w.scriptID = id
	} else {
		w.templateID = id
	}
	w.page = 0
	w.step = b.afterContent(w)
}

// afterContent is the step after the content is chosen: the summary when
// targets are known already, otherwise the targets.
func (b *Bot) afterContent(w *wizard) string {
	if len(w.groups)+len(w.servers) > 0 {
		return stepSummary
	}
	return stepTargets
}

// startCmd handles "/cmd [target] [commands]".
func (b *Bot) startCmd(r *req, arg string) {
	w := b.newWizard(r)
	w.kind = kindCommand
	if arg == "" {
		b.askCommands(r, w)
		return
	}
	target, rest, _ := strings.Cut(arg, " ")
	if i := strings.IndexByte(target, '\n'); i >= 0 {
		target, rest = target[:i], target[i+1:]+" "+rest
	}
	if !b.selectByName(r, w, target) {
		b.dropWizard(r)
		r.send(outMessage{Text: "🔎 No group or server called " + bold(target) + ".\n\nUse a group name, a server name, an IP or <code>all</code>, for example <code>/cmd web uptime</code>.",
			Keys: keyboard{{{Text: "🖥 Servers", Data: "sv"}, menuRow[0]}}})
		return
	}
	w.commands = strings.TrimSpace(rest)
	if w.commands == "" {
		b.askCommands(r, w)
		return
	}
	w.step = stepSummary
	b.renderWizard(r, w, true)
}

// selectByName selects a group, a server (name or IP) or "all" as targets.
func (b *Bot) selectByName(r *req, w *wizard, name string) bool {
	groups, _ := b.d.Store.Groups().List(r.ctx)
	if strings.EqualFold(name, "all") {
		for _, g := range groups {
			if g.ServerCount > 0 {
				w.groups[g.ID] = true
			}
		}
		return len(w.groups) > 0
	}
	for _, g := range groups {
		if strings.EqualFold(g.Name, name) {
			w.groups[g.ID] = true
			return true
		}
	}
	list, _ := b.d.Store.Servers().List(r.ctx, 0)
	for _, s := range list {
		if strings.EqualFold(s.Name, name) || s.Host == name {
			w.servers[s.ID] = true
			return true
		}
	}
	return false
}

// startRunOn starts the flow with one server selected (from its card).
func (b *Bot) startRunOn(r *req, serverID int64, kind string) {
	w := b.newWizard(r)
	w.servers[serverID] = true
	if kind == kindCommand {
		w.kind = kindCommand
		b.askCommands(r, w)
		return
	}
	b.renderWizard(r, w, false)
}

// runAgain fills the flow from a finished process and opens its summary.
func (b *Bot) runAgain(r *req, pid int64) {
	v, err := b.d.Engine.Get(r.ctx, pid)
	if err != nil {
		r.say("Could not open the process: "+userError(err), true)
		return
	}
	var cfg process.Config
	var sel process.TargetSelection
	_ = json.Unmarshal(v.Config, &cfg)
	_ = json.Unmarshal(v.Targets, &sel)
	w := b.newWizard(r)
	w.kind, w.onError = v.Type, v.OnError
	w.concurrency = min(v.Concurrency, b.d.Settings.Get().MaxConcurrency)
	groups, _ := b.d.Store.Groups().List(r.ctx)
	for _, g := range sel.Groups {
		if slices.ContainsFunc(groups, func(x store.Group) bool { return x.ID == g.ID }) {
			w.groups[g.ID] = true
		}
	}
	for _, s := range sel.Servers {
		if _, err := b.d.Store.Servers().Get(r.ctx, s.ID); err == nil {
			w.servers[s.ID] = true
		}
	}
	switch {
	case cfg.Command != nil:
		w.commands = cfg.Command.Commands
	case cfg.Script != nil:
		w.scriptID = cfg.Script.ID
	case cfg.Template != nil:
		w.templateID = cfg.Template.ID
	case cfg.Upload != nil:
		u := cfg.Upload
		w.fileID, w.url, w.destDir, w.createDir, w.overwrite = u.FileID, u.URL, u.DestDir, u.CreateDir, u.Overwrite
		w.fileName = u.FileName
		if u.Source == process.SourceLibrary {
			if f, err := b.d.Files.Get(r.ctx, u.FileID); err == nil {
				w.fileSize = f.Size
			} else {
				w.fileID = 0
				w.err = "The file “" + u.SourceName + "” is no longer in the Library. Choose another file."
			}
		}
	}
	w.step = stepSummary
	if len(w.groups)+len(w.servers) == 0 {
		w.step, w.err = stepTargets, "None of the original servers exist anymore. Choose new ones."
	}
	b.renderWizard(r, w, false)
}

// ---- prompts ----

func (b *Bot) askCommands(r *req, w *wizard) {
	r.c.ask = &prompt{kind: "commands", wizID: w.id}
	b.retireWizardMessage(r, w)
	text := "⌨️ <b>Send the commands to run</b>, one per line.\n\n" +
		"They run in one shell on each server and stop at the first command that fails; <code>cd</code> and variables carry over.\n\n" +
		"<i>/cancel to stop.</i>"
	if w.commands != "" {
		text += "\n\nCurrent commands:\n" + pre(cut(w.commands, 1500))
	}
	r.send(outMessage{Text: text, Force: &forceReply{ForceReply: true, Placeholder: "apt-get update"}})
}

func (b *Bot) askDest(r *req, w *wizard) {
	r.c.ask = &prompt{kind: "dest", wizID: w.id}
	b.retireWizardMessage(r, w)
	r.send(outMessage{Text: "📁 <b>Where should " + esc(w.fileName) + " go?</b>\n\n" +
		"Send the destination folder: an absolute path like <code>/opt/app</code>, or <code>~/app</code> for the SSH user's home.\n\n<i>/cancel to stop.</i>",
		Force: &forceReply{ForceReply: true, Placeholder: "/opt/app"}})
}

// onAnswer handles text the bot asked for.
func (b *Bot) onAnswer(r *req, text string) {
	ask, w := r.c.ask, r.c.wiz
	r.c.ask = nil
	if w == nil || w.id != ask.wizID {
		b.search(r, text)
		return
	}
	w.touched = time.Now()
	switch ask.kind {
	case "commands":
		w.commands = text
		w.step = b.afterContent(w)
	case "dest":
		dir := strings.TrimSpace(text)
		if !strings.HasPrefix(dir, "/") && dir != "~" && !strings.HasPrefix(dir, "~/") {
			r.send(outMessage{Text: "⚠️ " + code(dir) + " is not an absolute path. Start it with <code>/</code> or <code>~/</code>."})
			b.askDest(r, w)
			return
		}
		w.destDir = dir
		w.step = b.afterContent(w)
	}
	b.renderWizard(r, w, true)
}

// onDocument receives a file: it goes to the Library and into an upload.
func (b *Bot) onDocument(r *req, m *message) {
	d := m.Document
	w := r.c.wiz
	if w == nil || w.kind != kindUpload || w.step != stepFile {
		w = b.newWizard(r)
		w.kind = kindUpload
	}
	if d.FileSize > maxDownload {
		r.send(outMessage{Text: "⚠️ " + bold(d.FileName) + " is larger than 20 MB, the most a Telegram bot can download. Upload it in the panel's Library instead.",
			Keys: b.withPanelLink(keyboard{menuRow}, "🌐 Open Library", "/library")})
		return
	}
	name := d.FileName
	if name == "" {
		name = "file"
	}
	status := r.send(outMessage{Text: "⏬ Saving " + bold(name) + " to the Library…", Silent: true})
	r.cl.typing(r.ctx, r.c.id, "upload_document")
	body, err := r.cl.download(r.ctx, d.FileID)
	var f store.File
	if err == nil {
		f, err = b.d.Files.Upload(r.ctx, name, body)
		body.Close()
	}
	if err != nil {
		_ = r.cl.edit(r.ctx, r.c.id, status, outMessage{Text: "⚠️ Could not save " + bold(name) + ": " + esc(userError(err))})
		b.dropWizard(r)
		return
	}
	r.audit("file uploaded to library", "file", f.ID, "name", f.Name, "size", f.Size)
	_ = r.cl.edit(r.ctx, r.c.id, status, outMessage{Text: fmt.Sprintf("📎 %s (%s) saved to the Library.", bold(f.Name), sizeText(f.Size))})
	w.fileID, w.fileName, w.fileSize = f.ID, f.Name, f.Size
	// A caption with a path sets the destination right away.
	if dir := strings.TrimSpace(m.Caption); strings.HasPrefix(dir, "/") || dir == "~" || strings.HasPrefix(dir, "~/") {
		w.destDir = dir
		w.step = b.afterContent(w)
		b.renderWizard(r, w, true)
		return
	}
	b.askDest(r, w)
}

// ---- buttons ----

func (b *Bot) onWizard(r *req, parts []string) {
	if len(parts) == 0 {
		return
	}
	if parts[0] == "new" {
		w := b.newWizard(r)
		if len(parts) > 1 && parts[1] == kindCommand {
			w.kind = kindCommand
			b.askCommands(r, w)
			return
		}
		w.msgID = r.msgID
		b.renderWizard(r, w, false)
		return
	}
	id, _ := strconv.Atoi(parts[0])
	w := r.c.wiz
	if w == nil || w.id != id || time.Since(w.touched) > wizardTTL {
		r.say("This menu is out of date. Start again with /run.", true)
		r.show(b.home(r.ctx))
		return
	}
	w.touched = time.Now()
	w.msgID = r.msgID
	act := ""
	if len(parts) > 1 {
		act = parts[1]
	}
	argStr := func(i int) string {
		if i+1 < len(parts) {
			return parts[i+1]
		}
		return ""
	}
	argInt := func(i int) int64 {
		n, _ := strconv.ParseInt(argStr(i), 10, 64)
		return n
	}

	switch act {
	case "cancel":
		b.dropWizard(r)
		r.say("Cancelled", false)
		r.show(b.home(r.ctx))
		return
	case "k": // kind chosen
		w.kind, w.page = argStr(1), 0
		switch w.kind {
		case kindCommand:
			b.askCommands(r, w)
			return
		default:
			w.step = stepPick
		}
	case "pk": // pick from a list of matches by name
		b.choose(w, argStr(1), argInt(2))
	case "pick":
		id := argInt(1)
		switch w.kind {
		case kindScript, kindTemplate:
			b.choose(w, w.kind, id)
		case kindUpload:
			f, err := b.d.Files.Get(r.ctx, id)
			if err != nil {
				r.say("That file is no longer in the Library.", true)
				break
			}
			w.fileID, w.fileName, w.fileSize, w.url = f.ID, f.Name, f.Size, ""
			if w.destDir == "" {
				b.askDest(r, w)
				return
			}
			w.step = b.afterContent(w)
		}
	case "newfile":
		w.step = stepFile
	case "pg":
		w.page = int(argInt(1))
	case "g":
		gid := argInt(1)
		w.groups[gid] = !w.groups[gid]
		if !w.groups[gid] {
			delete(w.groups, gid)
		}
	case "srv":
		w.step, w.page, w.filter = stepServers, 0, ""
	case "s":
		sid := argInt(1)
		w.servers[sid] = !w.servers[sid]
		if !w.servers[sid] {
			delete(w.servers, sid)
		}
	case "via":
		r.say("This server is selected through its group. Unselect the group to pick servers one by one.", true)
		return
	case "tg":
		w.step, w.page = stepTargets, 0
	case "next":
		if len(w.groups)+len(w.servers) == 0 {
			r.say("Select at least one group or server.", true)
			return
		}
		w.step = stepSummary
	case "back":
		w.step, w.page = b.previous(w), 0
		if w.step == "" {
			w.step = stepKind
		}
	case "oe":
		if w.onError == settings.OnErrorStop {
			w.onError = settings.OnErrorContinue
		} else {
			w.onError = settings.OnErrorStop
		}
	case "cc":
		w.concurrency = stepConcurrency(w.concurrency, argStr(1) == "up", b.d.Settings.Get().MaxConcurrency)
	case "cd":
		w.createDir = !w.createDir
	case "ow":
		w.overwrite = !w.overwrite
	case "edit": // change the content from the summary
		switch w.kind {
		case kindCommand:
			b.askCommands(r, w)
			return
		case kindUpload:
			if argStr(1) == "dest" {
				b.askDest(r, w)
				return
			}
			w.step, w.page = stepPick, 0
		default:
			w.step, w.page = stepPick, 0
		}
	case "run":
		b.run(r, w)
		return
	}
	b.renderWizard(r, w, false)
}

// previous is the step "Back" goes to.
func (b *Bot) previous(w *wizard) string {
	switch w.step {
	case stepPick, stepFile:
		return stepKind
	case stepTargets:
		if w.kind == kindCommand {
			return stepKind
		}
		return stepPick
	case stepServers:
		return stepTargets
	case stepSummary:
		return stepTargets
	}
	return stepKind
}

func stepConcurrency(cur int, up bool, maxC int) int {
	i := slices.IndexFunc(concurrencySteps, func(v int) bool { return v >= cur })
	if i < 0 {
		i = len(concurrencySteps) - 1
	}
	if up {
		if concurrencySteps[i] == cur {
			i++
		}
		if i >= len(concurrencySteps) {
			return maxC
		}
		return min(concurrencySteps[i], maxC)
	}
	if i > 0 {
		i--
	}
	return max(1, min(concurrencySteps[i], maxC))
}

// ---- rendering ----

// renderWizard shows the current step. fresh sends it as a new message
// (after a typed answer) and retires the old one.
func (b *Bot) renderWizard(r *req, w *wizard, fresh bool) {
	m := b.wizardScreen(r, w)
	if fresh || r.msgID == 0 || (r.msgID != w.msgID && w.msgID != 0) {
		b.retireWizardMessage(r, w)
		w.msgID = r.send(m)
		return
	}
	w.msgID = r.show(m)
}

// retireWizardMessage removes the buttons of the flow's old message, so
// only the newest one can be used.
func (b *Bot) retireWizardMessage(r *req, w *wizard) {
	if w.msgID == 0 {
		return
	}
	_ = r.cl.edit(r.ctx, r.c.id, w.msgID, outMessage{Text: "▶️ <i>New process — continued below.</i>"})
	w.msgID = 0
}

func (w *wizard) data(act string, args ...any) string {
	s := fmt.Sprintf("w:%d:%s", w.id, act)
	for _, a := range args {
		s += fmt.Sprint(":", a)
	}
	return s
}

func (b *Bot) wizardScreen(r *req, w *wizard) outMessage {
	var m outMessage
	switch w.step {
	case stepKind:
		m = b.kindScreen(w)
	case stepPick:
		m = b.pickScreen(r, w)
	case stepFile:
		m = outMessage{Text: "📎 <b>Send the file now</b> as a document (up to 20 MB).\n\nAdd the destination folder as the caption, like <code>/opt/app</code>, to skip a step.",
			Keys: keyboard{{{Text: "‹ Back", Data: w.data("back")}, {Text: "✖ Cancel", Data: w.data("cancel")}}}}
	case stepTargets:
		m = b.targetsScreen(r, w)
	case stepServers:
		m = b.serversScreen(r, w)
	default:
		m = b.summaryScreen(r, w)
	}
	if w.err != "" {
		m.Text = "⚠️ " + esc(w.err) + "\n\n" + m.Text
		w.err = ""
	}
	return m
}

func (b *Bot) kindScreen(w *wizard) outMessage {
	return outMessage{Text: "▶️ <b>New process</b>\n\nWhat should run?", Keys: keyboard{
		{{Text: "📜 Script", Data: w.data("k", kindScript)}, {Text: "🧩 Template", Data: w.data("k", kindTemplate)}},
		{{Text: "⌨️ Commands", Data: w.data("k", kindCommand)}, {Text: "📤 Upload a file", Data: w.data("k", kindUpload)}},
		{{Text: "✖ Cancel", Data: w.data("cancel")}},
	}}
}

func (b *Bot) pickScreen(r *req, w *wizard) outMessage {
	type item struct {
		id          int64
		title, info string
	}
	var items []item
	var title, empty string
	switch w.kind {
	case kindScript:
		title, empty = "📜 <b>Choose a script</b>", "No scripts yet. Create one in the panel under Scripts."
		list, _ := b.d.Scripts.List(r.ctx)
		for _, s := range list {
			items = append(items, item{s.ID, s.Name, ""})
		}
	case kindTemplate:
		title, empty = "🧩 <b>Choose a template</b>", "No templates yet. Create one in the panel under Templates."
		list, _ := b.d.Templates.List(r.ctx)
		for _, t := range list {
			items = append(items, item{t.ID, t.Name, plural(len(t.Steps), "step", "steps")})
		}
	case kindUpload:
		title, empty = "📤 <b>Which file?</b>\n\nSend a new file, or pick one from the Library.", ""
		list, _ := b.d.Files.List(r.ctx)
		for _, f := range list {
			items = append(items, item{f.ID, f.Name, sizeText(f.Size)})
		}
	}
	keys := keyboard{}
	if w.kind == kindUpload {
		keys = append(keys, []button{{Text: "📎 Send a new file", Data: w.data("newfile"), Style: "primary"}})
	}
	page, p := pageOf(items, w.page)
	w.page = p
	for _, it := range page {
		text := label(it.title)
		if it.info != "" {
			text += " · " + it.info
		}
		keys = append(keys, []button{{Text: text, Data: w.data("pick", it.id)}})
	}
	if row := pager(w.data("pg")+":", w.page, len(items)); row != nil {
		keys = append(keys, row)
	}
	keys = append(keys, []button{{Text: "‹ Back", Data: w.data("back")}, {Text: "✖ Cancel", Data: w.data("cancel")}})
	text := title
	if len(items) == 0 && empty != "" {
		text += "\n\n" + esc(empty)
	}
	return outMessage{Text: text, Keys: keys}
}

// selection returns the selected servers (groups expanded) in inventory order.
func (b *Bot) selection(r *req, w *wizard) []store.Server {
	all, _ := b.d.Store.Servers().List(r.ctx, 0)
	var out []store.Server
	for _, s := range all {
		if w.servers[s.ID] || w.groups[s.GroupID] {
			out = append(out, s)
		}
	}
	return out
}

func (b *Bot) selectionText(r *req, w *wizard) string {
	sel := b.selection(r, w)
	if len(sel) == 0 {
		return "Nothing selected yet."
	}
	names := make([]string, 0, 6)
	for _, s := range sel[:min(len(sel), 6)] {
		names = append(names, serverName(s))
	}
	more := ""
	if len(sel) > len(names) {
		more = fmt.Sprintf(" and %d more", len(sel)-len(names))
	}
	return "<b>" + plural(len(sel), "server", "servers") + "</b>: " + esc(strings.Join(names, ", ")) + more
}

func (b *Bot) targetsScreen(r *req, w *wizard) outMessage {
	groups, _ := b.d.Store.Groups().List(r.ctx)
	keys := keyboard{}
	var row []button
	for _, g := range groups {
		mark := "▫️"
		if w.groups[g.ID] {
			mark = "✅"
		}
		row = append(row, button{Text: fmt.Sprintf("%s %s · %d", mark, label(g.Name), g.ServerCount), Data: w.data("g", g.ID)})
		if len(row) == 2 {
			keys = append(keys, row)
			row = nil
		}
	}
	if row != nil {
		keys = append(keys, row)
	}
	single := "🖥 Pick single servers…"
	if n := len(w.servers); n > 0 {
		single = fmt.Sprintf("🖥 Single servers · %d selected", n)
	}
	keys = append(keys, []button{{Text: single, Data: w.data("srv")}})
	keys = append(keys, []button{{Text: "Next ›", Data: w.data("next"), Style: "primary"}})
	keys = append(keys, []button{{Text: "‹ Back", Data: w.data("back")}, {Text: "✖ Cancel", Data: w.data("cancel")}})
	return outMessage{Text: "🎯 <b>Where should it run?</b>\nTap groups to select them, or pick single servers. A group includes servers added to it later.\n\n" +
		b.selectionText(r, w), Keys: keys}
}

func (b *Bot) serversScreen(r *req, w *wizard) outMessage {
	all, _ := b.d.Store.Servers().List(r.ctx, 0)
	list := all
	if f := strings.ToLower(w.filter); f != "" {
		list = nil
		for _, s := range all {
			if strings.Contains(strings.ToLower(s.Name), f) || strings.Contains(s.Host, f) {
				list = append(list, s)
			}
		}
	}
	items, p := pageOf(list, w.page)
	w.page = p
	keys := keyboard{}
	for _, s := range items {
		switch {
		case w.groups[s.GroupID]:
			keys = append(keys, []button{{Text: "☑️ " + label(serverName(s)) + " · via " + label(s.GroupName), Data: w.data("via")}})
		case w.servers[s.ID]:
			keys = append(keys, []button{{Text: "✅ " + label(serverName(s)) + " · " + s.Host, Data: w.data("s", s.ID)}})
		default:
			keys = append(keys, []button{{Text: "▫️ " + label(serverName(s)) + " · " + s.Host, Data: w.data("s", s.ID)}})
		}
	}
	if row := pager(w.data("pg")+":", w.page, len(list)); row != nil {
		keys = append(keys, row)
	}
	keys = append(keys, []button{{Text: "✓ Done", Data: w.data("tg"), Style: "primary"}})
	text := "🖥 <b>Pick servers</b>\nTap to select. Send a name or IP to filter the list."
	if w.filter != "" {
		text += "\nFilter: " + code(w.filter) + fmt.Sprintf(" · %d found", len(list))
	}
	if len(all) == 0 {
		text += "\n\nNo servers yet. Add servers in the panel."
	}
	return outMessage{Text: text + "\n\n" + b.selectionText(r, w), Keys: keys}
}

func (b *Bot) summaryScreen(r *req, w *wizard) outMessage {
	var sb strings.Builder
	sb.WriteString("▶️ <b>Ready to run</b>\n\n")
	edit := "✏️ Change"
	switch w.kind {
	case kindScript:
		name := "(deleted script)"
		if s, err := b.d.Scripts.Get(r.ctx, w.scriptID); err == nil {
			name = s.Name
		}
		fmt.Fprintf(&sb, "📜 <b>Script</b>  %s\n", esc(name))
		edit = "📜 Other script"
	case kindTemplate:
		name := "(deleted template)"
		if t, err := b.d.Templates.Get(r.ctx, w.templateID); err == nil {
			name = t.Name + " · " + plural(len(t.Steps), "step", "steps")
		}
		fmt.Fprintf(&sb, "🧩 <b>Template</b>  %s\n", esc(name))
		edit = "🧩 Other template"
	case kindCommand:
		sb.WriteString("⌨️ <b>Commands</b>\n" + pre(cut(w.commands, 1500)))
		edit = "✏️ Edit commands"
	case kindUpload:
		src := w.fileName
		if w.url != "" {
			src = w.url
		} else if w.fileSize > 0 {
			src += " (" + sizeText(w.fileSize) + ")"
		}
		dest := strings.TrimRight(w.destDir, "/") + "/" + w.fileName
		fmt.Fprintf(&sb, "📤 <b>File</b>  %s\n📁 <b>To</b>  %s\n", esc(src), code(dest))
		edit = "📤 Other file"
	}
	fmt.Fprintf(&sb, "🎯 %s\n", b.selectionText(r, w))
	onErr := "continue with the other servers"
	if w.onError == settings.OnErrorStop {
		onErr = "stop the process"
	}
	fmt.Fprintf(&sb, "⚙️ If a server fails: <b>%s</b> · <b>%d</b> at a time\n", onErr, w.concurrency)

	n := len(b.selection(r, w))
	keys := keyboard{{{Text: fmt.Sprintf("▶️ Run on %s", plural(n, "server", "servers")), Data: w.data("run"), Style: "success"}}}
	oeLabel := "⚙️ If a server fails: Continue"
	if w.onError == settings.OnErrorStop {
		oeLabel = "⚙️ If a server fails: Stop"
	}
	keys = append(keys,
		[]button{{Text: oeLabel, Data: w.data("oe")}},
		[]button{{Text: "➖", Data: w.data("cc", "down")}, {Text: fmt.Sprintf("%d at a time", w.concurrency), Data: "x"}, {Text: "➕", Data: w.data("cc", "up")}})
	if w.kind == kindUpload {
		keys = append(keys, []button{
			{Text: "📁 Create folder: " + yesNo(w.createDir), Data: w.data("cd")},
			{Text: "♻️ Replace file: " + yesNo(w.overwrite), Data: w.data("ow")},
		})
	}
	editRow := []button{{Text: "🎯 Targets", Data: w.data("tg")}}
	if w.url == "" {
		editRow = append(editRow, button{Text: edit, Data: w.data("edit")})
	}
	if w.kind == kindUpload {
		editRow = append(editRow, button{Text: "📁 Folder", Data: w.data("edit", "dest")})
	}
	keys = append(keys, editRow, []button{{Text: "✖ Cancel", Data: w.data("cancel")}})
	return outMessage{Text: sb.String(), Keys: keys}
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// ---- start ----

func (b *Bot) run(r *req, w *wizard) {
	spec := process.Spec{Type: w.kind, Concurrency: w.concurrency, OnError: w.onError}
	for id := range w.groups {
		spec.GroupIDs = append(spec.GroupIDs, id)
	}
	for id := range w.servers {
		spec.ServerIDs = append(spec.ServerIDs, id)
	}
	slices.Sort(spec.GroupIDs)
	slices.Sort(spec.ServerIDs)
	switch w.kind {
	case kindScript:
		spec.Script = &process.ScriptRef{ScriptID: w.scriptID}
		if s, err := b.d.Scripts.Get(r.ctx, w.scriptID); err == nil {
			spec.Name = s.Name
		}
	case kindTemplate:
		spec.Template = &process.TemplateRef{TemplateID: w.templateID}
		if t, err := b.d.Templates.Get(r.ctx, w.templateID); err == nil {
			spec.Name = t.Name
		}
	case kindCommand:
		spec.Command = &process.CommandConfig{Commands: w.commands}
		first, _, _ := strings.Cut(strings.TrimSpace(w.commands), "\n")
		spec.Name = cut(first, 60)
	case kindUpload:
		u := &process.UploadConfig{Source: process.SourceLibrary, FileID: w.fileID, DestDir: w.destDir, FileName: w.fileName,
			CreateDir: w.createDir, Overwrite: w.overwrite}
		if w.url != "" {
			u.Source, u.FileID, u.URL = process.SourceURL, 0, w.url
		}
		spec.Upload = u
		spec.Name = "Upload " + w.fileName
	}
	v, err := b.d.Engine.Start(r.ctx, spec)
	if err != nil {
		w.err = "Could not start: " + userError(err)
		b.renderWizard(r, w, false)
		return
	}
	r.audit("process started", "process", v.ID, "type", v.Type, "servers", v.Total)
	r.say("Started", false)
	b.dropWizard(r)
	b.openProcess(r, v.ID)
}
