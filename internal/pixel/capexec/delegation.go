package capexec

// Verbatim Go port of v1.8.x capabilities/delegation.py (G14, G23-3a/3b) +
// capabilities/federation.py (G23). Honesty rules carry over verbatim:
// persist BEFORE dispatch, never invent a submission endpoint, never re-run a
// side-effecting task with an uncertain outcome, cancel loudly (B1/B5).

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"app/internal/pixel/orgstore"
)

var harnessProvider = map[string]string{"openclaw": "openclaw_gateway", "hermes": "hermes_home"}

func digest8(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])[:8]
}

func makeTaskID(correlationID, target, objective string) string {
	sum := sha256.Sum256([]byte(correlationID + "|" + target + "|" + objective))
	return "task." + hex.EncodeToString(sum[:])[:12]
}

func planRequestID(taskID string) string { return fmt.Sprintf("request.plan.%s", digest8(taskID)) }

// TaskAudit exposes the delegation audit channel (delegation._audit) to the
// reconcile flow, which uses the same helper in v1 (reconcile.py imports
// _audit from delegation).
func TaskAudit(audit *orgstore.AuditStore, taskID, detail, outcome string) {
	delegationAudit(audit, taskID, detail, outcome)
}

func delegationAudit(audit *orgstore.AuditStore, taskID, detail, outcome string) {
	if outcome == "" {
		outcome = "info"
	}
	_ = audit.Append(map[string]any{
		"event_id":    fmt.Sprintf("deleg.%s.%s", taskID, digest8(taskID+detail)),
		"occurred_at": orgstore.Now(),
		"actor":       "system",
		"action":      "delegation",
		"outcome":     outcome,
		"detail":      detail,
	})
}

func marshalJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func parseJSONObject(raw any) map[string]any {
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

func harnessOf(db *orgstore.DB, row map[string]any) string {
	employee, err := orgstore.NewEmployeeStore(db).Get(asStr(row["assigned_employee_id"]))
	if err != nil || employee == nil {
		return "none"
	}
	if h := asStr(employee["harness"]); h != "" {
		return h
	}
	return "none"
}

// dispatchTask is _dispatch_task (delegation.py:83-134): honest refusals land
// the row nonterminal `blocked` (auditted); `cancelled` stays CHO-only.
func dispatchTask(db *orgstore.DB, registry *Registry, audit *orgstore.AuditStore, tasks *orgstore.TaskStore, row map[string]any) map[string]any {
	taskID := asStr(row["task_id"])
	harness := harnessOf(db, row)
	providerID := harnessProvider[harness]
	reg, _ := registry.Get(providerID)
	if reg == nil {
		reason := fmt.Sprintf("no harness provider for '%s'", harness)
		if _, err := tasks.Attach(taskID, map[string]any{"blocker": "B1", "blocked_reason": reason}, "blocked"); err != nil {
			return map[string]any{"error": err.Error()}
		}
		result := map[string]any{"task_id": taskID, "dispatched": false, "status": "blocked",
			"reason": reason, "blocker": "B1"}
		delegationAudit(audit, taskID, marshalJSON(result), "deny")
		return result
	}
	resp := map[string]any{"supported": false, "reason": "no handler"}
	if reg.Handler != nil {
		resp = reg.Handler.Invoke("task.submit", map[string]any{
			"task_id": taskID, "objective": row["objective"],
			"scope": row["operational_scope"], "correlation_id": row["correlation_id"],
			"requested_by": row["requested_by"],
		})
		if resp == nil {
			resp = map[string]any{"supported": false, "reason": "no handler"}
		}
	}
	if supported, _ := resp["supported"].(bool); !supported {
		blocker := "B1"
		if harness == "hermes" {
			blocker = "B5"
		}
		reason := asStr(resp["reason"])
		if reason == "" {
			reason = "harness does not support task.submit"
		}
		if _, err := tasks.Attach(taskID, map[string]any{"blocker": blocker, "blocked_reason": reason}, "blocked"); err != nil {
			return map[string]any{"error": err.Error()}
		}
		result := map[string]any{"task_id": taskID, "dispatched": false, "status": "blocked",
			"reason": reason, "blocker": blocker}
		delegationAudit(audit, taskID, marshalJSON(result), "deny")
		return result
	}
	fresh, _ := tasks.Get(taskID)
	if fresh != nil {
		switch asStr(fresh["status"]) {
		case "created", "planning", "blocked":
			if _, err := tasks.Transition(taskID, "authorized"); err != nil {
				return map[string]any{"error": err.Error()}
			}
		}
	}
	if _, err := tasks.Transition(taskID, "dispatched"); err != nil {
		return map[string]any{"error": err.Error()}
	}
	remoteRaw, _ := resp["result"].(map[string]any)
	remoteID := ""
	remoteState := ""
	var remoteOutput any
	if remoteRaw != nil {
		remoteID = asStr(remoteRaw["taskId"])
		remoteState = asStr(remoteRaw["state"])
		remoteOutput = remoteRaw["output"]
	}
	// C2/C-H1: durable correlation — native execution id + attempt live on the
	// organizational row (attempt derivable from the audit trail; no second
	// task store). Authorized re-dispatch starts a NEW attempt.
	var attempt int64 = 1
	if n, err := countPriorDispatches(db, taskID); err == nil {
		attempt = n + 1
	}
	nativeState := remoteState
	if nativeState == "" {
		nativeState = "dispatched"
	}
	if _, err := tasks.Attach(taskID, map[string]any{
		"remote_id":           remoteID,
		"last_native_state":   nativeState,
		"attempt":             attempt,
		"execution_uncertain": false,
	}, ""); err != nil {
		return map[string]any{"error": err.Error()}
	}
	delegationAudit(audit, taskID, marshalJSON(map[string]any{
		"task_id": taskID, "dispatched": true, "remote_id": remoteID}), "")
	// Synchronous execution surfaces (OpenAI-compatible chat completions)
	// return the terminal state and output in the submit response. When
	// present, walk the legal arc and persist the result immediately — no
	// background retrieval needed for single-turn synchronous dispatches.
	if remoteState == "completed" || remoteState == "failed" {
		if _, err := tasks.Transition(taskID, "running"); err != nil {
			return map[string]any{"error": err.Error()}
		}
		if remoteState == "completed" {
			if _, err := tasks.Transition(taskID, "completed"); err != nil {
				return map[string]any{"error": err.Error()}
			}
			blob, _ := json.Marshal(remoteOutput)
			_ = db.Tx(func(tx *sql.Tx) error {
				_, err := tx.Exec(
					"INSERT INTO task_results (task_id, status, result, updated_at) VALUES (?, 'completed', ?, ?)"+
						" ON CONFLICT(task_id) DO UPDATE SET status='completed', result=excluded.result, updated_at=excluded.updated_at",
					taskID, string(blob), orgstore.Now())
				return err
			})
		} else {
			if _, err := tasks.Transition(taskID, "failed"); err != nil {
				return map[string]any{"error": err.Error()}
			}
		}
		delegationAudit(audit, taskID, marshalJSON(map[string]any{
			"task_id": taskID, "state": remoteState, "via": "synchronous-submit"}), "")
		return map[string]any{"task_id": taskID, "dispatched": true, "remote_id": remoteID,
			"state": remoteState, "blocker": nil}
	}
	// C-H2: dispatch handoff acknowledged; 'running' arrives only via a native
	// execution observation.
	return map[string]any{"task_id": taskID, "dispatched": true, "remote_id": remoteID, "blocker": nil}
}

func countPriorDispatches(db *orgstore.DB, taskID string) (int64, error) {
	row, err := db.QueryOne(
		"SELECT COUNT(*) AS c FROM audit_events WHERE action = 'delegation'"+
			" AND detail LIKE ? AND detail LIKE '%\"dispatched\": true%'",
		fmt.Sprintf("%%%s%%", taskID))
	if err != nil || row == nil {
		return 0, err
	}
	switch v := row["c"].(type) {
	case int64:
		return v, nil
	case float64:
		return int64(v), nil
	}
	return 0, nil
}

// MakeDelegationAdapter builds the `delegate_task` adapter (delegation.py:139-218).
func MakeDelegationAdapter(db *orgstore.DB, registry *Registry, audit *orgstore.AuditStore) Adapter {
	return func(payload map[string]any, employeeID string, _ string) map[string]any {
		targetID := asStr(payload["target_employee_id"])
		objective := asStr(payload["objective"])
		scope := asStr(payload["scope"])
		if scope == "" {
			scope = "company"
		}
		correlationID := asStr(payload["correlation_id"])
		if correlationID == "" {
			correlationID = asStr(payload["request_key"])
		}
		if targetID == "" || objective == "" {
			panic(Failure("malformed delegation: target and objective required"))
		}

		store := orgstore.NewEmployeeStore(db)
		target, err := store.Get(targetID)
		if err != nil {
			panic(err)
		}
		if target == nil || !activeLifecycles[asStr(target["lifecycle"])] {
			panic(Failure("target employee not actionable"))
		}

		taskID := makeTaskID(correlationID, targetID, objective)
		tasks := orgstore.NewTaskStore(db)
		existing, err := tasks.Get(taskID)
		if err != nil {
			panic(err)
		}
		// duplicate suppression by deterministic id
		if existing != nil {
			switch asStr(existing["status"]) {
			case "cancelled", "failed", "verified":
				out := map[string]any{"replayed": true, "dispatched": nil}
				for k, v := range existing {
					out[k] = v
				}
				return out
			case "blocked":
				// retried through this same authorized path (fall through)
			default:
				// in-flight: replay without re-dispatch
				out := map[string]any{"replayed": true, "dispatched": nil}
				for k, v := range existing {
					out[k] = v
				}
				return out
			}
		}

		// 1. persist BEFORE any dispatch
		payloadOut := map[string]any{"target": targetID}
		if b, ok := payload["verify"].(bool); ok && b {
			payloadOut["verify"] = true
		}
		if _, err := tasks.Create(map[string]any{
			"task_id":              taskID,
			"kind":                 "delegation",
			"objective":            objective,
			"operational_scope":    scope,
			"requested_by":         employeeID,
			"assigned_employee_id": targetID,
			"status":               "created",
			"correlation_id":       correlationID,
			"payload":              payloadOut,
		}); err != nil {
			panic(err)
		}
		_ = payloadOut

		// 2. G23-3a plan gate: hold in planning with a pending owner approval
		if b, ok := payload["plan_required"].(bool); ok && b {
			if _, err := tasks.Transition(taskID, "planning"); err != nil {
				panic(err)
			}
			requestID := planRequestID(taskID)
			approvals := orgstore.NewApprovalStore(db)
			if got, _ := approvals.Get(requestID); got == nil {
				if _, err := approvals.Create(map[string]any{
					"request_id":        requestID,
					"task_id":           taskID,
					"requested_by":      employeeID,
					"reason":            truncate180("plan review: " + objective),
					"operational_scope": scope,
				}); err != nil {
					panic(err)
				}
			}
			result := map[string]any{"task_id": taskID, "dispatched": false,
				"planning": true, "approval_request_id": requestID}
			delegationAudit(audit, taskID, marshalJSON(result), "")
			return result
		}

		created, _ := tasks.Get(taskID)
		if created == nil {
			panic(Failure("task vanished after create: %s", taskID))
		}
		return dispatchTask(db, registry, audit, tasks, created)
	}
}

func truncate180(s string) string {
	if len(s) > 180 {
		return s[:180]
	}
	return s
}

// PlanFlow is make_plan_flow (G23-3a): the plan TEXT is inert data; the
// approve decision is an approvals-row record made by the owner session only.
type PlanFlow struct {
	Db        *orgstore.DB
	Reg       *Registry
	Audit     *orgstore.AuditStore
	Tasks     *orgstore.TaskStore
	Approvals *orgstore.ApprovalStore
}

func MakePlanFlow(db *orgstore.DB, reg *Registry, audit *orgstore.AuditStore) *PlanFlow {
	return &PlanFlow{Db: db, Reg: reg, Audit: audit,
		Tasks: orgstore.NewTaskStore(db), Approvals: orgstore.NewApprovalStore(db)}
}

func (f *PlanFlow) approvalState(taskID string) (map[string]any, error) {
	return f.Approvals.Get(planRequestID(taskID))
}

func (f *PlanFlow) PlanFor(taskID string) (map[string]any, error) {
	tasks := orgstore.NewTaskStore(f.Db)
	row, err := tasks.Get(taskID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, Failure("unknown task: %s", taskID)
	}
	payload := parseJSONObject(row["payload"])
	plan := asStr(payload["plan"])
	fresh := asStr(payload["planned_via"])
	if plan == "" {
		employee, _ := orgstore.NewEmployeeStore(f.Db).Get(asStr(row["assigned_employee_id"]))
		harness := "none"
		if employee != nil && asStr(employee["harness"]) != "" {
			harness = asStr(employee["harness"])
		}
		prompt := fmt.Sprintf("Task: %s\nAssigned to: %s (harness: %s). Produce a SHORT execution plan: 3-6 numbered steps, nothing else.",
			asStr(row["objective"]), asStr(row["assigned_employee_id"]), harness)
		result, err := f.Reg.InvokeProvider("litellm", "chat.completions", map[string]any{
			"messages": []any{map[string]any{"role": "user", "content": prompt}},
		})
		if err != nil {
			return nil, err // provider registry raises honestly (500 upstream)
		}
		plan = asStr(result["content"])
		fresh = fmt.Sprintf("litellm:%s", asStr(result["model"]))
		if _, err := tasks.Attach(taskID, map[string]any{"plan": plan, "planned_via": fresh}, ""); err != nil {
			return nil, err
		}
	}
	approval, _ := f.approvalState(taskID)
	final, _ := tasks.Get(taskID)
	if approval != nil {
		return map[string]any{
			"task_id": taskID, "plan": plan, "status": final["status"],
			"approval_request_id": approval["request_id"], "approval_status": approval["status"],
		}, nil
	}
	return map[string]any{
		"task_id": taskID, "plan": plan, "status": final["status"],
		"approval_request_id": nil, "approval_status": nil,
	}, nil
}

func (f *PlanFlow) Review(taskID, decision, decidedBy string) (map[string]any, error) {
	if decision != "approved" && decision != "denied" {
		return nil, Failure("decision must be approved or denied")
	}
	approval, err := f.approvalState(taskID)
	if err != nil {
		return nil, err
	}
	row, err := f.Tasks.Get(taskID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, Failure("unknown task: %s", taskID)
	}
	var existing any
	if approval != nil {
		existing = approval["status"]
	}
	if (approval != nil && asStr(existing) == "denied") || (approval == nil && decision == "denied") {
		if asStr(row["status"]) == "planning" {
			if _, err := f.Tasks.Transition(taskID, "cancelled"); err != nil {
				return nil, err
			}
		}
		finalRow, _ := f.Tasks.Get(taskID)
		if finalRow == nil {
			finalRow = row
		}
		delegationAudit(f.Audit, taskID, marshalJSON(map[string]any{"plan_review": "denied", "by": decidedBy}), "deny")
		return map[string]any{"task_id": taskID, "status": finalRow["status"], "dispatched": false}, nil
	}
	if approval != nil && asStr(existing) == "approved" && asStr(row["status"]) != "planning" {
		out := map[string]any{"plan_review": "approved", "dispatched": nil, "replayed": true}
		for k, v := range row {
			out[k] = v
		}
		return out, nil
	}
	if _, err := f.Approvals.Decide(planRequestID(taskID), decision, decidedBy); err != nil {
		return nil, Failure("approval no longer pending: %v", err) // decided elsewhere / raced → 409
	}
	if decision == "denied" {
		if _, err := f.Tasks.Transition(taskID, "cancelled"); err != nil {
			return nil, err
		}
		delegationAudit(f.Audit, taskID, marshalJSON(map[string]any{"plan_review": "denied", "by": decidedBy}), "deny")
		return map[string]any{"task_id": taskID, "status": "cancelled", "dispatched": false}, nil
	}
	dispatchedRow, err := f.Tasks.Get(taskID)
	if err != nil {
		return nil, err
	}
	if dispatchedRow == nil {
		return nil, Failure("task vanished: %s", taskID)
	}
	out := dispatchTask(f.Db, f.Reg, f.Audit, f.Tasks, dispatchedRow)
	out["plan_review"] = "approved"
	return out, nil
}

// ResultRetriever is make_result_retriever: uncertain outcomes stay uncertain.
func MakeResultRetriever(db *orgstore.DB, reg *Registry, audit *orgstore.AuditStore) func(taskID string) (map[string]any, error) {
	return func(taskID string) (map[string]any, error) {
		tasks := orgstore.NewTaskStore(db)
		row, err := tasks.Get(taskID)
		if err != nil {
			return nil, err
		}
		if row == nil {
			return nil, Failure("unknown task: %s", taskID)
		}
		status := asStr(row["status"])
		if status == "completed" || status == "verified" {
			saved, _ := db.QueryOne("SELECT result FROM task_results WHERE task_id = ?", taskID)
			var savedResult any = "{}"
			if saved != nil {
				savedResult = saved["result"]
			}
			if s, ok := savedResult.(string); ok {
				var parsed any
				if json.Unmarshal([]byte(s), &parsed) == nil {
					savedResult = parsed
				}
			}
			payload := parseJSONObject(row["payload"])
			return map[string]any{"result": savedResult, "task_id": taskID,
				"status": status, "verification": payload["verification"]}, nil
		}
		if status != "running" && status != "dispatched" {
			return map[string]any{"task_id": taskID, "status": status, "result": nil}, nil
		}
		if status == "dispatched" {
			if _, err := tasks.Transition(taskID, "running"); err != nil {
				return nil, err
			}
			row, _ = tasks.Get(taskID)
			if row == nil {
				return nil, Failure("unknown task: %s", taskID)
			}
			status = "running"
		}
		providerID := harnessProvider[harnessOf(db, row)]
		regProvider, _ := reg.Get(providerID)
		if regProvider == nil || regProvider.Handler == nil {
			return map[string]any{"task_id": taskID, "status": "running",
				"uncertain": true, "reason": "harness unavailable"}, nil
		}
		resp := regProvider.Handler.Invoke("task.result", map[string]any{"task_id": taskID})
		if resp == nil {
			resp = map[string]any{}
		}
		if supported, _ := resp["supported"].(bool); !supported {
			return map[string]any{"task_id": taskID, "status": "running",
				"uncertain": true, "reason": resp["reason"]}, nil
		}
		remote, _ := resp["result"].(map[string]any)
		state := ""
		if remote != nil {
			state = asStr(remote["state"])
		}
		if state == "completed" {
			output := remote["output"]
			if _, err := tasks.Transition(taskID, "completed"); err != nil {
				return nil, err
			}
			blob, _ := json.Marshal(output)
			if err := db.Tx(func(tx *sql.Tx) error {
				_, err := tx.Exec(
					"INSERT INTO task_results (task_id, status, result, updated_at) VALUES (?, 'completed', ?, ?)"+
						" ON CONFLICT(task_id) DO UPDATE SET status='completed', result=excluded.result, updated_at=excluded.updated_at",
					taskID, string(blob), orgstore.Now())
				return err
			}); err != nil {
				return nil, err
			}
			verification := verifyResult(db, reg, audit, tasks, taskID, output)
			if asStr(verification["verdict"]) == "verified" {
				final, err := tasks.Attach(taskID, map[string]any{"verification": verification}, "verified")
				if err != nil {
					return nil, err
				}
				return map[string]any{"task_id": taskID, "status": final["status"],
					"result": output, "verification": verification}, nil
			}
			if verification["verdict"] != "skipped" {
				final, err := tasks.Attach(taskID, map[string]any{"verification": verification}, "")
				if err != nil {
					return nil, err
				}
				return map[string]any{"task_id": taskID, "status": final["status"],
					"result": output, "verification": verification}, nil
			}
			return map[string]any{"task_id": taskID, "status": "completed",
				"result": output, "verification": nil}, nil
		}
		if state == "failed" {
			if _, err := tasks.Transition(taskID, "failed"); err != nil {
				return nil, err
			}
			return map[string]any{"task_id": taskID, "status": "failed", "result": remote["output"]}, nil
		}
		return map[string]any{"task_id": taskID, "status": status, "uncertain": true}, nil
	}
}

// verifyResult (G23-3b): one fresh harness re-poll vs the stored result.
// NEVER a re-dispatch: side effects are never re-run (G14 mandate).
func verifyResult(db *orgstore.DB, reg *Registry, audit *orgstore.AuditStore, tasks *orgstore.TaskStore, taskID string, storedOutput any) map[string]any {
	row, _ := tasks.Get(taskID)
	payload := parseJSONObject(nil)
	if row != nil {
		payload = parseJSONObject(row["payload"])
	}
	if b, _ := payload["verify"].(bool); !b {
		return map[string]any{"verdict": "skipped"}
	}
	providerID := harnessProvider[harnessOf(db, row)]
	regProvider, _ := reg.Get(providerID)
	verdict := "unavailable"
	detail := map[string]any{}
	if regProvider == nil || regProvider.Handler == nil {
		detail["reason"] = "harness unavailable"
	} else {
		resp := regProvider.Handler.Invoke("task.result", map[string]any{"task_id": taskID})
		var fresh map[string]any
		if resp != nil {
			if supported, _ := resp["supported"].(bool); supported {
				fresh, _ = resp["result"].(map[string]any)
			}
		}
		if fresh != nil && asStr(fresh["state"]) == "completed" {
			same := marshalJSON(fresh["output"]) == marshalJSON(storedOutput)
			if same {
				verdict, detail = "verified", map[string]any{}
			} else {
				verdict, detail = "divergent", map[string]any{"detail": "fresh re-poll diverged from the stored result"}
			}
		} else {
			detail["reason"] = "harness re-poll not supported"
		}
	}
	merged := map[string]any{"verification": verdict}
	for k, v := range detail {
		merged[k] = v
	}
	outcome := "info"
	if verdict != "verified" {
		outcome = "error"
	}
	delegationAudit(audit, taskID, marshalJSON(merged), outcome)
	out := map[string]any{"verdict": verdict, "checked_at": orgstore.Now()}
	for k, v := range detail {
		out[k] = v
	}
	return out
}

// ReconcileStale is delegation.reconcile_stale (D0 C-H1): a local cancellation
// proves nothing about remote execution — unacknowledged dispatches become
// OUTCOME-UNCERTAIN (never silently cancelled, never silently re-run).
func ReconcileStale(db *orgstore.DB) (map[string]any, error) {
	tasks := orgstore.NewTaskStore(db)
	rows, err := db.Query("SELECT task_id, status FROM tasks WHERE status IN ('dispatched')")
	if err != nil {
		return nil, err
	}
	out := map[string]any{"reconciled": []map[string]any{}}
	for _, row := range rows {
		if _, err := tasks.Attach(asStr(row["task_id"]), map[string]any{
			"execution_uncertain": true,
			"uncertain_since":     orgstore.Now(),
			"uncertain_reason":    "local restart/timeout: dispatch not re-acknowledged; remote outcome unknown",
		}, ""); err != nil {
			return nil, err
		}
		out["reconciled"] = append(out["reconciled"].([]map[string]any),
			map[string]any{"task_id": row["task_id"], "action": "marked-outcome-uncertain"})
	}
	return out, nil
}

// ---- federation.py (G23): manifest + sanitized event ingestion ----

var Manifest = map[string]any{
	"email.send": map[string]any{"owner": "openclaw", "scopes": []string{"mail.send"},
		"approval": "cho", "reporting": "task.result via openclaw_gateway",
		"note": "Harness owns retrieval/parse/draft/delivery; Pixel gets events+approvals."},
	"email.classify": map[string]any{"owner": "openclaw", "scopes": []string{"mail.read"},
		"approval": nil, "reporting": nil,
		"note": "Runs in the harness; Pixel receives only the proposed organizational action."},
	"messaging.post": map[string]any{"owner": "pixel", "scopes": []string{"comms.post"},
		"approval": nil, "reporting": "delivery status via gateway audit",
		"note": "Harnesses use established channels; Pixel coordinates and observes."},
	"memory.share": map[string]any{"owner": "pixel", "scopes": []string{"chroma.write"},
		"approval": nil, "reporting": "chromadb heartbeat",
		"note": "Explicit shared org knowledge only; never auto-duplicate private agent memory."},
}

func FederationResolve(capabilityID string) (map[string]any, error) {
	row, ok := Manifest[capabilityID].(map[string]any)
	if !ok {
		return nil, Failure("capability not in manifest: %s", capabilityID)
	}
	return row, nil
}

// MakeFederationIngest (federation.py): one event id, one task — idempotency
// via the deterministic correlation id; events carry sanitized summaries only.
func MakeFederationIngest(db *orgstore.DB, reg *Registry, audit *orgstore.AuditStore) func(event map[string]any, requestedBy string) (map[string]any, error) {
	adapter := MakeDelegationAdapter(db, reg, audit)
	return func(event map[string]any, requestedBy string) (map[string]any, error) {
		if event == nil {
			return nil, Failure("event must be an object")
		}
		eventID := strings.TrimSpace(asStr(event["event_id"]))
		capabilityID := strings.TrimSpace(asStr(event["capability"]))
		if eventID == "" || capabilityID == "" {
			return nil, Failure("event requires event_id and capability")
		}
		cap, err := FederationResolve(capabilityID)
		if err != nil {
			return nil, err
		}
		if asStr(cap["owner"]) == "pixel" {
			return map[string]any{"event_id": eventID, "capability": capabilityID,
				"owner": "pixel", "dispatched": nil,
				"note": "pixel-owned capability executed internally"}, nil
		}
		// G23: a missing roster binding is an onboarding gap, never code around.
		employees, err := orgstore.NewEmployeeStore(db).All()
		if err != nil {
			return nil, err
		}
		target := ""
		for _, e := range employees {
			if asStr(e["harness"]) == asStr(cap["owner"]) && activeLifecycles[asStr(e["lifecycle"])] {
				target = asStr(e["employee_id"])
				break
			}
		}
		if target == "" {
			return nil, Failure("no active employee bound to harness '%s' — an onboarding gap, not an integration bug to code around", asStr(cap["owner"]))
		}
		approval := ""
		if a, _ := cap["approval"].(string); a != "" {
			approval = a
		}
		planRequired := approval == "cho"
		objective := strings.TrimSpace(asStr(event["summary"]))
		if objective == "" {
			objective = capabilityID
		}
		// the adapter consumes the event through the executor's authorized path
		return adapter(map[string]any{
			"target_employee_id": target,
			"objective":          objective,
			"scope":              "company",
			"correlation_id":     eventID,
			"plan_required":      planRequired,
			"capability":         capabilityID,
		}, requestedBy, ""), nil
	}
}
