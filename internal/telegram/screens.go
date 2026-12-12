package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/amqq/SSHCab/internal/process"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/sysinfo"
)

const pageSize = 8

var menuRow = []button{{Text: "‹ Menu", Data: "m"}}

// pager adds "‹ Newer / Older ›" style buttons when there is more than one
// page. prefix gets the page number appended.
func pager(prefix string, page, total int) []button {
	pages := (total + pageSize - 1) / pageSize
	if pages <= 1 {
		return nil
	}
	var row []button
	if page > 0 {
		row = append(row, button{Text: "‹ Prev", Data: fmt.Sprintf("%s%d", prefix, page-1)})
	}
	row = append(row, button{Text: fmt.Sprintf("%d / %d", page+1, pages), Data: "x"})
	if page < pages-1 {
		row = append(row, button{Text: "Next ›", Data: fmt.Sprintf("%s%d", prefix, page+1)})
	}
	return row
}

func pageOf[T any](list []T, page int) ([]T, int) {
	pages := max(1, (len(list)+pageSize-1)/pageSize)
	page = max(0, min(page, pages-1))
	from := page * pageSize
	return list[from:min(len(list), from+pageSize)], page
}

func failText(what string, err error) outMessage {
	return outMessage{Text: "⚠️ Could not " + what + ": " + esc(userError(err)), Keys: keyboard{menuRow}}
}

// ---- home and status ----

func (b *Bot) home(ctx context.Context) outMessage {
	nServers, _ := b.d.Store.Servers().Count(ctx)
	nGroups, _ := b.d.Store.Groups().Count(ctx)
	running := b.d.Engine.ActiveCount()
	runLine := "Nothing running"
	if running > 0 {
		runLine = "⏳ " + plural(running, "process", "processes") + " running"
	}
	text := fmt.Sprintf("🖥 <b>SSHCab</b>\n%s in %s · %s\n\nWhat would you like to do?",
		plural(nServers, "server", "servers"), plural(nGroups, "group", "groups"), runLine)
	runningLabel := "⏳ Running"
	if running > 0 {
		runningLabel = fmt.Sprintf("⏳ Running · %d", running)
	}
	keys := keyboard{
		{{Text: "▶️ Run", Data: "w:new", Style: "primary"}, {Text: "⌨️ Commands", Data: "w:new:command"}},
		{{Text: runningLabel, Data: "ru"}, {Text: "🕘 History", Data: "hi:0"}},
		{{Text: "🖥 Servers", Data: "sv"}, {Text: "📊 Status", Data: "st"}},
	}
	if l := b.panelLink("🌐 Open panel", "/"); l != nil {
		keys = append(keys, l)
	}
	return outMessage{Text: text, Keys: keys}
}

func (b *Bot) statusScreen(ctx context.Context) outMessage {
	nServers, _ := b.d.Store.Servers().Count(ctx)
	nGroups, _ := b.d.Store.Groups().Count(ctx)
	nScripts, _ := b.d.Store.Scripts().Count(ctx)
	nTemplates, _ := b.d.Store.Templates().Count(ctx)
	h := b.d.Metrics.Latest()
	var sb strings.Builder
	sb.WriteString("📊 <b>SSHCab status</b>\n\n")
	if !h.SampledAt.IsZero() {
		fmt.Fprintf(&sb, "🧠 CPU %.0f%%   💾 Memory %.0f%% (%s of %s)\n", h.CPUPercent, h.MemoryPercent,
			bytesText(h.MemoryUsed), bytesText(h.MemoryTotal))
		fmt.Fprintf(&sb, "🌐 Network ↑ %s/s  ↓ %s/s\n", bytesText(uint64(h.NetUpBps)), bytesText(uint64(h.NetDownBps)))
	}
	fmt.Fprintf(&sb, "🔌 SSH connections %d of %d\n", b.d.SSH.Active(), b.d.SSH.Max())
	fmt.Fprintf(&sb, "⏳ Processes running %d\n\n", b.d.Engine.ActiveCount())
	fmt.Fprintf(&sb, "🖥 %s · 📁 %s\n📜 %s · 🧩 %s\n", plural(nServers, "server", "servers"), plural(nGroups, "group", "groups"),
		plural(nScripts, "script", "scripts"), plural(nTemplates, "template", "templates"))
	if b.d.Version != "" {
		fmt.Fprintf(&sb, "\n<i>SSHCab %s · updated %s</i>", esc(b.d.Version), ago(time.Now()))
	}
	return outMessage{Text: sb.String(), Keys: keyboard{{{Text: "🔄 Refresh", Data: "st"}, menuRow[0]}}}
}

