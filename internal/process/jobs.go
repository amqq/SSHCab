package process

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"

	"github.com/amqq/SSHCab/internal/sftpx"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/textutil"
)

type wrapperResult struct {
	code    int
	err     error // infrastructure error (upload failed, connection lost, timeout)
	markers markerState
}

func (w wrapperResult) exit() *int {
	if w.err != nil || w.code < 0 {
		return nil
	}
	c := w.code
	return &c
}

// uploadWrapper writes the wrapper to a private temp file on the server.
func uploadWrapper(ctx context.Context, c *sshx.Client, script string) (string, error) {
	var out, errb bytes.Buffer
	code, err := c.Stream(ctx, uploadWrapperCmd, sshx.StreamOptions{
		Stdin: func(w io.WriteCloser) {
			go func() {
				_, _ = io.WriteString(w, script)
				_ = w.Close()
			}()
		},
		Stdout: &out, Stderr: &errb,
	})
	p, _, _ := strings.Cut(out.String(), "\n")
	if err != nil || code != 0 {
		if remotePathRE.MatchString(p) {
			// The file was created before the failure: remove it.
			cctx, cancel := cleanupCtx()
			_, _ = c.Run(cctx, "rm -f -- "+shellQuote(p), 1024)
			cancel()
		}
		if err != nil {
			return "", err
		}
	}
	if code != 0 || !remotePathRE.MatchString(p) {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = fmt.Sprintf("exit code %d", code)
		}
		return "", fmt.Errorf("could not create a temporary file on the server: %s", textutil.Cut(msg, 300))
	}
	return p, nil
}

// cleanupCtx is used for best-effort work after the run context ended.
func cleanupCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}

// wrapOpts tune one wrapper run.
type wrapOpts struct {
	drv        *inputDriver  // answers prompts; the run then uses a PTY
	secrets    []string      // masked in output
	inactivity time.Duration // fail after this long without output (0 = off)
	capture    *outBuf       // receives raw stdout (template conditions)
}

// runWrapper uploads and runs a wrapper on one server, streaming output to
// the target.
func (r *run) runWrapper(ctx context.Context, c *sshx.Client, lt *liveTarget, w wrapper, o wrapOpts) wrapperResult {
	drv := o.drv
	remote, err := uploadWrapper(ctx, c, w.Script)
	if err != nil {
		return wrapperResult{code: -1, err: err}
	}
	defer func() {
		cctx, cancel := cleanupCtx()
		defer cancel()
		_, _ = c.Run(cctx, "rm -f -- "+shellQuote(remote), 1024)
	}()

	pty := drv != nil
	if r.cfg.Template == nil { // template targets mix PTY and plain steps
		lt.mu.Lock()
		lt.t.Combined = pty
		lt.mu.Unlock()
	}

	var (
		mmu     sync.Mutex
		markers markerState
		lastOut = time.Now()
	)
	onMarker := func(payload string) {
		mmu.Lock()
		markers.handle(payload)
		st := markers.Stage
		saw := markers.sawStage
		mmu.Unlock()
		if drv != nil && saw && strings.HasPrefix(payload, "STAGE:") && st < len(w.Stages) && w.Stages[st].Label == "installation" {
			drv.activate()
		}
	}
	onRaw := func(p []byte) {
		mmu.Lock()
		lastOut = time.Now()
		mmu.Unlock()
		if drv != nil {
			drv.output(p)
		}
	}
	onRawOut := func(p []byte) {
		onRaw(p)
		if o.capture != nil {
			o.capture.write(p)
		}
	}
	outF := newFilter(w.Token, o.secrets, onMarker, onRawOut, func(p []byte) { r.write(lt, "stdout", p) })
	errF := newFilter(w.Token, o.secrets, onMarker, onRaw, func(p []byte) { r.write(lt, "stderr", p) })

	runCtx, cancelRun := context.WithCancelCause(ctx)
	defer cancelRun(nil)

	// Watchdog: prompt timeouts, sequential inputs and the inactivity timeout.
	stopWatch := make(chan struct{})
	var watchWG sync.WaitGroup
	if drv != nil || o.inactivity > 0 {
		watchWG.Add(1)
		go func() {
			defer watchWG.Done()
			t := time.NewTicker(250 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-stopWatch:
					return
				case <-runCtx.Done():
					return
				case <-t.C:
				}
				if drv != nil {
					if err := drv.tick(); err != nil {
						cancelRun(err)
						return
					}
				}
				if o.inactivity > 0 {
					mmu.Lock()
					idle := time.Since(lastOut)
					mmu.Unlock()
					if idle > o.inactivity {
						cancelRun(fmt.Errorf("No output for %s; the script may be waiting for input that is not configured", o.inactivity)) //nolint:staticcheck // shown to users
						return
					}
				}
			}
		}()
	}

	opts := sshx.StreamOptions{PTY: pty, Stdout: outF, Stderr: errF}
	if drv != nil {
		opts.Stdin = func(w io.WriteCloser) { drv.attach(w) }
	}
	code, err := c.Stream(runCtx, runCmd(remote), opts)
	close(stopWatch)
	watchWG.Wait()
	outF.Close()
	errF.Close()

	mmu.Lock()
	res := wrapperResult{code: code, markers: markers}
	mmu.Unlock()

	if runCtx.Err() != nil {
		// Kill the whole process group on the server; the SSH signal only
		// reaches the shell, not the commands it started.
		if res.markers.PID > 0 {
			cctx, cancel := cleanupCtx()
			_, _ = c.Run(cctx, killCmd(res.markers.PID, remote), 1024)
			cancel()
		}
		if ctx.Err() == nil { // our own watchdog stopped it
			res.err = context.Cause(runCtx)
		} else {
			res.err = context.Cause(ctx)
		}
		res.code = -1
		return res
	}
	if err != nil {
		res.err = err
	}
	return res
}

