package reconcile

// Verbatim Go port of v1.8.x capabilities/reconcile.py (G35-C + F9 +
// C7): observe_execution, queue_view, cross_domain_projection.
// discover_resources / dependency_scan / decision_scan / ownership_* ride
// negotiation.py and are GO-5 (docs/GO-3.md scope note). Every state map,
// reason string and SQL shape below is copied from the v1 source.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"app/internal/pixel/capexec"
	"app/internal/pixel/orgstore"
)

// NativeTargets is NATIVE_STATE_MAP (reconcile.py:28-42): native harness
// state -> organizational transition target. Unmapped states are
// observation-only; "unavailable" never maps (attempt-aware branch below).
var NativeTargets = map[string]string{
	"accepted":                "authorized", // queued harness-side, not yet dispatched
	"dispatch_refused":        "blocked",
	"dispatched":              "dispatched", // C-H2: acknowledgment is NOT execution
	"running":                 "running",    // self-move: evidence merge only
	"waiting":                 "waiting",
	"completed":               "completed", // native completed; evidence pending verify
	"failed":                  "failed",
	"intentionally_cancelled": "cancelled", // the CHO's own cancel, echoed back
}

// RequiredAction is _REQUIRED_ACTION (reconcile.py:45-57): deterministic
// zero-inference CHO guidance per organizational status.
var RequiredAction = map[string]string{
	"created":    "accept (RUN/OFFER/accept) or ignore",
	"planning":   "review the submitted plan",
	"authorized": "no action; awaiting dispatch",
	"dispatched": "no action; dispatch acknowledged, execution unconfirmed",
	"running":    "no action; awaiting harness completion",
	"waiting":    "unblock the harness dependency then resume",
	"blocked":    "clear the blocker or cancel the task",
	"completed":  "verify against organizational evidence (or reject)",
	"verified":   "no action; done",
	"failed":     "decide: re-dispatch with a fresh request_key or abandon",
	"cancelled":  "no action; intentionally closed",
}

// UncertainAction is _UNCERTAIN_ACTION (D0 C-H1): an execution-uncertain row
// always needs CHO investigation before any retry.
const UncertainAction = "investigate the remote outcome before any retry; automatic retry is barred"

const QueuePolicy = "deterministic reconciliation over TASK_TRANSITIONS; zero inference"
const WorkLifePolicy = "scope-tagged aggregates only; no record contents cross domains"

var postStates = map[string]bool{
	"dispatched": true, "running": true, "waiting": true,
	"completed": true, "failed": true, "unavailable": true,
}

var terminalStates = map[string]bool{
	"completed": true, "cancelled": true, "failed": true, "verified": true,
}

func asStr(v any) string { s, _ := v.(string); return s }

func pyStr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case string:
		return t
	default:
		return fmt.Sprintf("%v", t)
	}
}

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case string:
		return t != ""
	case bool:
		return t
	case int64:
		return t != 0
	case float64:
		return t != 0
	default:
		return true
	}
}

func marshalJSONC(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func parseMap(raw any) map[string]any {
	s, _ := raw.(string)
	if s == "" {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return map[string]any{}
	}
	return out
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+2)
	for k, v := range m {
		out[k] = v
	}
	return out
}

// MaybeJSON is _maybe_json (best-effort decode; undecodable/falsy -> nil).
func MaybeJSON(raw any) any {
	if !truthy(raw) {
		return nil
	}
	if s, ok := raw.(string); ok {
		var v any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			return nil
		}
		return v
	}
	return raw
}

