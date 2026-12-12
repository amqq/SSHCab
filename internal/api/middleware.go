// Middleware: client IP, security headers, failed-request blocking,
// authentication, CSRF and the restore gate.

package api

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/auth"
	"github.com/amqq/SSHCab/internal/store"
)

func (s *server) clientIPMiddleware(c fiber.Ctx) error {
	peer := c.RequestCtx().RemoteIP().String()
	c.Locals(localIP, s.ClientIP.Resolve(peer, func(h string) string {
		// A header sent several times is read as one comma-separated list,
		// so a client cannot hide its own X-Forwarded-For line in front of
		// the one the proxy appended.
		var vals []string
		for _, v := range c.Request().Header.PeekAll(h) {
			vals = append(vals, string(v))
		}
		return strings.Join(vals, ",")
	}))
	return c.Next()
}

func ip(c fiber.Ctx) string {
	v, _ := c.Locals(localIP).(string)
	return v
}

func securityHeaders(c fiber.Ctx) error {
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("X-Frame-Options", "DENY")
	c.Set("Referrer-Policy", "same-origin")
	c.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
		"img-src 'self' data:; font-src 'self' data:; connect-src 'self'; object-src 'none'; "+
		"base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	return c.Next()
}

// rateLimit rejects blocked IPs and counts failed requests: failed logins
// (401 from /auth/login), rejected API tokens and every 403. Requests that are simply missing a
// valid session get 401 but are not counted, so an expired session in an
// open tab cannot lock the admin out.
func (s *server) rateLimit(c fiber.Ctx) error {
	clientIP := auth.LimitKey(ip(c))
	if blocked, left := s.Limiter.Blocked(clientIP); blocked {
		c.Set("Retry-After", strconv.Itoa(int(left.Seconds())+1))
		return writeError(c, fiber.StatusTooManyRequests, "too many failed requests; try again later", nil)
	}
	err := c.Next()
	status := c.Response().StatusCode()
	isLogin := c.Method() == fiber.MethodPost && strings.HasSuffix(c.Path(), "/auth/login")
	badToken := c.Get(fiber.HeaderAuthorization) != "" && status == fiber.StatusUnauthorized
	noCount, _ := c.Locals(localNoFailCount).(bool)
	if !noCount && (status == fiber.StatusForbidden || badToken || (isLogin && status == fiber.StatusUnauthorized)) {
		cur := s.Settings.Get()
		if s.Limiter.Fail(clientIP, auth.Limits{
			MaxFailures: cur.FailedRequestsLimit,
			Window:      cur.FailedRequestsWindow.D(),
			Block:       cur.BlockDuration.D(),
		}) {
			s.Log.Warn("client blocked after repeated failed requests", "ip", clientIP)
			s.Telegram.ClientBlocked(clientIP)
		}
	}
	return err
}

func (s *server) requireSession(c fiber.Ctx) error {
	if h := c.Get(fiber.HeaderAuthorization); h != "" {
		// API token. Failed attempts count toward the request blocking.
		plain, ok := strings.CutPrefix(h, "Bearer ")
		if !ok {
			return fiber.NewError(fiber.StatusUnauthorized, "use \"Authorization: Bearer <token>\"")
		}
		tok, ok := s.Tokens.Check(c.Context(), strings.TrimSpace(plain), ip(c))
		if !ok {
			return fiber.NewError(fiber.StatusUnauthorized, "invalid or expired API token")
		}
		c.Locals(localToken, tok)
		return c.Next()
	}
	token := c.Cookies(s.Config.Auth.Session.CookieName)
	_, ok := s.Sessions.Get(token)
	if !ok {
		if token != "" {
			s.clearSessionCookie(c)
		}
		return fiber.NewError(fiber.StatusUnauthorized, "not logged in")
	}
	return c.Next()
}

func viaToken(c fiber.Ctx) bool {
	_, ok := c.Locals(localToken).(store.APIToken)
	return ok
}

// panelOnly rejects requests authenticated with an API token.
func (s *server) panelOnly(c fiber.Ctx) error {
	if viaToken(c) {
		c.Locals(localNoFailCount, true)
		return fiber.NewError(fiber.StatusForbidden, auth.ErrTokenSession.Error())
	}
	return c.Next()
}

// restoreGate refuses changes while a backup is being restored: the
// restored database replaces everything written until the restart.
func (s *server) restoreGate(c fiber.Ctx) error {
	switch c.Method() {
	case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
		return c.Next()
	}
	if s.Backups != nil && s.Backups.Restoring() {
		c.Set("Retry-After", "10")
		return fiber.NewError(fiber.StatusServiceUnavailable, "a backup is being restored; SSHCab restarts shortly")
	}
	return c.Next()
}

// csrfCheck requires the custom header on state-changing requests and
// rejects requests whose Origin does not match the Host.
func (s *server) csrfCheck(c fiber.Ctx) error {
	switch c.Method() {
	case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
		return c.Next()
	}
	if viaToken(c) {
		return c.Next() // a bearer token is not sent by browsers on their own: no CSRF
	}
	// These rejections are not counted as failed requests: any web page can
	// make the admin's browser send them, and that must not block the admin.
	if c.Get(csrfHeader) != csrfValue {
		c.Locals(localNoFailCount, true)
		return fiber.NewError(fiber.StatusForbidden, "missing "+csrfHeader+" header")
	}
	if origin := c.Get("Origin"); origin != "" && !sameOrigin(c, origin) {
		c.Locals(localNoFailCount, true)
		return fiber.NewError(fiber.StatusForbidden, "cross-origin request rejected")
	}
	return c.Next()
}

// sameOrigin reports whether origin (scheme://host[:port]) names the host
// the request was sent to.
func sameOrigin(c fiber.Ctx, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return strings.EqualFold(u.Host, string(c.Request().Host()))
}
