package tests

// R7 (docs/GO-8.md): the OpenClaw adapter rides the boot registry — env
// wiring, real GO-8 R4 adapter flow, and the byte-stable offline refusal.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"app/internal/pixel/capexec"
	"app/internal/pixel/office"
)

// TestOpenClawBootRefusal: absent gateway URL keeps the byte-stable refusal
// (B1 lives at the bootstrap/delegation layer; this layer reflects adapter
// config — openclaw.py:51).
func TestOpenClawBootRefusal(t *testing.T) {
	old, had := os.LookupEnv("OPENCLAW_GATEWAY_URL")
	_ = os.Unsetenv("OPENCLAW_GATEWAY_URL")
	_ = os.Unsetenv("OPENCLAW_GATEWAY_TOKEN")
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("OPENCLAW_GATEWAY_URL", old)
		}
	})
	reg := capexec.HonestBootRegistry()
	p, ok := reg.Get("openclaw_gateway")
	if !ok || p.Handler == nil {
		t.Fatal("openclaw_gateway provider not registered")
	}
	resp := p.Handler.Invoke("gateway.health", nil)
	if resp["supported"] != false ||
		resp["reason"] != "gateway offline (OPENCLAW_GATEWAY_URL unset)" {
		t.Fatalf("offline refusal: %v", resp)
	}
}

// TestOpenClawBootLiveLeg: URL set → the real adapter serves the documented
// OpenAI-compatible surface (probe + single-turn execution + result cache).
func TestOpenClawBootLiveLeg(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/models" && r.Method == http.MethodGet:
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"},{"id":"m2"}]}`))
		case r.URL.Path == "/v1/chat/completions" && r.Method == http.MethodPost:
			if r.Header.Get("Authorization") != "Bearer gw-tok" {
				w.WriteHeader(401)
				return
			}
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"model":"m1","choices":[{"message":{"content":"done"}}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer gw.Close()
	t.Setenv("OPENCLAW_GATEWAY_URL", gw.URL)
	t.Setenv("OPENCLAW_GATEWAY_TOKEN", "gw-tok")

	reg := capexec.HonestBootRegistry()
	p, _ := reg.Get("openclaw_gateway")

	health := p.Handler.Invoke("gateway.health", nil)
	if health["supported"] != true || health["kind"] != "health" {
		t.Fatalf("health envelope: %v", health)
	}
	result, _ := health["result"].(map[string]any)
	if result["online"] != true || len(asAnyListLen(result["models"])) != 2 {
		t.Fatalf("health result: %v", result)
	}

	submit := p.Handler.Invoke("task.submit",
		map[string]any{"task_id": "t1", "objective": "do a thing"})
	if submit["supported"] != true || submit["kind"] != "execution" {
		t.Fatalf("submit envelope: %v", submit)
	}
	out, _ := submit["result"].(map[string]any)
	if out["state"] != "completed" || out["output"] != "done" || out["model"] != "m1" {
		t.Fatalf("submit result: %v", out)
	}
	res := p.Handler.Invoke("task.result", map[string]any{"task_id": "t1"})
	if res["kind"] != "execution_result" {
		t.Fatalf("task.result: %v", res)
	}
	if refused := p.Handler.Invoke("task.cancel", nil); refused["supported"] != false ||
		!strings.Contains(asString(refused["reason"]), "WebSocket RPC surface") {
		t.Fatalf("ws-only refusal: %v", refused)
	}
	if unknown := p.Handler.Invoke("made.up", nil); unknown["reason"] != "unknown operation" {
		t.Fatalf("unknown op: %v", unknown)
	}
}

// TestOpenClawBootOfflineConfigured: URL set but the gateway is dead — the
// adapter leg stays honest (R4 error strings), never the stub's reason.
func TestOpenClawBootOfflineConfigured(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	dead.Close() // listener closed: connections refused
	t.Setenv("OPENCLAW_GATEWAY_URL", dead.URL)
	reg := capexec.HonestBootRegistry()
	p, _ := reg.Get("openclaw_gateway")
	resp := p.Handler.Invoke("task.submit",
		map[string]any{"task_id": "t1", "objective": "x"})
	if resp["supported"] != false || resp["reason"] != "gateway offline" {
		t.Fatalf("offline-configured: %v", resp)
	}
}

// TestOpenClawGoldenPython: the health row is field-by-field compared to the
// live v1 registration + health-loop projection (uv run from the v1 repo —
// TestOfficeGoldenPython pattern).
func TestOpenClawGoldenPython(t *testing.T) {
	uv := pythonToolchain(t)
	script := `import json, sys
sys.path.insert(0, "src")
from pixel_startup.main import Container, Settings, _register_openclaw
container = Container()
settings = Settings()
_register_openclaw(container, settings)
reg = next(r for r in container.registry.all() if r.provider_id == "openclaw_gateway")
state = reg.state.value
observed = None
try:
    observed = reg.handler.probe()  # the adapter has no probe(): health.py:48-50 -> honest None
except Exception:
    observed = None
print(json.dumps({"id": reg.provider_id, "category": reg.category.value,
    "state": state, "configured": reg.endpoint is not None,
    "connected": state in ("qualified", "active"), "observed": observed}))`

	repo, err := filepath.Abs(filepath.Join("..", "..", "pixel-startup"))
	if err != nil {
		t.Skipf("v1 repo path: %v", err)
	}
	cmd := exec.Command(uv, "run", "python", "-c", script)
	cmd.Dir = repo
	combined, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("python golden failed: %v (%s)", err, string(combined))
	}
	lines := strings.Split(strings.TrimSpace(string(combined)), "\n")
	var want map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &want); err != nil {
		t.Fatalf("unparseable: %v (%.200s)", err, combined)
	}

	old, had := os.LookupEnv("OPENCLAW_GATEWAY_URL")
	_ = os.Unsetenv("OPENCLAW_GATEWAY_URL")
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("OPENCLAW_GATEWAY_URL", old)
		}
	})
	body := office.BootRegistry(nil).ServicesBody(map[string]map[string]any{})
	var got map[string]any
	for _, s := range body["services"].([]any) {
		if row, _ := s.(map[string]any); row["id"] == "openclaw_gateway" {
			got = row
		}
	}
	if got == nil {
		t.Fatal("openclaw row missing from the boot registry")
	}
	for _, k := range []string{"id", "category", "state", "configured", "connected", "observed"} {
		if !reflect.DeepEqual(got[k], want[k]) {
			t.Fatalf("row[%s]: go=%v (%T) python=%v (%T)", k, got[k], got[k], want[k], want[k])
		}
	}
}
