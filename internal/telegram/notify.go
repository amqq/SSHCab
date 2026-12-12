package telegram

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/process"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/store"
)

// note is a notification for every allowed user.
type note struct {
	pid     int64 // process notes reply to the chat's live message
	process *process.ProcessView
	text    string
	keys    keyboard
}

// ProcessFinished is the engine's OnFinish hook. It does not block.
func (b *Bot) ProcessFinished(v process.ProcessView) {
	if b == nil {
		return
	}
	switch b.d.Settings.Get().TelegramNotify {
	case settings.NotifyOff:
		return
	case settings.NotifyFailed:
		if v.Status == store.ProcessSucceeded && v.Failed == 0 {
			return
		}
	}
	b.enqueue(note{pid: v.ID, process: &v})
}

// LoginSucceeded reports a panel login.
func (b *Bot) LoginSucceeded(ip string) {
	b.security("🔐 <b>Panel login</b> from " + code(ip))
}

// TokenCreated reports a new API token.
func (b *Bot) TokenCreated(name, ip string) {
	b.security("🔑 <b>API token created</b>: " + esc(name) + " from " + code(ip))
}

// ClientBlocked reports an IP blocked after repeated failed requests.
func (b *Bot) ClientBlocked(ip string) {
	b.security("🚫 <b>Blocked</b> " + code(ip) + " after repeated failed logins or rejected requests.")
}

// Interrupted reports processes that a restart interrupted.
func (b *Bot) Interrupted(n int) {
	if b == nil || n == 0 || b.d.Settings.Get().TelegramNotify == settings.NotifyOff {
		return
	}
	b.enqueue(note{text: "⚠️ SSHCab restarted while " + plural(n, "process was", "processes were") + " running. They are marked as failed.",
		keys: keyboard{{{Text: "🕘 History", Data: "hi:0"}}}})
}

func (b *Bot) security(text string) {
	if b == nil || !b.d.Settings.Get().TelegramNotifySecurity {
		return
	}
	b.enqueue(note{text: text})
}

func (b *Bot) enqueue(n note) {
	if b.d.Settings.Get().TelegramBotToken == "" {
		return
	}
	select {
	case b.notes <- n:
	default:
		b.d.Log.Warn("telegram: notification queue full; notification dropped")
	}
}

func (b *Bot) client() (*client, context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cl, b.ctx
}

// sendNotes delivers notifications. Notes that arrive while the bot is
// connecting wait up to a minute.
func (b *Bot) sendNotes(ctx context.Context) {
	for {
		var n note
		select {
		case <-ctx.Done():
			return
		case n = <-b.notes:
		}
		cl, cctx := b.client()
		// Wait for a bot that is connecting, not for one that failed.
		for wait := 0; cl == nil && wait < 60 && b.Status().Error == ""; wait++ {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			cl, cctx = b.client()
		}
		if cl == nil {
			b.d.Log.Warn("telegram: bot not connected; notification dropped", "error", b.Status().Error)
			continue
		}
		if n.process != nil {
			n.text, n.keys = b.processNote(cctx, *n.process)
		}
		for _, uid := range b.d.Settings.Get().TelegramUsers() {
			m := outMessage{Text: n.text, Keys: n.keys}
			if n.pid != 0 {
				m.ReplyTo = b.liveMessage(uid, n.pid)
			}
			if _, err := cl.send(cctx, uid, m); err != nil {
				// The user never opened the bot or blocked it.
				b.d.Log.Debug("telegram: notification not delivered", "user_id", uid, "error", err)
			}
		}
	}
}

func (b *Bot) processNote(ctx context.Context, v process.ProcessView) (string, keyboard) {
	var sb strings.Builder
	head := map[string]string{store.ProcessSucceeded: "Finished", store.ProcessFailed: "Failed", store.ProcessCancelled: "Cancelled"}[v.Status]
	if v.Status == store.ProcessSucceeded && v.Failed > 0 {
		head = "Finished with failures"
	}
	fmt.Fprintf(&sb, "%s <b>%s:</b> %s  <i>#%d</i>\n", processIcon(v), head, esc(processName(v)), v.ID)
	fmt.Fprintf(&sb, "%d of %d servers succeeded", v.Succeeded, v.Total)
	if v.EndedAt != nil {
		fmt.Fprintf(&sb, " · %s", duration(v.EndedAt.Sub(v.StartedAt)))
	}
	sb.WriteString("\n")
	if v.Error != "" {
		sb.WriteString("⚠️ " + esc(cut(v.Error, 600)) + "\n")
	}
	if v.Failed > 0 {
		if ts, err := b.d.Engine.Targets(ctx, v.ID); err == nil {
			var failed []string
			for _, t := range ts {
				if t.Status == store.TargetFailed {
					failed = append(failed, t.ServerName)
				}
			}
			if len(failed) > 0 {
				shown := failed[:min(len(failed), 10)]
				line := "❌ " + strings.Join(shown, ", ")
				if len(failed) > len(shown) {
					line += fmt.Sprintf(" and %d more", len(failed)-len(shown))
				}
				sb.WriteString(esc(line) + "\n")
			}
		}
	}
	keys := keyboard{{{Text: "Open", Data: fmt.Sprintf("p:%d", v.ID)}}}
	if v.Failed > 0 {
		keys[0] = append(keys[0], button{Text: "❗ Errors", Data: fmt.Sprintf("pe:%d", v.ID)})
	}
	if l := b.panelLink("🌐 Panel", fmt.Sprintf("/processes/%d", v.ID)); l != nil {
		keys[0] = append(keys[0], l...)
	}
	return sb.String(), keys
}

// userError turns a service error into a sentence for the chat.
func userError(err error) string {
	var ve *apperr.Validation
	var ue *apperr.Unprocessable
	var se *settings.ValidationError
	switch {
	case errors.As(err, &ve):
		if len(ve.Fields) == 0 {
			return ve.Msg
		}
		var parts []string
		for _, v := range ve.Fields {
			parts = append(parts, v)
		}
		slices.Sort(parts)
		return strings.Join(parts, "; ")
	case errors.As(err, &ue):
		return ue.Msg
	case errors.As(err, &se):
		return se.Error()
	case errors.Is(err, store.ErrNotFound):
		return "it no longer exists"
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	}
	return cut(err.Error(), 300)
}
