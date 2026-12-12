// Streaming request and response bodies: uploads and downloads of any size
// without holding them in memory.

package api

import (
	"fmt"
	"io"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
)

// deadlineReader extends the connection read deadline while a large upload
// streams in; server.read_timeout then limits idle time, not total time.
type deadlineReader struct {
	r       io.Reader
	extend  func()
	n, max  int64
	tooBig  bool
	lastExt time.Time
}

func (d *deadlineReader) Read(p []byte) (int, error) {
	if time.Since(d.lastExt) > time.Second {
		d.extend()
		d.lastExt = time.Now()
	}
	n, err := d.r.Read(p)
	d.n += int64(n)
	if d.n > d.max {
		d.tooBig = true
		return n, errBodyTooLarge
	}
	return n, err
}

var errBodyTooLarge = fiber.NewError(fiber.StatusRequestEntityTooLarge, "the file is larger than server.body_limit")

// contentDisposition builds an attachment header that is safe for any name.
func contentDisposition(name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, url.PathEscape(name))
}

// writeDeadlineReader keeps extending the connection's write deadline while
// a large download streams, so server.write_timeout limits stalls, not the
// total transfer time.
type writeDeadlineReader struct {
	r       io.Reader
	closer  func() error
	extend  func()
	lastExt time.Time
}

func (w *writeDeadlineReader) Read(p []byte) (int, error) {
	if time.Since(w.lastExt) > time.Second {
		w.extend()
		w.lastExt = time.Now()
	}
	return w.r.Read(p)
}

// Close is called by fasthttp when the response body has been sent.
func (w *writeDeadlineReader) Close() error { return w.closer() }

func (s *server) streamDownload(c fiber.Ctx, name string, size int64, r io.Reader, closer func() error) error {
	timeout := s.Config.Server.WriteTimeout
	c.Set(fiber.HeaderContentType, "application/octet-stream")
	c.Set(fiber.HeaderContentDisposition, contentDisposition(name))
	c.Set(fiber.HeaderCacheControl, "no-store")
	// Fiber recycles c after the handler returns, but the fasthttp context
	// stays valid until the streamed body has been written.
	rctx := c.RequestCtx()
	_ = rctx.SetWriteDeadline(time.Now().Add(timeout))
	return c.SendStream(&writeDeadlineReader{r: r, closer: closer, extend: func() {
		_ = rctx.SetWriteDeadline(time.Now().Add(timeout))
	}}, streamLength(size))
}

// streamLength converts a file size for SendStream: -1 (unknown length,
// chunked) when it does not fit in an int, so 32-bit builds never send a
// wrong Content-Length.
func streamLength(size int64) int {
	if size < 0 || uint64(size) > math.MaxInt {
		return -1
	}
	return int(size)
}
