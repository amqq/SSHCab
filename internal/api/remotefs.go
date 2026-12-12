package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/pkg/sftp"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/sftpx"
	"github.com/amqq/SSHCab/internal/sshx"
)

// The File Manager tab: browse, upload, download, create folders, rename
// and delete on a server over SFTP. Each request opens its own SSH
// connection (counted in ssh.max_connections) and closes it when done.

type remoteFS struct {
	ssh  *sshx.Client
	sftp *sftp.Client
}

func (r *remoteFS) Close() error {
	_ = r.sftp.Close()
	return r.ssh.Close()
}

func (s *server) openFS(ctx context.Context, id int64) (*remoteFS, error) {
	srv, err := s.Store.Servers().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	c, err := s.Servers.Connect(ctx, srv, s.Servers.Options())
	if err != nil {
		return nil, &apperr.Unprocessable{Msg: "SSH connection failed: " + err.Error()}
	}
	sc, err := sftp.NewClient(c.Client)
	if err != nil {
		_ = c.Close()
		return nil, &apperr.Unprocessable{Msg: "SFTP is not available on this server: " + err.Error()}
	}
	return &remoteFS{ssh: c, sftp: sc}, nil
}

// resolve turns user input into a clean absolute path. Empty and "~" mean
// the SSH user's home directory; "~/x" is relative to it.
func (r *remoteFS) resolve(p string) (string, error) {
	p = strings.TrimSpace(p)
	if strings.ContainsRune(p, 0) {
		return "", apperr.Field("path", "invalid path")
	}
	if p == "" || p == "~" || strings.HasPrefix(p, "~/") {
		home, err := r.sftp.Getwd()
		if err != nil {
			return "", fsErr(err)
		}
		p = path.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
	}
	if !strings.HasPrefix(p, "/") {
		return "", apperr.Field("path", "use an absolute path, or ~ for the home directory")
	}
	return path.Clean(p), nil
}

// fsErr turns SFTP errors into messages for the panel.
func fsErr(err error) error {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return &apperr.Unprocessable{Msg: "no such file or directory"}
	case errors.Is(err, os.ErrPermission):
		return &apperr.Unprocessable{Msg: "permission denied"}
	case errors.Is(err, os.ErrExist):
		return &apperr.Unprocessable{Msg: "a file with this name already exists"}
	}
	var se *sftp.StatusError
	if errors.As(err, &se) {
		msg := strings.TrimPrefix(se.Error(), "sftp: ")
		if i := strings.Index(msg, "("); i > 0 {
			msg = strings.TrimSpace(msg[:i])
		}
		return &apperr.Unprocessable{Msg: msg}
	}
	return &apperr.Unprocessable{Msg: err.Error()}
}

type fsEntry struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Type     string    `json:"type"` // dir | file | link | other
	LinkDir  bool      `json:"link_dir,omitempty"`
	Size     int64     `json:"size"`
	Mode     string    `json:"mode"`
	Modified time.Time `json:"modified"`
	UID      uint32    `json:"uid"`
	GID      uint32    `json:"gid"`
}

func (s *server) fsLog(c fiber.Ctx, msg string, id int64, args ...any) {
	s.Log.Info(msg, append([]any{"server", id, "ip", ip(c)}, args...)...)
}

