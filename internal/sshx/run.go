package sshx

import (
	"bytes"
	"context"
	"errors"
	"io"
)

// Result is the outcome of one remote command.
type Result struct {
	Stdout    string
	Stderr    string
	ExitCode  int
	Truncated bool // output exceeded the limit and was cut
}

// LimitedBuffer keeps at most Limit bytes and drops the rest while still
// reporting full writes, so the remote command is never blocked.
type LimitedBuffer struct {
	Limit     int64
	buf       bytes.Buffer
	Truncated bool
}

func (b *LimitedBuffer) Write(p []byte) (int, error) {
	if room := b.Limit - int64(b.buf.Len()); room > 0 {
		if int64(len(p)) > room {
			b.buf.Write(p[:room])
			b.Truncated = true
		} else {
			b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.Truncated = true
	}
	return len(p), nil
}

func (b *LimitedBuffer) String() string { return b.buf.String() }

// ErrNoExitStatus is returned when the remote side closed without an exit status.
var ErrNoExitStatus = errors.New("command ended without an exit status (connection lost?)")

// Run executes cmd in a new session and waits for it. A non-zero exit code is
// not an error: check Result.ExitCode. When ctx is cancelled, SIGTERM is sent
// to the remote command and the session is closed.
func (c *Client) Run(ctx context.Context, cmd string, outputLimit int64) (Result, error) {
	stdout := &LimitedBuffer{Limit: outputLimit}
	stderr := &LimitedBuffer{Limit: outputLimit}
	code, err := c.Stream(ctx, cmd, StreamOptions{Stdout: stdout, Stderr: stderr})
	return Result{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code,
		Truncated: stdout.Truncated || stderr.Truncated}, err
}

// RunScript runs a POSIX sh script whatever the user's login shell is
// (fish and csh reject sh syntax): the server starts "sh -s" and the script
// is sent on stdin.
func (c *Client) RunScript(ctx context.Context, script string, outputLimit int64) (Result, error) {
	stdout := &LimitedBuffer{Limit: outputLimit}
	stderr := &LimitedBuffer{Limit: outputLimit}
	code, err := c.Stream(ctx, "sh -s", StreamOptions{Stdout: stdout, Stderr: stderr, Stdin: func(w io.WriteCloser) {
		_, _ = io.WriteString(w, script+"\n")
		_ = w.Close()
	}})
	return Result{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code,
		Truncated: stdout.Truncated || stderr.Truncated}, err
}