// ---- processes ----

func (b *Bot) runningScreen(ctx context.Context) outMessage {
	list, err := b.d.Engine.List(ctx, true)
	if err != nil {
		return failText("load the processes", err)
	}
	if len(list) == 0 {
		return outMessage{Text: "⏳ <b>Running</b>\n\nNothing is running right now.",
			Keys: keyboard{{{Text: "▶️ Run something", Data: "w:new", Style: "primary"}}, {{Text: "🔄 Refresh", Data: "ru"}, menuRow[0]}}}
	}
	keys := keyboard{}
	for _, v := range list {
		keys = append(keys, []button{{Text: fmt.Sprintf("⏳ %s · %d/%d", label(processName(v)), v.Done, v.Total), Data: fmt.Sprintf("p:%d", v.ID)}})
	}
	keys = append(keys, []button{{Text: "🔄 Refresh", Data: "ru"}, menuRow[0]})
	return outMessage{Text: "⏳ <b>Running</b> · " + plural(len(list), "process", "processes") + "\n\nTap one to follow it live.", Keys: keys}
}

func (b *Bot) historyScreen(ctx context.Context, page int) outMessage {
	list, err := b.d.Engine.List(ctx, false)
	if err != nil {
		return failText("load the history", err)
	}
	if len(list) == 0 {
		return outMessage{Text: "🕘 <b>History</b>\n\nNo finished processes yet.", Keys: keyboard{menuRow}}
	}
	items, page := pageOf(list, page)
	keys := keyboard{}
	for _, v := range items {
		when := v.StartedAt
		if v.EndedAt != nil {
			when = *v.EndedAt
		}
		keys = append(keys, []button{{Text: fmt.Sprintf("%s %s · %s", processIcon(v), label(processName(v)), agoText(when)), Data: fmt.Sprintf("p:%d", v.ID)}})
	}
	if row := pager("hi:", page, len(list)); row != nil {
		keys = append(keys, row)
	}
	keys = append(keys, menuRow)
	return outMessage{Text: "🕘 <b>History</b> · " + plural(len(list), "process", "processes") + ", newest first", Keys: keys}
}

// processScreen is the process card; running reports whether it is live.
func (b *Bot) processScreen(ctx context.Context, id int64) (outMessage, bool) {
	v, err := b.d.Engine.Get(ctx, id)
	if err != nil {
		return failText("open the process", err), false
	}
	targets, _ := b.d.Engine.Targets(ctx, id)
	running := v.Status == store.ProcessRunning
	keys := keyboard{}
	if running {
		keys = append(keys, []button{{Text: "⛔ Cancel", Data: fmt.Sprintf("px:%d", id), Style: "danger"}, {Text: "🖥 Servers", Data: fmt.Sprintf("pc:%d:0", id)}})
	} else {
		row := []button{{Text: "🖥 Servers", Data: fmt.Sprintf("pc:%d:0", id)}}
		if v.Failed > 0 {
			row = append(row, button{Text: fmt.Sprintf("❗ Errors · %d", v.Failed), Data: fmt.Sprintf("pe:%d", id)})
		}
		keys = append(keys, row, []button{{Text: "🔁 Run again", Data: fmt.Sprintf("pr:%d", id)}})
	}
	if l := b.panelLink("🌐 Open in panel", fmt.Sprintf("/processes/%d", id)); l != nil {
		keys = append(keys, l)
	}
	keys = append(keys, menuRow)
	text := processText(v, targets)
	if running {
		text += "\n<i>Updates live.</i>"
	}
	return outMessage{Text: text, Keys: keys}, running
}

