package sshx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"golang.org/x/crypto/ssh"
)

// StreamOptions configure Client.Stream.
type StreamOptions struct {
	// PTY requests a pseudo-terminal. stdout and stderr are then one stream
	// (written to Stdout).
	PTY  bool
	Cols int
	Rows int
	// Stdin, if set, is called with a writer connected to the remote stdin.
	// The remote side gets EOF when Stdin is nil.
	Stdin  func(w io.WriteCloser)
	Stdout io.Writer
	Stderr io.Writer
}

// Stream runs cmd and streams its output. A non-zero exit code is returned
// as the code, not as an error. When ctx is cancelled, SIGTERM is sent and
// the session is closed; the returned error is the context error.
func (c *Client) Stream(ctx context.Context, cmd string, o StreamOptions) (int, error) {
	sess, err := c.NewSession()
	if err != nil {
		return -1, fmt.Errorf("open session: %w", err)
	}
	defer sess.Close()

	if o.PTY {
		cols, rows := o.Cols, o.Rows
		if cols <= 0 {
			cols = 200
		}
		if rows <= 0 {
			rows = 50
		}
		if err := sess.RequestPty("xterm-256color", rows, cols, ptyModes); err != nil {
			return -1, fmt.Errorf("request PTY: %w", err)
		}
	}
	sess.Stdout = o.Stdout
	sess.Stderr = o.Stderr
	if sess.Stdout == nil {
		sess.Stdout = io.Discard
	}
	if sess.Stderr == nil {
		sess.Stderr = io.Discard
	}
	var stdin io.WriteCloser
	if o.Stdin != nil {
		if stdin, err = sess.StdinPipe(); err != nil {
			return -1, fmt.Errorf("stdin: %w", err)
		}
	}

	if err := sess.Start(cmd); err != nil {
		return -1, fmt.Errorf("start command: %w", err)
	}
	if o.Stdin != nil {
		o.Stdin(stdin)
	}

	waitErr := make(chan error, 1)
	go func() { waitErr <- sess.Wait() }()

	select {
	case err = <-waitErr:
	case <-ctx.Done():
		_ = sess.Signal(ssh.SIGTERM)
		select {
		case werr := <-waitErr:
			_ = werr // cancelled: the exit status no longer matters
		case <-time.After(2 * time.Second):
			_ = sess.Close()
			// Wait for the output copies to stop so nothing writes to
			// Stdout or Stderr after Stream returned.
			select {
			case werr := <-waitErr:
				_ = werr
			case <-time.After(2 * time.Second):
			}
		}
		_ = sess.Close()
		return -1, ctx.Err()
	}
	return exitCode(err)
}

func exitCode(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitStatus(), nil
	}
	var missing *ssh.ExitMissingError
	if errors.As(err, &missing) {
		return -1, ErrNoExitStatus
	}
	return -1, err
}
