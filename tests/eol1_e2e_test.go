package tests

// EOL-1H integrated acceptance (docs/EOL-1.md): the full email operational
// loop through the LIVE route surface — harness fixture → manifest facets →
// policy create → collection run → reconcile → CHO focus → decision.
// Implementation qualification only (synthetic harness home); live-harness
// qualification is recorded separately in the ledger.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"app/internal/pixel/organalysis"
	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"
)

func TestEOL1H_EndToEnd(t *testing.T) {
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")
	auth := bearer("tok-test")
	db := orgDBFor(t)

	identity := "mbx.openproject.ops-acme"
	// live harness fixture: gateway alive (this pid), one labeled mailbox
	home := t.TempDir()
	writeJSON(t, filepath.Join(home, "gateway_state.json"), map[string]any{
		"gateway_state": "running", "pid": os.Getpid(),
		"platforms": map[string]any{
			"openproject": map[string]any{
				"state": "connected", "operations": []any{"imap.list"},
				"mailboxes":            []any{"ops@acme"},
				"capabilities":         map[string]any{"imap": "available"},
				"credential_authority": "sops",
			},
		},
	})
	writeJSON(t, filepath.Join(home, "runtime", "active_sessions.json"),
		map[string]any{"entries": []any{}})
	t.Setenv("HERMES_HOME", home)
	stamp := freshStamp(2)
	eolWriteSnapshot(t, home, identity, "hermes", "company", stamp, []map[string]any{
		{"id": "m-1", "subject": "Calendar invite: kickoff", "from": "ops@acme",
			"thread_id": "t-1", "collected_at": stamp},
		{"id": "m-2", "subject": "Your order was delivered", "from": "ops@acme",
			"thread_id": "t-1", "collected_at": freshStamp(3)},
	})

	// discovery: the manifest facet reports the mailbox identity (row 1)
	got := do(t, h, "GET", "/api/v1/federation/harness-manifests", auth, nil)
	if got.status != 200 {
		t.Fatalf("manifests: %d %s", got.status, got.body)
	}
	var found bool
	for _, raw := range jsonBody(t, got)["manifests"].([]any) {
		m := raw.(map[string]any)
		if asString(m["harness"]) != "hermes" {
			continue
		}
		for _, mb := range m["mailboxes"].([]any) {
			if asString(mb.(map[string]any)["identity"]) == identity {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("live discovery missing mailbox: %s", got.body)
	}

	// recorded ownership FIRST (discovery does not authorize — mandate 3):
	// the policy-create without a decision must refuse (rows 3/6)
	pol := do(t, h, "POST", "/api/v1/collection/policies", auth, map[string]any{
		"account": identity, "scope": "company"})
	if pol.status != 400 {
		t.Fatalf("unauthorized policy create must refuse: %d %s", pol.status, pol.body)
	}
	if ref := reconcile.OwnershipDecision(db, identity, "company", "owner", false); ref == "" {
		t.Fatalf("ownership refused")
	}
	pol = do(t, h, "POST", "/api/v1/collection/policies", auth, map[string]any{
		"account": identity, "scope": "company"})
	if pol.status != 200 {
		t.Fatalf("policy: %d %s", pol.status, pol.body)
	}
	policyID := asString(jsonBody(t, pol)["policy_id"])

	// collection through the snapshot transport (row 4)
	run := do(t, h, "POST", fmt.Sprintf("/api/v1/collection/run/%s", policyID), auth, nil)
	if run.status != 200 {
		t.Fatalf("run: %d %s", run.status, run.body)
	}
	if jsonBody(t, run)["new"].(float64) != 2 {
		t.Fatalf("collected: %s", run.body)
	}

	// reconcile: deterministic, idempotent, zero inference (rows 7/15)
	if made := organalysis.ReconcileMail(db, "company", nil); made["proposals_created"].(int64) != 1 {
		t.Fatalf("reconcile: %v", made)
	}
	econRows, _ := db.Query(
		"SELECT task_id FROM tasks WHERE kind IN ('g35.reservation','g35.usage')")
	if len(econRows) != 0 {
		t.Fatalf("zero-inference invariant: %d rows", len(econRows))
	}

	// CHO presentation + decision (rows 8/12/13)
	got = do(t, h, "GET", "/api/v1/org/focus?scope=company", auth, nil)
	var item map[string]any
	for _, it := range jsonBody(t, got)["items"].([]any) {
		if m := it.(map[string]any); asString(m["type"]) == "mail_proposal" {
			item = m
		}
	}
	if item == nil {
		t.Fatalf("proposal not presented to the CHO: %s", got.body)
	}
	taskID := asString(item["source_ref"])
	acc := do(t, h, "POST", fmt.Sprintf("/api/v1/mail/proposals/%s/decision", taskID),
		auth, map[string]any{"decision": "accept"})
	if acc.status != 200 {
		t.Fatalf("accept: %d %s", acc.status, acc.body)
	}
	row, _ := orgstore.NewTaskStore(db).Get(taskID)
	if asString(row["status"]) != "authorized" {
		t.Fatalf("authorized work: %v", row["status"])
	}
	// deterministic briefing from the same findings (row 12)
	r1 := organalysis.DailyReport(db, "company", "2099-01-01")
	r2 := organalysis.DailyReport(db, "company", "2099-01-01")
	if len(r1["findings"].([]any)) == 0 || !eolSameJSON(r1["findings"], r2["findings"]) {
		t.Fatalf("briefing determinism: %v vs %v", r1["findings"], r2["findings"])
	}
}

func eolSameJSON(a, b any) bool {
	sa, _ := json.Marshal(a)
	sb, _ := json.Marshal(b)
	return string(sa) == string(sb)
}

// freshStamp returns a stamp minutes-old vs the REAL clock (the live adapter
// compares against orgstore.Now) — a day-anchored fixture ages out per the
// ledger's own trap rule.
func freshStamp(minutesAgo int) string {
	return time.Now().UTC().Add(-time.Duration(minutesAgo) * time.Minute).
		Format("2006-01-02T15:04:05Z")
}