// ObserveExecution is observe_execution (reconcile.py:695-843): durable
// observation + attempt-correlated mapped transition. Uncorrelated post-
// dispatch observations stay unresolved; stale observations never regress
// terminal state (CAS refuses; the observation is still auditted).
func ObserveExecution(db *orgstore.DB, taskID, nativeState string, nativeExecutionID, evidenceRef any) map[string]any {
	audit := orgstore.NewAuditStore(db)
	tasks := orgstore.NewTaskStore(db)
	row, err := tasks.Get(taskID)
	if err != nil {
		return map[string]any{"task_id": taskID, "reconciled": false, "reason": err.Error()}
	}
	if row == nil {
		return map[string]any{"task_id": taskID, "reconciled": false, "reason": "unknown task"}
	}
	payload := parseMap(row["payload"])
	remoteID := asStr(payload["remote_id"])
	attempt := payload["attempt"]
	uncertain, _ := payload["execution_uncertain"].(bool)
	evidence := map[string]any{"task_id": taskID, "native_state": nativeState, "attempt": attempt}
	if truthy(nativeExecutionID) {
		evidence["native_execution_id"] = nativeExecutionID
	}
	if truthy(evidenceRef) {
		evidence["evidence_ref"] = evidenceRef
	}
	post := postStates[nativeState]
	rowStatus := asStr(row["status"])
	terminal := terminalStates[rowStatus]
	correlated := false
	if s, ok := nativeExecutionID.(string); ok {
		correlated = s == remoteID
	}
	// C-H1/C4: a post-dispatch observation must belong to the recorded
	// attempt; a late result from an earlier attempt never completes a later
	// one, and uncorrelated outcomes stay unresolved.
	if post && remoteID != "" && !correlated {
		out := cloneMap(evidence)
		out["reconciled"] = false
		out["reason"] = fmt.Sprintf(
			"uncorrelated observation: native execution '%s' != recorded attempt (remote_id '%s', attempt %s); outcome left unresolved",
			pyStr(nativeExecutionID), remoteID, pyStr(attempt))
		detail := cloneMap(out)
		detail["outcome"] = "uncorrelated observation, not applied"
		capexec.TaskAudit(audit, taskID, marshalJSONC(detail), "info")
		return out
	}
	target := ""
	if nativeState == "unavailable" {
		if remoteID != "" && !terminal {
			// C-H1: the harness held the task and disconnected: did it run?
			// Outcome UNCERTAIN - no transition, no automatic retry.
			if _, err := tasks.Attach(taskID, map[string]any{
				"execution_uncertain": true,
				"uncertain_since":     orgstore.Now(),
				"uncertain_reason":    "harness unavailable after dispatch",
				"last_native_state":   nativeState,
			}, ""); err != nil {
				return map[string]any{"task_id": taskID, "reconciled": false, "reason": err.Error()}
			}
			out := cloneMap(evidence)
			out["reconciled"] = false
			out["transition"] = nil
			out["reason"] = "execution outcome UNCERTAIN: harness unavailable after dispatch - " +
				"investigate the remote outcome before any retry; automatic retry is barred"
			detail := cloneMap(out)
			detail["outcome"] = "outcome uncertain"
			capexec.TaskAudit(audit, taskID, marshalJSONC(detail), "info")
			return out
		}
		if terminal {
			detail := cloneMap(evidence)
			detail["outcome"] = "observed after terminal state; not applied"
			capexec.TaskAudit(audit, taskID, marshalJSONC(detail), "info")
			out := cloneMap(evidence)
			out["reconciled"] = false
			out["reason"] = fmt.Sprintf("task already terminal (%s)", rowStatus)
			return out
		}
		// pre-dispatch: local row never reached a harness -> retryable blocker
		target = "blocked"
	} else {
		mapped, ok := NativeTargets[nativeState]
		if !ok {
			detail := cloneMap(evidence)
			detail["outcome"] = "observed, not mapped"
			capexec.TaskAudit(audit, taskID, marshalJSONC(detail), "info")
			out := cloneMap(evidence)
			out["reconciled"] = false
			out["reason"] = fmt.Sprintf("unknown native state '%s'", nativeState)
			return out
		}
		target = mapped
	}
	// C-H1: a correlated post-dispatch observation clears the uncertainty
	// facet (evidence arrived for the recorded attempt).
	progress := map[string]any{"last_native_state": nativeState}
	if post && remoteID != "" && correlated && uncertain {
		progress["execution_uncertain"] = false
	}
	out := map[string]any{}
	err = func() error {
		switch {
		case rowStatus == target:
			if _, err := tasks.Attach(taskID, progress, ""); err != nil {
				return err
			}
			out = cloneMap(evidence)
			out["reconciled"] = true
			out["transition"] = nil
			out["reason"] = "already in target state"
		case rowStatus == "dispatched" && target == "completed":
			// correlated completion without an observed 'running' ping: walk
			// the legal arc (dispatched -> running -> completed).
			if _, err := tasks.Attach(taskID, progress, "running"); err != nil {
				return err
			}
			if _, err := tasks.Attach(taskID, progress, "completed"); err != nil {
				return err
			}
			out = cloneMap(evidence)
			out["reconciled"] = true
			out["transition"] = "dispatched -> completed (via running)"
		default:
			if _, err := tasks.Attach(taskID, progress, target); err != nil {
				return err
			}
			out = cloneMap(evidence)
			out["reconciled"] = true
			out["transition"] = fmt.Sprintf("%s -> %s", rowStatus, target)
		}
		return nil
	}()
	if err != nil {
		if orgstore.IsStorageError(err) {
			out = cloneMap(evidence)
			out["reconciled"] = false
			out["reason"] = fmt.Sprintf("stale observation refused: %s", err)
		} else {
			return map[string]any{"task_id": taskID, "reconciled": false, "reason": err.Error()}
		}
	}
	capexec.TaskAudit(audit, taskID, marshalJSONC(out), "info")
	return out
}

