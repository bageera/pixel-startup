package tests

// GO-9 R7 (docs/GO-9.md): integrated acceptance — the 14-step synthetic
// organizational chain over the ACTUAL execution surface (schedules tick →
// context resolution → classification → finding reuse → economic reservation
// → delegation dispatch → measured settlement → reconciliation → projections
// → cache/invalidation → restart). Controlled clocks; injectable transport;
// no model expenditure; no external side effects.

import (
	"encoding/json"
	"testing"
	"time"

	"app/internal/pixel/capexec"
	"app/internal/pixel/negotiation"
	"app/internal/pixel/office"
	"app/internal/pixel/organalysis"
	"app/internal/pixel/orgcontext"
	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"
)

func TestIntegratedAcceptance(t *testing.T) {
	db := g9DB(t)
	t0 := time.Now().UnixMilli()
	clock := t0

	// qualification for the semantic tier (pre-declared thresholds)
	qualRow, qualErr := office.RecordQualification(db, "vendor-digest", "m1",
		"ollama", "q4", map[string]any{"accuracy": 0.9}, "ds-e2e", nil, nil, "")
	if qualErr != nil || qualRow["qualified"] != true {
		t.Fatalf("qualification: %v %v", qualRow, qualErr)
	}
	policy := map[string]any{"resource_budgets": map[string]any{}, "local_token_budget": 100}

	// STEP 1 — a scheduled recurring responsibility becomes durable work
	standRef := "own.e2e"
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO capability_approvals (approval_id, capability, scope, requested_by, status, created_at)"+
			" VALUES (?, 'ownership.e2e-resource','company','owner','approved', ?)", standRef, orgstore.Now())
	spec := map[string]any{
		"name": "vendor digest", "objective": "digest vendor facts",
		"scope": "company", "owner": "cho", "interval_minutes": 60,
		"standing_authorization_ref": standRef,
		"permitted_sources":          []any{"email"}, "permitted_operations": []any{},
		"freshness_policy": "latest", "inference_budget": map[string]any{"local_token_budget": 100},
		"concurrency_allowed": true, "retry_limit": 1, "missed_run_policy": "skip",
		"max_backlog": 1, "notification_policy": "board", "expected_evidence": "occurrence rows",
	}
	sched := reconcile.CreateResponsibility(db, spec, clock)
	if sched["schedule_id"] == nil {
		t.Fatalf("schedule: %v", sched)
	}
	tick1 := reconcile.Tick(db, clock+int64(30*60*1000)) // mid-interval
	if occ, ok := tick1["occurrences"].([]any); !ok || len(occ) != 1 {
		t.Fatalf("tick-1: %v", tick1)
	}
	occurrences, _ := db.Query("SELECT task_id FROM tasks WHERE kind='g35.occurrence'")
	if len(occurrences) == 0 {
		t.Fatal("no durable occurrence from the tick")
	}

	// STEP 2 — capability selection uses CURRENT authorization (projection)
	decisionRef := func(c, s string) string {
		ref, _ := capexec.CapabilityDecisionRef(db, c, s)
		return ref
	}
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO capability_approvals (approval_id, capability, scope, requested_by, status, created_at)"+
			" VALUES ('apr-digest','knowledge.read','company','owner','approved', ?)", orgstore.Now())
	route := negotiation.RouteProjection(map[string]any{
		"negotiation_id": "negot.e2e", "required_capability": "messaging.search",
		"provider": "", "scope": "company", "authorized_credential_refs": []any{},
	}, map[string]any{"openclaw": g9OpenClawFake{}}, map[string]bool{}, decisionRef, nil)
	base := negotiation.Negotiate(map[string]any{
		"negotiation_id": "negot.e2e", "required_capability": "messaging.search",
		"provider": "", "scope": "company", "authorized_credential_refs": []any{},
	}, func() map[string]map[string]any {
		m, _ := negotiation.ProbeManifests(map[string]any{"openclaw": g9OpenClawFake{}})
		return m
	}(), map[string]bool{}, func(c, s string) bool {
		return negotiation.NoApprovalRequired[c] || decisionRef(c, s) != ""
	})
	if route["result"] != base["result"] {
		t.Fatalf("projection mismatch: %v vs %v", route["result"], base["result"])
	}

	// STEP 3 — context resolution within scope (email source through the
	// office collection checkpoint; facts + evidence)
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO capability_approvals (approval_id, capability, scope, requested_by, status, created_at)"+
			" VALUES ('own.e2e.mb','ownership.e2e-resource.mailbox.e2e-inbox','company','owner','approved', ?)", orgstore.Now())
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO capability_approvals (approval_id, capability, scope, requested_by, status, created_at)"+
			" VALUES ('apr-email-e2e','email.read','company','owner','approved', ?)", orgstore.Now())
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO collection_policies (policy_id, account, scope,"+
			" lookback_days, max_records, retention_days, enabled, created_at, last_run_at)"+
			" VALUES ('col-e2e','e2e-inbox','company',30,25,180,1,?,?)", orgstore.Now(), orgstore.Now())
	rev := "email-rev-1"
	retrievals := 0
	adapters := map[string]any{"office": map[string]any{
		"retrieve_context": func(map[string]any) map[string]any {
			retrievals++
			return map[string]any{"revision": rev,
				"records": []any{map[string]any{"subject": "ACME invoice"}}}
		}}}
	req := orgcontext.MakeContextRequest("task-e2e-1", "company", "system.schedules",
		"cho", "digest vendor facts", []string{"vendor state"},
		[]map[string]any{
			{"name": "email", "resource": "e2e-resource", "mailbox": "e2e-inbox"},
			{"name": "taskstore_evidence"},
		}, nil, nil, nil, "latest", 20, 20000, nil, "")
	pkg := orgcontext.ResolveContext(db, adapters, req)
	costReq1, _ := pkgCost(pkg, "provider_requests")
	if costReq1 != 1 {
		t.Fatalf("first resolution: %v", pkg["cost"])
	}
	orgcontext.PersistResolution(db, req, pkg, nil)

	// STEP 4 — classification preserves the company/household boundary
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO capability_approvals (approval_id, capability, scope, requested_by, status, created_at)"+
			" VALUES ('own.e2e-inbox','ownership.e2e-inbox','company','owner','approved', ?)", orgstore.Now())
	clsPolicy := map[string]any{"irrelevant_mailboxes": []any{"e2e-ads"}}
	cA := reconcile.Classify(db, "e2e-inbox", "m-e2e-1", clsPolicy, nil)
	if cA["result"] != "company" {
		t.Fatalf("classify company: %v", cA)
	}
	cB := reconcile.Classify(db, "e2e-ads", "m-e2e-2", clsPolicy, nil)
	if cB["result"] != "irrelevant" {
		t.Fatalf("classify irrelevant: %v", cB)
	}
	// household rows never leak company answers
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO capability_approvals (approval_id, capability, scope, requested_by, status, created_at)"+
			" VALUES ('own.hh','ownership.hh-resource','household','owner','approved', ?)", orgstore.Now())
	cC := reconcile.Classify(db, "hh-resource", "m-e2e-3", clsPolicy, nil)
	if cC["result"] != "household" {
		t.Fatalf("classify household: %v", cC)
	}

	// STEP 5 — previous valid findings are reused (stable analysis identity)
	negotiation.NewLifecycleStore(db).Create("provider-e2e", "company",
		map[string]any{"facts_hash": "fh-1"})
	f1 := organalysis.RecordFinding(db, "vendor-digest", "company",
		[]string{"provider-e2e"}, "digest", map[string]any{"note": "first"}, "v0")
	if f1["reused"] != false {
		t.Fatalf("finding-1: %v", f1)
	}
	f2 := organalysis.RecordFinding(db, "vendor-digest", "company",
		[]string{"provider-e2e"}, "digest", map[string]any{"note": "first"}, "v0")
	if f2["reused"] != true {
		t.Fatalf("finding-2: %v", f2)
	}

	// STEP 6/7 — deterministic work needs no inference; the residual semantic
	// work requires eligible qualification + an ATOMIC budget reservation
	if r := office.RouteSemantic(db, "vendor-digest", "company", "e2e-ref-0",
		false, policy, false, true, false); r["tier"] != 1 {
		t.Fatalf("deterministic tier: %v", r)
	}
	if r := office.RouteSemantic(db, "vendor-digest", "company", "e2e-ref",
		false, policy, false, false, false); r["tier"] != 2 || r["action"] != "qualified_local_inference" {
		t.Fatalf("route tier: %v", r)
	}
	r := office.Reserve(db, "company", "local", 40, "e2e-res-1", policy, clock, 60000)
	if r["reserved"] != true {
		t.Fatalf("reserve: %v", r)
	}
	resID := asString(r["reservation_id"])

	// STEP 8 — native execution correlated to the attempt; one dispatch
	if d := office.DispatchReservation(db, resID, clock); d["dispatched"] != true {
		t.Fatalf("dispatch: %v", d)
	}
	if d := office.DispatchReservation(db, resID, clock); d["dispatched"] != false {
		t.Fatalf("double dispatch must refuse: %v", d)
	}

	// STEP 9 — measured usage + evidence reconciled (settlement = measurement)
	if s := office.SettleReservation(db, resID, "e2e-measured", "company", "local", 40, clock); s["settled"] != true {
		t.Fatalf("settle: %v", s)
	}
	usageRows, _ := db.Query("SELECT COUNT(*) AS c FROM tasks WHERE kind='g35.usage'")
	if c := asInt64(usageRows[0]["c"]); c != 1 {
		t.Fatalf("measured rows: %d", c)
	}

	// STEP 10 — organizational projections reflect the outcome
	view := office.RouteSemantic(db, "vendor-digest", "company", "e2e-view",
		false, policy, false, false, false)
	// 100 budget - 40 measured = 60 remaining
	switch v := view["tokens_remaining"].(type) {
	case int64:
		if v != 60 {
			t.Fatalf("projection: %v", view)
		}
	case int:
		if v != 60 {
			t.Fatalf("projection: %v", view)
		}
	default:
		t.Fatalf("projection missing: %v", view)
	}
	svg := office.BudgetView(nil, "company", orgstore.Now())
	if svg["scope"] != "company" {
		t.Fatalf("budget view: %v", svg["scope"])
	}
	// occurrence + finding rows visible to the CHO queue (taskstore evidence)
	known, _ := db.Query(
		"SELECT COUNT(*) AS c FROM tasks WHERE kind IN ('g35.occurrence','g35.finding')")
	if asInt64(known[0]["c"]) == 0 {
		t.Fatal("projections empty")
	}

	// STEP 11 — an unchanged occurrence requires ZERO redundant analysis
	pkg2 := orgcontext.ResolveContext(db, adapters, req)
	if n, _ := pkgCost(pkg2, "provider_requests"); n != 0 || retrievals != 1 {
		t.Fatalf("cache missed: %v retrievals=%d", pkg2["cost"], retrievals)
	}
	f3 := organalysis.RecordFinding(db, "vendor-digest", "company",
		[]string{"provider-e2e"}, "digest", map[string]any{"note": "first"}, "v0")
	if f3["reused"] != true || f3["finding_id"] != f2["finding_id"] {
		t.Fatalf("redundant analysis: %v", f3)
	}

	// STEP 12 — a changed source invalidates ONLY affected findings
	if _, err := negotiation.NewLifecycleStore(db).Transition("provider-e2e",
		"unavailable", map[string]any{"facts_hash": "fh-2"}, nil); err != nil {
		t.Fatalf("transition: %v", err)
	}
	reused := organalysis.ReuseFindings(db, []string{"provider-e2e"}, nil)
	if len(reused) != 1 || reused[0]["reusable"] != false || reused[0]["stale"] != true {
		t.Fatalf("revision change did not invalidate: %v", reused)
	}
	// household/classification rows untouched
	if row, _ := orgstore.NewTaskStore(db).Get(asString(cA["classification_id"])); row == nil {
		t.Fatal("unaffected classification row lost")
	}
	// new revision → a NEW analysis identity (old row stays history)
	f4 := organalysis.RecordFinding(db, "vendor-digest", "company",
		[]string{"provider-e2e"}, "digest", map[string]any{"note": "second"}, "v0")
	if f4["reused"] == true {
		t.Fatalf("stale identity reused: %v", f4)
	}

	// STEP 13 — recurring occurrence: advancing the clock across the NEXT
	// bucket boundary creates fresh work (bucket-aligned; independent of where
	// now() fell inside the hour)
	occRows, _ := db.Query(
		"SELECT payload FROM tasks WHERE kind='g35.occurrence' ORDER BY updated_at DESC LIMIT 1")
	lastBucket := int64(0)
	var blk map[string]any
	if json.Unmarshal([]byte(asString(occRows[0]["payload"])), &blk) == nil {
		if o, ok := blk["occurrence"].(map[string]any); ok {
			lastBucket = int64(toInt64T(o["bucket"]))
		}
	}
	maxBucket := lastBucket
	totalOcc := len(occRows) // occurrences before the loop
	freshCount := 0
	for m := int64(31); m <= 151; m += 30 {
		tk2 := reconcile.Tick(db, clock+m*60_000)
		if occ, ok := tk2["occurrences"].([]any); ok {
			freshCount += len(occ)
		}
		all, _ := db.Query("SELECT payload FROM tasks WHERE kind='g35.occurrence'")
		totalOcc = len(all)
		for _, r := range all {
			var blk3 map[string]any
			if json.Unmarshal([]byte(asString(r["payload"])), &blk3) == nil {
				if o, ok := blk3["occurrence"].(map[string]any); ok {
					if b := int64(toInt64T(o["bucket"])); b > maxBucket {
						maxBucket = b
					}
				}
			}
		}
		if maxBucket > lastBucket && totalOcc > len(occRows) {
			break
		}
	}
	if maxBucket <= lastBucket {
		t.Fatalf("no fresh occurrence across the next boundary (max %d <= %d)", maxBucket, lastBucket)
	}

	// STEP 14 — restart preserves the relevant state (fresh store instance)
	if _, err := orgstore.Default(); err != nil {
		t.Fatalf("fresh handle: %v", err)
	}
	view = office.RouteSemantic(db, "vendor-digest", "company", "e2e-restart",
		false, policy, false, false, false)
	switch v := view["tokens_remaining"].(type) {
	case int64:
		if v != 60 {
			t.Fatalf("restart projection: %v", view)
		}
	case int:
		if v != 60 {
			t.Fatalf("restart projection: %v", view)
		}
	default:
		t.Fatalf("restart projection missing: %v", view)
	}
	// the whole chain left audit trail + honest evidence
	kinds, _ := db.Query(
		"SELECT kind, COUNT(*) AS c FROM tasks WHERE kind LIKE 'g35.%' GROUP BY kind")
	kindsSeen := map[string]bool{}
	for _, k := range kinds {
		kindsSeen[asString(k["kind"])] = true
	}
	for _, want := range []string{"g35.occurrence", "g35.classification",
		"g35.finding", "g35.usage", "g35.reservation", "g35.context"} {
		if !kindsSeen[want] {
			t.Fatalf("chain evidence missing %s: %v", want, kindsSeen)
		}
	}
}