// openProcess shows a process and keeps the message live while it runs.
func (b *Bot) openProcess(r *req, id int64) {
	m, running := b.processScreen(r.ctx, id)
	msgID := r.show(m)
	if running && msgID != 0 {
		b.startWatch(r, id, msgID)
	}
}

// liveWatch is the process a message follows and the goroutine updating
// it. Each goroutine stops when the entry is no longer its own, so a
// message never has two of them.
type liveWatch struct {
	pid int64
	seq uint64
}

// startWatch updates a process message every few seconds until the
// process ends or the message shows something else.
func (b *Bot) startWatch(r *req, pid, msgID int64) {
	w := watch{chatID: r.c.id, msgID: msgID}
	b.mu.Lock()
	if cur, ok := b.live[w]; ok && cur.pid == pid {
		b.mu.Unlock()
		return // already watched
	}
	b.watchSeq++
	me := liveWatch{pid: pid, seq: b.watchSeq}
	b.live[w] = me
	b.mu.Unlock()
	ctx, cl, c := r.ctx, r.cl, r.c
	go func() {
		t := time.NewTicker(b.d.ProgressEvery)
		defer t.Stop()
		deadline := time.Now().Add(maxWatchedTime)
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			c.mu.Lock()
			b.mu.Lock()
			still := b.live[w] == me
			if still && !b.allowed(w.chatID) {
				delete(b.live, w) // the user was removed from the allowed list
				still = false
			}
			b.mu.Unlock()
			if !still {
				c.mu.Unlock()
				return
			}
			m, running := b.processScreen(ctx, pid)
			err := cl.edit(ctx, w.chatID, w.msgID, m)
			if !running || err != nil || time.Now().After(deadline) {
				b.mu.Lock()
				if b.live[w] == me {
					delete(b.live, w)
				}
				b.mu.Unlock()
				c.mu.Unlock()
				return
			}
			c.mu.Unlock()
		}
	}()
}

// liveMessage returns a message in chatID that follows process pid.
func (b *Bot) liveMessage(chatID, pid int64) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	for w, p := range b.live {
		if p.pid == pid && w.chatID == chatID {
			return w.msgID
		}
	}
	return 0
}

func (b *Bot) processServers(ctx context.Context, id int64, page int) outMessage {
	v, err := b.d.Engine.Get(ctx, id)
	if err != nil {
		return failText("open the process", err)
	}
	targets, err := b.d.Engine.Targets(ctx, id)
	if err != nil {
		return failText("load the servers", err)
	}
	// Failures first: they are what people look for.
	order := map[string]int{store.TargetFailed: 0, store.TargetRunning: 1, store.TargetPending: 2, store.TargetSkipped: 3, store.TargetSucceeded: 4}
	slices.SortStableFunc(targets, func(a, c process.TargetView) int { return order[a.Status] - order[c.Status] })
	items, page := pageOf(targets, page)
	keys := keyboard{}
	for _, t := range items {
		keys = append(keys, []button{{Text: targetIcon(t.Status) + " " + label(t.ServerName), Data: fmt.Sprintf("pt:%d:%d", id, t.ID)}})
	}
	if row := pager(fmt.Sprintf("pc:%d:", id), page, len(targets)); row != nil {
		keys = append(keys, row)
	}
	keys = append(keys, []button{{Text: "‹ Process", Data: fmt.Sprintf("p:%d", id)}})
	return outMessage{Text: fmt.Sprintf("🖥 <b>Servers</b> of %s  <i>#%d</i>\n\nTap a server for its output.", bold(processName(v)), id), Keys: keys}
}

