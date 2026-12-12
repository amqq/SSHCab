//go:build !windows

// Package sshtest provides a small in-process SSH server for tests and local
// development. It runs "exec" requests with the local /bin/sh.
//
// It is NOT a secure SSH server and must never be exposed to a network.
package sshtest

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Server is a test SSH server.
type Server struct {
	Addr     string // host:port it listens on
	Host     string
	Port     int
	User     string
	Password string
	// Env is added to the environment of every command (tests use it to
	// make servers behave differently). Set it before the first connection,
	// or use StartWithEnv.
	Env []string
	// AuthorizedKey, if set, is accepted for public key auth.
	AuthorizedKey ssh.PublicKey
	HostSigner    ssh.Signer

	ln     net.Listener
	wg     sync.WaitGroup
	cancel context.CancelFunc
}

// Start listens on addr (use "127.0.0.1:0" for a random port).
func Start(addr, user, password string) (*Server, error) {
	return StartWithEnv(addr, user, password, nil)
}

// StartWithEnv is Start with extra environment variables for every command.
func StartWithEnv(addr, user, password string, env []string) (*Server, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, err
	}
	return start(addr, user, password, signer, env)
}

// StartWithHostKey is Start with a fixed host key.
func StartWithHostKey(addr, user, password string, hostKey ssh.Signer) (*Server, error) {
	return start(addr, user, password, hostKey, nil)
}

func start(addr, user, password string, hostKey ssh.Signer, env []string) (*Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	tcp := ln.Addr().(*net.TCPAddr)
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{Addr: ln.Addr().String(), Host: tcp.IP.String(), Port: tcp.Port, User: user, Password: password,
		Env: env, HostSigner: hostKey, ln: ln, cancel: cancel}
	s.wg.Add(1)
	go s.serve(ctx)
	return s, nil
}

// Close stops the server.
func (s *Server) Close() {
	s.cancel()
	_ = s.ln.Close()
	s.wg.Wait()
}

func (s *Server) config() *ssh.ServerConfig {
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if c.User() == s.User && s.Password != "" && string(pw) == s.Password {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == s.User && s.AuthorizedKey != nil && string(key.Marshal()) == string(s.AuthorizedKey.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
	}
	cfg.AddHostKey(s.HostSigner)
	return cfg
}

func (s *Server) serve(ctx context.Context) {
	defer s.wg.Done()
	for {
		nc, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleConn(ctx, nc)
		}()
	}
}

func (s *Server) handleConn(ctx context.Context, nc net.Conn) {
	defer nc.Close()
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer stop()
	_, chans, reqs, err := ssh.NewServerConn(nc, s.config())
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nch := range chans {
		if nch.ChannelType() != "session" {
			_ = nch.Reject(ssh.UnknownChannelType, "only session channels")
			continue
		}
		ch, creqs, err := nch.Accept()
		if err != nil {
			continue
		}
		go s.handleSession(ch, creqs)
	}
}

type ptyRequest struct {
	Term          string
	Cols, Rows    uint32
	Width, Height uint32
	Modes         string
}

func (s *Server) handleSession(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	var (
		cmd  *exec.Cmd
		mu   sync.Mutex
		ptyR *ptyRequest
		ptmx *os.File
		// closed when all PTY output was copied to the channel
		drained = make(chan struct{})
	)
	done := make(chan struct{})
	start := func(c *exec.Cmd) error {
		mu.Lock()
		defer mu.Unlock()
		cmd = c
		c.Env = append(os.Environ(), s.Env...)
		if ptyR != nil {
			c.Env = append(c.Env, "TERM="+ptyR.Term)
			f, err := pty.StartWithSize(c, &pty.Winsize{Cols: uint16(ptyR.Cols), Rows: uint16(ptyR.Rows)})
			if err != nil {
				return err
			}
			ptmx = f
			go func() { _, _ = io.Copy(f, ch) }()
			go func() { _, _ = io.Copy(ch, f); close(drained) }()
			return nil
		}
		c.Stdin, c.Stdout, c.Stderr = ch, ch, ch.Stderr()
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return c.Start()
	}
	for {
		select {
		case req, ok := <-reqs:
			if !ok {
				return
			}
			switch req.Type {
			case "pty-req":
				var p ptyRequest
				if err := ssh.Unmarshal(req.Payload, &p); err != nil {
					_ = req.Reply(false, nil)
					continue
				}
				mu.Lock()
				ptyR = &p
				mu.Unlock()
				_ = req.Reply(true, nil)
			case "window-change":
				var w struct{ Cols, Rows, Width, Height uint32 }
				if ssh.Unmarshal(req.Payload, &w) == nil {
					mu.Lock()
					if ptmx != nil {
						_ = pty.Setsize(ptmx, &pty.Winsize{Cols: uint16(w.Cols), Rows: uint16(w.Rows)})
					}
					mu.Unlock()
				}
			case "subsystem":
				var sub struct{ Name string }
				if ssh.Unmarshal(req.Payload, &sub) != nil || sub.Name != "sftp" {
					_ = req.Reply(false, nil)
					continue
				}
				_ = req.Reply(true, nil)
				srv, err := sftp.NewServer(ch)
				if err != nil {
					return
				}
				_ = srv.Serve()
				_ = srv.Close()
				return
			case "exec", "shell":
				mu.Lock()
				started := cmd != nil
				mu.Unlock()
				if started { // one command per channel
					_ = req.Reply(false, nil)
					continue
				}
				command := ""
				if req.Type == "exec" {
					if len(req.Payload) < 4 {
						_ = req.Reply(false, nil)
						continue
					}
					n := binary.BigEndian.Uint32(req.Payload)
					if uint64(n) > uint64(len(req.Payload)-4) {
						_ = req.Reply(false, nil)
						continue
					}
					command = string(req.Payload[4 : 4+n])
				}
				c := exec.Command("/bin/sh", "-c", command)
				if req.Type == "shell" {
					c = exec.Command("/bin/sh", "-i")
				}
				err := start(c)
				_ = req.Reply(err == nil, nil)
				if err != nil {
					return
				}
				go func(c *exec.Cmd) {
					code := 0
					if err := c.Wait(); err != nil {
						var ee *exec.ExitError
						if errors.As(err, &ee) {
							code = ee.ExitCode()
							if code < 0 {
								code = 143
							}
						} else {
							code = 255
						}
					}
					mu.Lock()
					f := ptmx
					mu.Unlock()
					if f != nil {
						// Report the exit only after the output was copied.
						select {
						case <-drained:
						case <-time.After(2 * time.Second):
						}
						_ = f.Close()
					}
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ C uint32 }{uint32(code)}))
					close(done)
				}(c)
			case "signal":
				mu.Lock()
				if cmd != nil && cmd.Process != nil {
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
				}
				mu.Unlock()
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
			default:
				if req.WantReply {
					_ = req.Reply(req.Type == "env", nil)
				}
			}
		case <-done:
			return
		}
	}
}

// PortString returns the port as a string.
func (s *Server) PortString() string { return strconv.Itoa(s.Port) }
