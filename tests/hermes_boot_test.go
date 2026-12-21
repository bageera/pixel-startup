package tests

// R8 (docs/GO-8.md): hermes_home boot row — evidence-gated filesystem probe
// riding the SAME negotiation adapter the manifests probe; v1 _register_hermes
// (main.py:486) + hermes.py probe contract.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"app/internal/pixel/negotiation"
	"app/internal/pixel/office"
)

func hermesFixture(t *testing.T, deadPid int) string {
	t.Helper()
	home := t.TempDir()
	gw := `{"gateway_state":"running","pid":` + itoa(os.Getpid()) +
		`,"active_agents":2,"platforms":{"mattermost":{"state":"connected",
		"operations":["read_channels","send_message"],"instance":"pixel",
		"suggested_scope":"company","capabilities":{"task.result":"available"},
		"mailboxes":["inbox","alerts"],"teams":["pixel"],
		"credential_authority":"env"}}}`
	if err := os.WriteFile(filepath.Join(home, "gateway_state.json"), []byte(gw), 0o600); err != nil {
		t.Fatal(err)
	}
	sessions := `{"entries":[{"session_id":"s1","surface":"gateway:mattermost",
		"pid":` + itoa(deadPid) + `,"started_at":1700000000}]}`
	if err := os.MkdirAll(filepath.Join(home, "runtime"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "runtime", "active_sessions.json"), []byte(sessions), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func hermesRow(t *testing.T) map[string]any {
	t.Helper()
	probes := map[string]map[string]any{}
	if ha := negotiation.NewHermesFromEnv(); ha != nil {
		probes["hermes_home"] = ha.Probe() // same shape the handler emits
	}
	body := office.BootRegistry(nil).ServicesBody(probes)
	for _, s := range body["services"].([]any) {
		if row, _ := s.(map[string]any); row["id"] == "hermes_home" {
			return row
		}
	}
	t.Fatal("hermes_home row missing")
	return nil
}

// TestHermesBootRowOffline: fresh empty home → configured (endpoint always
// the home str, v1 parity) but honestly candidate; observed carries the
// probe dict (v1: observed = handler.probe()).
func TestHermesBootRowOffline(t *testing.T) {
	t.Setenv("HERMES_HOME", t.TempDir())
	row := hermesRow(t)
	if row["state"] != "candidate" || row["configured"] != true ||
		row["connected"] != false {
		t.Fatalf("offline row: %v", row)
	}
	obs, _ := row["observed"].(map[string]any)
	if obs == nil || obs["online"] != false ||
		asString(obs["home"]) != os.Getenv("HERMES_HOME") {
		t.Fatalf("offline observed: %v", obs)
	}
}

// TestHermesBootRowQualified: gateway running + a LIVE session (test pid)
// → evidence-gated promotion to qualified/connected, facets carried.
func TestHermesBootRowQualified(t *testing.T) {
	t.Setenv("HERMES_HOME", hermesFixture(t, os.Getpid()))
	row := hermesRow(t)
	if row["state"] != "qualified" || row["configured"] != true ||
		row["connected"] != true {
		t.Fatalf("qualified row: %v", row)
	}
	obs, _ := row["observed"].(map[string]any)
	if obs["online"] != true {
		t.Fatalf("observed: %v", obs)
	}
	gw, _ := obs["gateway"].(map[string]any)
	if gw["state"] != "running" {
		t.Fatalf("gateway: %v", gw)
	}
	if _, ok := obs["platform_credential_authorities"].(map[string]any); !ok {
		t.Fatalf("authority facet missing: %v", obs)
	}
}

// TestHermesBootRowFileLiveness: PIXEL_HERMES_LIVENESS=file trusts the lease
// files (Docker-VM pid noise) — a DEAD-pid session still counts.
func TestHermesBootRowFileLiveness(t *testing.T) {
	t.Setenv("HERMES_HOME", hermesFixture(t, 999999))
	t.Setenv("PIXEL_HERMES_LIVENESS", "file")
	row := hermesRow(t)
	if row["state"] != "qualified" || row["connected"] != true {
		t.Fatalf("file-liveness row: %v", row)
	}
	obs, _ := row["observed"].(map[string]any)
	sessions, _ := obs["sessions"].([]any)
	if len(sessions) != 1 {
		t.Fatalf("file mode sessions: %v", obs["sessions"])
	}
}

// TestHermesGoldenPython: probe dict byte-parity vs live v1 HermesHomeAdapter
// (same fixture files, pid liveness both sides).
func TestHermesGoldenPython(t *testing.T) {
	uv := pythonToolchain(t)
	home := hermesFixture(t, os.Getpid())

	repo, err := filepath.Abs(filepath.Join("..", "..", "pixel-startup"))
	if err != nil {
		t.Skipf("v1 repo path: %v", err)
	}
	cmd := exec.Command(uv, "run", "python", "-c", `import json, sys
sys.path.insert(0, "src")
from pixel_startup.harnesses.hermes import HermesHomeAdapter
a = HermesHomeAdapter(hermes_home="`+home+`")
print(json.dumps(a.probe()))`)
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

	t.Setenv("HERMES_HOME", home)
	row := hermesRow(t)
	var got map[string]any
	got, _ = row["observed"].(map[string]any)
	if got == nil {
		t.Fatal("hermes observed missing")
	}
	for _, k := range []string{"home", "online", "gateway", "platforms",
		"platform_operations", "platform_scope_suggestions", "platform_instances",
		"platform_capabilities", "platform_mailboxes", "platform_teams",
		"platform_credential_authorities", "sessions", "profiles"} {
		if !reflect.DeepEqual(got[k], want[k]) {
			t.Fatalf("probe[%s]: go=%v python=%v", k, got[k], want[k])
		}
	}
}
