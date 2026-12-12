package api

import (
	"io/fs"
	"mime"
	"path"
	"strings"

	"github.com/gofiber/fiber/v3"
)

const uiNotBuilt = `<!doctype html><meta charset="utf-8"><title>SSHCab</title>
<p style="font-family:sans-serif">The admin panel was not built into this binary. Run <code>make build</code>.</p>`

// uiHandler serves the embedded single-page app. Unknown paths return
// index.html so client-side routes work on reload.
func (s *server) uiHandler() fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Method() != fiber.MethodGet && c.Method() != fiber.MethodHead {
			return fiber.NewError(fiber.StatusMethodNotAllowed, "method not allowed")
		}
		p := strings.TrimPrefix(path.Clean("/"+c.Path()), "/")
		if p != "" && p != "index.html" {
			if data, err := fs.ReadFile(s.UI, p); err == nil {
				ct := mime.TypeByExtension(path.Ext(p))
				if ct == "" {
					ct = "application/octet-stream"
				}
				c.Set(fiber.HeaderContentType, ct)
				if strings.HasPrefix(p, "assets/") {
					// Vite adds content hashes to asset names.
					c.Set(fiber.HeaderCacheControl, "public, max-age=31536000, immutable")
				} else {
					c.Set(fiber.HeaderCacheControl, "public, max-age=3600")
				}
				return c.Send(data)
			}
			if strings.HasPrefix(p, "assets/") {
				return fiber.NewError(fiber.StatusNotFound, "not found")
			}
		}
		index, err := fs.ReadFile(s.UI, "index.html")
		c.Set(fiber.HeaderCacheControl, "no-cache")
		c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
		if err != nil {
			return c.Status(fiber.StatusServiceUnavailable).SendString(uiNotBuilt)
		}
		return c.Send(index)
	}
}
