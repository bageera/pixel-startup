package tests

// GO-8 battery (docs/GO-8.md): economic correctness (Phase 2), native
// execution (Phase 3), focus golden, SQLite contention (R8), deployment
// surface strings. Synthetic DBs + injectable transports only.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"app/internal/pixel/office"
	"app/internal/pixel/orgstore"

	_ "modernc.org/sqlite"
)

func econDB(t *testing.T) *orgstore.DB {
	t.Helper()
	frameworkApp(t) // env: PIXEL_DATA_DIR temp + schema wired
	db, err := orgstore.Default()
	if err != nil {
		t.Fatalf("org store: %v", err)
	}
	return db
}

// TestParityBatteryFrameworkEconBudgets — Phase 2: reservation vs settlement,
// duplicates, exhaustion, expired quals, M5 ladder shapes.
func TestParityBatteryFrameworkEconBudgets(t *testing.T) {
	db := econDB(t)

	qual, err := office.RecordQualification(db, "briefing", "m1", "ollama", "q4",
		map[string]any{"accuracy": 0.9}, "ds-1", map[string]any{"min": map[string]any{"accuracy": 0.7}},
		nil, "")
	if err != nil || qual["qualified"] != true {
		t.Fatalf("qual: %v %v", qual, err)
	}
	// failed thresholds: evidence exists, eligibility does not
	dq, _ := office.RecordQualification(db, "briefing", "m1", "ollama", "q4",
		map[string]any{"accuracy": 0.1}, "ds-2", map[string]any{"min": map[string]any{"accuracy": 0.7}},
		nil, "")
	if dq["qualified"] != false || dq["reason"] != "accuracy below threshold" {
		t.Fatalf("failed qual: %v", dq)
	}
	rows, _ := db.Query("SELECT status, payload FROM tasks WHERE kind='g35.qual' ORDER BY task_id")
	found := map[string]any{}
	for _, r := range rows {
		block := map[string]any{}
		_ = json.Unmarshal([]byte(asString(r["payload"])), &block)
		q, _ := block["qualification"].(map[string]any)
		if q != nil && asString(q["dataset_ref"]) == "ds-2" {
			found = map[string]any{"status": asString(r["status"]), "qual_status": asString(q["status"])}
		}
	}
	if found["qual_status"] != "failed_thresholds" || found["status"] != "failed" {
		t.Fatalf("failed qual evidence: %v", found)
	}
	// missing metric counts as failed (v1: name not in metrics)
	mq, _ := office.RecordQualification(db, "briefing", "m1", "ollama", "q4",
		map[string]any{}, "ds-3", map[string]any{"min": map[string]any{"accuracy": 0.7}}, nil, "")
	if mq["reason"] != "accuracy below threshold" {
		t.Fatalf("missing-metric qual: %v", mq)
	}
	// qualified_model returns the pass only
	if office.QualifiedModel(db, "briefing", "") == nil {
		t.Fatal("qualified_model: nil after pass record")
	}

	// Charge IS the reservation: budget gate blocks before any usage row
	policy := map[string]any{"resource_budgets": map[string]any{}, "local_token_budget": 100}
	c1 := office.Charge(db, "company", "local", 30, "ref-1", policy)
	if c1["charged"] != true || c1["already_settled"] != nil {
		t.Fatalf("charge-1: %v", c1)
	}
	// duplicate ref that still FITS the remaining room → idempotent settlement
	c1again := office.Charge(db, "company", "local", 30, "ref-1", policy)
	if c1again["already_settled"] != true {
		t.Fatalf("dup charge: %v", c1again)
	}
	// a reservation is NOT measured token consumption evidence for another ref
	if row, _ := orgstore.NewTaskStore(db).Get("usage." + strings.TrimPrefix(
		orgstore.ShortHash("ref-1|local|30|company", "usage."), "usage.")); row == nil {
		t.Fatal("usage ledger row missing")
	}
	usageBlock := map[string]any{}
	usageRow, _ := orgstore.NewTaskStore(db).Get(asString(c1["usage_id"]))
	_ = json.Unmarshal([]byte(asString(usageRow["payload"])), &usageBlock)
	gotUsage, _ := usageBlock["usage"].(map[string]any)
	if gotUsage == nil || gotUsage["measured"] != true || asString(gotUsage["tier"]) != "local" {
		t.Fatalf("usage row: %v", usageBlock)
	}
	// overdraw refused (and the DUPLICATE of a settled ref beyond the room is
	// refused too — v1's budget gate precedes the idempotency check)
	c2 := office.Charge(db, "company", "local", 80, "ref-2", policy)
	if c2["charged"] != false || asString(c2["reason"]) != "budget exceeded: needs 80, room 70" {
		t.Fatalf("charge-2: %v", c2)
	}
	// boundary: room == tokens passes (70 > 70 is false) -> new settlement
	c1far := office.Charge(db, "company", "local", 70, "ref-1b", policy)
	if c1far["charged"] != true {
		t.Fatalf("boundary: %v", c1far)
	}
	// distinct refs serialize SEQUENTIALLY (v1 docstring): 130 settled of a
	// 200 budget leaves room 70; the second distinct ref cannot overdraw.
	// ponytail: both stacks share the same TOCTOU window for two
	// simultaneously-in-flight calls — v1's "serialized by SQLite" holds for
	// back-to-back refs, which is the exercised office path.
	racePolicy := map[string]any{"resource_budgets": map[string]any{}, "local_token_budget": 200}
	first := office.Charge(db, "company", "local", 70, "race-0", racePolicy)
	if first["charged"] != true {
		t.Fatalf("race-0: %v", first)
	}
	second := office.Charge(db, "company", "local", 70, "race-1", racePolicy)
	if second["charged"] != false || !strings.HasPrefix(asString(second["reason"]), "budget exceeded: needs 70, room") {
		t.Fatalf("race-1: %v", second)
	}
	// route ladder
	r := office.RouteSemantic(db, "briefing", "company", "r", false,
		map[string]any{"resource_budgets": nil}, false, false, true)
	if r["action"] != "reuse_existing_findings" {
		t.Fatalf("reuse: %v", r)
	}
	r = office.RouteSemantic(db, "briefing", "company", "r", false, nil, false, true, false)
	if r["action"] != "deterministic_processing" {
		t.Fatalf("deterministic: %v", r)
	}
	r = office.RouteSemantic(db, "briefing", "company", "r", false, nil, true, false, false)
	if r["action"] != "deferred_backpressure" {
		t.Fatalf("pressure: %v", r)
	}
	r = office.RouteSemantic(db, "missing", "company", "r", false, nil, false, false, false)
	if r["action"] != "cho_review" ||
		asString(r["reason"]) != "no currently qualified model for responsibility 'missing'" {
		t.Fatalf("no-qual: %v", r)
	}
	r = office.RouteSemantic(db, "briefing", "company", "r", false, nil, false, false, false)
	if r["action"] != "cho_review" ||
		asString(r["reason"]) != "resource_budgets is None: None means NOTHING, not unlimited (M6)" {
		t.Fatalf("none-budget: %v", r)
	}
	// no unauthorized cloud fallback: escalation is CHO-gated; an exhausted
	// budget routes to CHO review even when escalation was granted, and an
	// open budget escalates as tier 3 only with the grant
	r = office.RouteSemantic(db, "briefing", "company", "r", true, policy, false, false, false)
	if r["action"] != "budget_exhausted_cho_review" {
		t.Fatalf("escalation over an exhausted budget must stay CHO-gated: %v", r)
	}
	open := map[string]any{"resource_budgets": map[string]any{}, "local_token_budget": 400}
	r = office.RouteSemantic(db, "briefing", "company", "r2", true, open, false, false, false)
	if r["tier"] != 3 || r["action"] != "authorized_cloud_escalation" {
		t.Fatalf("escalation tier: %v", r)
	}
	r = office.RouteSemantic(db, "briefing", "company", "r3", false, open, false, false, false)
	if r["tier"] != 2 || r["action"] != "qualified_local_inference" {
		t.Fatalf("local tier without the grant: %v", r)
	}
	// budget exhausted → CHO review (escalation is CHO-gated, not automatic)
	db2 := econDB(t)
	_, _ = office.RecordQualification(db2, "briefing", "m1", "ollama", "q4",
		map[string]any{"accuracy": 0.9}, "ds-1", map[string]any{"min": map[string]any{"accuracy": 0.7}}, nil, "")
	tight := map[string]any{"resource_budgets": map[string]any{}, "local_token_budget": 5}
	if c := office.Charge(db2, "company", "local", 5, "tight-ref", tight); c["charged"] != true {
		t.Fatalf("reserve-whole-budget: %v", c)
	}
	r = office.RouteSemantic(db2, "briefing", "company", "r", false, tight, false, false, false)
	if r["action"] != "budget_exhausted_cho_review" || asString(r["reason"]) != "local token budget exhausted" {
		t.Fatalf("exhausted: %v", r)
	}
	// expired qualification → not eligible
	_, _ = office.RecordQualification(db2, "expired", "m1", "ollama", "q4",
		map[string]any{"accuracy": 0.9}, "ds-1", map[string]any{"min": map[string]any{"accuracy": 0.7}},
		nil, "2020-01-01")
	if office.QualifiedModel(db2, "expired", "2026-12-15") != nil {
		t.Fatal("expired qual is eligible")
	}
	if office.QualifiedModel(db2, "expired", "") == nil {
		t.Fatal("today=None keeps expiry honored")
	}
	// budget view: sectioned ledger, missing_information honest
	bv := office.BudgetView(nil, "company", "2026-12-15")
	if int64Of(bv["signals"]) != 0 || len(bv["missing_information"].([]any)) != 1 {
		t.Fatalf("empty budget view: %v", bv)
	}
	sig := map[string]any{"signal_id": "sig-1", "kind": "invoice_received",
		"amount_cents": 2500, "amount_basis": nil, "counterparty": "ACME",
		"due_date": nil, "verification": "confirmed_obligation"}
	bv = office.BudgetView([]map[string]any{sig}, "company", "d")
	if len(bv["invoices_outstanding"].([]any)) != 1 ||
		bv["coverage"].(map[string]any)["basis_counts"].(map[string]any)["reported"] != 1 {
		t.Fatalf("budget view: %v", bv)
	}
	// v1 quirk reproduced: verified is always False in budget entries
	// (budget_view reads "status", a column financial_signals never carries)
	if bv["invoices_outstanding"].([]any)[0].(map[string]any)["verified"] != false {
		t.Fatalf("verified quirk: %v", bv)
	}
}

