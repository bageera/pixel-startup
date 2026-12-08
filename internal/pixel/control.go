package pixel

// NewControlMux serves the parity slice through the Go standard library
// only (cmd/control uses it; tests drive it directly). Same primitives as
// the framework handlers — app/internal/pixel is the single parity source.

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

func writeJSON(w http.ResponseWriter, status int, payload map[string]any, setCookie string) {
	w.Header().Set("Content-Type", "application/json")
	if setCookie != "" {
		w.Header().Set("Set-Cookie", setCookie)
	}
	w.WriteHeader(status)
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = w.Write(b)
}

func writeEnvelope(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, ErrorEnvelope(status, message), "")
}

func SetCookieHeader(value string, maxAge int) string {
	return CookieName + "=" + value + "; HttpOnly; SameSite=Lax; Path=/; Max-Age=" + strconv.Itoa(maxAge)
}

func LogoutSetCookie() string { return "pixel_session=; HttpOnly; SameSite=Lax; Path=/; Max-Age=0" }

func bearerOrCookie(r *http.Request) (string, string) {
	authz := r.Header.Get("Authorization")
	token := strings.TrimPrefix(authz, "Bearer ")
	if token == authz {
		token = ""
	}
	var cookie string
	if c, err := r.Cookie(CookieName); err == nil {
		cookie = c.Value
	}
	return token, cookie
}

func controlHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"status": "ok"}, "")
}

func controlReadyz(w http.ResponseWriter, _ *http.Request) {
	if !Ready() {
		writeEnvelope(w, 503, "starting")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"status": "ready"}, "")
}

func controlVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"name": AppName, "version": AppVersion}, "")
}

func controlPing(w http.ResponseWriter, r *http.Request) {
	token, cookie := bearerOrCookie(r)
	if method, ok := LoadSettings().RequireAuth(token, cookie); ok {
		writeJSON(w, 200, map[string]any{"pong": true, "auth": method}, "")
		return
	}
	writeEnvelope(w, 401, "authentication required")
}

func controlAuthCheck(w http.ResponseWriter, r *http.Request) {
	token, cookie := bearerOrCookie(r)
	if _, ok := LoadSettings().OfficeWriteAuth(token, cookie); ok {
		writeJSON(w, 200, map[string]any{"success": true}, "")
		return
	}
	writeEnvelope(w, 401, "authentication required")
}

func controlAuthLogout(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"success": true}, LogoutSetCookie())
}

func controlAuthLogin(w http.ResponseWriter, r *http.Request) {
	s := LoadSettings()
	var body struct {
		Password string `json:"password"`
	}
	if r.Header.Get("Content-Type") == "application/json" {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	if s.DashboardPassword == "" { // kiosk
		if s.HasSecret() {
			value := CreateSessionCookie(s.SessionSecret, SessionTTL, Now())
			writeJSON(w, 200, map[string]any{"success": true}, SetCookieHeader(value, int(SessionTTL.Seconds())))
			return
		}
		writeJSON(w, 200, map[string]any{"success": true}, "")
		return
	}
	clientIP := ClientHost(r.RemoteAddr)
	if DefaultLoginGuard.Limited(clientIP, Now()) {
		writeJSON(w, 429, map[string]any{"success": false, "error": "too many attempts, retry later"}, "")
		return
	}
	if body.Password != "" && s.HasSecret() && body.Password == s.DashboardPassword {
		DefaultLoginGuard.Clear(clientIP)
		value := CreateSessionCookie(s.SessionSecret, SessionTTL, Now())
		writeJSON(w, 200, map[string]any{"success": true}, SetCookieHeader(value, int(SessionTTL.Seconds())))
		return
	}
	if body.Password != "" && !s.HasSecret() {
		writeJSON(w, 503, map[string]any{"success": false, "error": "session secret not configured"}, "")
		return
	}
	DefaultLoginGuard.RegisterFailure(clientIP, Now())
	writeJSON(w, 401, map[string]any{"success": false}, "")
}

func controlNotFound(w http.ResponseWriter, _ *http.Request) {
	writeEnvelope(w, 404, "not found")
}

// NewControlMux returns the stdlib mux for the parity slice. Unmatched paths
// (favicon, unknown) fall to the "/" catch writing the v1 404 envelope.
func NewControlMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", controlHealthz)
	mux.HandleFunc("GET /readyz", controlReadyz)
	mux.HandleFunc("GET /api/v1/version", controlVersion)
	mux.HandleFunc("GET /api/v1/ping", controlPing)
	mux.HandleFunc("GET /api/v1/auth/check", controlAuthCheck)
	mux.HandleFunc("POST /api/v1/auth/logout", controlAuthLogout)
	mux.HandleFunc("POST /api/auth/login", controlAuthLogin)
	mux.HandleFunc("GET /", controlNotFound)
	return mux
}
