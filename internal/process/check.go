package process

import (
	"context"
	"errors"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/files"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/store"
)

const (
	checkTimeout     = time.Minute
	checkOutputLimit = 64 << 10
)

// CommandCheck is the result of running commands on a sample server.
type CommandCheck struct {
	ServerID   int64  `json:"server_id"`
	ServerName string `json:"server_name"`
	Host       string `json:"host"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   *int   `json:"exit_code"`
	Error      string `json:"error"`
	Truncated  bool   `json:"truncated"`
}

// CheckCommand runs commands on one server and returns the output. Nothing
// is stored.
func (e *Engine) CheckCommand(ctx context.Context, serverID int64, commands string) (CommandCheck, error) {
	if strings.TrimSpace(commands) == "" {
		return CommandCheck{}, apperr.Field("commands", "enter at least one command")
	}
	srv, err := e.Store.Servers().Get(ctx, serverID)
	if err != nil {
		return CommandCheck{}, err
	}
	res := CommandCheck{ServerID: srv.ID, ServerName: srv.Name, Host: srv.Host}
	ctx, cancel := context.WithTimeoutCause(ctx, checkTimeout, errors.New("the check timed out after 1 minute"))
	defer cancel()

	c, err := e.Servers.Connect(ctx, srv, e.Servers.Options())
	if err != nil {
		res.Error = "SSH connection failed: " + dialMessage(err)
		return res, nil
	}
	defer c.Close()

	// Reuse the real run path with a throwaway target.
	r := &run{e: e, cfg: Config{Command: &CommandConfig{Commands: commands}}, byID: map[int64]*liveTarget{}}
	lt := &liveTarget{out: outBuf{limit: checkOutputLimit}, errb: outBuf{limit: checkOutputLimit}, carry: map[string][]byte{}}
	wr := r.runCommands(ctx, c, lt, commands, nil)
	res.Stdout, res.Stderr = lt.out.String(), lt.errb.String()
	res.Truncated = lt.out.truncated || lt.errb.truncated
	res.ExitCode = wr.exit()
	res.Error = commandMessage(wr, commands)
	return res, nil
}

// UploadCheck is the destination state on one server.
type UploadCheck struct {
	ServerID   int64  `json:"server_id"`
	ServerName string `json:"server_name"`
	Host       string `json:"host"`
	Dir        string `json:"dir"`
	DirExists  bool   `json:"dir_exists"`
	FileExists bool   `json:"file_exists"`
	Error      string `json:"error"`
}

// CheckUpload checks the destination directory and file on every target.
func (e *Engine) CheckUpload(ctx context.Context, serverIDs, groupIDs []int64, destDir, fileName string) ([]UploadCheck, error) {
	destDir = strings.TrimSpace(destDir)
	if destDir == "" {
		return nil, apperr.Field("dest_dir", "enter the destination directory")
	}
	name, err := files.CleanName(fileName)
	if err != nil {
		return nil, apperr.Field("file_name", "enter a destination file name")
	}
	srvs, _, err := e.resolveTargets(ctx, serverIDs, groupIDs)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*checkTimeout)
	defer cancel()

	out := make([]UploadCheck, len(srvs))
	sem := make(chan struct{}, max(1, e.Settings.Get().DefaultConcurrency))
	var wg sync.WaitGroup
	for i, s := range srvs {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, s store.Server) {
			defer wg.Done()
			defer func() { <-sem }()
			out[i] = e.checkUploadOne(ctx, s, destDir, name)
		}(i, s)
	}
	wg.Wait()
	return out, nil
}

func (e *Engine) checkUploadOne(ctx context.Context, s store.Server, dir, name string) UploadCheck {
	res := UploadCheck{ServerID: s.ID, ServerName: s.Name, Host: s.Host, Dir: dir}
	c, err := e.Servers.Connect(ctx, s, e.Servers.Options())
	if err != nil {
		res.Error = "SSH connection failed: " + dialMessage(err)
		return res
	}
	defer c.Close()
	sc, closeSC, err := openSFTP(ctx, c)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer closeSC()
	res.Dir = resolveDir(sc, dir)
	st, err := sc.Stat(res.Dir)
	switch {
	case err != nil && errors.Is(err, os.ErrNotExist):
		return res
	case err != nil:
		res.Error = sftpErr("check directory", err).Error()
		return res
	case !st.IsDir():
		res.Error = res.Dir + " exists but is not a directory"
		return res
	}
	res.DirExists = true
	if fst, err := sc.Stat(path.Join(res.Dir, name)); err == nil {
		res.FileExists = true
		if fst.IsDir() {
			res.Error = path.Join(res.Dir, name) + " is a directory"
		}
	}
	return res
}

// dialMessage returns the cause of a failed connection without the
// address prefix of sshx.DialError.
func dialMessage(err error) string {
	var de *sshx.DialError
	if errors.As(err, &de) {
		return de.Err.Error()
	}
	return err.Error()
}