func (b *Bot) targetScreen(ctx context.Context, pid, tid int64) outMessage {
	t, err := b.d.Engine.Target(ctx, pid, tid)
	if err != nil {
		return failText("open the server's result", err)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s %s  <code>%s</code>\n", targetIcon(t.Status), bold(t.ServerName), esc(t.Host))
	status := map[string]string{store.TargetPending: "Waiting", store.TargetRunning: "Running", store.TargetSucceeded: "Succeeded",
		store.TargetFailed: "Failed", store.TargetSkipped: "Skipped"}[t.Status]
	sb.WriteString(status)
	if t.ExitCode != nil {
		fmt.Fprintf(&sb, " · exit code %d", *t.ExitCode)
	}
	if t.StartedAt != nil && t.EndedAt != nil {
		fmt.Fprintf(&sb, " · %s", duration(t.EndedAt.Sub(*t.StartedAt)))
	}
	sb.WriteString("\n")
	if t.Error != "" {
		fmt.Fprintf(&sb, "\n⚠️ %s\n", esc(cut(t.Error, 600)))
	}
	const maxSteps = 15 // keeps the message under Telegram's 4096 characters
	for i, s := range t.Steps {
		if i == maxSteps {
			fmt.Fprintf(&sb, "<i>… %d more steps in the panel</i>\n", len(t.Steps)-maxSteps)
			break
		}
		line := fmt.Sprintf("%s %s", targetIcon(s.Status), s.Name)
		if s.Branch != "" {
			line += " → " + s.Branch
		}
		sb.WriteString(esc(cut(line, 120)) + "\n")
	}
	out := combined(t)
	if strings.TrimSpace(out) != "" {
		fmt.Fprintf(&sb, "\n<b>Last lines</b>\n%s", pre(tail(out, 25, 2500)))
	}
	keys := keyboard{}
	if strings.TrimSpace(out) != "" {
		keys = append(keys, []button{{Text: "📄 Full output as a file", Data: fmt.Sprintf("po:%d:%d", pid, tid)}})
	}
	keys = append(keys, []button{{Text: "‹ Servers", Data: fmt.Sprintf("pc:%d:0", pid)}, {Text: "‹ Process", Data: fmt.Sprintf("p:%d", pid)}})
	return outMessage{Text: sb.String(), Keys: keys}
}

func combined(t process.TargetView) string {
	var out string
	if t.Stdout != nil {
		out = *t.Stdout
	}
	if t.Stderr != nil && strings.TrimSpace(*t.Stderr) != "" {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += *t.Stderr
	}
	return out
}

func (b *Bot) sendOutput(r *req, pid, tid int64) {
	t, err := b.d.Engine.Target(r.ctx, pid, tid)
	if err != nil {
		r.say("Could not load the output: "+userError(err), true)
		return
	}
	r.answerNow("Sending the file…")
	cl := r.cl
	cl.typing(r.ctx, r.c.id, "upload_document")
	name := fmt.Sprintf("process-%d-%s.log", pid, safeName(t.ServerName))
	note := ""
	if t.Truncated {
		note = "\n<i>The output was cut at the output limit from Settings.</i>"
	}
	if err := cl.sendDocument(r.ctx, r.c.id, name, []byte(combined(t)),
		fmt.Sprintf("📄 Output of %s in process #%d%s", bold(t.ServerName), pid, note), nil); err != nil {
		r.send(outMessage{Text: "⚠️ Could not send the file: " + esc(err.Error())})
	}
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
			return r
		}
		return '_'
	}, s)
	return cut(s, 60)
}

