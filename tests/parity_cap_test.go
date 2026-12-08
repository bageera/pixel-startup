package tests

// GO-2 route parity battery (framework app only; docs/GO-2.md R12-R13).
// Compact: auth, executor HTTP contract, replay, federation manifest/events.

import (
	"fmt"
	"strings"
	"testing"

	"app/internal/pixel/orgstore"
)

func TestParityBatteryFrameworkCapRoutes(t *testing.T) {
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")
	auth := bearer("tok-test")

	// every GO-2 route requires authentication
	for _, probe := range []struct{ method, path string }{
		{"GET", "/api/v1/delegate/unknown/plan"},
		{"POST", "/api/v1/delegate/unknown/review"},
		{"GET", "/api/v1/delegate/unknown/result"},
		{"POST", "/api/v1/federation/events"},
		{"GET", "/api/v1/federation/manifest"},
		{"POST", "/api/v1/capabilities/execute"},
	} {
		got := do(t, h, probe.method, probe.path, bearer("nope"), nil)
		expect(t, got, 401, map[string]any{"error": map[string]any{
			"code": float64(401), "message": "authentication required"}})
	}

	// 404 contracts on unknown tasks (flow boundary, honest detail-free plan)
	got := do(t, h, "GET", "/api/v1/delegate/task.nope/plan", auth, nil)
	expect(t, got, 404, map[string]any{"error": map[string]any{
		"code": float64(404), "message": "task not found"}})
	got = do(t, h, "GET", "/api/v1/delegate/task.nope/result", auth, nil)
	expect(t, got, 404, map[string]any{"error": map[string]any{
		"code": float64(404), "message": "task not found"}})
	got = do(t, h, "POST", "/api/v1/delegate/task.nope/review", auth,
		map[string]any{"decision": "approved"})
	expect(t, got, 404, map[string]any{"error": map[string]any{
		"code": float64(404), "message": "unknown task: task.nope"}})
	// invalid decision → 409 via DelegationFailure detail
	d, err := orgstore.Default()
	if err != nil {
		t.Fatal(err)
	}
	emp := orgstore.NewEmployeeStore(d)
	if err := emp.Upsert(map[string]any{
		"employee_id": "worker", "display_name": "Worker", "sprite_id": "c9",
		"harness": "openclaw", "lifecycle": "registered", "operational_scope": "company",
		"authorization_context": []string{"delegate.openclaw.task", "synthetic.report",
			"synthetic.restricted.write", "vault.credential.op"},
		"asserted_id": "worker",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := emp.SetLifecycle("worker", "available"); err != nil {
		t.Fatal(err)
	}
	b, err := emp.Bind("worker", "openclaw", "agent.w", "inst.w", "", "")
	if err != nil {
		t.Fatal(err)
	}
	bindingID := fmt.Sprintf("%v", b["binding_id"])
	if _, err := emp.VerifyBinding("worker", bindingID); err != nil {
		t.Fatal(err)
	}

	// executor HTTP contract: 403 generic (nothing sensitive echoed)
	got = do(t, h, "POST", "/api/v1/capabilities/execute", auth, map[string]any{
		"binding_id": bindingID, "capability": "synthetic.restricted.write",
		"request_key": "rk-http-deny",
	})
	expect(t, got, 403, map[string]any{"error": map[string]any{
		"code": float64(403), "message": "capability execution denied"}})
	// envelope validation: credential_refs are ENV KEY NAMES only (G34-C 4)
	got = do(t, h, "POST", "/api/v1/capabilities/execute", auth, map[string]any{
		"binding_id": bindingID, "capability": "synthetic.restricted.write",
		"request_key": "rk-http-env", "credential_refs": []any{"bad-name"},
	})
	expect(t, got, 400, map[string]any{"error": map[string]any{
		"code": float64(400), "message": "credential_refs must be <=8 ENV KEY NAMES"}})
	got = do(t, h, "POST", "/api/v1/capabilities/execute", auth, map[string]any{
		"binding_id": bindingID, "capability": "synthetic.restricted.write",
		"request_key": "rk-http-exp", "expiration": "yesterday",
	})
	expect(t, got, 400, map[string]any{"error": map[string]any{
		"code": float64(400), "message": "expiration must be ISO-8601"}})

	// happy path + replay: bearer re-verifies through the workload token map
	got = do(t, h, "POST", "/api/v1/capabilities/execute", auth, map[string]any{
		"binding_id": bindingID, "capability": "synthetic.report", "request_key": "rk-http-ok",
	})
	if got.status != 200 || !strings.Contains(got.body, `"execution_id":"rk-http-ok"`) {
		t.Fatalf("execute: %d %s", got.status, got.body)
	}
	got = do(t, h, "POST", "/api/v1/capabilities/execute", auth, map[string]any{
		"binding_id": bindingID, "capability": "synthetic.report", "request_key": "rk-http-ok",
	})
	if got.status != 200 || !strings.Contains(got.body, `"replayed":true`) {
		t.Fatalf("replay: %d %s", got.status, got.body)
	}

	// federation manifest + events contract
	got = do(t, h, "GET", "/api/v1/federation/manifest", auth, nil)
	if got.status != 200 || !strings.Contains(got.body, "email.send") {
		t.Fatalf("manifest: %d %s", got.status, got.body)
	}
	got = do(t, h, "POST", "/api/v1/federation/events", auth, map[string]any{"event_id": "x"})
	expect(t, got, 400, map[string]any{"error": map[string]any{
		"code": float64(400), "message": "event requires event_id and capability"}})
	// memory.share is pixel-owned: acknowledged without dispatch
	got = do(t, h, "POST", "/api/v1/federation/events", auth, map[string]any{
		"event_id": "ev-pix-1", "capability": "memory.share"})
	if got.status != 200 || !strings.Contains(got.body, `"owner":"pixel"`) {
		t.Fatalf("pixel-owned event: %d %s", got.status, got.body)
	}
}
