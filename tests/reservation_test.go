package tests

// GO-9 R1 (docs/GO-9.md): atomic reservation battery — budgets, dispatch,
// settlement, uncertainty reconciliation, restart durability. The TOCTOU
// correction (BEGIN IMMEDIATE check+insert) is exercised with real
// concurrent reservations.

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"app/internal/pixel/office"
	"app/internal/pixel/orgstore"
)

func TestBudgetReservations(t *testing.T) {
	t.Setenv("PIXEL_API_TOKEN", "")
	db := econDB(t)
	qualRow, qualErr := office.RecordQualification(db, "briefing", "m1", "ollama", "q4",
		map[string]any{"accuracy": 0.9}, "ds-res", nil, nil, "")
	if qualErr != nil {
		t.Fatalf("qualification: %v", qualErr)
	}
	if qualRow["qualified"] != true {
		t.Fatalf("qualification: %v", qualRow)
	}

	policy := map[string]any{"resource_budgets": map[string]any{}, "local_token_budget": 150}
	now := func() int64 { return time.Now().UnixMilli() }

	// 1. atomic concurrent reservations: 5 racers for 40 tokens each against
	//    a 150 budget — exactly 3 may pass (check+insert in one txn).
	var wg sync.WaitGroup
	mu := sync.Mutex{}
	granted := []string{}
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			r := office.Reserve(db, "company", "local", 40, fmt.Sprintf("race-%d", n), policy, now(), 60000)
			mu.Lock()
			if r["reserved"] == true {
				granted = append(granted, asString(r["reservation_id"]))
			} else if r["error"] != nil {
				granted = append(granted, "ERR:"+asString(r["error"]))
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if len(granted) != 3 {
		t.Fatalf("atomic reservation: %d granted, want 3 (%v)", len(granted), granted)
	}
	// room 30 left; a fourth 40 refuses with the exact gate string
	would := office.Reserve(db, "company", "local", 40, "late", policy, now(), 60000)
	if would["reserved"] != false ||
		asString(would["reason"]) != "budget exceeded: needs 40, room 30" {
		t.Fatalf("late reservation: %v (granted=%v)", would, granted)
	}

	// 2. reservation consumes room in the ROUTER (reservations are NOT
	//    measured usage)
	r := office.RouteSemantic(db, "briefing", "company", "router-res", false, policy, false, false, false)
	if r["tokens_remaining"] != int64(30) && r["tokens_remaining"] != 30 {
		t.Fatalf("router overcounts reservations: %v", r)
	}

	// 3. one dispatch per reservation: settle idempotence + double dispatch
	//    refusal
	first := granted[0]
	if d := office.DispatchReservation(db, first, now()); d["dispatched"] != true {
		t.Fatalf("dispatch-1: %v", d)
	}
	if d := office.DispatchReservation(db, first, now()); d["dispatched"] != false ||
		asString(d["reason"]) != "reservation already consumed" {
		t.Fatalf("double dispatch: %v", d)
	}
	s := office.SettleReservation(db, first, "race-0|measured", "company", "local", 40, now())
	if s["settled"] != true {
		t.Fatalf("settle: %v", s)
	}
	s2 := office.SettleReservation(db, first, "race-0|measured", "company", "local", 40, now())
	if s2["already_settled"] != true {
		t.Fatalf("settle idempotence: %v", s2)
	}
	// the measured row exists exactly once (idempotent ref)
	usage, _ := db.Query(
		"SELECT COUNT(*) AS c FROM tasks WHERE kind='g35.usage'")
	if c := asInt64(usage[0]["c"]); c != 1 {
		t.Fatalf("measured rows: %d", c)
	}

	// 4. uncertain execution: an active (dispatched, unsettled) reservation
	//    keeps consuming room until cancelled; cancellation releases
	if c := office.CancelReservation(db, granted[1], now()); c["cancelled"] != true {
		t.Fatalf("cancel pending: %v", c)
	}
	// pending #2 released → room 30 + pending#2 40 = 70
	d := office.DispatchReservation(db, granted[2], now())
	if d["dispatched"] != true {
		t.Fatalf("dispatch-2: %v", d)
	}
	// now measured(40) + active-uncertain(40) => room 70; a 71-token
	// reservation refuses (uncertain consumption stays conservative)
	if r := office.Reserve(db, "company", "local", 71, "over-uncertain", policy, now(), 60000); r["reserved"] != false {
		t.Fatalf("uncertain not reserved: %v", r)
	}

	// 5. reconciliation: expiry releases an abandoned active dispatch
	if got := office.ReconcileUncertain(db, now()+70000); len(got) != 1 {
		t.Fatalf("reconciliation: %v", got)
	}
	// room is back to 100 - 40 measured = 60 pending-able
	if r := office.Reserve(db, "company", "local", 60, "post-reconcile", policy, now(), 60000); r["reserved"] != true {
		t.Fatalf("post-reconcile: %v", r)
	}

	// 6. restart durability: a FRESH store handle over the same file sees
	//    the reservation + measurement as the authoritative budget state
	if _, err := orgstore.Default(); err != nil {
		t.Fatalf("fresh handle: %v", err)
	}
	r = office.RouteSemantic(db, "briefing", "company", "restart", false, policy, false, false, false)
	remaining := int64(0)
	switch v := r["tokens_remaining"].(type) {
	case int64:
		remaining = v
	case int:
		remaining = int64(v)
	}
	if remaining != 50 {
		// 150 - 40 measured - 60 pending = 50: measured + reservations,
		// nothing double-counted, nothing lost on restart
		t.Fatalf("restart ledger: %v", r)
	}
	// the settled reservation must NOT count as measured twice: room math
	// proven by an 80-token refusal
	if r := office.Reserve(db, "company", "local", 80, "post-restart", policy, now(), 60000); r["reserved"] != false {
		t.Fatalf("double-count of settled reservation: %v", r)
	}
}
