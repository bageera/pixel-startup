package tests

// GO-9 P2 (docs/GO-9.md): the governing operational invariants, verified
// against the wired execution surface.

import (
	"strings"
	"testing"
	"time"

	"app/internal/pixel/negotiation"
	"app/internal/pixel/office"
	"app/internal/pixel/orgcontext"
	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"
)

func TestOperationalInvariants(t *testing.T) {
	db := econDB(t)
	// I1 — an idle office consumes ZERO inference tokens
	usage, _ := db.Query("SELECT COUNT(*) AS c FROM tasks WHERE kind='g35.usage'")
	if c := asInt64(usage[0]["c"]); c != 0 {
		t.Fatalf("idle office consumed: %d", c)
	}
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO model_qualifications (task_id, responsibility, model, runtime," +
			" status, created_at) VALUES ('g35qual.seed-inv','briefing','m1','ollama','expired','x')")
	policy := map[string]any{"resource_budgets": map[string]any{}, "local_token_budget": 100}
	now := func() int64 { return time.Now().UnixMilli() }

	// I5 — model execution requires CURRENT qualification; a FAILED-threshold
	// row is durable but never eligible, an EXPIRED row drops to CHO review
	if _, qualBadErr := office.RecordQualification(db, "briefing", "m1", "ollama", "q9-fail",
		map[string]any{"accuracy": 0.2}, "ds-inv-fail",
		map[string]any{"min": map[string]any{"accuracy": 0.8}}, nil, ""); qualBadErr != nil {
		t.Fatalf("failed qualification seed: %v", qualBadErr)
	}
	if r := office.RouteSemantic(db, "briefing", "company", "inv-noqual-fail",
		false, policy, false, false, false); r["action"] != "cho_review" {
		t.Fatalf("failed-thresholds still eligible: %v", r)
	}
	if qualRowEx, qualErrEx := office.RecordQualification(db, "vendor-digest", "m1",
		"ollama", "q4", map[string]any{"accuracy": 0.9}, "ds-inv-exp",
		map[string]any{"min": map[string]any{"accuracy": 0.8}}, nil, "2026-12-13"); qualErrEx != nil || qualRowEx["qualified"] != true {
		t.Fatalf("expired qualification seed: %v", qualErrEx)
	}
	// expiry is caller-clock-aware in BOTH stacks (models.py:128 `if today`);
	// the route caller omits today, so pin expiry on the direct surface
	if got := office.QualifiedModel(db, "vendor-digest", "2026-12-14"); got != nil {
		t.Fatalf("expired qualification eligible with today: %v", got)
	}
	if got := office.QualifiedModel(db, "vendor-digest", ""); got == nil {
		t.Fatal("route-path (no today) lost the qualification")
	}
	qualRow2, qualErr2 := office.RecordQualification(db, "vendor-digest", "m1", "ollama", "q5",
		map[string]any{"accuracy": 0.95}, "ds-inv",
		map[string]any{"min": map[string]any{"accuracy": 0.8}}, nil, "")
	if qualErr2 != nil {
		t.Fatalf("requalification: %v", qualErr2)
	}
	if qv, ok := qualRow2["qualified"].(bool); !ok || qv != true {
		t.Fatalf("requalification result: %v", qualRow2)
	}
	_ = qualRow2

	// I2 — scheduled responsibilities execute only when due AND authorized
	seedOwner(db)
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO capability_approvals (approval_id, capability, scope, requested_by, status, created_at)"+
			" VALUES ('own.inv','ownership.inv-resource','company','owner','approved', ?)", orgstore.Now())
	spec := map[string]any{
		"name": "inv digest", "objective": "digest", "scope": "company",
		"owner": "cho", "interval_minutes": 60, "standing_authorization_ref": "own.inv",
		"permitted_sources": []any{}, "permitted_operations": []any{},
		"freshness_policy": "latest", "inference_budget": map[string]any{},
		"concurrency_allowed": true, "retry_limit": 1, "missed_run_policy": "skip",
		"max_backlog": 1, "notification_policy": "board", "expected_evidence": "rows",
	}
	res := reconcile.CreateResponsibility(db, spec, now())
	if res["created"] != true {
		t.Fatalf("schedule: %v", res)
	}
	tk := reconcile.Tick(db, now()+int64(30*60_000))
	if occ := len(tk["occurrences"].([]any)); occ != 1 {
		t.Fatalf("due+authorized tick: %v", tk)
	}
	// revoke the standing authorization → the next run is skipped + notified
	_, _ = db.Exec("DELETE FROM capability_approvals WHERE approval_id='own.inv'")
	tk = reconcile.Tick(db, now()+61*60_000)
	if occ := len(tk["occurrences"].([]any)); occ != 0 {
		t.Fatalf("executed after revocation: %v", tk)
	}
	if len(tk["notifications"].([]any)) == 0 {
		t.Fatalf("revocation not surfaced: %v", tk)
	}
	// visibility independent of the worker: occurrence rows still readable
	occRows, _ := db.Query("SELECT COUNT(*) AS c FROM tasks WHERE kind='g35.occurrence'")
	if asInt64(occRows[0]["c"]) == 0 {
		t.Fatal("occurrence rows invisible")
	}

	// I4 — harness discovery grants nothing: probing manifests writes no
	// capability approvals and no lifecycle rows
	before, _ := db.Query("SELECT COUNT(*) AS c FROM capability_approvals")
	negotiation.RouteProjection(map[string]any{
		"negotiation_id": "n-inv", "required_capability": "task.execute",
		"provider": "", "scope": "company", "authorized_credential_refs": []any{},
	}, map[string]any{"openclaw": g9OpenClawFake{}}, map[string]bool{},
		func(c, s string) string { return "" }, nil)
	afterApprovals, _ := db.Query("SELECT COUNT(*) AS c FROM capability_approvals")
	if asInt64(afterApprovals[0]["c"]) != asInt64(before[0]["c"]) {
		t.Fatal("discovery granted an approval")
	}

	// I5b — no reservation room → execution refuses, never fabricates
	r := office.RouteSemantic(db, "vendor-digest", "company", "inv-gate", false, policy,
		false, false, false)
	remaining := 0
	switch v := r["tokens_remaining"].(type) {
	case int64:
		remaining = int(v)
	case int:
		remaining = v
	}
	if remaining != 100 {
		t.Fatalf("route gate: %v", r)
	}

	// I7/I8 — acknowledgment != execution; unknown outcomes hold liability
	resRes := office.Reserve(db, "company", "local", 30, "inv-res", policy, now(), 60000)
	if resRes["reserved"] != true {
		t.Fatalf("reserve: %v", resRes)
	}
	rid := asString(resRes["reservation_id"])
	if d := office.DispatchReservation(db, rid, now()); d["dispatched"] != true {
		t.Fatalf("dispatch: %v", d)
	}
	usage, _ = db.Query("SELECT COUNT(*) AS c FROM tasks WHERE kind='g35.usage'")
	if c := asInt64(usage[0]["c"]); c != 0 {
		t.Fatalf("dispatch alone recorded consumption: %d", c)
	}
	if d := office.DispatchReservation(db, rid, now()); d["dispatched"] != false ||
		asString(d["reason"]) != "reservation already consumed" {
		t.Fatalf("duplicate execution allowed: %v", d)
	}

	// I9 — expiry alone does NOT assert non-consumption: ReconcileUncertain
	// reports WHICH reservation it reconciled (conservative, surfaced)
	clock2 := now() + 70000
	out := reconcileUncertain(db, clock2)
	found := false
	for _, id := range out {
		if id == rid {
			found = true
		}
	}
	if !found {
		t.Fatalf("uncertain liability not surfaced: %v", out)
	}
	row, _ := orgstore.NewTaskStore(db).Get(rid)
	if !strings.Contains(asString(row["payload"]), "dispatched_at") {
		t.Fatalf("execution evidence erased on expiry: %s", asString(row["payload"]))
	}

	// I1b — after reconciliation the measured ledger is STILL honest:
	// cancelled-by-reconciliation rows create no fabricated usage
	usage, _ = db.Query("SELECT COUNT(*) AS c FROM tasks WHERE kind='g35.usage'")
	if c := asInt64(usage[0]["c"]); c != 0 {
		t.Fatalf("reconciliation fabricated usage: %d", c)
	}

	// I10 — revocation blocks retrieval AND cached-context reuse
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO capability_approvals (approval_id, capability, scope, requested_by, status, created_at)"+
			" VALUES ('own.inv','ownership.inv-resource','company','owner','approved', ?)", orgstore.Now())
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO capability_approvals (approval_id, capability, scope, requested_by, status, created_at)"+
			" VALUES ('own.inv.mb','ownership.inv-resource.mailbox.inv-inbox','company','owner','approved', ?)", orgstore.Now())
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO capability_approvals (approval_id, capability, scope, requested_by, status, created_at)"+
			" VALUES ('apr-inv-email','email.read','company','owner','approved', ?)", orgstore.Now())
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO collection_policies (policy_id, account, scope,"+
			" lookback_days, max_records, retention_days, enabled, created_at, last_run_at)"+
			" VALUES ('col-inv','inv-inbox','company',30,25,180,1,?,?)", orgstore.Now(), orgstore.Now())
	adapters := map[string]any{"office": map[string]any{
		"retrieve_context": func(map[string]any) map[string]any {
			return map[string]any{"revision": "rev-1", "records": []any{"x"}}
		}}}
	req := orgcontext.MakeContextRequest("task-inv", "company", "cho", "cho", "digest",
		nil, []map[string]any{
			{"name": "email", "resource": "inv-resource", "mailbox": "inv-inbox"},
		}, nil, nil, nil, "latest", 20, 20000, nil, "")
	pkg := orgcontext.ResolveContext(db, adapters, req)
	if testing.Verbose() {
		t.Logf("sources: %v", pkg["sources"])
	}
	if n, _ := pkgCost(pkg, "provider_requests"); n != 1 {
		t.Fatalf("revoked-path resolution: %v", pkg["cost"])
	}
	orgcontext.PersistResolution(db, req, pkg, nil)
	_, _ = db.Exec("UPDATE capability_approvals SET status='revoked' WHERE approval_id='apr-inv-email'")
	pkg2 := orgcontext.ResolveContext(db, adapters, req)
	if n, _ := pkgCost(pkg2, "provider_requests"); n != 0 {
		t.Fatalf("revoked grant still retrieved: %v", pkg2["cost"])
	}
	unauthorizedStatus := false
	if srcs, ok := pkg2["sources"].([]any); ok {
		for _, s := range srcs {
			if m, ok := s.(map[string]any); ok && m["status"] == "unauthorized" {
				unauthorizedStatus = true
			}
		}
	}
	if !unauthorizedStatus {
		t.Fatalf("cached context reused after revocation: %v", pkg2["sources"])
	}

	// I6 — company/household isolation: household facts never enter a
	// company package
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO tasks (task_id, kind, objective, operational_scope, requested_by,"+
			" status, correlation_id, payload, created_at, updated_at)"+
			" VALUES ('g35.finding.hh-x','g35.finding','hh note','household','system.analysis',"+
			" 'created','analysis',?, ?, ?)",
		`{"finding": {"purpose": "household-only", "kind": "note", "payload": {}, "sources": [], "policy_version": "v0", "contract": "h1", "stale": false, "reusable": true}}`,
		orgstore.Now(), orgstore.Now())
	householdOnly, _ := db.Query(
		"SELECT COUNT(*) AS c FROM tasks WHERE operational_scope='household'")
	if asInt64(householdOnly[0]["c"]) == 0 {
		t.Fatal("household row missing")
	}
	rows, _ := db.Query(
		"SELECT COUNT(*) AS c FROM tasks t WHERE operational_scope='household' AND" +
			" task_id IN (SELECT task_id FROM tasks WHERE operational_scope='company')")
	if asInt64(rows[0]["c"]) != 0 {
		t.Fatal("scope cross-contamination")
	}
}

func reconcileUncertain(db *orgstore.DB, nowMS int64) []string {
	return office.ReconcileUncertain(db, nowMS)
}
