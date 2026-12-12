package process

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/amqq/SSHCab/internal/scripts"
)

// sequentialQuiet is how long the script must be silent before the next
// sequential value is sent. A value sent while the script is busy simply
// waits in the terminal buffer until the next `read`.
const sequentialQuiet = time.Second

// promptWindow is how much recent output is searched for prompts.
const promptWindow = 8 << 10

// ErrPromptTimeout is returned when a prompt with a timeout did not appear.
type ErrPromptTimeout struct {
	Pattern string
	After   time.Duration
}

func (e *ErrPromptTimeout) Error() string {
	return fmt.Sprintf("prompt timeout: %q did not appear within %s", e.Pattern, e.After)
}

type matcher struct {
	in    scripts.Input
	re    *regexp.Regexp
	fired bool
}

func (m *matcher) matches(text string) bool {
	if m.re != nil {
		return m.re.MatchString(text)
	}
	return strings.Contains(text, m.in.Pattern)
}

// inputDriver answers prompts of a running script. It becomes active when
// the installation stage starts; output before that is ignored.
type inputDriver struct {
	mu       sync.Mutex
	w        io.Writer
	matchers []*matcher
	seq      []string
	seqNext  int

	active          bool
	activeSince     time.Time
	window          []byte
	lastOutput      time.Time
	sentSinceOutput bool
	now             func() time.Time
}

func newInputDriver(inputs []scripts.Input) *inputDriver {
	d := &inputDriver{now: time.Now}
	for _, in := range inputs {
		switch in.Type {
		case scripts.InputSequential:
			d.seq = append(d.seq, in.Value)
		case scripts.InputMatch:
			m := &matcher{in: in}
			if in.Regex {
				m.re = regexp.MustCompile(in.Pattern) // validated when the script was saved
			}
			d.matchers = append(d.matchers, m)
		}
	}
	return d
}

// attach sets the remote stdin.
func (d *inputDriver) attach(w io.Writer) {
	d.mu.Lock()
	d.w = w
	d.mu.Unlock()
}

// activate starts answering (called when the installation stage begins).
func (d *inputDriver) activate() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.active {
		d.active = true
		d.activeSince = d.now()
		d.lastOutput = d.now()
		d.window = d.window[:0]
	}
}

func (d *inputDriver) send(v string) {
	if d.w != nil {
		_, _ = io.WriteString(d.w, v+"\n")
	}
}

// output feeds cleaned remote output (markers removed, not masked).
func (d *inputDriver) output(p []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(p) == 0 {
		return
	}
	d.lastOutput = d.now()
	d.sentSinceOutput = false
	if !d.active {
		return
	}
	d.window = append(d.window, p...)
	if len(d.window) > promptWindow {
		d.window = d.window[len(d.window)-promptWindow:]
	}
	text := ansiRE.ReplaceAllString(string(d.window), "")
	for _, m := range d.matchers {
		if m.fired && !m.in.Repeat {
			continue
		}
		if m.matches(text) {
			m.fired = true
			d.send(m.in.Value)
			d.window = d.window[:0]
			d.sentSinceOutput = true
			return
		}
	}
}

// tick sends sequential values after quiet periods and enforces prompt
// timeouts. It returns an error when the run must fail.
func (d *inputDriver) tick() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.active {
		return nil
	}
	now := d.now()
	for _, m := range d.matchers {
		if t := m.in.TimeoutDuration(); t > 0 && !m.fired && now.Sub(d.activeSince) > t {
			return &ErrPromptTimeout{Pattern: m.in.Pattern, After: t}
		}
	}
	if d.seqNext < len(d.seq) && !d.sentSinceOutput && now.Sub(d.lastOutput) >= sequentialQuiet {
		// A pending prompt that matches a rule is answered by output(); only
		// unmatched waits get the next sequential value.
		d.send(d.seq[d.seqNext])
		d.seqNext++
		d.sentSinceOutput = true
		d.window = d.window[:0]
	}
	return nil
}

// secrets returns the input values, for masking.
func secretsOf(inputs []scripts.Input) []string {
	out := make([]string, 0, len(inputs))
	for _, in := range inputs {
		out = append(out, in.Value)
	}
	return out
}
