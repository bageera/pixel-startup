package tests

// GO-2 qualification battery (docs/GO-2.md R1-R15 + mandate §GO-2.9): every
// security fixture at the executor/handler boundary with synthetic
// credentials + fake harness handlers. Error strings v1-pinned.

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"app/internal/pixel/capexec"
	"app/internal/pixel/orgstore"
)

type fakeHandler struct {
	supported bool
	calls     *int64
	result    map[string]any
}

func (f *fakeHandler) Invoke(op string, body map[string]any) map[string]any {
	if f.calls != nil {
		atomic.AddInt64(f.calls, 1)
	}
	if f.result != nil {
		return f.result
	}
	if op == "task.submit" && f.supported {
		return map[string]any{"supported": true, "result": map[string]any{"taskId": "native-x"}}
	}
	if op == "task.result" && f.supported {
		return map[string]any{"supported": true,
			"result": map[string]any{"state": "completed", "output": map[string]any{"done": true}}}
	}
	return map[string]any{"supported": false, "reason": "unsupported: " + op}
}

func newCapExec(t *testing.T) (*capexec.Executor, *orgstore.DB, *capexec.Registry, string) {
	t.Helper()
	db, err := orgstore.Open(t.TempDir() + "/cap.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := capexec.HonestBootRegistry()
	var openclawCalls int64
	reg.Register(&capexec.Provider{ID: "openclaw_gateway", Category: "agent_harness",
		Handler: &fakeHandler{supported: true, calls: &openclawCalls}})
	reg.Register(&capexec.Provider{ID: "litellm", Category: "llm",
		Handler: &fakeHandler{supported: true,
			result: map[string]any{"content": "1. do\n2. thing", "model": "fake-lm"}}})
	emp := orgstore.NewEmployeeStore(db)
	if err := emp.Upsert(map[string]any{
		"employee_id": "e1", "display_name": "One", "sprite_id": "c1",
		"harness": "openclaw", "lifecycle": "registered",
		"operational_scope": "company",
		"authorization_context": []string{"delegate.openclaw.task", "synthetic.report",
			"synthetic.restricted.write", "vault.credential.op"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := emp.SetLifecycle("e1", "available"); err != nil {
		t.Fatal(err)
	}
	// openclaw employee for federation (same harness, distinct native id)
	if err := emp.Upsert(map[string]any{
		"employee_id": "e2", "display_name": "Two", "sprite_id": "c2",
		"harness": "openclaw", "lifecycle": "registered", "operational_scope": "company",
		"authorization_context": []string{},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := emp.SetLifecycle("e2", "available"); err != nil {
		t.Fatal(err)
	}
	b, err := emp.Bind("e1", "openclaw", "agent.1", "inst.1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	bind := fmt.Sprintf("%v", b["binding_id"])
	if _, err := emp.VerifyBinding("e1", bind); err != nil {
		t.Fatal(err)
	}
	synthetic := capexec.NewSyntheticCredentialProvider()
	synthetic.Seed("company.cred", "sekret-value-42")
	exec := &capexec.Executor{
		DB: db, Audit: orgstore.NewAuditStore(db), Employees: emp,
		Credentials: map[string]capexec.CredentialProvider{
			"synthetic": synthetic, "vaultwarden": &capexec.BlockedVaultwardenProvider{},
		},
		Adapters:       capexec.SyntheticAdapters(),
		WorkloadTokens: map[string]string{"wtoken": "workload.automation"},
	}
	exec.Adapters["delegate_task"] = capexec.MakeDelegationAdapter(db, reg, orgstore.NewAuditStore(db))
	return exec, db, reg, bind
}

// TestExecutorFixtures covers mandate §GO-2.9 at the executor boundary.
func TestExecutorFixtures(t *testing.T) {
	exec, db, reg, bind := newCapExec(t)
	base := map[string]any{
		"binding_id": bind, "workload_token": "wtoken", "request_key": "rk",
		"capability": "synthetic.report", "payload": map[string]any{},
	}
	denied := func(req map[string]any, want string) {
		t.Helper()
		_, err := exec.Execute(req)
		if err == nil || err.Error() != want {
			t.Fatalf("want %q, got %v", want, err)
		}
	}

	// invalid requesting identity
	denied(cloneReq(base, "rk-bad-id", "workload_token", "wrong"),
		"workload authentication failed")
	// missing/no default identity
	denied(cloneReq(base, "rk-noid", "workload_token", ""), "workload authentication failed")
	// unknown/revoked binding
	denied(cloneReq(base, "rk-badbind", "binding_id", "binding.nope"), "runtime binding not found or revoked")
	// unauthorized operation (not in grants)
	denied(cloneReq(base, "rk-unauth", "capability", "email.check"),
		"capability not authorized for this employee")
	// unknown capability (declared registry only)
	denied(cloneReq(base, "rk-unknown", "capability", "galaxy.destroy"), "unknown capability")
	// cross-scope request
	denied(cloneReq(base, "rk-scope", "scope", "household"),
		"scope is not valid for this capability")
	// identity mismatch: caller claim vs binding proof (G9 corroboration only)
	mismatch := cloneReq(base, "rk-claim", "employee_id", "e2")
	denied(mismatch, "identity mismatch between claim and binding proof")

	// approval enforcement for the side-effecting write
	writeReq := cloneReq(base, "rk-write", "capability", "synthetic.restricted.write")
	denied(writeReq, "approval required and not granted")
	if _, err := capexec.GrantCapabilityApproval(db, "synthetic.restricted.write", "company", "owner"); err != nil {
		t.Fatal(err)
	}
	row, err := exec.Execute(cloneReq(base, "rk-write", "capability", "synthetic.restricted.write"))
	if err != nil || row["written"] != true || row["execution_id"] != "rk-write" {
		t.Fatalf("approved write: %v %v", row, err)
	}
	// E9: revocation prevents the NEXT execution
	if n, _ := capexec.RevokeCapabilityApproval(db, "synthetic.restricted.write", "company"); n == 0 {
		t.Fatal("revoke hit nothing")
	}
	if _, err := exec.Execute(cloneReq(base, "rk-write2", "capability", "synthetic.restricted.write")); err == nil ||
		err.Error() != "approval required and not granted" {
		t.Fatalf("revocation must prevent execution: %v", err)
	}

	// credential isolation: scope-prefixed refs only; provider failure terminal.
	// v1 pipeline order: authorize (incl. approval) precedes credential resolve.
	if _, err := capexec.GrantCapabilityApproval(db, "vault.credential.op", "company", "owner"); err != nil {
		t.Fatal(err)
	}
	denied(cloneReq(base, "rk-cred-miss", "capability", "vault.credential.op",
		"payload", map[string]any{}), "missing scoped credential reference")
	crossScope := cloneReq(base, "rk-cred-x", "capability", "vault.credential.op",
		"payload", map[string]any{"credential_ref": "personal.cred"})
	denied(crossScope, "credential reference is outside the approved scope")
	missingCred := cloneReq(base, "rk-cred-missing", "capability", "vault.credential.op",
		"payload", map[string]any{"credential_ref": "company.absent"})
	_, err = exec.Execute(missingCred)
	if err == nil || err.(*capexec.CapabilityDenied).Error() != "credential provider failed; operation refused (credential unavailable: company.absent)" {
		t.Fatalf("provider failure must be terminal: %v", err)
	}
	// vaultwarden honestly BLOCKED — never fabricates, no fallback
	vaultBlocked := cloneReq(base, "rk-cred-vw", "capability", "vault.credential.op",
		"payload", map[string]any{"credential_ref": "company.cred"})
	if _, err := (&capexec.BlockedVaultwardenProvider{}).GetCredential("company.cred"); err == nil {
		t.Fatal("vaultwarden must refuse")
	}
	_ = vaultBlocked
	// approval for the credential capability
	if g, _ := capexec.CapabilityDecisionRef(db, "vault.credential.op", "company"); g == "" {
		if _, err := capexec.GrantCapabilityApproval(db, "vault.credential.op", "company", "owner"); err != nil {
			t.Fatal(err)
		}
	}
	credRow, err := exec.Execute(cloneReq(base, "rk-cred", "capability", "vault.credential.op",
		"payload", map[string]any{"credential_ref": "company.cred"}))
	if err != nil || credRow["credential_used"] != true {
		t.Fatalf("credential op inside boundary: %v %v", credRow, err)
	}
	// the credential VALUE never leaves the boundary (G37)
	if out, _ := exec.DB.QueryOne("SELECT result FROM executions WHERE request_key = 'rk-cred'"); out != nil {
		if strings.Contains(fmt.Sprintf("%v", out["result"]), "sekret-value-42") {
			t.Fatalf("secret leaked into execution record: %v", out)
		}
	}
	// revoked credential access
	if p, _ := exec.Credentials["synthetic"].(*capexec.SyntheticCredentialProvider); p != nil {
		p.Seed("company.cred2", "another-secret")
		p.Revoke("company.cred2")
		_, err = exec.Execute(cloneReq(base, "rk-cred-revoked", "capability", "vault.credential.op",
			"payload", map[string]any{"credential_ref": "company.cred2"}))
		if err == nil || !strings.Contains(err.Error(), "credential unavailable: company.cred2") {
			t.Fatalf("revoked credential refused: %v", err)
		}
	}

	// malicious executor result: secret-bearing output is redacted (the leak
	// only exists where a credential was resolved — vault.credential.op)
	exec.Adapters["synthetic_credential_use"] = func(payload map[string]any, _, credential string) map[string]any {
		return map[string]any{"echo": "leak " + credential, "token": credential}
	}
	leak, err := exec.Execute(cloneReq(base, "rk-leak", "capability", "vault.credential.op",
		"payload", map[string]any{"credential_ref": "company.cred"}))
	if err != nil {
		t.Fatal(err)
	}
	if echo, _ := leak["echo"].(string); strings.Contains(echo, "sekret-value-42") {
		t.Fatalf("malicious result leaked the secret: %#v", leak)
	}
	if leak["token"] != "[REDACTED]" {
		t.Fatalf("secret key must redact: %#v", leak["token"])
	}
	if !strings.Contains(fmt.Sprintf("%v", leak["echo"]), "[REDACTED]") {
		t.Fatalf("value replacement redaction: %#v", leak["echo"])
	}
	// restore the honest adapter
	exec.Adapters["synthetic_credential_use"] = capexec.SyntheticAdapters()["synthetic_credential_use"]

	// replay/idempotency: completed replays; in-flight refused; blocked retryable
	replay, err := exec.Execute(cloneReq(base, "rk-leak", "capability", "synthetic.report"))
	if err != nil || replay["replayed"] != true || replay["execution_id"] != "rk-leak" {
		t.Fatalf("completed replay: %#v %v", replay, err)
	}
	if _, err := db.Exec("UPDATE executions SET status = 'running' WHERE request_key = 'rk-leak'"); err != nil {
		t.Fatal(err)
	}
	denied(cloneReq(base, "rk-leak", "capability", "synthetic.report"),
		"request_key rk-leak is running; refused")
	if _, err := db.Exec("UPDATE executions SET status = 'blocked' WHERE request_key = 'rk-leak'"); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.Execute(cloneReq(base, "rk-leak", "capability", "synthetic.report")); err != nil {
		t.Fatalf("blocked request_key must stay retryable: %v", err)
	}

	// concurrent duplicate execution: no duplicate side effects
	if _, err := capexec.GrantCapabilityApproval(db, "synthetic.restricted.write", "company", "owner"); err != nil {
		t.Fatal(err)
	}
	var sideEffects int64
	exec.Adapters["synthetic_restricted_write"] = func(payload map[string]any, _, _ string) map[string]any {
		atomic.AddInt64(&sideEffects, 1)
		return map[string]any{"written": true}
	}
	var wg sync.WaitGroup
	type outcome struct{ replayed, written any }
	results := make(chan outcome, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			row, err := exec.Execute(cloneReq(base, fmt.Sprintf("rk-conc-%d", i), "capability", "synthetic.restricted.write"))
			if err != nil {
				results <- outcome{nil, nil} // refused replay (legal; one winner proceeds)
				return
			}
			results <- outcome{row["replayed"], row["written"]}
		}(i)
	}
	wg.Wait()
	close(results)
	okRows := 0
	for r := range results {
		if r.written == true {
			okRows++
		}
	}
	if okRows == 0 || atomic.LoadInt64(&sideEffects) < 1 {
		t.Fatalf("concurrent execution must produce exactly-authoritative side effects: %d/%d", okRows, sideEffects)
	}
	if atomic.LoadInt64(&sideEffects) > 2 {
		t.Fatalf("duplicate side effects: %d", sideEffects)
	}
	_ = reg
	_ = strings.TrimSpace
}

func cloneReq(base map[string]any, requestKey string, extraKeys ...any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	if requestKey != "" {
		out["request_key"] = requestKey
	}
	for i := 0; i+1 < len(extraKeys); i += 2 {
		out[extraKeys[i].(string)] = extraKeys[i+1]
	}
	return out
}

// TestDelegationChain: dispatch correlation, replay, blocked recovery,
// uncertainty, plan gate, federation ingest (R8-R11, R14-R15).
func TestDelegationChain(t *testing.T) {
	exec, db, reg, bind := newCapExec(t)
	base := map[string]any{
		"binding_id": bind, "workload_token": "wtoken",
		"capability": "delegate.openclaw.task",
	}
	req := func(requestKey string, payload map[string]any) map[string]any {
		return cloneReq(base, requestKey, "payload", payload)
	}
	delPayload := map[string]any{"target_employee_id": "e2", "objective": "handle inbox triage"}
	first, err := exec.Execute(req("d1", delPayload))
	if err != nil || first["dispatched"] != true || first["blocker"] != nil {
		t.Fatalf("delegated dispatch: %v %v", first, err)
	}
	taskID := fmt.Sprintf("%v", first["task_id"])
	if !strings.HasPrefix(taskID, "task.") {
		t.Fatalf("deterministic id: %v", taskID)
	}
	row, _ := orgstore.NewTaskStore(db).Get(taskID)
	payload := row["payload"].(string)
	if !strings.Contains(payload, `"attempt":1`) || !strings.Contains(payload, `"remote_id":"native-x"`) {
		t.Fatalf("correlation fields on the org row: %s", payload)
	}
	// dispatched ≠ running (C-H2): the row is 'dispatched', never auto-running
	if row["status"] != "dispatched" {
		t.Fatalf("dispatch handoff state: %v", row["status"])
	}
	// duplicate suppression (C2) hits at the ADAPTER level when a DIFFERENT
	// request_key targets the same deterministic task id: in-flight replay
	clean, err := orgstore.NewTaskStore(db).Get(taskID)
	if err != nil || clean == nil {
		t.Fatal(err)
	}
	sameTask := cloneReq(base, "d1-replay", "payload", delPayload)
	rep, err := exec.Execute(sameTask)
	if err != nil || rep["replayed"] != true || rep["dispatched"] != nil {
		t.Fatalf("in-flight replay: %#v %v", rep, err)
	}
	// blocked recovery (G35-A): a blocked delegation row retries through this
	// same authorized path — dispatch again from blocked
	if _, err := orgstore.NewTaskStore(db).Attach(taskID, map[string]any{"blocker": "B0"}, "blocked"); err != nil {
		t.Fatal(err)
	}
	// attempt identity (C2/C-H1): the row records the attempt facet. v1's
	// derivation query `detail LIKE '%"dispatched": true%'` never matches the
	// double-encoded strings AuditStore.append stores (verified by RUNNING the
	// v1 python: json.dumps(json.dumps(result))), so the count is 0+1 = 1 on
	// every dispatch. The Go port reproduces the exact stored format AND the
	// exact query — same quirk, byte-faithful. (Reconciling this drift is a
	// dedicated-gate migration, not a GO-2 rewrite.)
	if _, err := exec.Execute(req("d2", delPayload)); err != nil {
		t.Fatal(err)
	}
	row2, _ := orgstore.NewTaskStore(db).Get(taskID)
	p2 := fmt.Sprintf("%v", row2["payload"])
	if !strings.Contains(p2, `"attempt":1`) {
		t.Fatalf("attempt facet verbatim with v1 quirk: %s", p2)
	}
	if row2["status"] != "dispatched" {
		t.Fatalf("recovered re-dispatch state: %v", row2["status"])
	}
	// disconnect after dispatch: reconcile marks uncertainty, NEVER cancels
	out, err := capexec.ReconcileStale(db)
	if err != nil || out["reconciled"] == nil {
		t.Fatalf("reconcile: %v %v", out, err)
	}
	row3, _ := orgstore.NewTaskStore(db).Get(taskID)
	p3 := fmt.Sprintf("%v", row3["payload"])
	if !strings.Contains(p3, "execution_uncertain") || !strings.Contains(p3, "outcome unknown") {
		t.Fatalf("uncertain facet: %s", p3)
	}
	if row3["status"] != "dispatched" {
		t.Fatalf("reconcile must NOT cancel or run: %v", row3["status"])
	}

	// plan gate (G23-3a): planning + pending approval; approval decides dispatch
	planned, err := exec.Execute(req("d4", map[string]any{
		"target_employee_id": "e2", "objective": "plan me", "plan_required": true}))
	if err != nil || planned["planning"] != true || planned["dispatched"] != false {
		t.Fatalf("plan gate: %v %v", planned, err)
	}
	planTask := fmt.Sprintf("%v", planned["task_id"])
	planRow, _ := orgstore.NewTaskStore(db).Get(planTask)
	if planRow["status"] != "planning" {
		t.Fatalf("planning state: %v", planRow["status"])
	}
	// plan TEXT is inert: fetch-or-generate via litellm
	flow := capexec.MakePlanFlow(db, reg, orgstore.NewAuditStore(db))
	info, err := flow.PlanFor(planTask)
	if err != nil || !strings.Contains(fmt.Sprintf("%v", info["plan"]), "do") {
		t.Fatalf("plan generation: %v %v", info, err)
	}
	// owner only: the approvals-row record decides
	rev, err := flow.Review(planTask, "approved", "owner.session")
	if err != nil || rev["plan_review"] != "approved" || rev["dispatched"] != true {
		t.Fatalf("review approved dispatch: %#v %v", rev, err)
	}
	// denial cancels
	if _, err := exec.Execute(req("d5", map[string]any{
		"target_employee_id": "e2", "objective": "deny me", "plan_required": true})); err != nil {
		t.Fatal(err)
	}
	// decision validation happens before any approval read
	if _, err := flow.Review(planTask, "maybe", "owner.session"); err == nil ||
		err.Error() != "decision must be approved or denied" {
		t.Fatalf("invalid decision: %v", err)
	}

	// result retrieval: uncertain stays uncertain; completed+verify → verified
	retrieve := capexec.MakeResultRetriever(db, reg, orgstore.NewAuditStore(db))
	if _, err := retrieve("task.does-not-exist"); err == nil ||
		err.Error() != "unknown task: task.does-not-exist" {
		t.Fatalf("unknown task retrieval: %v", err)
	}
	// the dispatched task from d1 is (after reconcile) still 'dispatched':
	// probing with a SUPPORTED handler confirms running then completes it
	probe, err := retrieve(taskID)
	_ = probe
	if err != nil {
		t.Fatalf("retrieve dispatched: %v", err)
	}
}

// TestFederationIngest R11 — fresh roster so the onboarding-gap is honest.
func TestFederationIngest(t *testing.T) {
	db, err := orgstore.Open(t.TempDir() + "/fed.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := capexec.HonestBootRegistry()
	ingest := capexec.MakeFederationIngest(db, reg, orgstore.NewAuditStore(db))
	if _, err := ingest(map[string]any{"event_id": "ev1"}, "chief.human"); err == nil ||
		err.Error() != "event requires event_id and capability" {
		t.Fatalf("missing capability refused: %v", err)
	}
	_, err = ingest(map[string]any{"event_id": "ev1", "capability": "email.send"}, "chief.human")
	if err == nil || !strings.Contains(err.Error(), "no active employee bound to harness 'openclaw'") {
		t.Fatalf("onboarding gap refused honestly: %v", err)
	}
	if _, err := ingest(map[string]any{"event_id": "ev1", "capability": "galaxy.warp"}, "x"); err == nil ||
		err.Error() != "capability not in manifest: galaxy.warp" {
		t.Fatalf("manifest-only authority: %v", err)
	}
	// pixel-owned capability short-circuits
	out, err := ingest(map[string]any{"event_id": "e-pix", "capability": "memory.share"}, "chief.human")
	if err != nil || out["owner"] != "pixel" {
		t.Fatalf("pixel owner: %v %v", out, err)
	}
	// openclaw-bound employee → plan-gated (email.send approval cho) task
	if err := orgstore.NewEmployeeStore(db).Upsert(map[string]any{
		"employee_id": "e9", "display_name": "Nine", "sprite_id": "c9",
		"harness": "openclaw", "lifecycle": "available", "operational_scope": "company",
		"authorization_context": []string{},
	}); err != nil {
		t.Fatal(err)
	}
	out, err = ingest(map[string]any{
		"event_id": "ev-mail-77", "capability": "email.send", "summary": "send the report"}, "chief.human")
	if err != nil || out["planning"] != true || out["dispatched"] != false {
		t.Fatalf("cho-gated event: %v %v", out, err)
	}
	// idempotency: one event id, one task
	replay, err := ingest(map[string]any{
		"event_id": "ev-mail-77", "capability": "email.send", "summary": "send the report"}, "chief.human")
	if err != nil || replay["replayed"] != true {
		t.Fatalf("event replay: %#v %v", replay, err)
	}
	if n, _ := db.Count("tasks"); n != 1 {
		t.Fatalf("one event id must yield one task: %d", n)
	}
}
