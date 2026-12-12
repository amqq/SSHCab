package process

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Control markers are written by the generated wrapper script as
// "\x1eSSHCAB:<token>:<payload>\x1e". The token is random per run, so
// remote output cannot fake a marker. Markers are removed from the output
// before it is stored or shown.
const markerSep = 0x1e

// maskText replaces script input values in displayed output.
const maskText = "••••••"

// minMaskLen: shorter values (y, yes, 1) are not masked; masking them would
// make ordinary output unreadable.
const minMaskLen = 4

// filter is a streaming filter over one output stream. It strips control
// markers (reporting them to onMarker), passes the cleaned bytes to onRaw
// (used for prompt matching), masks secrets and passes the result to onOut.
type filter struct {
	prefix   []byte
	secrets  [][]byte
	onMarker func(payload string)
	onRaw    func([]byte)
	onOut    func([]byte)

	pending  []byte // held back: could be the start of a marker or secret
	inMarker bool
	marker   []byte
}

func newFilter(token string, secrets []string, onMarker func(string), onRaw, onOut func([]byte)) *filter {
	f := &filter{
		prefix:   []byte("\x1eSSHCAB:" + token + ":"),
		onMarker: onMarker,
		onRaw:    onRaw,
		onOut:    onOut,
	}
	for _, s := range secrets {
		if len(s) >= minMaskLen {
			f.secrets = append(f.secrets, []byte(s))
		}
	}
	return f
}

func (f *filter) emit(raw []byte) {
	if len(raw) == 0 {
		return
	}
	if f.onRaw != nil {
		f.onRaw(raw)
	}
	f.onOut(f.mask(raw))
}

// mask replaces complete secrets inside b. Secrets split across writes are
// handled by the hold-back logic in Write.
func (f *filter) mask(b []byte) []byte {
	for _, s := range f.secrets {
		if bytes.Contains(b, s) {
			b = bytes.ReplaceAll(b, s, []byte(maskText))
		}
	}
	return b
}

// Write processes the next chunk of output. It never fails.
func (f *filter) Write(p []byte) (int, error) {
	buf := append(f.pending, p...)
	f.pending = nil
	for len(buf) > 0 {
		if f.inMarker {
			i := bytes.IndexByte(buf, markerSep)
			if i < 0 {
				if len(f.marker)+len(buf) > 256 { // not a real marker; give up on it
					f.inMarker = false
					f.marker = nil
					continue
				}
				f.marker = append(f.marker, buf...)
				return len(p), nil
			}
			f.marker = append(f.marker, buf[:i]...)
			if f.onMarker != nil {
				f.onMarker(string(f.marker))
			}
			f.inMarker, f.marker = false, nil
			buf = buf[i+1:]
			continue
		}
		if i := bytes.Index(buf, f.prefix); i >= 0 {
			f.emit(buf[:i])
			f.inMarker = true
			buf = buf[i+len(f.prefix):]
			continue
		}
		hold := f.holdBack(buf)
		f.emit(buf[:len(buf)-hold])
		f.pending = append([]byte(nil), buf[len(buf)-hold:]...)
		break
	}
	return len(p), nil
}

// holdBack returns how many trailing bytes of b could start a marker or a
// secret and must wait for more data.
func (f *filter) holdBack(b []byte) int {
	best := 0
	check := func(pat []byte) {
		max := len(pat) - 1
		if max > len(b) {
			max = len(b)
		}
		for n := max; n > best; n-- {
			if bytes.Equal(b[len(b)-n:], pat[:n]) {
				best = n
				return
			}
		}
	}
	check(f.prefix)
	for _, s := range f.secrets {
		check(s)
	}
	return best
}

// Close flushes held-back bytes.
func (f *filter) Close() {
	if len(f.pending) > 0 {
		f.emit(f.pending)
		f.pending = nil
	}
}

// outBuf keeps up to limit bytes of output.
type outBuf struct {
	limit     int
	buf       bytes.Buffer
	truncated bool
}

func (o *outBuf) write(p []byte) {
	room := o.limit - o.buf.Len()
	switch {
	case room <= 0:
		o.truncated = o.truncated || len(p) > 0
	case len(p) > room:
		// Cut at a character boundary: stored output stays valid UTF-8.
		for room > 0 && !utf8.RuneStart(p[room]) {
			room--
		}
		o.buf.Write(p[:room])
		o.truncated = true
	default:
		o.buf.Write(p)
	}
}

func (o *outBuf) String() string { return o.buf.String() }

// utf8Split returns the longest prefix of b that ends on a complete UTF-8
// sequence and the incomplete remainder (at most 3 bytes).
func utf8Split(b []byte) (complete, rest []byte) {
	for i := 1; i <= 3 && i <= len(b); i++ {
		c := b[len(b)-i]
		if c < 0x80 { // ASCII: everything before and including it is complete
			break
		}
		if c >= 0xC0 { // start byte
			if !utf8.FullRune(b[len(b)-i:]) {
				return b[:len(b)-i], b[len(b)-i:]
			}
			break
		}
	}
	return b, nil
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-Z\\-_]`)

// lastLine returns the last non-empty line of output without escape codes,
// for the live status table.
func lastLine(s string) string {
	if len(s) > 8192 {
		s = s[len(s)-8192:]
	}
	s = ansiRE.ReplaceAllString(s, "")
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := lines[i]
		if j := strings.LastIndexByte(l, '\r'); j >= 0 { // progress bars redraw with \r
			l = l[j+1:]
		}
		if l = strings.TrimSpace(l); l != "" {
			if len(l) > 300 {
				l = l[:300] + "…"
			}
			return strings.ToValidUTF8(l, "")
		}
	}
	return ""
}

// normalize prepares output for grouping identical results.
func normalize(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}