func (b *Bot) errorsScreen(ctx context.Context, id int64) outMessage {
	v, err := b.d.Engine.Get(ctx, id)
	if err != nil {
		return failText("open the process", err)
	}
	groups, err := b.d.Engine.Groups(ctx, id, true)
	if err != nil {
		return failText("load the errors", err)
	}
	targets, _ := b.d.Engine.Targets(ctx, id)
	names := map[int64]string{}
	for _, t := range targets {
		names[t.ID] = t.ServerName
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "❗ <b>Unique errors</b> of %s  <i>#%d</i>\n", bold(processName(v)), id)
	if len(groups) == 0 {
		sb.WriteString("\nNo errors.")
	}
	for i, g := range groups {
		var who []string
		for _, tid := range g.TargetIDs {
			who = append(who, names[tid])
		}
		block := fmt.Sprintf("\n<b>%s</b>: %s\n%s", plural(g.Count, "server", "servers"),
			esc(cut(strings.Join(who, ", "), 200)), pre(tail(g.Text, 12, 700)))
		if sb.Len()+len(block) > maxText {
			fmt.Fprintf(&sb, "\n… %d more in the panel", len(groups)-i)
			break
		}
		sb.WriteString(block)
	}
	return outMessage{Text: sb.String(), Keys: keyboard{
		{{Text: "🖥 Servers", Data: fmt.Sprintf("pc:%d:0", id)}, {Text: "‹ Process", Data: fmt.Sprintf("p:%d", id)}},
	}}
}

func (b *Bot) askCancel(r *req, id int64) {
	v, err := b.d.Engine.Get(r.ctx, id)
	if err != nil {
		r.say("Could not open the process: "+userError(err), true)
		return
	}
	if v.Status != store.ProcessRunning {
		r.say("The process has already finished.", true)
		b.openProcess(r, id)
		return
	}
	r.askConfirm(fmt.Sprintf("⛔ Cancel %s?\n\n%d of %d servers are done. Running servers are stopped; the rest are skipped.",
		bold(processName(v)), v.Done, v.Total), "⛔ Cancel process", func(r *req) {
		if err := b.d.Engine.Cancel(id); err != nil {
			r.say("Could not cancel: "+userError(err), true)
		} else {
			r.audit("process cancelled", "process", id)
			r.say("Cancelling…", false)
		}
		b.openProcess(r, id)
	})
}

// ---- servers ----

func (b *Bot) groupsScreen(ctx context.Context) outMessage {
	groups, err := b.d.Store.Groups().List(ctx)
	if err != nil {
		return failText("load the groups", err)
	}
	total := 0
	for _, g := range groups {
		total += g.ServerCount
	}
	keys := keyboard{{{Text: fmt.Sprintf("🖥 All servers · %d", total), Data: "sl:0:0"}}}
	var row []button
	for _, g := range groups {
		row = append(row, button{Text: fmt.Sprintf("📁 %s · %d", label(g.Name), g.ServerCount), Data: fmt.Sprintf("sl:%d:0", g.ID)})
		if len(row) == 2 {
			keys = append(keys, row)
			row = nil
		}
	}
	if row != nil {
		keys = append(keys, row)
	}
	keys = append(keys, menuRow)
	return outMessage{Text: "🖥 <b>Servers</b>\n\nChoose a group, or send me a name or IP to search.", Keys: keys}
}

func (b *Bot) serverList(ctx context.Context, groupID int64, page int) outMessage {
	list, err := b.d.Store.Servers().List(ctx, groupID)
	if err != nil {
		return failText("load the servers", err)
	}
	title := "All servers"
	if groupID > 0 {
		g, err := b.d.Store.Groups().Get(ctx, groupID)
		if err != nil {
			return failText("open the group", err)
		}
		title = "📁 " + g.Name
	}
	if len(list) == 0 {
		return outMessage{Text: "🖥 <b>" + esc(title) + "</b>\n\nNo servers here. Add servers in the panel.",
			Keys: keyboard{{{Text: "‹ Groups", Data: "sv"}}}}
	}
	items, page := pageOf(list, page)
	keys := keyboard{}
	for _, s := range items {
		keys = append(keys, []button{{Text: label(serverName(s)) + " · " + s.Host, Data: fmt.Sprintf("s:%d:%d:%d", s.ID, groupID, page)}})
	}
	if row := pager(fmt.Sprintf("sl:%d:", groupID), page, len(list)); row != nil {
		keys = append(keys, row)
	}
	keys = append(keys, []button{{Text: "‹ Groups", Data: "sv"}, menuRow[0]})
	return outMessage{Text: fmt.Sprintf("🖥 <b>%s</b> · %s", esc(title), plural(len(list), "server", "servers")), Keys: keys}
}

