package telegram

import (
	"fmt"
	"html"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/amqq/SSHCab/internal/process"
	"github.com/amqq/SSHCab/internal/store"
)

// Telegram allows 4096 characters per message; leave room for markup.
const maxText = 3800

func esc(s string) string { return html.EscapeString(s) }

func bold(s string) string { return "<b>" + esc(s) + "</b>" }
func code(s string) string { return "<code>" + esc(s) + "</code>" }
func pre(s string) string  { return "<pre>" + esc(s) + "</pre>" }

// quote is a collapsed block (tap to expand) for long details.
func quote(s string) string { return "<blockquote expandable>" + esc(s) + "</blockquote>" }

// ago shows a time relative to now in the user's language and time zone;
// the fallback text is for older Telegram apps.
func ago(t time.Time) string {
	return fmt.Sprintf(`<tg-time unix="%d" format="r">%s</tg-time>`, t.Unix(), esc(agoText(t)))
}

// agoText is a short relative time for button labels ("5m ago").
func agoText(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func duration(d time.Duration) string {
	switch {
	case d < time.Second:
		return "under a second"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	default:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func bytesText(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// bar is a 10-step progress bar.
func bar(percent int) string {
	percent = max(0, min(100, percent))
	n := (percent + 5) / 10
	return strings.Repeat("▰", n) + strings.Repeat("▱", 10-n)
}

// cut shortens s to at most n runes, marking the cut.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// tail keeps the last n lines and at most max runes of s.
func tail(s string, n, maxRunes int) string {
	s = strings.TrimRight(s, "\n ")
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := strings.Join(lines, "\n")
	if r := []rune(out); len(r) > maxRunes {
		out = "…" + string(r[len(r)-maxRunes+1:])
	}
	return out
}

// label names a button: short, single line.
func label(s string) string { return cut(strings.Join(strings.Fields(s), " "), 40) }

// ---- processes ----

var typeInfo = map[string]struct{ icon, name string }{
	process.TypeCommand:  {"⌨️", "Command Runner"},
	process.TypeScript:   {"📜", "Script Runner"},
	process.TypeTemplate: {"🧩", "Template Runner"},
	process.TypeUpload:   {"📤", "File Uploader"},
}

func processIcon(v process.ProcessView) string {
	switch v.Status {
	case store.ProcessRunning:
		return "⏳"
	case store.ProcessSucceeded:
		if v.Failed > 0 {
			return "⚠️"
		}
		return "✅"
	case store.ProcessCancelled:
		return "⛔"
	default:
		return "❌"
	}
}

func processName(v process.ProcessView) string {
	if strings.TrimSpace(v.Name) != "" {
		return v.Name
	}
	return fmt.Sprintf("Process #%d", v.ID)
}

var statusText = map[string]string{
	store.ProcessRunning:   "Running",
	store.ProcessSucceeded: "Finished",
	store.ProcessFailed:    "Failed",
	store.ProcessCancelled: "Cancelled",
}

func targetIcon(status string) string {
	switch status {
	case store.TargetRunning:
		return "⏳"
	case store.TargetSucceeded:
		return "✅"
	case store.TargetFailed:
		return "❌"
	case store.TargetSkipped:
		return "⏭"
	default:
		return "▫️"
	}
}

// processText is the process card: status, progress and failures.
func processText(v process.ProcessView, targets []process.TargetView) string {
	var sb strings.Builder
	ti := typeInfo[v.Type]
	fmt.Fprintf(&sb, "%s %s  <i>#%d</i>\n", processIcon(v), bold(processName(v)), v.ID)
	fmt.Fprintf(&sb, "%s %s · %s\n", ti.icon, ti.name, esc(cut(v.TargetLabel, 200)))
	if v.Status == store.ProcessRunning {
		fmt.Fprintf(&sb, "\n%s %d%%  ·  %d of %d done\n", bar(v.Percent), v.Percent, v.Done, v.Total)
	} else {
		fmt.Fprintf(&sb, "\n<b>%s</b>", statusText[v.Status])
		if v.EndedAt != nil {
			fmt.Fprintf(&sb, " in %s", duration(v.EndedAt.Sub(v.StartedAt)))
		}
		sb.WriteString("\n")
	}
	parts := []string{fmt.Sprintf("✅ %d succeeded", v.Succeeded)}
	if v.Failed > 0 {
		parts = append(parts, fmt.Sprintf("❌ %d failed", v.Failed))
	}
	if v.Running > 0 {
		parts = append(parts, fmt.Sprintf("⏳ %d running", v.Running))
	}
	if waiting := v.Total - v.Done - v.Running - v.Skipped; v.Status == store.ProcessRunning && waiting > 0 {
		parts = append(parts, fmt.Sprintf("▫️ %d waiting", waiting))
	}
	if v.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("⏭ %d skipped", v.Skipped))
	}
	sb.WriteString(strings.Join(parts, "   ") + "\n")
	fmt.Fprintf(&sb, "Started %s\n", ago(v.StartedAt))
	if v.Error != "" {
		fmt.Fprintf(&sb, "\n⚠️ %s\n", esc(cut(v.Error, 600)))
	}

	var failed []string
	for _, t := range targets {
		if t.Status == store.TargetFailed {
			failed = append(failed, fmt.Sprintf("❌ %s: %s", t.ServerName, cut(t.Error, 120)))
		}
	}
	if len(failed) > 0 {
		shown := failed[:min(len(failed), 8)]
		txt := strings.Join(shown, "\n")
		if len(failed) > len(shown) {
			txt += fmt.Sprintf("\n… and %d more", len(failed)-len(shown))
		}
		sb.WriteString("\n" + quote(txt))
	}
	return sb.String()
}

func sizeText(n int64) string { return bytesText(uint64(max(n, 0))) } //nolint:gosec // clamped to >= 0
