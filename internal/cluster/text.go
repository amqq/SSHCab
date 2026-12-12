package cluster

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/amqq/SSHCab/internal/textutil"
)

// ansiRE matches CSI and OSC sequences and two-byte escapes.
var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?<=>!]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[@-Z\\-_=>]`)

// plainLines removes escape codes and returns the visible lines. Text before
// the last \r of a line is dropped (progress bars redraw with \r).
func plainLines(raw []byte) []string {
	s := ansiRE.ReplaceAllString(string(raw), "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if j := strings.LastIndexByte(l, '\r'); j >= 0 {
			l = l[j+1:]
		}
		lines[i] = strings.Map(func(r rune) rune {
			if (r < 0x20 && r != '\t') || r == 0x7f || r == utf8.RuneError {
				return -1
			}
			return r
		}, l)
	}
	return lines
}

// normalize is the form in which command outputs are compared: no escape
// codes, no leading or trailing whitespace on lines, no blank lines.
func normalize(raw []byte) string {
	var out []string
	for _, l := range plainLines(raw) {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// tailLines returns the last n non-empty visible lines of raw.
func tailLines(raw []byte, n int) []string {
	lines := plainLines(raw)
	var out []string
	for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
		if l := strings.TrimRight(lines[i], " \t"); strings.TrimSpace(l) != "" {
			out = append(out, textutil.Cut(l, 300))
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// diffExcerpts returns short excerpts of a and b around their first
// differing line.
func diffExcerpts(a, b string) (string, string) {
	la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
	i := 0
	for i < len(la) && i < len(lb) && la[i] == lb[i] {
		i++
	}
	from := max(0, i-1)
	pick := func(l []string) string {
		if from >= len(l) {
			return ""
		}
		return textutil.Cut(strings.Join(l[from:min(len(l), from+5)], "\n"), 400)
	}
	return pick(la), pick(lb)
}

// isFullScreen reports whether output switched to the alternate screen
// (editors, pagers, top); such commands are not compared.
func isFullScreen(raw []byte) bool {
	return bytes.Contains(raw, []byte("\x1b[?1049h")) || bytes.Contains(raw, []byte("\x1b[?1047h")) ||
		bytes.Contains(raw, []byte("\x1b[?47h"))
}

// ring keeps the last max bytes of terminal output.
type ring struct {
	max int
	b   []byte
}

func (r *ring) write(p []byte) {
	r.b = append(r.b, p...)
	if len(r.b) > 2*r.max {
		keep := r.b[len(r.b)-r.max:]
		// Start on a line boundary so replay does not begin mid-sequence.
		if i := bytes.IndexByte(keep[:min(len(keep), 4096)], '\n'); i >= 0 {
			keep = keep[i+1:]
		}
		r.b = append(make([]byte, 0, 2*r.max), keep...)
	}
}

// bytes returns the stored output (at most max bytes, starting on a line).
func (r *ring) bytes() []byte {
	if len(r.b) <= r.max {
		return r.b
	}
	keep := r.b[len(r.b)-r.max:]
	if i := bytes.IndexByte(keep[:min(len(keep), 4096)], '\n'); i >= 0 {
		keep = keep[i+1:]
	}
	return keep
}

// tail returns up to n bytes from the end.
func (r *ring) tail(n int) []byte {
	if len(r.b) <= n {
		return r.b
	}
	return r.b[len(r.b)-n:]
}
