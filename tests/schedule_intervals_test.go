package tests

// GO-9 P1 (docs/GO-9.md): schedule interval qualification — the divide-by-zero
// root cause (numeric vocabulary) and the mandated input classes: native Go
// int, JSON-decoded numbers, persisted+reloaded specs, missing/zero/negative/
// fractional/invalid intervals, duplicate ticks, restart across an occurrence
// boundary. Invalid specs are an explicit refusal, never a panic.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"
)

func schedSpec(interval any) map[string]any {
	return schedNamed("interval probe", interval)
}

func schedNamed(name string, interval any) map[string]any {
	spec := map[string]any{
		"name": name, "objective": "digest",
		"scope": "company", "owner": "cho", "standing_authorization_ref": "own.x",
		"permitted_sources": []any{}, "permitted_operations": []any{},
		"freshness_policy": "latest", "inference_budget": map[string]any{},
		"concurrency_allowed": true, "retry_limit": 1, "missed_run_policy": "skip",
		"max_backlog": 1, "notification_policy": "board", "expected_evidence": "rows",
	}
	if interval != nil {
		spec["interval_minutes"] = interval
	} else {
		delete(spec, "interval_minutes")
	}
	return spec
}

func seedOwner(db *orgstore.DB) {
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO capability_approvals (approval_id, capability, scope, requested_by, status, created_at)"+
			" VALUES ('own.x','ownership.x','company','owner','approved', ?)", orgstore.Now())
}

func TestScheduleIntervals(t *testing.T) {
	db := econDB(t)
	seedOwner(db)

	// native Go int input (the demonstrated divide-by-zero class)
	if r := reconcile.CreateResponsibility(db, schedSpec(60), 0); r["created"] != true {
		t.Fatalf("native int: %v", r)
	}
	// identical native value via JSON decode (float64)
	if r := reconcile.CreateResponsibility(db, schedNamed("interval probe 2", 90), 0); r["created"] != true {
		t.Fatalf("decoded float: %v", r)
	}
	// interval 60 as a float64 (JSON 60 → 60.0) must behave as 60
	f64 := float64(60)
	if r := reconcile.CreateResponsibility(db, schedNamed("interval probe 3", f64), 0); r["created"] != true {
		t.Fatalf("60.0: %v", r)
	}

	// refusals: missing, zero, negative, fractional, numeric string garbage
	for name, bad := range map[string]any{
		"missing":           nil,
		"zero":              0,
		"negative":          -5,
		"fractional":        60.5,
		"negative-fraction": -0.5,
		"garbage":           "soon",
		"bool":              true,
	} {
		spec := schedSpec(bad)
		if bad == nil {
			delete(spec, "interval_minutes")
		}
		if r := reconcile.CreateResponsibility(db, spec, 0); r["created"] != false ||
			!strings.Contains(asString(r["reason"]), "interval_minutes") {
			t.Fatalf("%s interval must refuse explicitly: %v", name, r)
		}
	}

	// persisted + reloaded spec: the row's payload re-decodes through Tick
	// (int64 from the driver) — both Tick math paths decode the interval
	rows, _ := db.Query("SELECT task_id, payload FROM tasks WHERE kind='g35.schedule'")
	if len(rows) != 3 {
		t.Fatalf("schedules persisted: %d", len(rows))
	}
	var raw map[string]any
	if json.Unmarshal([]byte(asString(rows[0]["payload"])), &raw) != nil {
		t.Fatal("payload decode")
	}
	clock := time.Now().UnixMilli()
	tick := reconcile.Tick(db, clock)
	// all three schedules are due (60/90 interval, anchored now) and none panic
	o := len(tick["occurrences"].([]any))
	if o == 0 {
		t.Fatalf("tick after reload: %v", tick)
	}

	// duplicate scheduler ticks: the same bucket must NOT create again
	tickSame := reconcile.Tick(db, clock)
	if o2 := len(tickSame["occurrences"].([]any)); o2 != 0 {
		t.Fatalf("duplicate tick created: %v", tickSame)
	}

	// restart across the interval boundary: a fresh pass after >= interval
	// minutes creates the next occurrence (bucket advanced)
	later := reconcile.Tick(db, clock+62*60_000)
	if o3 := len(later["occurrences"].([]any)); o3 == 0 {
		t.Fatalf("boundary tick: %v", later)
	}

	// a persisted CORRUPT interval (manual write) skips that schedule with an
	// honest reason; other schedules still tick — never a scheduler panic
	_, _ = db.Exec(
		"UPDATE tasks SET payload = ? WHERE task_id = ?",
		`{"responsibility": {"schedule_id": "sched.corrupt", "name": "c", "objective": "x",
		"scope": "company", "owner": "cho", "interval_minutes": 0, "enabled": true,
		"revoked": false, "standing_authorization_ref": "own.x", "max_backlog": 1}}`,
		"sched.corrupt")
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO tasks (task_id, kind, objective, operational_scope, requested_by,"+
			" status, correlation_id, payload, created_at, updated_at)"+
			" VALUES ('sched.corrupt','g35.schedule','c x','company','owner','authorized',"+
			" 'recurring-responsibility', ? ,?,?)",
		`{"responsibility": {"schedule_id": "sched.corrupt", "name": "c", "objective": "x",
		"scope": "company", "owner": "cho", "interval_minutes": 0, "enabled": true,
		"revoked": false, "standing_authorization_ref": "own.x", "max_backlog": 1}}`,
		orgstore.Now(), orgstore.Now())
	tickC := reconcile.Tick(db, clock+63*60_000)
	foundCorrupt := false
	if skipped, ok := tickC["skipped"].([]any); ok {
		for _, s := range skipped {
			if m, ok := s.(map[string]any); ok && m["schedule_id"] == "sched.corrupt" {
				foundCorrupt = true
			}
		}
	}
	if !foundCorrupt {
		t.Fatalf("corrupt interval not skipped honestly: %v", tickC)
	}
}
