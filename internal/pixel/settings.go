package pixel

import (
	"crypto/subtle"
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
)

// AppName and AppVersion pin the v1 /api/v1/version contract
// ({"name":"pixel-startup","version":<digit-led>}).
// AppName pins the v1 /api/v1/version name.
const AppName = "pixel-startup"

// AppVersion is the default build version; the linker or main() can override
// it via SetAppVersion. It is a var so that -X main.Version + a setter can
// inject a release tag at build time.
var AppVersion = "0.0.0+local"

// SetAppVersion overrides the build-time version value.
func SetAppVersion(v string) {
	AppVersion = v
}

// Settings is the env-backed parity slice of v1 Settings (config.py). v1
// reads boot-time state; the slice reads per-request env (behaviorally
// identical for the pinned cases; noted in the GO-0 ledger).
type Settings struct {
	APIToken          string // PIXEL_API_TOKEN
	SessionSecret     string // PIXEL_SESSION_SECRET
	DashboardPassword string // DASHBOARD_PASSWORD
	AllowNoPassword   bool   // PIXEL_ALLOW_NO_PASSWORD
}

func LoadSettings() Settings {
	return Settings{
		APIToken:          os.Getenv("PIXEL_API_TOKEN"),
		SessionSecret:     os.Getenv("PIXEL_SESSION_SECRET"),
		DashboardPassword: os.Getenv("DASHBOARD_PASSWORD"),
		AllowNoPassword:   envBool("PIXEL_ALLOW_NO_PASSWORD"),
	}
}

func envBool(key string) bool {
	switch strings.ToLower(os.Getenv(key)) {
	case "true", "1":
		return true
	}
	return false
}

func (s Settings) HasToken() bool  { return s.APIToken != "" }
func (s Settings) HasSecret() bool { return s.SessionSecret != "" }

func constantTimeEquals(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// RequireAuth (v1 require_auth): bearer if valid, else session cookie,
// else fail (caller renders the 401 envelope). Empty env values are
// fail-closed exactly like v1's unset secrets.
func (s Settings) RequireAuth(bearerToken, cookieValue string) (string, bool) {
	if bearerToken != "" && s.HasToken() && constantTimeEquals(bearerToken, s.APIToken) {
		return "bearer", true
	}
	if cookieValue != "" && s.HasSecret() && VerifySessionCookie(s.SessionSecret, cookieValue, Now()) {
		return "session", true
	}
	return "", false
}

// OfficeWriteAuth (v1 office_write_auth): kiosk bypass first, strict second.
func (s Settings) OfficeWriteAuth(bearerToken, cookieValue string) (string, bool) {
	if s.AllowNoPassword {
		return "kiosk", true
	}
	return s.RequireAuth(bearerToken, cookieValue)
}

// ErrorEnvelope is v1 build_error: {"error":{"code","message"}} (+"detail"
// omitted; the slice pins none of the 422 details).
func ErrorEnvelope(status int, message string) map[string]any {
	return map[string]any{"error": map[string]any{"code": status, "message": message}}
}

// MarshalEnvelope renders the envelope bytes for the stdlib control
// (no trailing newline — parity with v1 JSONResponse).
func MarshalEnvelope(status int, message string) []byte {
	b, err := json.Marshal(ErrorEnvelope(status, message))
	if err != nil {
		panic(err) // unreachable for map[string]any of scalars
	}
	return b
}

// Ready mirrors v1 app.state.ready. The slice boots ready (the v1 lifespan
// sets it true after successful boot; the toggle exists for the 503 pin and
// for the later GH integration to drive).
var readyFlag atomic.Bool

func init() { readyFlag.Store(true) }

func SetReady(v bool) { readyFlag.Store(v) }
func Ready() bool     { return readyFlag.Load() }
