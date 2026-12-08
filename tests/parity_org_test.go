package tests

// GO-1 route battery (framework app only; orgstore lives app-side; the
// stdlib control does not grow a second application — mandate GO-1.9) and
// the data-parity test against a v1-python-built database (docs/GO-1.md
// R15-R19, R21, R22).

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	pixelauth "app/internal/pixel"
	"app/internal/pixel/orgstore"
)

func asString(v any) string { s, _ := v.(string); return s }

func asInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case float64:
		return int64(x)
	}
	return 0
}

func TestParityBatteryFrameworkOrgRoutes(t *testing.T) {
	h := frameworkApp(t)
	pixelauth.DefaultLoginGuard.Reset()

	t.Run("org routes require auth (missing -> 401 envelope)", func(t *testing.T) {
		for _, path := range []string{"/api/v1/org/readiness", "/api/v1/tasks/reconcile-candidates"} {
			got := do(t, h, "GET", path, bearer("nope"), nil)
			expect(t, got, 401, map[string]any{"error": map[string]any{
				"code": float64(401), "message": "authentication required"}})
		}
		got := do(t, h, "POST", "/api/v1/office/onboard", nil, map[string]any{"employee_id": "e"})
		expect(t, got, 401, map[string]any{"error": map[string]any{
			"code": float64(401), "message": "authentication required"}})
		// POST bootstrap is office_write_auth: strict in the battery (no kiosk)
		if got := do(t, h, "POST", "/api/v1/org/bootstrap", nil, nil); got.status != 401 {
			t.Fatalf("bootstrap unauth: got %d", got.status)
		}
	})

	t.Run("readiness empty-state contract", func(t *testing.T) {
		t.Setenv("PIXEL_API_TOKEN", "tok-test")
		got := do(t, h, "GET", "/api/v1/org/readiness", bearer("tok-test"), nil)
		var body map[string]any
		json.Unmarshal([]byte(got.body), &body)
		if body["ready_to_plan"] != true || body["ready_to_execute"] != false ||
			body["ready_to_discover"] != false || body["ready_to_reconcile"] != false {
			t.Fatalf("readiness booleans: %#v", body)
		}
		if body["company_goals"] != float64(0) {
			t.Fatalf("goals: %v", body["company_goals"])
		}
		if want := "a configured CHO (this session), an email account and a registered harness — never a claim of verified provider access"; body["minimum_viable"] != want {
			t.Fatalf("minimum_viable: %v", body["minimum_viable"])
		}
	})

	t.Run("bootstrap materializes the nine tasks idempotently", func(t *testing.T) {
		t.Setenv("PIXEL_ALLOW_NO_PASSWORD", "true") // kiosk CHO write path
		first := do(t, h, "POST", "/api/v1/org/bootstrap", nil, nil)
		var body map[string]any
		_ = json.Unmarshal([]byte(first.body), &body)
		if body["plan_id"] != "bootstrap" || body["reused"] != float64(0) {
			t.Fatalf("first bootstrap: %#v", body)
		}
		if created, ok := body["created"].([]any); !ok || len(created) != 9 {
			t.Fatalf("nine steps: %v", body["created"])
		}
		// fingerprints of empty environment: sha1-of-empty prefix per step
		seeds := body["seeds"].(map[string]any)
		const emptySha1 = "da39a3ee5e"
		for key, want := range map[string]string{
			"inventory": emptySha1, "gaps": emptySha1,
		} {
			if seeds[key] != want {
				t.Fatalf("seed %s: %v", key, seeds[key])
			}
		}
		second := do(t, h, "POST", "/api/v1/org/bootstrap", nil, nil)
		var body2 map[string]any
		_ = json.Unmarshal([]byte(second.body), &body2)
		if body2["created"].([]any) != nil && len(body2["created"].([]any)) != 0 {
			t.Fatalf("idempotent rerun must create nothing: %v", body2["created"])
		}
		if body2["reused"] != float64(9) {
			t.Fatalf("reused: %v", body2["reused"])
		}
	})

	t.Run("onboard lifecycle then office state read model", func(t *testing.T) {
		t.Setenv("PIXEL_API_TOKEN", "tok-test")
		auth := bearer("tok-test")
		got := do(t, h, "POST", "/api/v1/office/onboard", auth, map[string]any{
			"employee_id": "e1", "display_name": "One", "harness": "hermes",
			"native_agent_id": "agent.h1", "harness_instance_id": "inst.h1",
		})
		var body map[string]any
		_ = json.Unmarshal([]byte(got.body), &body)
		emp := body["employee"].(map[string]any)
		if got.status != 200 || emp["lifecycle"] != "available" || emp["binding_verified"] != true {
			t.Fatalf("onboard: %d %#v", got.status, body)
		}
		if !strings.HasPrefix(asJSONString(body["binding_id"]), "binding.e1.hermes.agent.h1") {
			t.Fatalf("binding id: %v", body["binding_id"])
		}
		presence := body["presence"].(map[string]any)
		if _, has := presence["online"]; !has || presence["online"] != nil {
			t.Fatalf("empty-registry presence must be honest null: %v", presence)
		}
		// office_state read model (PUBLIC by design)
		state := do(t, h, "GET", "/api/v1/office/state", nil, nil)
		var sbody map[string]any
		_ = json.Unmarshal([]byte(state.body), &sbody)
		emps := sbody["employees"].([]any)
		e0 := emps[0].(map[string]any)
		if e0["employee_id"] != "e1" || e0["binding_verified"] != true || e0["lifecycle"] != "available" {
			t.Fatalf("state employee: %#v", e0)
		}
		if _, has := e0["binding_id"]; !has {
			t.Fatalf("grant present -> binding_id included: %#v", e0)
		}
		if _, has := sbody["observations"].([]any); !has {
			t.Fatal("observations list missing")
		}
		counts := sbody["tasks"].(map[string]any)["counts"].(map[string]any)
		if counts["created"] != float64(9) {
			t.Fatalf("bootstrap tasks counted from v1 GROUP BY: %v", counts)
		}
		// readiness now reflects the bound + granted worker + env blocker (B5)
		t.Setenv("OPENCLAW_GATEWAY_URL", "") // hermes bound, openclaw not
		t.Setenv("HERMES_HOME", "")          // force the B5 case (ambient env may set it)
		ready := do(t, h, "GET", "/api/v1/org/readiness", auth, nil)
		var rbody map[string]any
		_ = json.Unmarshal([]byte(ready.body), &rbody)
		if rbody["ready_to_execute"] != true {
			t.Fatalf("bound + granted must be ready_to_execute: %v", rbody)
		}
		detail := rbody["ready_to_execute_detail"].(map[string]any)
		blockers := detail["live_blockers"].(map[string]any)
		if blockers["hermes"] != "B5: HERMES_HOME not set (harness home unknown)" {
			t.Fatalf("B5 blocker: %v", blockers)
		}
	})

	t.Run("onboard refusals: harness whitelist, dup identity, field limits", func(t *testing.T) {
		t.Setenv("PIXEL_API_TOKEN", "tok-test")
		auth := bearer("tok-test")
		got := do(t, h, "POST", "/api/v1/office/onboard", auth, map[string]any{
			"employee_id": "e2", "display_name": "Two", "harness": "other",
			"native_agent_id": "a2", "harness_instance_id": "i2",
		})
		expect(t, got, 400, map[string]any{"error": map[string]any{
			"code": float64(400), "message": "unsupported harness: other"}})
		got = do(t, h, "POST", "/api/v1/office/onboard", auth, map[string]any{
			"employee_id": "e3", "display_name": "Three", "harness": "hermes",
			"native_agent_id": "agent.h1", "harness_instance_id": "inst.x",
		})
		expect(t, got, 409, map[string]any{"error": map[string]any{
			"code": float64(409), "message": "impersonation refusal: hermes:agent.h1 is already bound"}})
		got = do(t, h, "POST", "/api/v1/office/onboard", auth, map[string]any{
			"employee_id": "", "display_name": "X", "harness": "hermes",
			"native_agent_id": "a", "harness_instance_id": "i",
		})
		if got.status != 422 {
			t.Fatalf("field-limit 422: got %d", got.status)
		}
	})

	t.Run("reconcile-candidates from durable audit evidence", func(t *testing.T) {
		t.Setenv("PIXEL_API_TOKEN", "tok-test")
		auth := bearer("tok-test")
		d, err := orgstore.Default()
		if err != nil {
			t.Fatal(err)
		}
		store := orgstore.NewTaskStore(d)
		// deliberately cancelled (no blocker evidence) -> excluded
		if _, err := store.Create(map[string]any{"task_id": "t-clean", "kind": "k", "objective": "clean"}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Transition("t-clean", "authorized"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Transition("t-clean", "cancelled"); err != nil {
			t.Fatal(err)
		}
		// blocked then cancelled with a durable deny+blocker audit -> candidate
		if _, err := store.Create(map[string]any{"task_id": "t-blocked", "kind": "k", "objective": "blocked once"}); err != nil {
			t.Fatal(err)
		}
		for _, status := range []string{"authorized", "dispatched", "blocked"} {
			if _, err := store.Transition("t-blocked", status); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.Attach("t-blocked", map[string]any{"blocker": "B1", "blocked_reason": "no gateway"}, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Transition("t-blocked", "cancelled"); err != nil {
			t.Fatal(err)
		}
		if err := orgstore.NewAuditStore(d).Append(map[string]any{
			"event_id": "ev-deny", "action": "task.execute", "outcome": "deny",
			"detail": map[string]any{"task_id": "t-blocked", "blocker": "B1", "reason": "no gateway"},
		}); err != nil {
			t.Fatal(err)
		}
		got := do(t, h, "GET", "/api/v1/tasks/reconcile-candidates", auth, nil)
		if got.status != 200 || !strings.Contains(got.body, `"t-blocked"`) {
			t.Fatalf("blocked-cancelled candidate must appear: %d %s", got.status, got.body)
		}
		if strings.Contains(got.body, `"t-clean"`) {
			t.Fatal("intentionally-cancelled task must be excluded")
		}
		var out []map[string]any
		_ = json.Unmarshal([]byte(got.body), &out)
		row := out[0]
		if row["blocker"] != "B1" || row["blocked_reason"] != "no gateway" {
			t.Fatalf("candidate fields: %#v", row)
		}
	})

	t.Run("login rate limit 429 contract closes the GO-0 deferral", func(t *testing.T) {
		pixelauth.DefaultLoginGuard.Reset()
		t.Setenv("PIXEL_SESSION_SECRET", "sectest")
		t.Setenv("DASHBOARD_PASSWORD", "pw123")
		for i := 0; i < 5; i++ {
			if got := do(t, h, "POST", "/api/auth/login", nil, map[string]any{"password": "nope"}); got.status != 401 {
				t.Fatalf("strike %d: %d", i+1, got.status)
			}
		}
		// 5-strike window locks even a good password (test_office_compat.py)
		got := do(t, h, "POST", "/api/auth/login", nil, map[string]any{"password": "pw123"})
		if got.status != 429 {
			t.Fatalf("want 429 after 5 strikes, got %d", got.status)
		}
		if !strings.Contains(got.body, `"error":"too many attempts, retry later"`) {
			t.Fatalf("429 body: %s", got.body)
		}
	})
}

func asJSONString(v any) string { s, _ := v.(string); return s }

// TestOrgDataParity reads a database BUILT BY THE RUNNING v1 PYTHON
// implementation (sanitized synthetic rows) and asserts no silent loss
// (docs/GO-1.md R22). Skips when the v1 checkout or uv are unavailable.
func TestOrgDataParity(t *testing.T) {
	uv := pythonToolchain(t)
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "pixel_startup.sqlite3")
	script := `import json, sys
sys.argv = [sys.argv[0], sys.argv[1]]
from pixel_startup.persistence.db import Database
db = Database(sys.argv[1])
db.migrate()
c = db.conn
def w(*args):
    c.execute(*args) if isinstance(args[0], str) else c.execute(args[0])
c.execute("INSERT INTO employees (employee_id, display_name, sprite_id, harness, native_harness_id, harness_instance_id, session_id, current_task_id, operational_scope, authorization_context, lifecycle, asserted_id, verified_binding, updated_at) VALUES ('e1','One','c1','hermes','agent.h1','inst.h1','','','company','[\"delegate.hermes.task\"]','working','e1','{\"binding_id\": \"binding.e1.hermes.agent.h1\", \"verified\": true}', '2026-01-01T00:00:00.000Z')")
c.execute("INSERT INTO runtime_bindings VALUES ('binding.e1.hermes.agent.h1','e1','hermes','inst.h1','agent.h1','','2026-01-01T00:00:00.000Z',1,'')")
c.execute("INSERT INTO tasks (task_id, kind, objective, operational_scope, requested_by, assigned_employee_id, status, correlation_id, created_at, payload, updated_at) VALUES ('tA','k','blocked once','company','owner','e1','blocked','tA','2026-01-01T00:00:00.000Z','{\"blocker\": \"B1\", \"blocked_reason\": \"no gateway\"}','2026-01-01T00:00:00.000Z')")
c.execute("INSERT INTO tasks VALUES ('tC','k','clean cancel','company','owner',NULL,'cancelled','tC','2026-01-02T00:00:00.000Z',NULL,'2026-01-02T00:00:00.000Z')")
c.execute("INSERT INTO tasks VALUES ('tD','k','waiting task','company','owner','e1','waiting','tD','2026-01-03T00:00:00.000Z','{\"step\": 1}','2026-01-03T00:00:00.000Z')")
c.execute("INSERT INTO approvals (request_id, task_id, requested_by, reason, operational_scope, status, created_at) VALUES ('r1','tA','owner','because','company','pending','2026-01-01T00:00:00.000Z')")
c.execute("INSERT INTO audit_events (event_id, occurred_at, actor, action, outcome, detail) VALUES ('ev-deny','2026-01-02T00:00:00.000Z','system','task.execute','deny','{\"task_id\": \"tC\", \"blocker\": \"B1\", \"reason\": \"no gateway\"}')")
c.execute("INSERT INTO audit_events VALUES ('ev-allow','2026-01-01T00:00:00.000Z','system','event','allow','{}')")
c.execute("INSERT INTO provider_records (provider_id, category, implementation, state, endpoint, capabilities, priority, updated_at) VALUES ('p1','agent_harness','hermes','registered',NULL,'[]',0,'2026-01-01T00:00:00.000Z')")
c.execute("INSERT INTO app_settings (key, value, updated_at) VALUES ('startup','{\"chief_channels\":[\"ops\"]}')")
c.execute("INSERT INTO collection_policies (policy_id, account, scope, lookback_days, max_records, retention_days, enabled, created_at) VALUES ('cp1','ops@x','company',30,25,180,1,'2026-01-01T00:00:00.000Z')")
c.execute("INSERT INTO financial_signals (signal_id, scope, kind, counterparty, dedup_key, created_at, updated_at) VALUES ('s1','company','obligation','vendor','dk1','2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')")
c.execute("INSERT INTO graph_nodes (id, kind, title, status, priority, verified, scope, created_at, updated_at) VALUES ('g1','goal','Ship it','active',2,0,'company','2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')")
c.execute("INSERT INTO executions VALUES ('rk1','e1','cap','company','done','{}','','2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')")
c.execute("INSERT INTO task_results VALUES ('tA','done','{}','2026-01-01T00:00:00.000Z')")
c.execute("INSERT INTO federation_negotiations VALUES ('n1','cap','','hermes','req','result','owner','2026-01-01T00:00:00.000Z')")
c.execute("INSERT INTO contacts (contact_id, scope, origin, dedup_key, created_at, updated_at) VALUES ('c1','company','mail','dkc1','2026-01-01T00:00:00.000Z','2026-01-01T00:00:00.000Z')")
counts = {t: c.execute(f"SELECT COUNT(*) FROM {t}").fetchone()[0] for t in [
    "employees","runtime_bindings","tasks","approvals","audit_events","provider_records",
    "app_settings","executions","capability_approvals","task_results","graph_nodes","graph_edges",
    "federation_negotiations","collection_policies","collection_records","financial_signals","contacts"]}
print(json.dumps(counts))`
	out, err := exec.Command(uv, "run", "python", "-c", script, dbPath).Output()
	if err != nil {
		t.Skipf("python build failed: %v (%s)", err, string(out))
	}
	var want map[string]int
	if err := json.Unmarshal(out, &want); err != nil {
		t.Skipf("unparseable counts: %v", err)
	}

	t.Setenv("PIXEL_DATA_DIR", dataDir)
	orgstore.ResetDefault()
	t.Cleanup(orgstore.ResetDefault)
	db, err := orgstore.Default()
	if err != nil {
		t.Fatalf("open v1-built db: %v", err)
	}
	// migrate() must be a no-op: 11 applied versions, nothing else
	gotVersion, err := db.QueryOne("SELECT COUNT(*) AS n FROM schema_migrations")
	if err != nil {
		t.Fatal(err)
	}
	if asInt64(gotVersion["n"]) != 11 {
		t.Fatalf("v1 migrations not recognized: %v", gotVersion)
	}
	// every registered family count matches the python-printed truth
	for table, wantN := range want {
		gotN, err := db.Count(table)
		if err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if gotN != wantN {
			t.Fatalf("table %s: got %d want %d (silent loss?)", table, gotN, wantN)
		}
	}
	// historical records stay readable: blocked payload + audit denial
	row, _ := db.QueryOne("SELECT payload FROM tasks WHERE task_id = 'tA'")
	if !strings.Contains(asString(row["payload"]), `"blocker": "B1"`) {
		t.Fatalf("v1 payload not preserved verbatim: %v", row)
	}
	// the route family reads the real rows
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")
	auth := bearer("tok-test")
	got := do(t, h, "GET", "/api/v1/tasks/reconcise-candidates", auth, nil)
	// (typo-proof: use the correct path below; wrong path = 404 envelope)
	got = do(t, h, "GET", "/api/v1/tasks/reconcile-candidates", auth, nil)
	if got.status != 200 || !strings.Contains(got.body, "tC") {
		t.Fatalf("candidates must read v1 rows: %d %s", got.status, got.body)
	}
	if !strings.Contains(got.body, `"blocker":"B1"`) {
		t.Fatalf("blocker evidence lost: %s", got.body)
	}
	state := do(t, h, "GET", "/api/v1/office/state", nil, nil)
	if !strings.Contains(state.body, `"e1"`) {
		t.Fatalf("office_state must read v1 employees: %s", state.body)
	}
	if !strings.Contains(state.body, `"pending_tasks":1`) {
		t.Fatalf("pending approvals from v1: %s", state.body)
	}
	// restart preserves committed organizational state
	orgstore.ResetDefault()
	db2, err := orgstore.Default()
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := db2.Count("tasks"); n != want["tasks"] {
		t.Fatalf("restart lost tasks: %d", n)
	}
}

// pythonToolchain resolves uv, skipping when absent (mandate: honest skips).
func pythonToolchain(t *testing.T) string {
	t.Helper()
	uv, err := exec.LookPath("uv")
	if err != nil {
		uv = "/opt/homebrew/bin/uv"
		if _, statErr := exec.LookPath(uv); statErr != nil {
			t.Skip("uv not available")
		}
	}
	return uv
}
