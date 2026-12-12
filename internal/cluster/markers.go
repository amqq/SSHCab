package cluster

import (
	"bytes"
	"strconv"
	"strings"
)

// The shell hooks print invisible OSC sequences that mark readiness and the
// start and end of every command:
//
//	ESC ] 6973 ; <token> ; R BEL           hooks are installed
//	ESC ] 6973 ; <token> ; N BEL           no supported shell, no comparison
//	ESC ] 6973 ; <token> ; C BEL           a command starts
//	ESC ] 6973 ; <token> ; D ; <exit> ; <command> BEL   a command ended
//
// The token is random per session so command output cannot fake markers.
// Markers are removed from the stream before it is stored or shown.

const markerPrefix = "\x1b]6973;"

// maxMarker is the longest marker body accepted; longer sequences are
// passed through as ordinary output.
const maxMarker = 512

type marker struct {
	kind byte // 'R', 'N', 'C' or 'D'
	exit int
	cmd  string
}

type markerFilter struct {
	tok     string
	pending []byte
}

// feed splits p into output and markers and calls data and mark in stream
// order. Slices passed to data are only valid during the call.
func (f *markerFilter) feed(p []byte, data func([]byte), mark func(marker)) {
	b := p
	if len(f.pending) > 0 {
		b = append(f.pending, p...)
		f.pending = nil
	}
	prefix := []byte(markerPrefix)
	for len(b) > 0 {
		i := bytes.Index(b, prefix)
		if i < 0 {
			k := partialSuffix(b, prefix)
			if len(b) > k {
				data(b[:len(b)-k])
			}
			if k > 0 {
				f.pending = append([]byte(nil), b[len(b)-k:]...)
			}
			return
		}
		if i > 0 {
			data(b[:i])
			b = b[i:]
		}
		end := bytes.IndexByte(b[len(prefix):], '\a')
		if end < 0 {
			if len(b)-len(prefix) > maxMarker {
				data(b[:len(prefix)])
				b = b[len(prefix):]
				continue
			}
			f.pending = append([]byte(nil), b...)
			return
		}
		body := string(b[len(prefix) : len(prefix)+end])
		seq := b[:len(prefix)+end+1]
		b = b[len(seq):]
		if mk, ok := f.parse(body); ok {
			mark(mk)
		} else {
			data(seq)
		}
	}
}

func (f *markerFilter) parse(body string) (marker, bool) {
	tok, rest, ok := strings.Cut(body, ";")
	if !ok || tok != f.tok || rest == "" {
		return marker{}, false
	}
	switch rest[0] {
	case 'R', 'N', 'C':
		return marker{kind: rest[0]}, len(rest) == 1
	case 'D':
		parts := strings.SplitN(rest, ";", 3)
		if len(parts) < 2 || parts[0] != "D" {
			return marker{}, false
		}
		code, err := strconv.Atoi(parts[1])
		if err != nil {
			return marker{}, false
		}
		mk := marker{kind: 'D', exit: code}
		if len(parts) == 3 {
			mk.cmd = strings.TrimSpace(parts[2])
		}
		return mk, true
	}
	return marker{}, false
}

// partialSuffix returns the length of the longest suffix of b that is a
// proper prefix of p.
func partialSuffix(b, p []byte) int {
	n := min(len(p)-1, len(b))
	for k := n; k > 0; k-- {
		if bytes.Equal(b[len(b)-k:], p[:k]) {
			return k
		}
	}
	return 0
}
