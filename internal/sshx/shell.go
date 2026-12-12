package sshx

import (
	"errors"
	"fmt"
	"io"
	"sync"

	"golang.org/x/crypto/ssh"
)

// Shell is an interactive login shell with a PTY (the live terminal).
type Shell struct {
	sess   *ssh.Session
	out    *io.PipeReader
	Stdin  io.WriteCloser
	Output io.Reader // stdout and stderr combined by the PTY
}

var ptyModes = ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 38400, ssh.TTY_OP_OSPEED: 38400}

// OpenShell starts the user's interactive login shell sized cols x rows.
func (c *Client) OpenShell(cols, rows int) (*Shell, error) { return c.OpenPTY("", cols, rows) }

// OpenPTY runs cmd in a PTY sized cols x rows, or the login shell when cmd
// is empty.
func (c *Client) OpenPTY(cmd string, cols, rows int) (*Shell, error) {
	sess, err := c.NewSession()
	if err != nil {
		return nil, fmt.Errorf("open session: %w", err)
	}
	if err := sess.RequestPty("xterm-256color", clamp(rows, 1, 1000), clamp(cols, 1, 1000), ptyModes); err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("request PTY: %w", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return nil, err
	}
	// With a PTY, stderr is normally empty; both streams go to one pipe so
	// neither can stall the session.
	pr, pw := io.Pipe()
	w := &lockedWriter{w: pw}
	sess.Stdout, sess.Stderr = w, w
	start := sess.Shell
	if cmd != "" {
		start = func() error { return sess.Start(cmd) }
	}
	if err := start(); err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("start shell: %w", err)
	}
	sh := &Shell{sess: sess, out: pr, Stdin: stdin, Output: pr}
	go func() {
		// Output ends with io.EOF when the shell exits (with any status) and
		// with the error when the connection is lost.
		err := sess.Wait()
		var ee *ssh.ExitError
		if err != nil && !errors.As(err, &ee) {
			_ = pw.CloseWithError(err)
			return
		}
		_ = pw.Close()
	}()
	return sh, nil
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// Resize changes the terminal size.
func (s *Shell) Resize(cols, rows int) error {
	return s.sess.WindowChange(clamp(rows, 1, 1000), clamp(cols, 1, 1000))
}

// Close ends the session. Unread output is discarded, so the session's
// copy goroutines never block on the pipe.
func (s *Shell) Close() error {
	err := s.sess.Close()
	_ = s.out.CloseWithError(io.ErrClosedPipe)
	return err
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