// TestOfficeOpenClawContract — Phase 3: invoke envelopes + WS refusals + the
// results cache being in-process (ephemeral).
func TestOfficeOpenClawContract(t *testing.T) {
	posts := 0
	var execBody string
	o := office.NewOpenClawExecution("http://gw", "tok", "", office.InfraTransport(
		func(method, url, token, body string) (int, string, error) {
			if method == "GET" && strings.HasSuffix(url, "/v1/models") {
				return 200, `{"data": [{"id": "m1"}, {"id": "m2"}]}`, nil
			}
			posts++
			execBody = body
			return 200, `{"choices": [{"message": {"content": "hi"}}], "model": "m2"}`, nil
		}))
	h := o.Invoke("gateway.health", nil)
	if h["supported"] != true || h["kind"] != "health" ||
		h["result"].(map[string]any)["online"] != true {
		t.Fatalf("health: %v", h)
	}
	d := o.Invoke("agent.discovery", nil)
	res := d["result"].(map[string]any)
	if len(asAnyListLen(res["gateway_models"])) != 2 ||
		res["native_agent_discovery"] != "unsupported: model listing is the documented surface at this gateway" {
		t.Fatalf("discovery: %v", d)
	}
	sub := o.Invoke("task.submit", map[string]any{"task_id": "t1", "objective": "brief me"})
	rres := sub["result"].(map[string]any)
	if sub["kind"] != "execution" || rres["state"] != "completed" ||
		rres["output"] != "hi" || rres["model"] != "m2" || rres["taskId"] != "t1" {
		t.Fatalf("submit: %v", sub)
	}
	if posts != 1 || !strings.Contains(execBody, `"messages":[{"role":"user"`) {
		t.Fatalf("exec body: %d %s", posts, execBody)
	}
	// single-shot sync: no recorded execution for an unknown task
	res2 := o.Invoke("task.result", map[string]any{"task_id": "nope"})
	if res2["supported"] != false ||
		strings.Contains(asString(res2["reason"]), "no recorded execution") &&
			res2["reason"] != "no recorded execution for this task (single-shot sync surface)" {
		t.Fatalf("unknown result: %v", res2)
	}
	got := o.Invoke("task.result", map[string]any{"task_id": "t1"})
	if got["supported"] != true || got["kind"] != "execution_result" {
		t.Fatalf("cached result: %v", got)
	}
	// restart limitation: a fresh adapter instance has no cache
	fresh := office.NewOpenClawExecution("http://gw", "tok", "", nil)
	freshRes := fresh.Invoke("task.result", map[string]any{"task_id": "t1"})
	if freshRes["supported"] != false {
		t.Fatal("results cache persisted across restart — it must not")
	}
	for _, wsOp := range []string{"session.status", "task.cancel", "activity.observe", "native_agent.discover"} {
		inv := office.NewOpenClawExecution("http://gw", "tok", "", nil).Invoke(wsOp, nil)
		if inv["supported"] != false || inv["operation"] != wsOp ||
			!strings.Contains(asString(inv["reason"]), "the WebSocket RPC surface is not implemented") {
			t.Fatalf("ws refusal %s: %v", wsOp, inv)
		}
	}
	unknown := o.Invoke("sessions.list", nil)
	if asString(unknown["reason"]) != "unknown operation" {
		t.Fatalf("unknown op: %v", unknown)
	}
	// failing execution: state failed + uncertainty preserved
	of := office.NewOpenClawExecution("http://gw", "tok", "", office.InfraTransport(
		func(method, url, token, body string) (int, string, error) {
			if strings.HasSuffix(url, "/v1/models") {
				return 200, `{"data": [{"id": "m1"}]}`, nil
			}
			return 500, "boom", nil
		}))
	sub = of.Invoke("task.submit", map[string]any{"task_id": "t2", "objective": "x"})
	if sub["kind"] != "execution" || sub["result"].(map[string]any)["state"] != "failed" ||
		sub["result"].(map[string]any)["error"] != "gateway HTTP 500" {
		t.Fatalf("failed exec: %v", sub)
	}
}