// QueueView is queue_view (reconcile.py:862-919): one CHO-readable queue row
// per non-terminal task (+ failed/cancelled tail). Deterministic SQL + dict
// lookups; zero inference.
func QueueView(db *orgstore.DB) []map[string]any {
	out := []map[string]any{}
	employees := map[string]string{}
	if rows, err := db.Query("SELECT employee_id, harness FROM employees"); err == nil {
		for _, r := range rows {
			employees[asStr(r["employee_id"])] = asStr(r["harness"])
		}
	}
	taskRows, err := db.Query(
		"SELECT t.task_id, t.kind, t.status, t.assigned_employee_id, t.updated_at, t.objective," +
			" json_extract(t.payload, '$.blocker') AS blocker," +
			" json_extract(t.payload, '$.blocked_reason') AS blocked_reason," +
			" json_extract(t.payload, '$.last_native_state') AS last_native_state," +
			" json_extract(t.payload, '$.remote_id') AS remote_id," +
			" json_extract(t.payload, '$.attempt') AS attempt," +
			" json_extract(t.payload, '$.execution_uncertain') AS execution_uncertain," +
			" json_extract(t.payload, '$.uncertain_reason') AS uncertain_reason," +
			" json_extract(t.payload, '$.discovery.resources') AS discovery_resources," +
			" json_extract(t.payload, '$.gap') AS gap," +
			" json_extract(t.payload, '$.decision') AS decision," +
			" json_extract(t.payload, '$.sources') AS context_sources" +
			" FROM tasks t WHERE t.status NOT IN ('verified')" +
			" ORDER BY t.updated_at DESC LIMIT 20")
	if err != nil {
		return out
	}
	for _, r := range taskRows {
		last, _ := db.QueryOne(
			"SELECT occurred_at, outcome, detail FROM audit_events WHERE detail LIKE ?"+
				" AND action = 'delegation'"+
				" ORDER BY occurred_at DESC, event_id DESC LIMIT 1",
			fmt.Sprintf(`%%"%s"%%`, asStr(r["task_id"])))
		progress := map[string]any{}
		if last != nil {
			if d := asStr(last["detail"]); strings.HasPrefix(d, "{") {
				_ = json.Unmarshal([]byte(d), &progress)
			}
		}
		uncertain := false
		switch v := r["execution_uncertain"].(type) {
		case int64:
			uncertain = v != 0
		case float64:
			uncertain = v != 0
		case bool:
			uncertain = v
		}
		required := RequiredAction[asStr(r["status"])]
		if uncertain {
			required = UncertainAction
		} else if required == "" {
			required = "cho_attention"
		}
		execID := r["remote_id"]
		if !truthy(execID) {
			execID = progress["remote_id"]
		}
		lastNative := r["last_native_state"]
		if !truthy(lastNative) {
			lastNative = progress["native_state"]
		}
		item := map[string]any{
			"task_id":             r["task_id"],
			"kind":                r["kind"],
			"status":              r["status"],
			"objective":           truncate(asStr(r["objective"]), 160),
			"harness":             employees[asStr(r["assigned_employee_id"])],
			"native_execution_id": execID,
			"attempt":             r["attempt"],
			"last_native_state":   lastNative,
			"blocker":             r["blocker"],
			"execution_uncertain": uncertain,
			"uncertain_reason":    r["uncertain_reason"],
			"required_action":     required,
		}
		if last == nil {
			item["last_observed_at"] = nil
		} else {
			item["last_observed_at"] = last["occurred_at"]
		}
		// D9/E8: discover rows carry their recorded inventory; gap rows carry
		// the configuration dependency - both payload-derived, zero inference
		for _, key := range []string{"discovery_resources", "gap", "decision", "context_sources"} {
			item[key] = MaybeJSON(r[key])
		}
		harness, ok := employees[asStr(r["assigned_employee_id"])]
		if !ok {
			harness = "none" // employees.get(id, "none")
		}
		item["harness"] = harness
		out = append(out, item)
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// CrossDomainProjection is cross_domain_projection (reconcile.py:90-168): F9
// CHO-ONLY summary aggregates over existing TaskStore rows. Household rows
// appear only here; company rows stay out of household-only sections.
func CrossDomainProjection(db *orgstore.DB) map[string]any {
	sections := map[string]any{
		"business_commitments":  []any{},
		"household_commitments": []any{},
		"financial_obligations": []any{},
		"upcoming_deadlines":    []any{},
		"pending_decisions":     []any{},
		"scheduling_conflicts":  []any{},
	}
	inFlight := map[string]bool{
		"created": true, "planning": true, "authorized": true, "dispatched": true,
		"running": true, "waiting": true, "blocked": true,
	}
	kinds := []string{"g35.gap", "g35.decision", "g35.classification", "g35.bootstrap", "delegation"}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(kinds)), ", ")
	args := make([]any, len(kinds))
	for i, k := range kinds {
		args[i] = k
	}
	rows, err := db.Query(
		"SELECT task_id, kind, objective, operational_scope, status, updated_at"+
			" FROM tasks WHERE kind IN ("+marks+") ORDER BY updated_at DESC LIMIT 50",
		args...)
	if err != nil {
		rows = nil
	}
	for _, row := range rows {
		scope := asStr(row["operational_scope"])
		status := asStr(row["status"])
		kind := asStr(row["kind"])
		entry := map[string]any{
			"scope":   scope,
			"kind":    kind,
			"ref":     row["task_id"],
			"summary": truncate(asStr(row["objective"]), 120),
			"status":  status,
		}
		if inFlight[status] {
			if scope == "household" {
				sections["household_commitments"] = append(
					sections["household_commitments"].([]any), entry)
			} else if scope == "company" {
				sections["business_commitments"] = append(
					sections["business_commitments"].([]any), entry)
			}
		}
		if kind == "g35.decision" && status == "created" {
			sections["pending_decisions"] = append(sections["pending_decisions"].([]any), entry)
		}
		if kind == "g35.gap" && status == "created" {
			gaps, _ := sections["configuration_gaps"].([]any)
			gaps = append(gaps, entry)
			sections["configuration_gaps"] = gaps
		}
	}
	// G35-K: deadlines/conflicts/obligations from EXISTING findings + finance
	// records only — scope-tagged, never record contents; stale findings are
	// flagged rather than silently dropped.
	deadlines := []any{}
	byDue := map[string][]string{}
	findingRows, _ := db.Query(
		"SELECT task_id, payload, operational_scope FROM tasks WHERE kind='g35.finding'")
	for _, row := range findingRows {
		var block map[string]any
		if payload, ok := row["payload"].(string); ok {
			_ = json.Unmarshal([]byte(payload), &block)
		}
		if block == nil {
			continue
		}
		finding, _ := block["finding"].(map[string]any)
		if finding == nil {
			continue
		}
		if stale, ok := finding["stale"].(bool); ok && stale {
			continue
		}
		fPayload, _ := finding["payload"].(map[string]any)
		due := asStr(fPayload["due_date"])
		if due == "" {
			continue
		}
		scope := asStr(row["operational_scope"])
		deadlines = append(deadlines, map[string]any{
			"ref": row["task_id"], "scope": scope, "due": due})
		byDue[due] = append(byDue[due], scope)
	}
	sort.SliceStable(deadlines, func(i, j int) bool {
		return asStr(deadlines[i].(map[string]any)["due"]) <
			asStr(deadlines[j].(map[string]any)["due"])
	})
	sections["upcoming_deadlines"] = deadlines
	// a scheduling conflict = the SAME due date claims both scopes' attention
	dueKeys := make([]string, 0, len(byDue))
	for due := range byDue {
		dueKeys = append(dueKeys, due)
	}
	sort.Strings(dueKeys)
	conflicts := []any{}
	for _, due := range dueKeys {
		scopes := byDue[due]
		unique := map[string]bool{}
		names := []string{}
		for _, s := range scopes {
			if !unique[s] {
				unique[s] = true
				names = append(names, s)
			}
		}
		sort.Strings(names)
		if len(names) > 1 {
			conflicts = append(conflicts, map[string]any{"due": due, "scopes": names})
		}
	}
	sections["scheduling_conflicts"] = conflicts
	obligations := []any{}
	if sigs, err := db.Query(
		"SELECT * FROM financial_signals WHERE scope = ? ORDER BY created_at", "company"); err == nil {
		for _, sig := range sigs {
			// python truthiness: amount_cents None/0 contribute no obligation
			switch v := sig["amount_cents"].(type) {
			case int64:
				if v == 0 {
					continue
				}
			case float64:
				if v == 0 {
					continue
				}
			case nil:
				continue
			}
			obligations = append(obligations, map[string]any{
				"ref": sig["signal_id"], "basis": sig["amount_basis"]})
		}
	}
	sections["financial_obligations"] = obligations
	return sections
}
