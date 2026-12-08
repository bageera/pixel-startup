// Package pixel wires the GO-0 parity slice into go.laravel.com/web handlers
// (routes/api.go registers them). Auth/envelope primitives live in
// app/internal/pixel, shared with cmd/control.
package pixel

import (
	"strconv"

	web "go.laravel.com/web"

	pixelauth "app/internal/pixel"
)

func Healthz(_ *web.Request) *web.Response {
	return web.JSON(map[string]any{"status": "ok"})
}

func Readyz(_ *web.Request) *web.Response {
	if !pixelauth.Ready() {
		return web.JSON(pixelauth.ErrorEnvelope(503, "starting")).WithStatus(503)
	}
	return web.JSON(map[string]any{"status": "ready"}).WithHeader("Cache-Control", "no-store")
}

func Version(_ *web.Request) *web.Response {
	return web.JSON(map[string]any{"name": pixelauth.AppName, "version": pixelauth.AppVersion})
}

func Ping(r *web.Request) *web.Response {
	if method, ok := pixelauth.LoadSettings().RequireAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); ok {
		return web.JSON(map[string]any{"pong": true, "auth": method})
	}
	return web.JSON(pixelauth.ErrorEnvelope(401, "authentication required")).WithStatus(401)
}

func AuthCheck(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); ok {
		return web.JSON(map[string]any{"success": true})
	}
	return web.JSON(pixelauth.ErrorEnvelope(401, "authentication required")).WithStatus(401)
}

// authLogoutSetCookie is the byte-exact v1 logout cookie (auth.py _cookie).
const authLogoutSetCookie = "pixel_session=; HttpOnly; SameSite=Lax; Path=/; Max-Age=0"

func AuthLogout(_ *web.Request) *web.Response {
	return web.JSON(map[string]any{"success": true}).WithHeader("Set-Cookie", authLogoutSetCookie)
}

// sessionSetCookie is the byte-exact v1 _cookie(value, max_age).
func sessionSetCookie(value string, maxAge int) string {
	return pixelauth.CookieName + "=" + value + "; HttpOnly; SameSite=Lax; Path=/; Max-Age=" + strconv.Itoa(maxAge)
}

// NotFound serves the v1 favicon pin (main.py:629): node PUBLIC_FILES maps
// favicon.ico to null -> 404 with the standard envelope.
func NotFound(_ *web.Request) *web.Response {
	return web.JSON(pixelauth.ErrorEnvelope(404, "not found")).WithStatus(404)
}

func AuthLogin(r *web.Request) *web.Response {
	s := pixelauth.LoadSettings()
	var body struct {
		Password string `json:"password"`
	}
	_ = r.JSONInto(&body)          // malformed/absent body behaves like {} at parity
	if s.DashboardPassword == "" { // kiosk: one process, one secret, one cookie
		if s.HasSecret() {
			value := pixelauth.CreateSessionCookie(s.SessionSecret, pixelauth.SessionTTL, pixelauth.Now())
			return web.JSON(map[string]any{"success": true}).
				WithHeader("Set-Cookie", sessionSetCookie(value, int(pixelauth.SessionTTL.Seconds())))
		}
		return web.JSON(map[string]any{"success": true}) // no secret => nothing to sign (v1 parity)
	}
	clientIP := pixelauth.ClientHost(r.RemoteAddr)
	if pixelauth.DefaultLoginGuard.Limited(clientIP, pixelauth.Now()) {
		// 5-strike window locks even a good password (test_office_compat.py:100)
		return web.JSON(map[string]any{"success": false, "error": "too many attempts, retry later"}).WithStatus(429)
	}
	if body.Password != "" && s.HasSecret() && body.Password == s.DashboardPassword {
		pixelauth.DefaultLoginGuard.Clear(clientIP) // success pops the counter (before the secret check, v1 order)
		value := pixelauth.CreateSessionCookie(s.SessionSecret, pixelauth.SessionTTL, pixelauth.Now())
		return web.JSON(map[string]any{"success": true}).
			WithHeader("Set-Cookie", sessionSetCookie(value, int(pixelauth.SessionTTL.Seconds())))
	}
	if body.Password != "" && !s.HasSecret() {
		// fail closed: no secret => a cookie could never verify later
		return web.JSON(map[string]any{"success": false, "error": "session secret not configured"}).WithStatus(503)
	}
	pixelauth.DefaultLoginGuard.RegisterFailure(clientIP, pixelauth.Now())
	return web.JSON(map[string]any{"success": false}).WithStatus(401)
}
