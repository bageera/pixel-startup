package tests

// GO-5 lifecycle regression battery (docs/GO-5.md): evidence preservation,
// unchanged-fact reuse, authority-change invalidation and the "unrelated
// providers stay untouched" pin — library-level (the route battery covers the
// HTTP surface over the same stores). v1 semantics: each discovery turn needs
// its OWN authorized bootstrap row; a completed row refuses re-discovery.

import (
	"path/filepath"
	"testing"

	"app/internal/pixel/negotiation"
	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"
)

func TestDiscoverLifecycleRegression(t *testing.T) {
	db, err := orgstore.Open(filepath.Join(t.TempDir(), "lr.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	audit := orgstore.NewAuditStore(db)
	adapters := map[string]any{"openclaw": &fakeOpenclaw{online: true}, "hermes": &fakeHermes{}}
	tasks := orgstore.NewTaskStore(db)
	row := func(id string) {
		if _, err := tasks.Create(map[string]any{
			"task_id": id, "kind": "g35.bootstrap", "objective": "discover",
			"operational_scope": "company", "requested_by": "owner",
			"status": "authorized", "correlation_id": "d", "payload": map[string]any{"step": 2},
		}); err != nil {
			t.Fatal(err)
		}
	}

	// unrelated provider: seeded g34 row must stay touch-for-touch identical
	lc := negotiation.NewLifecycleStore(db)
	_, _ = lc.Create("g34.comms.email", "company", nil)
	_, _ = lc.Transition("g34.comms.email", "configured_unverified",
		map[string]any{"verification_freshness": true},
		map[string]any{"config_revision": "seeded-1", "verified_at": "2026-11-01T00:00:00Z"})
	before, _ := lc.Get("g34.comms.email")

	row("d1")
	if res := reconcile.DiscoverResources(db, adapters, audit, "d1", "owner"); res["discovered"] != true {
		t.Fatalf("discover: %v", res)
	}
	assertG35d(t, lc, "g35d.hermes.openproject", "discovered", "env")
	d1Row, _ := tasks.Get("d1")
	if asString(d1Row["status"]) != "completed" {
		t.Fatalf("bootstrap walk: %v", d1Row["status"])
	}
	dim1 := decodeMap(asString(readDims(t, db, "g35d.hermes.openproject")))

	// unchanged facts reuse the record touch-for-touch (no writes at all)
	row("d1r")
	if res := reconcile.DiscoverResources(db, adapters, audit, "d1r", "owner"); res["discovered"] != true {
		t.Fatalf("re-discover: %v", res)
	}
	dim2 := decodeMap(asString(readDims(t, db, "g35d.hermes.openproject")))
	if dim1["facts_hash"] != dim2["facts_hash"] {
		t.Fatalf("facts must be stable for unchanged claims: %v != %v", dim1["facts_hash"], dim2["facts_hash"])
	}
	after1, _ := lc.Get("g34.comms.email")
	for _, k := range []string{"state", "verification", "dimensions", "updated_at"} {
		if asString(fmtAny2(before[k])) != asString(fmtAny2(after1[k])) {
			t.Fatalf("unrelated provider changed on %s: %v -> %v", k, before[k], after1[k])
		}
	}

	// G37-E1: a changed credential authority invalidates execution eligibility
	row("d2")
	hermes := &fakeHermes{authority: "sops"}
	adapters["hermes"] = hermes
	if res := reconcile.DiscoverResources(db, adapters, audit, "d2", "owner"); res["discovered"] != true {
		t.Fatalf("authority-change discover: %v", res)
	}
	rowD2, _ := lc.Get("g35d.hermes.openproject")
	dims3 := rowD2["dimensions"].(map[string]any)
	if dims3["authority_changed"] != true || asString(rowD2["state"]) != "unavailable" {
		t.Fatalf("authority change must invalidate: state=%v dims=%v", rowD2["state"], dims3)
	}
	if dims3["authority_changed_from"] != "env" || asString(dims3["credential_authority"]) != "sops" {
		t.Fatalf("authority change details: %v", dims3)
	}

	// same-authority re-assert clears the stale flag (recovery is evidence):
	// python treats the authority SWITCH BACK as a new invalidation (sops ->
	// env changes the fact set); the flag clears only when the SAME authority
	// re-asserts, which here means leaving it at "sops" for one more turn.
	row("d3")
	if res := reconcile.DiscoverResources(db, adapters, audit, "d3", "owner"); res["discovered"] != true {
		t.Fatalf("recovery discover: %v", res)
	}
	rowD3, _ := lc.Get("g35d.hermes.openproject")
	dims4 := rowD3["dimensions"].(map[string]any)
	if dims4["authority_changed"] != false {
		t.Fatalf("recovered authority must clear the flag: %v", dims4)
	}
}

func readDims(t *testing.T, db *orgstore.DB, id string) any {
	t.Helper()
	r, _ := db.QueryOne("SELECT dimensions AS d FROM provider_records WHERE provider_id = ?", id)
	return r["d"]
}

func assertG35d(t *testing.T, lc *negotiation.ProviderLifecycleStore, id, state, authority string) {
	t.Helper()
	row, _ := lc.Get(id)
	if row == nil {
		t.Fatalf("missing %s", id)
	}
	dims := row["dimensions"].(map[string]any)
	if asString(row["state"]) != state {
		t.Fatalf("%s state: %v", id, row["state"])
	}
	if asString(dims["credential_authority"]) != authority {
		t.Fatalf("%s authority: %v", id, dims["credential_authority"])
	}
	if dims["evidence_ref"] != "task:d1" {
		t.Fatalf("%s evidence_ref: %v", id, dims["evidence_ref"])
	}
}

func fmtAny2(v any) string { return marshalAny(v) }
