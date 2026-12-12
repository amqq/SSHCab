// Package sshx is SSHCab's SSH layer: connection limits, authentication,
// host key verification, keepalive and command execution.
//
// It has no dependency on the web layer or the database so it can be tuned
// and tested on its own.
package sshx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

// Target describes how to reach and authenticate to one server.
type Target struct {
	Host       string
	Port       int
	User       string
	Password   string
	PrivateKey string
	Passphrase string
	// KnownHostKey is the stored host key in authorized_keys format.
	// Empty means the key is not known yet (first connection).
	KnownHostKey string
}

// Addr returns host:port.
func (t Target) Addr() string { return net.JoinHostPort(t.Host, strconv.Itoa(t.Port)) }

// Options are per-connection settings taken from the panel settings.
type Options struct {
	ConnectTimeout    time.Duration
	KeepaliveInterval time.Duration // 0 disables keepalive
	VerifyHostKey     bool          // trust-on-first-use when true
}

// HostKeyMismatchError is returned when a server presents a different host
// key than the one stored on its first connection.
type HostKeyMismatchError struct {
	Expected string // fingerprint
	Got      string // fingerprint
}

func (e *HostKeyMismatchError) Error() string {
	return fmt.Sprintf("host key changed: expected %s, got %s (reset the host key on the server page if this change is expected)", e.Expected, e.Got)
}

// DialError is a connection or handshake failure. Err holds the reason
// without the address, so identical failures on many servers group together.
type DialError struct {
	Addr string
	Op   string // "connect" or "ssh"
	Err  error
}

func (e *DialError) Error() string { return e.Op + " " + e.Addr + ": " + e.Err.Error() }
func (e *DialError) Unwrap() error { return e.Err }

// Manager limits the number of simultaneous SSH connections across the
// whole application (ssh.max_connections).
type Manager struct {
	sem    chan struct{}
	active atomic.Int64
}

// NewManager creates a manager that allows at most max open connections.
func NewManager(max int) *Manager {
	return &Manager{sem: make(chan struct{}, max)}
}

// Active returns the number of open SSH connections.
func (m *Manager) Active() int { return int(m.active.Load()) }

// Max returns the connection limit.
func (m *Manager) Max() int { return cap(m.sem) }

// Client is an open SSH connection. Close must be called to free its slot.
type Client struct {
	*ssh.Client
	// HostKey is the key the server presented, in authorized_keys format.
	HostKey string

	closeOnce sync.Once
	release   func()
	done      chan struct{}
}

// Close closes the connection and releases its slot in the manager.
func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		close(c.done)
		err = c.Client.Close()
		c.release()
	})
	return err
}

// Dial opens a connection, waiting for a free slot if the limit is reached.
func (m *Manager) Dial(ctx context.Context, t Target, o Options) (*Client, error) {
	select {
	case m.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	m.active.Add(1)
	var released atomic.Bool
	release := func() {
		if released.CompareAndSwap(false, true) {
			m.active.Add(-1)
			<-m.sem
		}
	}

	c, err := dial(ctx, t, o)
	if err != nil {
		release()
		return nil, err
	}
	c.release = release
	c.done = make(chan struct{})
	if o.KeepaliveInterval > 0 {
		go c.keepalive(o.KeepaliveInterval)
	}
	return c, nil
}

func dial(ctx context.Context, t Target, o Options) (*Client, error) {
	auth, err := authMethods(t)
	if err != nil {
		return nil, err
	}
	timeout := o.ConnectTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	var presented ssh.PublicKey
	cfg := &ssh.ClientConfig{
		User:    t.User,
		Auth:    auth,
		Timeout: timeout,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			presented = key
			if !o.VerifyHostKey || t.KnownHostKey == "" {
				return nil
			}
			known, _, _, _, err := ssh.ParseAuthorizedKey([]byte(t.KnownHostKey))
			if err != nil {
				return fmt.Errorf("stored host key is invalid: %w", err)
			}
			if !bytes.Equal(known.Marshal(), key.Marshal()) {
				return &HostKeyMismatchError{Expected: ssh.FingerprintSHA256(known), Got: ssh.FingerprintSHA256(key)}
			}
			return nil
		},
	}
	if o.VerifyHostKey && t.KnownHostKey != "" {
		// Ask for the same key type that was stored, so a server with several
		// host keys does not present a different (valid) one.
		if known, _, _, _, err := ssh.ParseAuthorizedKey([]byte(t.KnownHostKey)); err == nil {
			cfg.HostKeyAlgorithms = hostKeyAlgorithms(known.Type())
		}
	}

	addr := t.Addr()
	d := net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, &DialError{Addr: addr, Op: "connect", Err: simplifyNetErr(err)}
	}

	// Bound the handshake by the timeout and by ctx.
	_ = conn.SetDeadline(time.Now().Add(timeout))
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	sc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	stopped := stop()
	if err != nil {
		_ = conn.Close()
		if !stopped && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var mm *HostKeyMismatchError
		if errors.As(err, &mm) {
			return nil, mm
		}
		return nil, &DialError{Addr: addr, Op: "ssh", Err: simplifySSHErr(err)}
	}
	if !stopped {
		_ = sc.Close()
		return nil, ctx.Err()
	}
	_ = conn.SetDeadline(time.Time{})

	c := &Client{Client: ssh.NewClient(sc, chans, reqs)}
	if presented != nil {
		c.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(presented)))
	}
	return c, nil
}

func authMethods(t Target) ([]ssh.AuthMethod, error) {
	var methods []ssh.AuthMethod
	if t.PrivateKey != "" {
		signer, err := ParseSigner(t.PrivateKey, t.Passphrase)
		if err != nil {
			return nil, err
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if t.Password != "" {
		pw := t.Password
		methods = append(methods,
			ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = pw
				}
				return answers, nil
			}),
		)
	}
	if len(methods) == 0 {
		return nil, errors.New("no SSH password or private key configured")
	}
	return methods, nil
}

func hostKeyAlgorithms(keyType string) []string {
	switch keyType {
	case ssh.KeyAlgoRSA:
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
	default:
		return []string{keyType}
	}
}

func (c *Client) keepalive(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			// SendRequest waits for the reply without a deadline; a half-open
			// connection would block it forever.
			reply := make(chan error, 1)
			go func() {
				_, _, err := c.SendRequest("keepalive@openssh.com", true, nil)
				reply <- err
			}()
			select {
			case err := <-reply:
				if err != nil {
					_ = c.Close()
					return
				}
			case <-time.After(every):
				_ = c.Close() // no answer within one interval: the connection is dead
				return
			case <-c.done:
				return
			}
		}
	}
}

func simplifyNetErr(err error) error {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return errors.New("connection timed out")
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "connection refused"):
		return errors.New("connection refused")
	case strings.Contains(msg, "no route to host"):
		return errors.New("no route to host")
	case strings.Contains(msg, "no such host"):
		return errors.New("host name could not be resolved")
	}
	return err
}

func simplifySSHErr(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "unable to authenticate"):
		return errors.New("authentication failed (check username, password or key)")
	case strings.Contains(msg, "i/o timeout"):
		return errors.New("SSH handshake timed out")
	case errors.Is(err, io.EOF), strings.Contains(msg, "EOF"):
		return errors.New("connection closed by server during handshake")
	}
	return err
}