func serverName(s store.Server) string {
	if s.Name != "" {
		return s.Name
	}
	return s.Host
}

// serverScreen is a server card. back is the list it was opened from;
// note is a line shown on top (the result of an action).
func (b *Bot) serverScreen(ctx context.Context, id, groupID int64, page int, note string) outMessage {
	s, err := b.d.Store.Servers().Get(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return outMessage{Text: "This server is no longer in the inventory.", Keys: keyboard{{{Text: "‹ Servers", Data: "sv"}}}}
		}
		return failText("open the server", err)
	}
	var sb strings.Builder
	if note != "" {
		sb.WriteString(note + "\n\n")
	}
	fmt.Fprintf(&sb, "🖥 %s\n<code>%s@%s:%d</code> · 📁 %s\n", bold(serverName(s)), esc(s.Username), esc(s.Host), s.Port, esc(s.GroupName))
	if s.SystemInfo != "" {
		var info sysinfo.Info
		if json.Unmarshal([]byte(s.SystemInfo), &info) == nil {
			var parts []string
			for _, p := range []string{info.OS, info.Arch} {
				if p != "" {
					parts = append(parts, p)
				}
			}
			if info.CPUCores > 0 {
				parts = append(parts, plural(info.CPUCores, "core", "cores"))
			}
			if info.MemoryTotal > 0 {
				parts = append(parts, bytesText(info.MemoryTotal)+" RAM")
			}
			if len(parts) > 0 {
				sb.WriteString("💻 " + esc(strings.Join(parts, " · ")) + "\n")
			}
			if info.DiskTotal > 0 {
				fmt.Fprintf(&sb, "💽 Disk %s of %s used\n", bytesText(info.DiskUsed), bytesText(info.DiskTotal))
			}
		}
	}
	var where []string
	for _, p := range []string{s.Datacenter, s.Country, s.City} {
		if p != "" && p != "NA" {
			where = append(where, p)
		}
	}
	if len(where) > 0 {
		sb.WriteString("📍 " + esc(strings.Join(where, " · ")) + "\n")
	}
	if s.LastConnectedAt != nil {
		fmt.Fprintf(&sb, "🔌 Last connected %s\n", ago(*s.LastConnectedAt))
	} else {
		sb.WriteString("🔌 Never connected\n")
	}
	if s.HostKey == "" {
		sb.WriteString("🔑 Host key not stored yet (saved on the next connection)\n")
	}
	ref := fmt.Sprintf("%d:%d:%d", id, groupID, page)
	keys := keyboard{
		{{Text: "▶️ Run here", Data: fmt.Sprintf("sr:%d", id), Style: "primary"}, {Text: "⌨️ Commands here", Data: fmt.Sprintf("sc:%d", id)}},
		{{Text: "🔄 Check connection & refresh info", Data: "si:" + ref}},
		{{Text: "🔑 Reset host key", Data: fmt.Sprintf("sk:%d", id)}, {Text: "🗑 Delete", Data: fmt.Sprintf("sd:%d", id), Style: "danger"}},
	}
	if l := b.panelLink("🌐 Open in panel", fmt.Sprintf("/servers/%d", id)); l != nil {
		keys = append(keys, l)
	}
	keys = append(keys, []button{{Text: "‹ Back", Data: fmt.Sprintf("sl:%d:%d", groupID, page)}, menuRow[0]})
	return outMessage{Text: sb.String(), Keys: keys}
}

// checkServer connects, refreshes Server Info and shows the result.
func (b *Bot) checkServer(r *req, id, groupID int64, page int) {
	r.answerNow("Connecting…")
	r.show(b.serverScreen(r.ctx, id, groupID, page, "🔄 <i>Connecting…</i>"))
	r.audit("server check", "server", id)
	ctx := r.ctx
	r.later(func() outMessage {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		note := "✅ <b>Connected.</b> Server info refreshed."
		if _, err := b.d.Servers.RefreshInfo(cctx, id); err != nil {
			note = "❌ <b>Check failed:</b> " + esc(userError(err))
		}
		return b.serverScreen(ctx, id, groupID, page, note)
	})
}

