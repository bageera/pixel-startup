package tests

// GO-8 R9 — provider boot probes (owner gap-table P1 row 3): production
// transport legs, litellm-only infra probe parity, the v1 17-row registry
// shape and the probe-existence observed rule (v1 health.py:45-50).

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

	"app/internal/pixel/office"
	"app/internal/pixel/orgstore"
)

func servicesByID(t *testing.T, body map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, s := range body["services"].([]any) {
		row, _ := s.(map[string]any)
		if id, _ := row["id"].(string); id != "" {
			out[id] = row
		}
	}
	return out
}

// rowState evaluates the row's evidence-gated state directly (ServicesBody
// recomputes state() per call — the same rule the handler rides).
func rowState(t *testing.T, id string) (map[string]map[string]any, map[string]any) {
	t.Helper()
	body := office.BootRegistry(nil).ServicesBody(map[string]map[string]any{})
	rows := servicesByID(t, body)
	row, ok := rows[id]
	if !ok {
		t.Fatalf("row %s missing", id)
	}
	return rows, row
}

// TestChromaProbeLeg (R9-c1): configured CHROMA_URL + no injected transport
// → the real heartbeat request; the row promotes on the evidence.
func TestChromaProbeLeg(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/heartbeat" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"nanosecond heartbeat":1}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("CHROMA_URL", srv.URL)

	health := office.NewChromaMemory(srv.URL, "", "", "").Health()
	if health["online"] != true {
		t.Fatalf("live heartbeat: %v", health)
	}
	keys, _ := health["heartbeat_keys"].([]any)
	if len(keys) != 1 || keys[0] != "nanosecond heartbeat" {
		t.Fatalf("heartbeat keys: %v", keys) // v1: sorted(body.keys())
	}
	// Bearer rides the chroma leg only when a token exists.
	authed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-chroma" {
			http.Error(w, "missing bearer", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"nanosecond heartbeat":1}`))
	}))
	defer authed.Close()
	c := office.NewChromaMemory(authed.URL, "tok-chroma", "", "")
	if c.Health()["online"] != true {
		t.Fatalf("token heartbeat: %v", c.Health())
	}
	_, row := rowState(t, "chromadb")
	if row["state"] != "qualified" || row["connected"] != true {
		t.Fatalf("promoted row: %v", row)
	}
	if row["observed"] != nil { // v1: health() is not .probe() — observed null
		t.Fatalf("observed must be null: %v", row["observed"])
	}
}

// TestLitellmProbeLeg (R9-c2): /health/liveliness evidence promotes the row;
// alias env ladders resolve; a non-200 stays honest candidate.
func TestLitellmProbeLeg(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health/liveliness" && r.Header.Get("Authorization") == "Bearer tok-lite" {
			_, _ = w.Write([]byte("I'm alive!")) // plain text body — never parsed
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("LITELLM_URL", srv.URL) // primary alias
	t.Setenv("LITELLM_TOKEN", "tok-lite")

	probe := office.NewInfra("litellm").LivelinessProbe()
	if probe["online"] != true {
		t.Fatalf("liveliness: %v", probe)
	}
	_, row := rowState(t, "litellm")
	if row["state"] != "qualified" || row["connected"] != true {
		t.Fatalf("promoted row: %v", row)
	}

	// Alias ladder: LITELLM_API_URL resolves when the primary is absent.
	t.Setenv("LITELLM_URL", "")
	t.Setenv("LITELLM_API_URL", strings.TrimSuffix(srv.URL, "/"))
	probe2 := office.NewInfra("litellm").LivelinessProbe()
	if probe2["online"] != true {
		t.Fatalf("alias liveliness: %v", probe2)
	}
	t.Setenv("LITELLM_API_URL", "")
	t.Setenv("LITELLM_TOKEN", "")

	// Non-200 → honest candidate (v1 raises → promotion never happens).
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusServiceUnavailable)
	}))
	defer dead.Close()
	t.Setenv("LITELLM_URL", dead.URL)
	_, row2 := rowState(t, "litellm")
	if row2["state"] != "candidate" || row2["observed"] != nil {
		t.Fatalf("dead probe row: %v", row2)
	}
}

// TestInfraCandidateParity — superseded premise, retained as promotion check:
// v1.8 had no odoo probe (R9-c2), but the 2.2.x provider-probe line wired
// evidence-gated probes for infra rows (README "Two-Layer Operation" / the
// onboarding runbook). A live /health now promotes odoo candidate -> qualified.
func TestInfraCandidateParity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK) // /health answers fine
	}))
	defer srv.Close()
	t.Setenv("ODOO_URL", srv.URL)
	_, row := rowState(t, "odoo")
	if row["state"] != "qualified" || row["configured"] != true || row["connected"] != true {
		t.Fatalf("odoo must promote on live /health evidence (2.2.x probe ladder): %v", row)
	}
}

// TestEmailRowParity (R9-c3/c4): the v1 comms_external email row exists
// (endpoint nil ⇒ configured false, candidate forever) and provider_records
// carries the v1 mattermost capabilities.
func TestEmailRowParity(t *testing.T) {
	body := office.BootRegistry(nil).ServicesBody(map[string]map[string]any{})
	rows := servicesByID(t, body)
	if len(rows) < 17 {
		t.Fatalf("v1 17-row registry shape: %d", len(rows))
	}
	email, ok := rows["email"]
	if !ok {
		t.Fatal("email row missing")
	}
	if email["state"] != "candidate" || email["connected"] != false ||
		email["configured"] != false || // endpoint nil ⇒ v1 configured false
		email["category"] != "comms_external" || email["observed"] != nil {
		t.Fatalf("email row (v1 comms.py:118-128): %v", email)
	}
	mm := rows["mattermost"]
	if mm["category"] != "comms_internal" {
		t.Fatalf("mattermost row: %v", mm)
	}

	db, err := orgstore.Open(t.TempDir() + "/gap.sqlite")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer db.Close()
	if _, err := db.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	reg := office.BootRegistry(db)
	n, err := reg.SyncProviderRecords(db)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if n < 17 {
		t.Fatalf("synced rows: %d", n)
	}
	got, err := db.QueryOne("SELECT capabilities FROM provider_records WHERE provider_id = 'mattermost'")
	if err != nil || got == nil {
		t.Fatalf("mattermost record: %v %v", err, got)
	}
	var caps []string
	_ = json.Unmarshal([]byte(got["capabilities"].(string)), &caps)
	if !reflect.DeepEqual(caps, []string{"comm.post", "comm.notify"}) {
		t.Fatalf("mattermost capabilities (v1 comms.py:32): %v", caps)
	}
}

// TestServicesGoldenPython (R9-c5): the full health/services body against
// live v1.8.2 for the same synthetic env (external endpoints scrubbed, own
// hermes home, one shared bearer). The two store rows are excluded — the
// Go-side pixel_office_go row (go/active) replaces v1's pixel_startup_sqlite
// (python/store row), a registered swap deviation predating this gate.
func TestServicesGoldenPython(t *testing.T) {
	home := t.TempDir()
	for _, k := range scrubKeys {
		t.Setenv(k, "")
	}
	t.Setenv("HERMES_HOME", home)

	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-r9") // AFTER frameworkApp: baseSecrets wipes earlier tokens

	got := do(t, h, "GET", "/api/v1/health/services", bearer("tok-r9"), nil)
	if got.status != 200 {
		t.Fatalf("go services: %d %s", got.status, got.body)
	}
	goRows := servicesByID(t, jsonBody(t, got))
	delete(goRows, "pixel_office_go")
	delete(goRows, "pixel_office_js") // js row carries a host-port endpoint; shape only

	skip := pythonServices(t, home)
	// The EOL-1A mailbox-identity facet rides ADDITIVELY beside the pinned
	// core probe keys (mandate-extension parity; R8 pins 13 core keys) —
	// strip it on both sides before the row compare.
	stripAdditive := func(row map[string]any) {
		if obs, ok := row["observed"].(map[string]any); ok {
			delete(obs, "platform_mailbox_labels")
		}
	}
	for id, want := range skip {
		have, ok := goRows[id]
		if !ok {
			t.Fatalf("row %s missing from the Go registry (v1 emits it)", id)
		}
		stripAdditive(have)
		stripAdditive(want)
		if !reflect.DeepEqual(have, want) {
			t.Fatalf("row %s\n go=%v\n v1=%v", id, have, want)
		}
	}
}

var scrubKeys = []string{
	"ODOO_URL", "ODOO_API_KEY", "HOMEASSISTANT_URL", "HOMEASSISTANT_TOKEN",
	"RUNDECK_URL", "RUNDECK_TOKEN", "GRAFANA_URL", "GRAFANA_TOKEN",
	"GITHUB_URL", "GITHUB_TOKEN", "FRESHRSS_URL", "FRESHRSS_TOKEN",
	"LITELLM_URL", "LITELLM_API_URL", "LITELLM_TOKEN", "LITELLM_API_KEY",
	"LITELLM_MODEL", "CALENDAR_URL", "CALENDAR_TOKEN", "MATTERMOST_URL",
	"MATTERMOST_TOKEN", "MINIO_ENDPOINT", "MINIO_ACCESS_KEY", "MINIO_SECRET_KEY",
	"CHROMA_URL", "CHROMA_API_TOKEN", "CHROMA_EMBED_URL", "EMAIL_IMAP_HOST",
	"EMAIL_USER", "EMAIL_PASSWORD", "MAIL2_HOST", "MAIL2_USER", "SSH_KEY_PATH",
	"OPENCLAW_GATEWAY_URL", "OPENCLAW_GATEWAY_TOKEN", "PIXEL_HERMES_LIVENESS",
}

// pythonServices boots REAL v1.8.2 (uv run, TestClient lifespan) and returns
// its health/services rows by id, minus the store row (registered deviation)
// and the js row (same shape, host endpoint).
func pythonServices(t *testing.T, hermesHome string) map[string]map[string]any {
	t.Helper()
	uv := pythonToolchain(t)
	script := `import json, os, sys
sys.path.insert(0, os.environ["V1_SRC"])
os.environ["HERMES_HOME"] = os.environ["GOLDEN_HERMES_HOME"]
os.environ["PIXEL_DATA_DIR"] = os.environ["GOLDEN_DATA_DIR"]
from fastapi.testclient import TestClient
from pixel_startup.main import create_app
app = create_app()
with TestClient(app) as client:
    r = client.get("/api/v1/health/services",
                   headers={"Authorization": "Bearer tok-r9"})
    body = r.json()
rows = {row["id"]: row for row in body["services"]}
rows.pop("pixel_startup_sqlite", None)
rows.pop("pixel_office_js", None)
print(json.dumps(rows))`
	// The v1 baseline repo: frameworkApp chdirs the process to the repo root
	// (parity harness .env convention), so resolve BOTH candidate depths.
	var repo string
	for _, cand := range []string{
		filepath.Join("..", "pixel-startup"),       // from the repo root (chdir'd)
		filepath.Join("..", "..", "pixel-startup"), // from tests/
	} {
		if abs, absErr := filepath.Abs(cand); absErr == nil {
			if _, statErr := os.Stat(filepath.Join(abs, "src", "pixel_startup", "main.py")); statErr == nil {
				repo = abs
				break
			}
		}
	}
	if repo == "" {
		t.Skip("v1 baseline repo not found next to the Go tree")
	}
	// Boot v1 from a cwd WITHOUT its production .env, with the integration
	// envs REMOVED from the child (unset ⇒ None, the real unconfigured state;
	// empty strings would read configured — the freshrss golden caught it).
	childEnv := []string{}
	for _, kv := range os.Environ() {
		name := kv
		if i := strings.IndexByte(kv, '='); i > 0 {
			name = kv[:i]
		}
		dropped := false
		for _, k := range scrubKeys {
			if name == k {
				dropped = true
				break
			}
		}
		if !dropped {
			childEnv = append(childEnv, kv)
		}
	}
	childEnv = append(childEnv,
		"V1_SRC="+filepath.Join(repo, "src"),
		"GOLDEN_HERMES_HOME="+hermesHome,
		"GOLDEN_DATA_DIR="+t.TempDir(),
		"PIXEL_API_TOKEN=tok-r9",
	)
	cmd := exec.Command(uv, "run", "--project", repo, "python", "-c", script)
	cmd.Dir = t.TempDir() // no .env in cwd — env-only Settings (census §3)
	cmd.Env = childEnv
	combined, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("python golden unavailable: %v (%s)", err, string(combined))
	}
	lines := strings.Split(strings.TrimSpace(string(combined)), "\n")
	var rows map[string]map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &rows); err != nil {
		t.Skipf("python golden parse: %v (%s)", err, lines[len(lines)-1])
	}
	return rows
}
