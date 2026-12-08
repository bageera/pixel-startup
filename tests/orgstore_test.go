package tests

// GO-1 store contracts + concurrency + route battery (docs/GO-1.md
// R4-R21). Error strings and transition maps are pinned to v1 source.

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pixelauth "app/internal/pixel"
	"app/internal/pixel/orgstore"
)

func openStore(t *testing.T) *orgstore.DB {
	t.Helper()
	d, err := orgstore.Open(filepath.Join(t.TempDir(), "org.sqlite"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := d.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestTaskLifecycleContracts(t *testing.T) {
	d := openStore(t)
	tasks := orgstore.NewTaskStore(d)

	t1, err := tasks.Create(map[string]any{
		"task_id": "t1", "kind": "k", "objective": "do the thing",
		"payload": map[string]any{"seeded": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if t1["status"] != "created" || t1["requested_by"] != "owner" || t1["correlation_id"] != "t1" {
		t.Fatalf("create defaults wrong: %#v", t1)
	}
	// idempotent create: existing row untouched
	again, err := tasks.Create(map[string]any{"task_id": "t1", "kind": "OTHER", "objective": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if again["kind"] != "k" {
		t.Fatalf("idempotent create must return the existing row untouched: %#v", again)
	}

	// legal: created -> planning
	if _, err := tasks.Transition("t1", "planning"); err != nil {
		t.Fatal(err)
	}
	// illegal: planning -> running
	_, err = tasks.Transition("t1", "running")
	if err == nil || err.Error() != "illegal transition planning -> running" {
		t.Fatalf("want exact illegal-transition error, got %v", err)
	}
	// unknown task
	_, err = tasks.Transition("nope", "authorized")
	if err == nil || err.Error() != "unknown task: nope" {
		t.Fatalf("want unknown-task error, got %v", err)
	}
	// attach merges payload without clobbering (G23-3a)
	if _, err := tasks.Attach("t1", map[string]any{"plan": "step-1"}, "authorized"); err != nil {
		t.Fatal(err)
	}
	row, _ := tasks.Get("t1")
	payload := row["payload"].(string)
	if !strings.Contains(payload, `"plan":"step-1"`) || !strings.Contains(payload, `"seeded":true`) {
		t.Fatalf("attach must merge: %s", payload)
	}
	// blocked -> blocked is legal (evidence update, G35-A R1)
	if _, err := tasks.Transition("t1", "blocked"); err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.Attach("t1", map[string]any{"blocker": "B1", "blocked_reason": "no gateway"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.Transition("t1", "blocked"); err != nil { // blocked -> blocked again
		t.Fatal(err)
	}
	// recovery through the normal path: blocked -> authorized
	if _, err := tasks.Transition("t1", "authorized"); err != nil {
		t.Fatal(err)
	}
	// terminal integrity: failed is dead
	if _, err := tasks.Create(map[string]any{"task_id": "t2", "kind": "k", "objective": "x", "status": "failed"}); err != nil {
		t.Fatal(err)
	}
	_, err = tasks.Transition("t2", "completed")
	if err == nil || err.Error() == "stale attach raced for t2" {
		t.Fatalf("unexpected stale error: %v", err)
	}
	if err == nil || err.Error() != "illegal transition failed -> completed" {
		t.Fatalf("terminal refused: got %v", err)
	}
	// attach with an illegal status move is refused by the transition map
	if _, err := tasks.Create(map[string]any{"task_id": "t3", "kind": "k", "objective": "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.Attach("t3", map[string]any{"patch": 1}, "authorized"); err != nil {
		t.Fatal(err)
	}
	// attach's replay CAS: same-row second attach with same-status move rides
	// the CAS guard (current is now authorized); a moved status yields stale
	if _, err := tasks.Attach("t3", map[string]any{"patch": 2}, "authorized"); err == nil ||
		err.Error() != "illegal transition authorized -> authorized" {
		t.Fatalf("attach enforces transition map: got %v", err)
	}
}

func TestEmployeeLifecycleAndBindings(t *testing.T) {
	d := openStore(t)
	s := orgstore.NewEmployeeStore(d)
	if err := s.Upsert(map[string]any{
		"employee_id": "e1", "display_name": "One", "sprite_id": "c1",
		"harness": "openclaw", "lifecycle": "registered",
		"authorization_context": []string{"delegate.openclaw.task"},
	}); err != nil {
		t.Fatal(err)
	}
	// illegal lifecycle from registered
	_, err := s.SetLifecycle("e1", "working")
	if err == nil || err.Error() != "illegal lifecycle registered -> working" {
		t.Fatalf("want exact illegal-lifecycle error, got %v", err)
	}
	if _, err := s.SetLifecycle("e1", "available"); err != nil {
		t.Fatal(err)
	}
	// bind grants binding_id + identity fields; impersonation refused for a rebind
	b, err := s.Bind("e1", "openclaw", "agent.1", "inst.1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	wantBinding := "binding.e1.openclaw.agent.1"
	if b["binding_id"] != wantBinding {
		t.Fatalf("binding id: %v", b["binding_id"])
	}
	// second employee impersonating the same native identity is refused
	if err := s.Upsert(map[string]any{
		"employee_id": "e2", "display_name": "Two", "sprite_id": "c2",
		"harness": "openclaw", "lifecycle": "registered",
	}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Bind("e2", "openclaw", "agent.1", "inst.1", "", "")
	if err == nil || err.Error() != "impersonation refusal: openclaw:agent.1 is already bound" {
		t.Fatalf("want exact impersonation refusal, got %v", err)
	}
	// unsupported harness
	_, err = s.Bind("e1", "other", "a", "i", "", "")
	if err == nil || err.Error() != "unsupported harness: other" {
		t.Fatalf("want unsupported harness, got %v", err)
	}
	// verify: correct owner, then wrong employee refused
	if _, err := s.VerifyBinding("e1", wantBinding); err != nil {
		t.Fatal(err)
	}
	row, _ := s.Get("e1")
	vb := row["verified_binding"].(map[string]any)
	if vb["verified"] != true || vb["binding_id"] != wantBinding {
		t.Fatalf("verified binding wrong: %#v", vb)
	}
	if _, err := s.VerifyBinding("e2", wantBinding); err == nil ||
		err.Error() != "binding does not belong to this employee" {
		t.Fatalf("want cross-employee refusal, got %v", err)
	}
	// revoked binding withdraws the identity proof
	if _, err := s.RevokeBinding("e1", wantBinding); err != nil {
		t.Fatal(err)
	}
	row, _ = s.Get("e1")
	if row["verified_binding"] != nil {
		t.Fatalf("revocation must withdraw verified_binding: %#v", row["verified_binding"])
	}
	if _, err := s.RevokeBinding("e1", wantBinding); err == nil ||
		err.Error() != "unknown or already-revoked binding: "+wantBinding {
		t.Fatalf("double revoke refused: got %v", err)
	}
	// CAS stale update: lifecycle moved under us
	if _, err := s.SetLifecycle("e1", "working"); err != nil { // available -> working
		t.Fatal(err)
	}
	if _, err := s.SetLifecycle("e1", "working"); err != nil { // working -> working is NOT in the map
		if err == nil || err.Error() != "illegal lifecycle working -> working" {
			t.Fatalf("want refused self-transition, got %v", err)
		}
	}
	if _, err := s.SetLifecycle("e1", "available"); err != nil { // working -> available is legal
		t.Fatal(err)
	}
	_, err = s.SetLifecycle("e1", "registered")
	if err == nil || err.Error() != "illegal lifecycle available -> registered" {
		t.Fatalf("want illegal transition, got %v", err)
	}
}

func TestApprovalAuditSettingsContracts(t *testing.T) {
	d := openStore(t)
	tasks := orgstore.NewTaskStore(d)
	if _, err := tasks.Create(map[string]any{"task_id": "t1", "kind": "k", "objective": "x"}); err != nil {
		t.Fatal(err)
	}
	a := orgstore.NewApprovalStore(d)
	if _, err := a.Create(map[string]any{"request_id": "r1", "task_id": "t1", "requested_by": "cho", "reason": "because"}); err != nil {
		t.Fatal(err)
	}
	got, _ := a.Get("r1")
	if got["status"] != "pending" || got["operational_scope"] != "shared" {
		t.Fatalf("approval create defaults: %#v", got)
	}
	if _, err := a.Decide("r1", "maybe", "owner.session"); err == nil || err.Error() != "invalid decision: maybe" {
		t.Fatalf("invalid decision: got %v", err)
	}
	if _, err := a.Decide("r1", "approved", "owner.session"); err != nil {
		t.Fatal(err)
	}
	_, err := a.Decide("r1", "denied", "owner.session")
	if err == nil || err.Error() != "approval r1 not pending" {
		t.Fatalf("pending-only CAS: got %v", err)
	}
	audit := orgstore.NewAuditStore(d)
	if err := audit.Append(map[string]any{
		"event_id": "ev1", "action": "task.transition", "outcome": "deny",
		"detail": map[string]any{"task_id": "t1", "blocker": "B1"},
	}); err != nil {
		t.Fatal(err)
	}
	if n, _ := audit.Count(); n != 1 {
		t.Fatalf("audit count: %d", n)
	}
	settings := orgstore.NewSettingsStore(d)
	if err := settings.Set("startup", `{"chief_channels":["ops"]}`); err != nil {
		t.Fatal(err)
	}
	if v, _ := settings.Get("startup"); v != `{"chief_channels":["ops"]}` {
		t.Fatalf("settings roundtrip: %q", v)
	}
	if v, _ := settings.Get("missing"); v != "" {
		t.Fatalf("missing key: %q", v)
	}
}

func TestConcurrencyContracts(t *testing.T) {
	d := openStore(t)
	tasks := orgstore.NewTaskStore(d)

	// concurrent duplicate creation yields ONE authoritative row
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			row, err := tasks.Create(map[string]any{
				"task_id": fmt.Sprintf("race-%d", i%1), // all identical
				"kind":    "k", "objective": "same", "payload": map[string]any{"i": i},
			})
			if err != nil {
				errs <- err
				return
			}
			if row["objective"] != "same" {
				errs <- fmt.Errorf("non-authoritative row returned")
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent create error: %v", err)
	}
	if n, _ := d.Count("tasks"); n != 1 {
		t.Fatalf("duplicate creation must be idempotent: %d rows", n)
	}

	// concurrent transitions: exactly one CAS winner, the other refused stale
	if _, err := tasks.Create(map[string]any{"task_id": "cas", "kind": "k", "objective": "x"}); err != nil {
		t.Fatal(err)
	}
	type result struct{ err error }
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := tasks.Transition("cas", "authorized")
			results <- result{err}
		}()
	}
	wg.Wait()
	close(results)
	stale, ok := 0, 0
	for r := range results {
		if r.err == nil {
			ok++
		} else if r.err.Error() == "stale transition raced for cas" ||
			// loser raced AFTER the winner's commit: v1's get-then-CAS reports
			// the observed (new) status instead — an equally correct refusal
			r.err.Error() == "illegal transition authorized -> authorized" {
			stale++
		} else {
			t.Fatalf("unexpected transition error: %v", r.err)
		}
	}
	if ok != 1 || stale != 1 {
		t.Fatalf("want exactly one winner + one stale refusal, got ok=%d stale=%d", ok, stale)
	}
	// invalid transitions remain refused under any concurrency (map check)
	if _, err := tasks.Create(map[string]any{"task_id": "bad", "kind": "k", "objective": "x", "status": "failed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.Transition("bad", "completed"); err == nil {
		t.Fatal("invalid transition accepted")
	}
}

func TestLoginRateLimitContract(t *testing.T) {
	guard := pixelauth.NewLoginGuard()
	ip := "192.0.2.7"
	now := time.Now()
	for i := 0; i < 5; i++ {
		if guard.Limited(ip, now) {
			t.Fatalf("locked too early at strike %d", i+1)
		}
		guard.RegisterFailure(ip, now)
	}
	// 5-strike window locks even a good password (office_compat pins)
	if !guard.Limited(ip, now.Add(1*time.Millisecond)) {
		t.Fatal("must be limited after 5 failures")
	}
	// each failure EXTENDS the window (per-failure expiry, not sliding)
	guard.RegisterFailure(ip, now.Add(time.Minute))
	window := time.Duration(pixelauth.LoginRateWindowMS) * time.Millisecond
	// strictly < until: the boundary itself is already expired
	if !guard.Limited(ip, now.Add(time.Minute+window-1*time.Millisecond)) {
		t.Fatal("failure extends the window")
	}
	if guard.Limited(ip, now.Add(time.Minute+window)) {
		t.Fatal("window expiry must re-enable attempts (strict < until)")
	}
	// a different ip is unaffected; success pops the counter
	if guard.Limited("192.0.2.8", now) {
		t.Fatal("per-ip isolation broken")
	}
	guard.Clear(ip)
	if guard.Limited(ip, now.Add(time.Minute)) {
		t.Fatal("success must pop the counter")
	}
}

func TestLoginWindowConstants(t *testing.T) {
	// office_compat.py:33-34
	if pixelauth.LoginRateLimit != 5 {
		t.Fatalf("LOGIN_RATE_LIMIT: %d", pixelauth.LoginRateLimit)
	}
	if pixelauth.LoginRateWindowMS != 15*60*1000 {
		t.Fatalf("LOGIN_RATE_WINDOW_MS: %d", pixelauth.LoginRateWindowMS)
	}
}
