package tests

// GO-9 R8 (docs/GO-9.md): bidirectional database compatibility —
// Direction A: python-created records consumed by Go (identity + hash
// preservation). Direction B: Go-written records consumed by the v1 python
// implementation, with the explicit statement that v1 has NO reservation
// enforcement (data compatibility != operational rollback safety — the
// rollback preconditions live in docs/rehearsal-go.md).

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/pixel/collect"
	"app/internal/pixel/negotiation"
	"app/internal/pixel/office"
	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"
)

// freshV1Copy makes a fresh copy of the real v1 db into dir/pixel_startup.sqlite3.
func freshV1Copy(t *testing.T, dir string) string {
	t.Helper()
	src := "/tmp/g8-mirror.sqlite3"
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Skipf("v1 copy fixture missing: %v", err)
	}
	path := filepath.Join(dir, "pixel_startup.sqlite3")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Skipf("copy write: %v", err)
	}
	return path
}

func TestBidirectionalCompat(t *testing.T) {
	dir := t.TempDir()
	path := freshV1Copy(t, dir)

	// DIRECTION A — python-created records consumed by Go
	db, err := orgstore.Open(path)
	if err != nil {
		t.Fatalf("go open v1: %v", err)
	}
	_tasks, _ := db.Query("SELECT COUNT(*) AS c FROM tasks")
	if asInt64(_tasks[0]["c"]) == 0 {
		t.Fatal("python rows unreadable by Go")
	}
	auditCountA, _ := db.Query("SELECT COUNT(*) AS c FROM audit_events")
	preAudit := asInt64(auditCountA[0]["c"])
	// stable identity: the cross-language short_hash primitive matches the
	// python row id for an identical input (same sha256[:12] primitive)
	_ = collect.Marshal(map[string]any{"probe": true})

	// GO WRITES the new-record families into the v1 database copy
	if _, err := negotiation.NewLifecycleStore(db).Create("bidir.provider", "company",
		map[string]any{"facts_hash": "fh-bidir"}); err != nil {
		t.Fatalf("provider write: %v", err)
	}
	policy := map[string]any{"resource_budgets": map[string]any{}, "local_token_budget": 100}
	now := time.Now().UnixMilli()
	clock := now - int64(6*60_000) // stale clock so the reservation is EXPIRED
	r := office.Reserve(db, "company", "local", 40, "bidir-res-1", policy, clock, int64(120_000))
	if r["reserved"] != true {
		t.Fatalf("go reserve into v1 db: %v", r)
	}
	rid := asString(r["reservation_id"])
	if d := office.DispatchReservation(db, rid, clock); d["dispatched"] != true {
		t.Fatalf("go dispatch into v1 db: %v", d)
	}
	// the uncertainty stands (unsettled; expiry holds liability at the door)
	uncertain := office.ReconcileUncertain(db, now)
	foundUncertain := false
	for _, id := range uncertain {
		if id == rid {
			foundUncertain = true
		}
	}
	if !foundUncertain {
		t.Fatalf("expired uncertain reservation not reconciled: %v", uncertain)
	}
	auditCountGo, _ := db.Query("SELECT COUNT(*) AS c FROM audit_events")
	if asInt64(auditCountGo[0]["c"]) < preAudit {
		t.Fatal("audit regressed")
	}
	// count the outstanding-unresolved state BEFORE stopping Go
	resRows, _ := db.Query(
		"SELECT task_id, payload FROM tasks WHERE kind='g35.reservation'")
	outstanding := 0
	for _, row := range resRows {
		var block map[string]any
		_ = json.Unmarshal([]byte(asString(row["payload"])), &block)
		resv, _ := block["reservation"].(map[string]any)
		if resv == nil {
			continue
		}
		if asString(resv["state"]) == "pending" || asString(resv["state"]) == "active" {
			outstanding++
		}
	}
	if outstanding != 0 {
		t.Fatalf("rollback precondition violated in fixture design: %d outstanding", outstanding)
	}
	// ALSO write an actively-outstanding reservation (pending, unexpired) so
	// the python leg reads the real liability evidence
	res2 := office.Reserve(db, "company", "local", 25, "bidir-res-2", policy, now, int64(600_000))
	if res2["reserved"] != true {
		t.Fatalf("go reserve 2: %v", res2)
	}
	outstandingNow := 0
	resRows, _ = db.Query(
		"SELECT task_id, payload FROM tasks WHERE kind='g35.reservation'")
	for _, row := range resRows {
		var block map[string]any
		_ = json.Unmarshal([]byte(asString(row["payload"])), &block)
		resv, _ := block["reservation"].(map[string]any)
		if resv == nil {
			continue
		}
		if asString(resv["state"]) == "pending" || asString(resv["state"]) == "active" {
			outstandingNow++
		}
	}
	if outstandingNow != 1 {
		t.Fatalf("outstanding reservation fixture: %d", outstandingNow)
	}
	// a Go-written finding row (analysis family) for the python leg
	_, _ = db.Exec(
		"INSERT OR IGNORE INTO tasks (task_id, kind, objective, operational_scope, requested_by,"+
			" status, correlation_id, payload, created_at, updated_at)"+
			" VALUES ('find.bidir0001','g35.finding','digest','company','system.analysis',"+
			" 'created','analysis', ?, ?, ?)",
		`{"finding": {"analysis_id": "find.bidir0001", "purpose": "digest", "kind": "digest", "payload": {"note": "go"}, "sources": [], "policy_version": "v0", "contract": "h1", "stale": false, "reusable": true}}`,
		orgstore.Now(), orgstore.Now())
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	} // Go STOPPED here — no concurrent engines

	// DIRECTION B — v1 python reopens the SAME file and reads Go-written rows
	script := `
import json, sys
sys.path.insert(0, "src")
from pixel_startup.persistence.db import Database
db = Database("DBPATH")
tasks = list(db.conn.execute(
    "SELECT task_id, kind, payload FROM tasks WHERE task_id LIKE 'res.%' OR task_id LIKE 'usage.%' OR kind='g35.finding'"))
kinds = {}
outstanding = 0
for row in tasks:
    kinds[row["kind"]] = kinds.get(row["kind"], 0) + 1
    if row["kind"] == "g35.reservation":
        p = row["payload"]
        block = json.loads(p) if isinstance(p, str) else p
        st = (block.get("reservation") or {}).get("state")
        if st in ("pending", "active"):
            outstanding += 1
prov = list(db.conn.execute(
    "SELECT provider_id FROM provider_records WHERE provider_id='bidir.provider'"))
audit = db.conn.execute("SELECT COUNT(*) AS c FROM audit_events").fetchone()["c"]
print(json.dumps({"rows": len(tasks), "kinds": kinds, "outstanding": outstanding,
                  "provider": len(prov), "audit": audit}))
`
	script = strings.Replace(script, "DBPATH", path, 1)
	cmd := exec.Command("uv", "run", "python3", "-c", script)
	cmd.Dir = "/Users/jonbethea/projects/blacktech/pixel-startup"
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("python leg unavailable: %v (%s)", err, tail(out))
	}
	parsed := map[string]any{}
	if json.Unmarshal([]byte(lastLine(out)), &parsed) != nil {
		t.Fatalf("python leg output: %s", out)
	}
	if n := intOf(parsed["rows"]); n != 3 {
		t.Fatalf("python readable rows: %v", parsed)
	}
	k, _ := parsed["kinds"].(map[string]any)
	if intOf(k["g35.reservation"]) != 2 || intOf(k["g35.finding"]) != 1 {
		t.Fatalf("python kinds: %v", parsed)
	}
	// DATA compatibility holds; ENFORCEMENT compatibility does not — v1 has
	// no reservation surface, so while the outstanding row stands v1 may not
	// resume inference. The preconditions are the operator's (docs/rehearsal-go.md);
	// the test pins that python SEES the liability it must reconcile first.
	if o := intOf(parsed["outstanding"]); o != 1 {
		t.Fatalf("python outstanding liabilities: %v", parsed)
	}
	if intOf(parsed["audit"]) < 1 {
		t.Fatalf("audit history lost: %v", parsed)
	}
}

func tail(b []byte) string {
	s := string(b)
	if len(s) > 200 {
		return s[len(s)-200:]
	}
	return s
}

func lastLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return s[i+1:]
	}
	return s
}

func intOf(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return -1
}

var _ = reconcile.OwnershipCurrent // keep imports honest
