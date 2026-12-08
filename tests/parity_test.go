package tests

// GO-0 G-0.3 battery: the IDENTICAL assertion set runs against
//   (a) the real Laravel Go app, laravel.New(bootstrap.Options()), and
//   (b) the plain net/http control, app/internal/pixel.NewControlMux().
// Synthetic credentials only (acceptance-gated harness rule): no real
// secrets, in-memory sqlite, no external calls.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"

	"app/bootstrap"
	pixelauth "app/internal/pixel"
)

func baseSecrets(t *testing.T) {
	t.Helper()
	t.Setenv("PIXEL_API_TOKEN", "")
	t.Setenv("PIXEL_SESSION_SECRET", "")
	t.Setenv("DASHBOARD_PASSWORD", "")
	t.Setenv("PIXEL_ALLOW_NO_PASSWORD", "false")
}

func frameworkApp(t *testing.T) http.Handler {
	t.Helper()
	t.Chdir("..") // repo root: .env, sqlite base path
	baseSecrets(t)
	t.Setenv("APP_ENV", "testing")
	t.Setenv("APP_DEBUG", "false")
	t.Setenv("DATABASE_URL", "sqlite::memory:")
	t.Setenv("PIXEL_DATA_DIR", filepath.Join(t.TempDir(), "data")) // org db (GO-1)
	app, err := laravel.New(bootstrap.Options())
	if err != nil {
		t.Fatalf("laravel.New: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app
}

func controlApp(_ *testing.T) http.Handler { return pixelauth.NewControlMux() }

type resp struct {
	status int
	header http.Header
	body   string
}

func do(t *testing.T, h http.Handler, method, path string, headers map[string]string, body any) resp {
	t.Helper()
	var payload io.Reader
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
		payload = strings.NewReader(string(raw))
	}
	req := httptest.NewRequest(method, path, payload)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := rec.Result()
	raw, _ = io.ReadAll(out.Body)
	defer out.Body.Close()
	return resp{status: out.StatusCode, header: out.Header.Clone(), body: string(raw)}
}

// expect asserts status + parsed-JSON equality (parsed, not byte-raw: two
// JSON serializers must agree on the VALUE shape).
func expect(t *testing.T, got resp, wantStatus int, want any) {
	t.Helper()
	if got.status != wantStatus {
		t.Fatalf("status: got %d want %d (body %q)", got.status, wantStatus, got.body)
	}
	var gotBody any
	if err := json.Unmarshal([]byte(got.body), &gotBody); err != nil {
		t.Fatalf("body not JSON: %q", got.body)
	}
	if want != nil && !reflect.DeepEqual(gotBody, want) {
		t.Fatalf("body mismatch:\n got  %#v\n want %#v", gotBody, want)
	}
}

func bearer(h string) map[string]string { return map[string]string{"Authorization": "Bearer " + h} }
func sessionCookie(value string) map[string]string {
	return map[string]string{"Cookie": pixelauth.CookieName + "=" + value}
}

// battery pins census §2/§3 + tests/test_health.py + test_auth.py +
// test_api_config_v1.py behavior for the GO-0 slice.
func battery(t *testing.T, h http.Handler) {
	t.Run("healthz public ok", func(t *testing.T) {
		expect(t, do(t, h, "GET", "/healthz", nil, nil), 200, map[string]any{"status": "ok"})
	})

	t.Run("readyz ready with no-store", func(t *testing.T) {
		got := do(t, h, "GET", "/readyz", nil, nil)
		expect(t, got, 200, map[string]any{"status": "ready"})
		if got.header.Get("Cache-Control") != "no-store" {
			t.Fatalf("cache-control: got %q", got.header.Get("Cache-Control"))
		}
	})

	t.Run("readyz 503 envelope when not ready", func(t *testing.T) {
		pixelauth.SetReady(false)
		t.Cleanup(func() { pixelauth.SetReady(true) })
		expect(t, do(t, h, "GET", "/readyz", nil, nil), 503,
			map[string]any{"error": map[string]any{"code": float64(503), "message": "starting"}})
	})

	t.Run("version public contract", func(t *testing.T) {
		got := do(t, h, "GET", "/api/v1/version", nil, nil)
		var body map[string]any
		if err := json.Unmarshal([]byte(got.body), &body); err != nil {
			t.Fatalf("not JSON: %q", got.body)
		}
		if body["name"] != "pixel-startup" {
			t.Fatalf("name: %v", body["name"])
		}
		v, _ := body["version"].(string)
		if v == "" || v[0] < '0' || v[0] > '9' {
			t.Fatalf("version not digit-led: %v", body["version"])
		}
		if got.status != 200 {
			t.Fatalf("status %d", got.status)
		}
	})

	t.Run("ping unauth 401 envelope", func(t *testing.T) {
		expect(t, do(t, h, "GET", "/api/v1/ping", nil, nil), 401,
			map[string]any{"error": map[string]any{"code": float64(401), "message": "authentication required"}})
	})

	t.Run("ping bearer accept and reject", func(t *testing.T) {
		t.Setenv("PIXEL_API_TOKEN", "tok-test")
		expect(t, do(t, h, "GET", "/api/v1/ping", bearer("tok-test"), nil), 200,
			map[string]any{"pong": true, "auth": "bearer"})
		expect(t, do(t, h, "GET", "/api/v1/ping", bearer("nope"), nil), 401, nil)
		expect(t, do(t, h, "GET", "/api/v1/ping", bearer("admin"), nil), 401, nil)
	})

	t.Run("ping session cookie accept", func(t *testing.T) {
		t.Setenv("PIXEL_SESSION_SECRET", "sectest")
		cookie := pixelauth.CreateSessionCookie("sectest", time.Hour, time.Now())
		expect(t, do(t, h, "GET", "/api/v1/ping", sessionCookie(cookie), nil), 200,
			map[string]any{"pong": true, "auth": "session"})
	})

	t.Run("ping session rejects expired wrong-secret garbage", func(t *testing.T) {
		t.Setenv("PIXEL_SESSION_SECRET", "sectest")
		expired := pixelauth.CreateSessionCookie("sectest", -time.Hour, time.Now())
		expect(t, do(t, h, "GET", "/api/v1/ping", sessionCookie(expired), nil), 401, nil)
		other := pixelauth.CreateSessionCookie("other-secret", time.Hour, time.Now())
		expect(t, do(t, h, "GET", "/api/v1/ping", sessionCookie(other), nil), 401, nil)
		expect(t, do(t, h, "GET", "/api/v1/ping", sessionCookie("garbage"), nil), 401, nil)
	})

	t.Run("authcheck gates on session or token", func(t *testing.T) {
		t.Setenv("PIXEL_API_TOKEN", "tok-test")
		expect(t, do(t, h, "GET", "/api/v1/auth/check", nil, nil), 401, nil)
		expect(t, do(t, h, "GET", "/api/v1/auth/check", bearer("tok-test"), nil), 200,
			map[string]any{"success": true})
	})

	t.Run("authcheck kiosk bypass", func(t *testing.T) {
		t.Setenv("PIXEL_ALLOW_NO_PASSWORD", "true")
		expect(t, do(t, h, "GET", "/api/v1/auth/check", nil, nil), 200,
			map[string]any{"success": true})
	})

	t.Run("logout expires the shared session", func(t *testing.T) {
		got := do(t, h, "POST", "/api/v1/auth/logout", nil, nil)
		expect(t, got, 200, map[string]any{"success": true})
		const want = "pixel_session=; HttpOnly; SameSite=Lax; Path=/; Max-Age=0"
		if gotC := got.header.Get("Set-Cookie"); gotC != want {
			t.Fatalf("set-cookie mismatch:\n got  %q\n want %q", gotC, want)
		}
	})

	t.Run("kiosk login issues a REAL shared session", func(t *testing.T) {
		t.Setenv("PIXEL_SESSION_SECRET", "sectest")
		t.Setenv("DASHBOARD_PASSWORD", "")
		got := do(t, h, "POST", "/api/auth/login", nil, map[string]any{"password": "anything"})
		expect(t, got, 200, map[string]any{"success": true})
		sc := got.header.Get("Set-Cookie")
		value, ok := strings.CutPrefix(sc, "pixel_session=")
		if !ok {
			t.Fatalf("no pixel_session cookie: %q", sc)
		}
		if !strings.HasPrefix(value, "v1.") {
			t.Fatalf("not a real v1 session: %q", value)
		}
		// the same cookie must satisfy strict require_auth surfaces (ping)
		expect(t, do(t, h, "GET", "/api/v1/ping", sessionCookie(value), nil), 200,
			map[string]any{"pong": true, "auth": "session"})
	})

	t.Run("kiosk login without secret succeeds but issues nothing", func(t *testing.T) {
		got := do(t, h, "POST", "/api/auth/login", nil, map[string]any{"password": "anything"})
		expect(t, got, 200, map[string]any{"success": true})
		if sc := got.header.Get("Set-Cookie"); sc != "" {
			t.Fatalf("no secret: cookie must not be issued, got %q", sc)
		}
	})

	t.Run("password login roundtrip, wrong password, no secret 503", func(t *testing.T) {
		pixelauth.DefaultLoginGuard.Reset() // per-subtest clean slate (guard is shared across stacks)
		t.Setenv("PIXEL_SESSION_SECRET", "sectest")
		t.Setenv("DASHBOARD_PASSWORD", "sekrit")
		expect(t, do(t, h, "POST", "/api/auth/login", nil, map[string]any{"password": "nope"}), 401,
			map[string]any{"success": false})
		got := do(t, h, "POST", "/api/auth/login", nil, map[string]any{"password": "sekrit"})
		expect(t, got, 200, map[string]any{"success": true})
		if value, ok := strings.CutPrefix(got.header.Get("Set-Cookie"), "pixel_session="); ok &&
			strings.HasPrefix(value, "v1.") {
			expect(t, do(t, h, "GET", "/api/v1/ping", sessionCookie(value), nil), 200,
				map[string]any{"pong": true, "auth": "session"})
		} else {
			t.Fatalf("no real cookie on correct password: %q", got.header.Get("Set-Cookie"))
		}
		t.Setenv("PIXEL_SESSION_SECRET", "")
		expect(t, do(t, h, "POST", "/api/auth/login", nil, map[string]any{"password": "sekrit"}), 503,
			map[string]any{"success": false, "error": "session secret not configured"})
	})

	t.Run("fail closed when secrets unset", func(t *testing.T) {
		baseSecrets(t)
		cookie := pixelauth.CreateSessionCookie("sectest", time.Hour, time.Now())
		expect(t, do(t, h, "GET", "/api/v1/ping", sessionCookie(cookie), nil), 401, nil)
		expect(t, do(t, h, "GET", "/api/v1/ping", bearer("anything"), nil), 401, nil)
	})

	t.Run("favicon 404 envelope", func(t *testing.T) {
		expect(t, do(t, h, "GET", "/favicon.ico", nil, nil), 404,
			map[string]any{"error": map[string]any{"code": float64(404), "message": "not found"}})
	})

	t.Run("unknown path 404 envelope", func(t *testing.T) {
		expect(t, do(t, h, "GET", "/api/v1/definitely-not-here", nil, nil), 404,
			map[string]any{"error": map[string]any{"code": float64(404), "message": "not found"}})
	})
}

func TestParityBatteryFrameworkApp(t *testing.T) {
	battery(t, frameworkApp(t))
}

func TestParityBatteryControl(t *testing.T) {
	battery(t, controlApp(t))
}

// TestCrossLanguageCookie runs the v1.8.x python implementation against the
// Go output (skips when uv or the v1 checkout are unavailable).
func TestCrossLanguageCookie(t *testing.T) {
	uv, err := exec.LookPath("uv")
	if err != nil {
		uv = "/opt/homebrew/bin/uv"
		if _, statErr := os.Stat(uv); statErr != nil {
			t.Skip("uv not available")
		}
	}
	if out, err := exec.Command(uv, "run", "python", "-c", "print('ok')").Output(); err != nil ||
		strings.TrimSpace(string(out)) != "ok" {
		t.Skipf("python toolchain unavailable: %v", err)
	}

	env := filteredEnv()
	cwd, err := os.Getwd()
	if err != nil {
		t.Skipf("no cwd: %v", err)
	}
	v1repo := filepath.Join(filepath.Dir(filepath.Dir(cwd)), "pixel-startup")
	if _, statErr := os.Stat(filepath.Join(v1repo, "src", "pixel_startup", "security", "auth.py")); statErr != nil {
		t.Skip("v1 checkout not found")
	}

	script := `import sys
from pixel_startup.security.auth import verify_session_cookie
ok = verify_session_cookie(sys.argv[2], sys.argv[1], now_ms=int(sys.argv[3]))
print("OK" if ok else "REJECT")`

	check := func(cookie string, nowMS int64, want string) {
		t.Helper()
		cmd := exec.Command(uv, "run", "python", "-c", script, cookie, goldenSecret,
			strconv.FormatInt(nowMS, 10))
		cmd.Env = env
		cmd.Dir = v1repo
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("python verify run: %v (%s)", err, string(out))
		}
		if got := strings.TrimSpace(string(out)); got != want {
			t.Fatalf("python verify: got %q want %q", got, want)
		}
	}

	goCookie := pixelauth.CreateSessionCookie(goldenSecret, time.Hour, time.UnixMilli(goldenNowMS))
	check(goCookie, goldenNowMS, "OK")                                       // Go-issued must verify in python
	check(goCookie, goldenNowMS+int64(time.Hour.Milliseconds())+1, "REJECT") // and expire there
	check(goldenLegacy, 1_600_003_600_000, "OK")                             // python-crafted legacy verifies there
}

// filteredEnv strips PYTHONPATH (harness shells inject the 3.14 venv).
func filteredEnv() []string {
	env := os.Environ()
	out := env[:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PYTHONPATH=") {
			out = append(out, kv)
		}
	}
	return out
}
