package telegram

import (
	"strconv"
	"strings"
	"time"
)

// botCommands appear in Telegram's command menu.
var botCommands = []command{
	{"menu", "Main menu"},
	{"run", "Run a script, template, commands or a file upload"},
	{"cmd", "Run commands: /cmd <group or server> <commands>"},
	{"running", "Processes running now"},
	{"history", "Finished processes"},
	{"servers", "Browse and manage servers"},
	{"status", "SSHCab status"},
	{"help", "What this bot can do"},
	{"cancel", "Stop what you are doing"},
}

func isCommand(cmd string) bool {
	switch cmd {
	case "start", "last", "server":
		return true
	}
	for _, c := range botCommands {
		if c.Command == cmd {
			return true
		}
	}
	return false
}

// splitCommand splits "/cmd@bot args" into "cmd" and "args" (args keep
// their line breaks).
func splitCommand(text string) (string, string) {
	head, rest, _ := strings.Cut(text, " ")
	if i := strings.IndexByte(head, '\n'); i >= 0 {
		head, rest = head[:i], head[i+1:]+" "+rest
	}
	head = strings.TrimPrefix(head, "/")
	if i := strings.IndexByte(head, '@'); i >= 0 {
		head = head[:i]
	}
	return strings.ToLower(head), strings.TrimSpace(rest)
}

func (b *Bot) onMessage(r *req, m *message) {
	if m.Document != nil {
		b.onDocument(r, m)
		return
	}
	text := strings.TrimSpace(m.Text)
	if strings.HasPrefix(text, "/") {
		cmd, arg := splitCommand(text)
		// While a question is open, "/opt/app" is an answer, not a command.
		if r.c.ask == nil || isCommand(cmd) {
			b.onCommand(r, cmd, arg)
			return
		}
	}
	if text == "" {
		return
	}
	if r.c.ask != nil {
		b.onAnswer(r, text)
		return
	}
	if w := r.c.wiz; w != nil && w.step == stepServers && time.Since(w.touched) < wizardTTL {
		// Filter the server list of the run flow.
		w.filter, w.page, w.touched = strings.TrimSpace(text), 0, time.Now()
		b.renderWizard(r, w, true)
		return
	}
	b.search(r, text)
}

func (b *Bot) onCommand(r *req, cmd, arg string) {
	if cmd != "cancel" {
		r.c.ask = nil // a new command replaces a pending question
	}
	switch cmd {
	case "start":
		name := r.user.FirstName
		if name == "" {
			name = r.user.Username
		}
		r.send(outMessage{Text: "👋 Hi " + esc(name) + "! I run tasks on your SSHCab servers.\n\n" +
			"Use the buttons below, the menu next to the message field, or send a server name to find it. /help lists everything."})
		r.send(b.home(r.ctx))
	case "menu":
		r.send(b.home(r.ctx))
	case "help":
		r.send(helpMessage())
	case "status":
		r.send(b.statusScreen(r.ctx))
	case "running":
		r.send(b.runningScreen(r.ctx))
	case "history", "last":
		r.send(b.historyScreen(r.ctx, 0))
	case "servers":
		if arg != "" {
			b.search(r, arg)
			return
		}
		r.send(b.groupsScreen(r.ctx))
	case "server":
		if arg == "" {
			r.send(b.groupsScreen(r.ctx))
			return
		}
		b.search(r, arg)
	case "run":
		b.startRun(r, arg)
	case "cmd":
		b.startCmd(r, arg)
	case "cancel":
		had := r.c.ask != nil || r.c.wiz != nil
		b.dropWizard(r)
		if had {
			r.send(outMessage{Text: "✖ Cancelled.", Keys: keyboard{{{Text: "‹ Menu", Data: "m"}}}})
		} else {
			r.send(outMessage{Text: "Nothing to cancel.", Keys: keyboard{{{Text: "‹ Menu", Data: "m"}}}})
		}
	default:
		r.send(outMessage{Text: "I don't know /" + esc(cmd) + ". Try /help.", Keys: keyboard{{{Text: "‹ Menu", Data: "m"}}}})
	}
}

func (b *Bot) onCallback(r *req, data string) {
	parts := strings.Split(data, ":")
	arg := func(i int) int64 {
		if i < len(parts) {
			n, _ := strconv.ParseInt(parts[i], 10, 64)
			return n
		}
		return 0
	}
	switch parts[0] {
	case "x": // label button
	case "m":
		r.show(b.home(r.ctx))
	case "st":
		r.show(b.statusScreen(r.ctx))
		r.say("Updated", false)
	case "ru":
		r.show(b.runningScreen(r.ctx))
	case "hi":
		r.show(b.historyScreen(r.ctx, int(arg(1))))
	case "p":
		b.openProcess(r, arg(1))
	case "pc":
		r.show(b.processServers(r.ctx, arg(1), int(arg(2))))
	case "pt":
		r.show(b.targetScreen(r.ctx, arg(1), arg(2)))
	case "po":
		b.sendOutput(r, arg(1), arg(2))
	case "pe":
		r.show(b.errorsScreen(r.ctx, arg(1)))
	case "px":
		b.askCancel(r, arg(1))
	case "pr":
		b.runAgain(r, arg(1))
	case "sv":
		r.show(b.groupsScreen(r.ctx))
	case "sl":
		r.show(b.serverList(r.ctx, arg(1), int(arg(2))))
	case "s":
		r.show(b.serverScreen(r.ctx, arg(1), arg(2), int(arg(3)), ""))
	case "si":
		b.checkServer(r, arg(1), arg(2), int(arg(3)))
	case "sk":
		b.askResetKey(r, arg(1))
	case "sd":
		b.askDelete(r, arg(1))
	case "sr":
		b.startRunOn(r, arg(1), "")
	case "sc":
		b.startRunOn(r, arg(1), kindCommand)
	case "ok", "no":
		if len(parts) == 2 {
			r.confirmed(parts[1], parts[0] == "ok")
		}
	case "w":
		b.onWizard(r, parts[1:])
	default:
		r.say("This button is no longer supported. Open /menu again.", true)
	}
}

func helpMessage() outMessage {
	return outMessage{Text: "❓ <b>What I can do</b>\n\n" +
		"▶️ /run — run a script, a template, commands or a file upload, step by step\n" +
		"   <i>/run Install nginx</i> jumps straight to a script or template\n" +
		"⌨️ /cmd — run commands, e.g. <code>/cmd web uptime</code>\n" +
		"   (the target is a group, a server name, an IP or <code>all</code>)\n" +
		"📤 Send me a file to upload it to servers\n" +
		"⏳ /running · 🕘 /history — follow, cancel or repeat processes\n" +
		"🖥 /servers — check, refresh info, reset host key, delete\n" +
		"🔎 Send any text to search servers by name or IP\n" +
		"📊 /status — SSHCab and connection status\n\n" +
		"Nothing runs before you confirm it. Processes started here show up in the panel like any other.",
		Keys: keyboard{{{Text: "‹ Menu", Data: "m"}}}}
}