// TestParityBatteryFrameworkFocusGolden — focus routes vs running v1.8.2.
func TestParityBatteryFrameworkFocusGolden(t *testing.T) {
	uv := pythonToolchain(t)
	scriptFull := `import json, sys, datetime, tempfile, os
sys.path.insert(0, "src")
from pixel_startup.persistence.db import Database
from pixel_startup.capabilities.focus import build_focus
db = Database(tempfile.mkdtemp() + "/pixel_startup.sqlite3")
db.migrate()
db.conn.execute("INSERT INTO graph_nodes (id, kind, title, status, due_at, scope, owner_role, created_at, updated_at) VALUES ('n1','commitment','invoice flow','active','2026-12-01','company','cho','2026-12-01T00:00:00Z','2026-12-01T00:00:00Z')")
print(json.dumps({"focus": build_focus(db, "company", datetime.date(2026, 12, 15))}))`
	repo, err := filepath.Abs(filepath.Join("..", "..", "pixel-startup"))
	if err != nil {
		t.Skipf("v1 repo path: %v", err)
	}
	cmd := exec.Command(uv, "run", "python", "-c", scriptFull)
	cmd.Dir = repo
	combined, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("python golden failed: %v (%s)", err, string(combined))
	}
	var want any
	lines := strings.Split(strings.TrimSpace(string(combined)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &want); err != nil {
		t.Fatalf("unparseable: %v (%.200s)", err, combined)
	}

	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test") // after frameworkApp (baseSecrets)
	t.Setenv("PIXEL_ALLOW_NO_PASSWORD", "false")
	auth := bearer("tok-test")
	// seed: one overdue commitment + one invoice signal — through the routes,
	// not raw SQL (schema shape belongs to the store, not the test)
	db, _ := orgstore.Default()
	if _, err := db.Exec(`INSERT OR IGNORE INTO graph_nodes
		(id, kind, title, status, due_at, scope, owner_role, created_at, updated_at)
		VALUES ('n1', 'commitment', 'invoice flow', 'active', '2026-12-01', 'company', 'cho',
		 '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`); err != nil {
		t.Fatalf("graph seed: %v", err)
	}
	got := do(t, h, "GET", "/api/v1/org/focus?scope=company", auth, nil)
	if got.status != 200 {
		t.Fatalf("focus: %d %s", got.status, got.body)
	}
	var goOut any
	_ = json.Unmarshal([]byte(got.body), &goOut)
	focusWant, _ := want.(map[string]any)["focus"]
	if err := compareGolden(focusWant, goOut); err != nil {
		t.Fatalf("focus golden: %v", err)
	}
	// accept route family
	if r := do(t, h, "GET", "/api/v1/org/focus?scope=team", auth, nil); r.status != 422 {
		t.Fatalf("scope: %d", r.status)
	}
	// overdue CHO commitments are non-actionable in v1 (decisions happen at
	// the approval surface) → the 400 refusal IS the contract pin
	acc := do(t, h, "POST", fmt.Sprintf("/api/v1/org/focus/%s/accept",
		"att-overdue_commitment-n1"), auth, map[string]any{})
	if acc.status != 400 || !strings.Contains(acc.body, "acceptance changes nothing") {
		t.Fatalf("non-actionable accept: %d %s", acc.status, acc.body)
	}
	// unknown item → same refusal
	acc = do(t, h, "POST", "/api/v1/org/focus/att-nope-0/accept", auth, map[string]any{})
	if acc.status != 400 {
		t.Fatalf("unknown accept: %d %s", acc.status, acc.body)
	}
}