func (s *server) fsList(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	fs, err := s.openFS(c.Context(), id)
	if err != nil {
		return err
	}
	defer fs.Close()
	dir, err := fs.resolve(c.Query("path"))
	if err != nil {
		return err
	}
	infos, err := fs.sftp.ReadDir(dir)
	if err != nil {
		return fsErr(err)
	}
	home, _ := fs.sftp.Getwd()
	out := make([]fsEntry, 0, len(infos))
	for _, fi := range infos {
		e := fsEntry{Name: fi.Name(), Path: path.Join(dir, fi.Name()), Size: fi.Size(), Mode: fi.Mode().String(),
			Modified: fi.ModTime().UTC()}
		switch {
		case fi.IsDir():
			e.Type = "dir"
		case fi.Mode()&os.ModeSymlink != 0:
			e.Type = "link"
			if st, err := fs.sftp.Stat(e.Path); err == nil && st.IsDir() {
				e.LinkDir = true
			}
		case fi.Mode().IsRegular():
			e.Type = "file"
		default:
			e.Type = "other"
		}
		if st, ok := fi.Sys().(*sftp.FileStat); ok {
			e.UID, e.GID = st.UID, st.GID
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		di := out[i].Type == "dir" || out[i].LinkDir
		dj := out[j].Type == "dir" || out[j].LinkDir
		if di != dj {
			return di
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return c.JSON(fiber.Map{"path": dir, "home": home, "entries": out})
}

func (s *server) fsDownload(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	// The connection outlives the handler: it is closed when the response
	// body has been sent (or the client went away).
	fs, err := s.openFS(context.Background(), id)
	if err != nil {
		return err
	}
	p, err := fs.resolve(c.Query("path"))
	if err != nil {
		_ = fs.Close()
		return err
	}
	st, err := fs.sftp.Stat(p)
	if err != nil {
		_ = fs.Close()
		return fsErr(err)
	}
	if st.IsDir() {
		_ = fs.Close()
		return &apperr.Unprocessable{Msg: "folders cannot be downloaded; download the files inside"}
	}
	f, err := fs.sftp.Open(p)
	if err != nil {
		_ = fs.Close()
		return fsErr(err)
	}
	s.fsLog(c, "file manager download", id, "path", p, "bytes", st.Size())
	return s.streamDownload(c, path.Base(p), st.Size(), f, func() error {
		_ = f.Close()
		return fs.Close()
	})
}

func (s *server) fsUpload(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	limit := int64(s.Config.Server.BodyLimit)
	if cl := c.Request().Header.ContentLength(); cl > 0 && int64(cl) > limit {
		return errBodyTooLarge
	}
	name := strings.TrimSpace(c.Query("name"))
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") || len(name) > 255 {
		return apperr.Field("name", "invalid file name")
	}
	fs, err := s.openFS(c.Context(), id)
	if err != nil {
		return err
	}
	defer fs.Close()
	dir, err := fs.resolve(c.Query("dir"))
	if err != nil {
		return err
	}
	dest := path.Join(dir, name)
	if st, err := fs.sftp.Stat(dest); err == nil {
		if st.IsDir() {
			return &apperr.Unprocessable{Msg: dest + " is a folder"}
		}
		if c.Query("overwrite") != "1" {
			return fiber.NewError(fiber.StatusConflict, name+" already exists in this folder")
		}
	}

	var body io.Reader
	if bs := c.Request().BodyStream(); bs != nil {
		body = bs
	} else {
		body = bytes.NewReader(c.Body())
	}
	timeout := s.Config.Server.ReadTimeout
	dr := &deadlineReader{r: body, max: limit, extend: func() {
		_ = c.RequestCtx().SetReadDeadline(time.Now().Add(timeout))
	}}

	tmp := sftpx.TempName(dest)
	f, err := fs.sftp.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fsErr(err)
	}
	n, err := io.Copy(f, dr)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil || dr.tooBig {
		_ = fs.sftp.Remove(tmp)
		if dr.tooBig {
			return errBodyTooLarge
		}
		return fsErr(err)
	}
	if err := sftpx.Replace(fs.sftp, tmp, dest, c.Query("overwrite") == "1"); err != nil {
		_ = fs.sftp.Remove(tmp)
		return fsErr(err)
	}
	s.fsLog(c, "file manager upload", id, "path", dest, "bytes", n)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"path": dest, "size": n})
}

type fsPathRequest struct {
	Path string `json:"path"`
	From string `json:"from"`
	To   string `json:"to"`
}

func (s *server) fsMkdir(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var req fsPathRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	fs, err := s.openFS(c.Context(), id)
	if err != nil {
		return err
	}
	defer fs.Close()
	p, err := fs.resolve(req.Path)
	if err != nil {
		return err
	}
	if _, err := fs.sftp.Lstat(p); err == nil {
		return &apperr.Unprocessable{Msg: path.Base(p) + " already exists"}
	}
	if err := fs.sftp.Mkdir(p); err != nil {
		return fsErr(err)
	}
	s.fsLog(c, "file manager create folder", id, "path", p)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"path": p})
}

func (s *server) fsRename(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var req fsPathRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	fs, err := s.openFS(c.Context(), id)
	if err != nil {
		return err
	}
	defer fs.Close()
	from, err := fs.resolve(req.From)
	if err != nil {
		return err
	}
	to, err := fs.resolve(req.To)
	if err != nil {
		return err
	}
	if from == "/" || from == to {
		return apperr.Field("to", "choose a different name")
	}
	if _, err := fs.sftp.Lstat(to); err == nil {
		return &apperr.Unprocessable{Msg: path.Base(to) + " already exists"}
	}
	if err := fs.sftp.Rename(from, to); err != nil {
		return fsErr(err)
	}
	s.fsLog(c, "file manager rename", id, "from", from, "to", to)
	return c.JSON(fiber.Map{"path": to})
}

func (s *server) fsDelete(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var req fsPathRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	fs, err := s.openFS(c.Context(), id)
	if err != nil {
		return err
	}
	defer fs.Close()
	p, err := fs.resolve(req.Path)
	if err != nil {
		return err
	}
	if p == "/" {
		return &apperr.Unprocessable{Msg: "the root folder cannot be deleted"}
	}
	st, err := fs.sftp.Lstat(p)
	if err != nil {
		return fsErr(err)
	}
	if st.IsDir() {
		err = fs.sftp.RemoveAll(p)
	} else {
		err = fs.sftp.Remove(p)
	}
	if err != nil {
		return fsErr(err)
	}
	s.fsLog(c, "file manager delete", id, "path", p, "folder", strconv.FormatBool(st.IsDir()))
	return c.JSON(fiber.Map{"ok": true})
}