// --- uploads -----------------------------------------------------------------

// prepareUpload resolves the local source file; HTTP sources are
// downloaded once for all servers.
func (r *run) prepareUpload() error {
	u := r.cfg.Upload
	if u.Source == SourceLibrary {
		f, err := r.e.Files.Get(r.ctx, u.FileID)
		if err != nil {
			return errors.New("the library file no longer exists")
		}
		r.srcPath = r.e.Files.Path(f)
		if _, err := os.Stat(r.srcPath); err != nil {
			return errors.New("the library file is missing on disk")
		}
		return nil
	}
	cur := r.e.Settings.Get()
	p, size, err := download(r.ctx, u.URL, r.e.TempDir, cur.HTTPDownloadTimeout.D(), cur.HTTPDownloadMaxSize.Int64())
	if err != nil {
		if r.ctx.Err() != nil {
			return context.Cause(r.ctx)
		}
		return fmt.Errorf("Download failed: %w", err) //nolint:staticcheck // shown to users
	}
	r.srcPath = p
	r.mu.Lock()
	u.Size = size
	r.mu.Unlock()
	r.e.Log.Info("downloaded upload source", "process", r.p.ID, "bytes", size)
	return nil
}

func download(ctx context.Context, rawURL, dir string, timeout time.Duration, max int64) (string, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "SSHCab")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", 0, fmt.Errorf("timed out after %s", timeout)
		}
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", 0, fmt.Errorf("the server answered %s", resp.Status)
	}
	if resp.ContentLength > max {
		return "", 0, fmt.Errorf("the file is larger than the %d byte limit", max)
	}
	f, err := os.CreateTemp(dir, "download-*")
	if err != nil {
		return "", 0, err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, max+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = fmt.Errorf("the file is larger than the %d byte limit", max)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		if ctx.Err() != nil {
			return "", 0, fmt.Errorf("timed out after %s", timeout)
		}
		return "", 0, err
	}
	return f.Name(), n, nil
}

// progressReader reports bytes read.
type progressReader struct {
	r    io.Reader
	n    int64
	tick func(n int64)
	last time.Time
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.n += int64(n)
	if time.Since(p.last) > 250*time.Millisecond || err != nil {
		p.last = time.Now()
		p.tick(p.n)
	}
	return n, err
}