func (b *Bot) askResetKey(r *req, id int64) {
	s, err := b.d.Store.Servers().Get(r.ctx, id)
	if err != nil {
		r.say("Could not open the server: "+userError(err), true)
		return
	}
	r.askConfirm(fmt.Sprintf("🔑 Reset the host key of %s?\n\nThe next connection trusts whatever key the server presents. Only do this if you know why the key changed (for example after a reinstall).",
		bold(serverName(s))), "🔑 Reset host key", func(r *req) {
		if err := b.d.Servers.ResetHostKey(r.ctx, id); err != nil {
			r.say("Could not reset the host key: "+userError(err), true)
			return
		}
		r.audit("host key reset", "server", id, "host", s.Host)
		r.show(b.serverScreen(r.ctx, id, s.GroupID, 0, "🔑 Host key reset. The next connection stores the new key."))
	})
}

func (b *Bot) askDelete(r *req, id int64) {
	s, err := b.d.Store.Servers().Get(r.ctx, id)
	if err != nil {
		r.say("Could not open the server: "+userError(err), true)
		return
	}
	r.askConfirm(fmt.Sprintf("🗑 Delete %s (<code>%s</code>) from the inventory?\n\nNothing changes on the server itself, and its process history stays.",
		bold(serverName(s)), esc(s.Host)), "🗑 Delete server", func(r *req) {
		if err := b.d.Servers.Delete(r.ctx, id); err != nil {
			r.say("Could not delete the server: "+userError(err), true)
			return
		}
		r.audit("server deleted", "server", id, "host", s.Host)
		m := b.serverList(r.ctx, s.GroupID, 0)
		m.Text = "🗑 " + bold(serverName(s)) + " deleted.\n\n" + m.Text
		r.show(m)
	})
}

// search finds servers and groups by name or address.
func (b *Bot) search(r *req, q string) {
	q = strings.TrimSpace(q)
	ql := strings.ToLower(q)
	all, err := b.d.Store.Servers().List(r.ctx, 0)
	if err != nil {
		r.send(failText("search", err))
		return
	}
	var hits []store.Server
	for _, s := range all {
		if strings.EqualFold(s.Name, q) || s.Host == q {
			hits = []store.Server{s} // exact match wins
			break
		}
		if strings.Contains(strings.ToLower(s.Name), ql) || strings.Contains(s.Host, ql) {
			hits = append(hits, s)
		}
	}
	groups, _ := b.d.Store.Groups().List(r.ctx)
	keys := keyboard{}
	for _, g := range groups {
		if strings.Contains(strings.ToLower(g.Name), ql) {
			keys = append(keys, []button{{Text: fmt.Sprintf("📁 %s · %d", label(g.Name), g.ServerCount), Data: fmt.Sprintf("sl:%d:0", g.ID)}})
		}
	}
	if len(hits) == 1 && len(keys) == 0 {
		r.send(b.serverScreen(r.ctx, hits[0].ID, hits[0].GroupID, 0, ""))
		return
	}
	if len(hits)+len(keys) == 0 {
		r.send(outMessage{Text: "🔎 Nothing found for " + bold(q) + ".\n\nSend part of a server name or IP, or use /help.",
			Keys: keyboard{{{Text: "🖥 All servers", Data: "sv"}, menuRow[0]}}})
		return
	}
	const most = 20
	for _, s := range hits[:min(len(hits), most)] {
		keys = append(keys, []button{{Text: label(serverName(s)) + " · " + s.Host, Data: fmt.Sprintf("s:%d:%d:0", s.ID, s.GroupID)}})
	}
	text := "🔎 " + plural(len(hits), "server", "servers") + " match " + bold(q)
	if len(hits) > most {
		text += fmt.Sprintf("\nShowing the first %d; send a longer name to narrow it down.", most)
	}
	keys = append(keys, menuRow)
	r.send(outMessage{Text: text, Keys: keys})
}
