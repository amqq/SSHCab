package api

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/auth"
	"github.com/amqq/SSHCab/internal/config"
	"github.com/amqq/SSHCab/internal/textutil"
	"github.com/amqq/SSHCab/internal/version"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type meResponse struct {
	Authenticated bool       `json:"authenticated"`
	Username      string     `json:"username,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	Version       string     `json:"version"`
}

func (s *server) login(c fiber.Ctx) error {
	var req loginRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	a := s.Config.Auth
	if !auth.CheckCredentials(req.Username, req.Password, a.Username, a.Password) {
		s.Log.Warn("failed login", "ip", ip(c), "username", textutil.Cut(req.Username, 64))
		return fiber.NewError(fiber.StatusUnauthorized, "invalid username or password")
	}
	s.Limiter.Reset(auth.LimitKey(ip(c)))
	lifetime := s.Settings.Get().SessionLifetime.D()
	token, sess := s.Sessions.Create(a.Username, ip(c), lifetime)
	c.Cookie(&fiber.Cookie{
		Name:     a.Session.CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(lifetime.Seconds()),
		Expires:  sess.ExpiresAt,
		HTTPOnly: true,
		Secure:   s.secureCookie(c),
		SameSite: fiber.CookieSameSiteStrictMode,
	})
	s.Log.Info("admin logged in", "ip", ip(c))
	s.Telegram.LoginSucceeded(ip(c))
	return c.JSON(meResponse{Authenticated: true, Username: sess.Username, ExpiresAt: &sess.ExpiresAt, Version: version.Version})
}

func (s *server) logout(c fiber.Ctx) error {
	s.Sessions.Delete(c.Cookies(s.Config.Auth.Session.CookieName))
	s.clearSessionCookie(c)
	return c.JSON(fiber.Map{"ok": true})
}

// me reports the login state. It always returns 200 so that loading the
// login page never counts as a failed request.
func (s *server) me(c fiber.Ctx) error {
	sess, ok := s.Sessions.Get(c.Cookies(s.Config.Auth.Session.CookieName))
	if !ok {
		return c.JSON(meResponse{Version: version.Version})
	}
	return c.JSON(meResponse{Authenticated: true, Username: sess.Username, ExpiresAt: &sess.ExpiresAt, Version: version.Version})
}

func (s *server) clearSessionCookie(c fiber.Ctx) {
	c.Cookie(&fiber.Cookie{
		Name:     s.Config.Auth.Session.CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HTTPOnly: true,
		Secure:   s.secureCookie(c),
		SameSite: fiber.CookieSameSiteStrictMode,
	})
}

// secureCookie applies auth.session.secure_cookie.
func (s *server) secureCookie(c fiber.Ctx) bool {
	switch s.Config.Auth.Session.SecureCookie {
	case config.SecureAlways:
		return true
	case config.SecureNever:
		return false
	}
	if s.Config.Server.TLS.Enabled() {
		return true
	}
	ph := s.Config.CDN.ProtoHeader
	if ph != "" && s.ClientIP.IsTrustedPeer(c.RequestCtx().RemoteIP().String()) {
		return strings.EqualFold(strings.TrimSpace(c.Get(ph)), "https")
	}
	return false
}