func sftpErr(op string, err error) error {
	var se *sftp.StatusError
	if errors.As(err, &se) {
		return fmt.Errorf("%s: %s", op, strings.TrimPrefix(se.Error(), "sftp: "))
	}
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("%s: permission denied", op)
	}
	return fmt.Errorf("%s: %w", op, err)
}

// openSFTP starts the SFTP subsystem and closes it when ctx ends (SFTP
// calls have no context of their own).
func openSFTP(ctx context.Context, c *sshx.Client) (*sftp.Client, func(), error) {
	sc, err := sftp.NewClient(c.Client, sftp.UseConcurrentWrites(true))
	if err != nil {
		return nil, nil, fmt.Errorf("SFTP is not available on this server: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = sc.Close() })
	return sc, func() { stop(); _ = sc.Close() }, nil
}

// resolveDir expands "~/" against the SFTP working directory (the home).
func resolveDir(sc *sftp.Client, dir string) string {
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		if wd, err := sc.Getwd(); err == nil {
			return path.Join(wd, strings.TrimPrefix(strings.TrimPrefix(dir, "~"), "/"))
		}
	}
	return dir
}

func (r *run) upload(ctx context.Context, c *sshx.Client, lt *liveTarget, u *UploadConfig, srcPath string) error {
	sc, closeSC, err := openSFTP(ctx, c)
	if err != nil {
		return err
	}
	defer closeSC()

	dir := resolveDir(sc, u.DestDir)
	st, err := sc.Stat(dir)
	switch {
	case err != nil && errors.Is(err, os.ErrNotExist):
		if !u.CreateDir {
			return fmt.Errorf("the destination directory %s does not exist", dir)
		}
		if err := sc.MkdirAll(dir); err != nil {
			return sftpErr("create directory "+dir, err)
		}
		r.write(lt, "stdout", []byte("Created directory "+dir+"\n"))
	case err != nil:
		return sftpErr("check "+dir, err)
	case !st.IsDir():
		return fmt.Errorf("%s exists but is not a directory", dir)
	}

	dest := path.Join(dir, u.FileName)
	if st, err := sc.Stat(dest); err == nil {
		if st.IsDir() {
			return fmt.Errorf("%s is a directory", dest)
		}
		if !u.Overwrite {
			return fmt.Errorf("%s already exists (enable replacing existing files to overwrite it)", dest)
		}
	}

	src, err := os.Open(srcPath) //nolint:gosec // a library or temp path chosen by SSHCab
	if err != nil {
		return fmt.Errorf("open source file: %w", err)
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return fmt.Errorf("open source file: %w", err)
	}
	total := info.Size()
	r.setProgress(lt, 0, total)

	tmp := sftpx.TempName(dest)
	f, err := sc.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return sftpErr("create "+tmp, err)
	}
	ok := false
	defer func() {
		if ok {
			return
		}
		// A cancelled ctx has already closed the SFTP client: remove the
		// partial file over a new session.
		if ctx.Err() == nil && sc.Remove(tmp) == nil {
			return
		}
		cctx, cancel := cleanupCtx()
		_, _ = c.Run(cctx, "rm -f -- "+shellQuote(tmp), 1024)
		cancel()
	}()
	pr := &progressReader{r: src, tick: func(n int64) { r.setProgress(lt, n, total) }}
	if _, err := io.Copy(f, pr); err != nil {
		_ = f.Close()
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return sftpErr("upload", err)
	}
	if err := f.Close(); err != nil {
		return sftpErr("upload", err)
	}
	if err := sftpx.Replace(sc, tmp, dest, u.Overwrite); err != nil {
		return sftpErr("move into place", err)
	}
	ok = true
	r.setProgress(lt, total, total)
	r.write(lt, "stdout", []byte(fmt.Sprintf("Uploaded %s (%d bytes) to %s\n", u.SourceName, total, dest)))
	return nil
}