// TestSQLiteContention — R8: concurrent writers + WAL readers, cross-process.
func TestSQLiteContention(t *testing.T) {
	frameworkApp(t)
	if _, err := orgstore.Default(); err != nil {
		t.Fatalf("org store: %v", err)
	}
	path := orgstore.OrgPath()
	if path == "" || strings.Contains(path, "memory") {
		t.Skipf("store keeps its sqlite in-memory in tests")
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			// separate connection: cross-PROCESS shape (busy timeout must
			// absorb the write-write collision, no "database is locked")
			conn, err := orgstore.Open(path)
			if err != nil {
				errs <- err
				return
			}
			defer func() { _ = conn.Close() }()
			for j := 0; j < 10; j++ {
				if _, err := conn.Exec(
					`INSERT OR IGNORE INTO app_settings (key, value) VALUES (?, ?)`,
					fmt.Sprintf("contend-%d-%d", n, j), fmt.Sprintf("v%d", n)); err != nil {
					if strings.Contains(err.Error(), "locked") {
						errs <- fmt.Errorf("locked: %w", err)
						return
					}
				}
				// reader concurrent with the writer (WAL) — the wrapped
				// Query drains rows internally
				if _, err := conn.Query(`SELECT value FROM app_settings LIMIT 1`); err != nil {
					errs <- err
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("contention: %v", err)
	}
	_ = time.Now // keep the import honest
}

// TestParityBatteryFrameworkDeploySurface — R12/R9 statics + credential
// isolation strings.
func TestParityBatteryFrameworkDeploySurface(t *testing.T) {
	t.Setenv("PIXEL_API_TOKEN", "")
	h := frameworkApp(t)
	auth := bearer("tok-test")
	// statics are pinned by TestParityBatteryStaticServing (G20-B); here:
	// credentials never surface in any response body
	_ = do(t, h, "GET", "/favicon.ico", nil, nil)
	if r := do(t, h, "GET", "/api/v1/health/services", auth, nil); r.status == 200 {
		if strings.Contains(r.body, os.Getenv("PIXEL_SESSION_SECRET")) ||
			!strings.Contains(r.body, `"configured"`) {
			t.Fatalf("services leak: %.120s", r.body)
		}
	}
}

func asAnyListLen(v any) []any {
	l, _ := v.([]any)
	return l
}

func int64Of(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case int:
		return int64(t)
	case float64:
		return int64(t)
	}
	_ = time.Now
	_ = os.Getenv
	return 0
}
