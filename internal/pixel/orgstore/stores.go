package orgstore

// Verbatim Go port of v1.8.x persistence/store.py contracts (docs/GO-1.md
// R4-R10). Error strings are byte-pinned to the python source; CAS guards
// are single statements with rowcount checks; multi-statement writes run
// inside Tx (BEGIN IMMEDIATE via the DSN _txlock).

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"modernc.org/sqlite"
	_ "modernc.org/sqlite"
)

// EMPLOYEE_LIFECYCLE_TRANSITIONS (db.py:325-336).
var EmployeeLifecycleTransitions = map[string]map[string]bool{
	"discovered": {"unassigned": true, "retired": true},
	"unassigned": {"registered": true, "retired": true},
	"registered": {"available": true, "retired": true},
	"available":  {"working": true, "waiting": true, "blocked": true, "offline": true, "retired": true, "on_demand": true},
	"working":    {"available": true, "waiting": true, "blocked": true, "offline": true},
	"waiting":    {"available": true, "working": true, "blocked": true, "offline": true},
	"blocked":    {"available": true, "working": true, "offline": true, "retired": true},
	"offline":    {"available": true, "retired": true},
	"on_demand":  {"available": true, "working": true, "waiting": true, "offline": true, "retired": true},
	"retired":    {},
}

// TASK_TRANSITIONS (db.py:338-361).
var TaskTransitions = map[string]map[string]bool{
	"created":    {"authorized": true, "planning": true, "blocked": true, "cancelled": true},
	"planning":   {"authorized": true, "blocked": true, "cancelled": true},
	"authorized": {"dispatched": true, "blocked": true, "cancelled": true},
	"dispatched": {"running": true, "blocked": true, "cancelled": true},
	"running":    {"completed": true, "failed": true, "blocked": true, "cancelled": true, "waiting": true},
	"waiting":    {"running": true, "completed": true, "failed": true, "blocked": true, "cancelled": true},
	"completed":  {"verified": true},
	// G35-A R1: nonterminal blocked; blocked -> blocked is legal (evidence update).
	"blocked":   {"authorized": true, "blocked": true, "cancelled": true},
	"failed":    {},
	"cancelled": {},
	"verified":  {},
}

var employeeColumns = []string{
	"employee_id", "display_name", "sprite_id", "harness",
	"native_harness_id", "harness_instance_id", "session_id", "current_task_id",
	"operational_scope", "authorization_context", "lifecycle", "asserted_id",
	"verified_binding", "updated_at",
}

// ---- EmployeeStore (store.py:41-201) ----

type EmployeeStore struct{ db *DB }

func NewEmployeeStore(db *DB) *EmployeeStore { return &EmployeeStore{db: db} }

func marshalJSONOr(value any, fallback string) string {
	if value == nil {
		return fallback
	}
	b, err := json.Marshal(value)
	if err != nil {
		return fallback
	}
	return string(b)
}

// decodeEmployeeRow mirrors store.Get/All: authorization_context always a
// parsed list (NULL -> []), verified_binding a parsed object or nil.
func decodeEmployeeRow(row map[string]any) map[string]any {
	var ac any
	if acRaw, _ := row["authorization_context"].(string); acRaw != "" {
		_ = json.Unmarshal([]byte(acRaw), &ac)
	}
	if ac == nil {
		ac = []any{}
	}
	row["authorization_context"] = ac
	if vbRaw, present := row["verified_binding"]; !present || vbRaw == nil || vbRaw == "" {
		row["verified_binding"] = nil
	} else if s, ok := vbRaw.(string); ok && s != "" {
		var vb any
		_ = json.Unmarshal([]byte(s), &vb)
		row["verified_binding"] = vb
	}
	return row
}

func (s *EmployeeStore) Upsert(employee map[string]any) error {
	values := make([]any, 0, len(employeeColumns))
	for _, c := range employeeColumns {
		switch c {
		case "updated_at":
			values = append(values, Now())
		case "authorization_context":
			raw, ok := employee["authorization_context"].(string)
			if employee["authorization_context"] == nil {
				raw = "[]"
				ok = true
			}
			if !ok {
				raw = marshalJSONOr(employee["authorization_context"], "[]")
			}
			values = append(values, raw)
		default:
			values = append(values, employee[c])
		}
	}
	cols := strings.Join(employeeColumns, ", ")
	placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(employeeColumns)), ", ")
	return s.db.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(
			fmt.Sprintf("INSERT OR REPLACE INTO employees (%s) VALUES (%s)", cols, placeholders),
			values...)
		return err
	})
}

func (s *EmployeeStore) Count() (int, error) { return s.db.Count("employees") }

func (s *EmployeeStore) Get(employeeID string) (map[string]any, error) {
	found, err := s.db.QueryOne("SELECT * FROM employees WHERE employee_id = ?", employeeID)
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, nil
	}
	return decodeEmployeeRow(found), nil
}

func (s *EmployeeStore) All() ([]map[string]any, error) {
	rows, err := s.db.Query("SELECT * FROM employees ORDER BY employee_id")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		decodeEmployeeRow(row)
	}
	return rows, nil
}

// write is store.py:89-105 _write: CAS — assignments applied only while the
// expected lifecycle holds; exact error strings on stale/unknown.
func (s *EmployeeStore) write(employeeID string, assignments map[string]any, expectedLifecycle string) (map[string]any, error) {
	keys := make([]string, 0, len(assignments))
	for k := range assignments {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	sets := make([]string, 0, len(assignments))
	values := make([]any, 0, len(assignments)+3)
	for _, k := range keys {
		sets = append(sets, k+" = ?")
		values = append(values, assignments[k])
	}
	values = append(values, Now(), employeeID, expectedLifecycle)
	res, err := s.db.db.Exec(
		fmt.Sprintf(
			"UPDATE employees SET %s, updated_at = ? WHERE employee_id = ? AND lifecycle = ?",
			strings.Join(sets, ", "),
		),
		values...,
	)
	if err != nil {
		return nil, err
	}
	if affected, _ := res.RowsAffected(); affected != 1 {
		current, getErr := s.Get(employeeID)
		if getErr != nil {
			return nil, getErr
		}
		if current == nil {
			return nil, storageErrorf("unknown employee: %s", employeeID)
		}
		return nil, storageErrorf("stale or illegal update for %s (lifecycle now %s)",
			employeeID, current["lifecycle"])
	}
	return s.Get(employeeID)
}

func (s *EmployeeStore) SetLifecycle(employeeID, newStatus string) (map[string]any, error) {
	current, err := s.Get(employeeID)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, storageErrorf("unknown employee: %s", employeeID)
	}
	lifecycle, _ := current["lifecycle"].(string)
	if !EmployeeLifecycleTransitions[lifecycle][newStatus] {
		return nil, storageErrorf("illegal lifecycle %s -> %s", lifecycle, newStatus)
	}
	return s.write(employeeID, map[string]any{"lifecycle": newStatus}, lifecycle)
}

// Bind is store.py:115-165: instance + native id mandatory; uniqueness by the
// migration-2 partial unique index — the impersonation guard. verified_binding
// is NOT granted here; only verify() grants it.
func (s *EmployeeStore) Bind(employeeID, harness, nativeAgentID, harnessInstanceID, profileLabel, provenance string) (map[string]any, error) {
	if harness != "openclaw" && harness != "hermes" {
		return nil, storageErrorf("unsupported harness: %s", harness)
	}
	if nativeAgentID == "" || harnessInstanceID == "" {
		return nil, storageErrorf("native_agent_id and harness_instance_id are required")
	}
	bindingID := fmt.Sprintf("binding.%s.%s.%s", employeeID, harness, nativeAgentID)
	err := s.db.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(
			"INSERT OR REPLACE INTO runtime_bindings (binding_id, employee_id, harness, harness_instance_id, native_agent_id, profile_label, bound_at, active, provenance) VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)",
			bindingID, employeeID, harness, harnessInstanceID, nativeAgentID, profileLabel, Now(), provenance,
		); err != nil {
			return err
		}
		_, err := tx.Exec(
			"UPDATE employees SET harness = ?, native_harness_id = ?, harness_instance_id = ?, updated_at = ? WHERE employee_id = ?",
			harness, nativeAgentID, harnessInstanceID, Now(), employeeID,
		)
		return err
	})
	if err != nil {
		var se *sqlite.Error
		if asErr(err, &se) && (se.Code() == 2067 || se.Code() == 19) {
			return nil, storageErrorf("impersonation refusal: %s:%s is already bound", harness, nativeAgentID)
		}
		return nil, err
	}
	row, err := s.Get(employeeID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"binding_id": bindingID}
	for k, v := range row {
		out[k] = v
	}
	return out, nil
}

// RevokeBinding is store.py:167-181: lease deactivated + verification withdrawn.
func (s *EmployeeStore) RevokeBinding(employeeID, bindingID string) (map[string]any, error) {
	res, err := s.db.db.Exec(
		"UPDATE runtime_bindings SET active = 0 WHERE binding_id = ? AND employee_id = ? AND active = 1",
		bindingID, employeeID,
	)
	if err != nil {
		return nil, err
	}
	if affected, _ := res.RowsAffected(); affected != 1 {
		return nil, storageErrorf("unknown or already-revoked binding: %s", bindingID)
	}
	row, err := s.Get(employeeID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, storageErrorf("unknown employee: %s", employeeID)
	}
	lifecycle, _ := row["lifecycle"].(string)
	return s.write(employeeID, map[string]any{"verified_binding": nil}, lifecycle)
}

// VerifyBinding is store.py:183-201: grant verified_binding only for an
// existing, active binding row that belongs to this employee.
func (s *EmployeeStore) VerifyBinding(employeeID, bindingID string) (map[string]any, error) {
	row, err := s.db.QueryOne("SELECT active FROM runtime_bindings WHERE binding_id = ?", bindingID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, storageErrorf("unknown or inactive binding: %s", bindingID)
	}
	if active, _ := row["active"].(int64); active != 1 {
		// tolerate float scan variants
		if f, _ := row["active"].(float64); f != 1 {
			return nil, storageErrorf("unknown or inactive binding: %s", bindingID)
		}
	}
	claimed, err := s.Get(employeeID)
	if err != nil {
		return nil, err
	}
	if claimed == nil {
		return nil, storageErrorf("unknown employee: %s", employeeID)
	}
	harness, _ := claimed["harness"].(string)
	native, _ := claimed["native_harness_id"].(string)
	expected := fmt.Sprintf("binding.%s.%s.%s", employeeID, harness, native)
	if bindingID != expected {
		return nil, storageErrorf("binding does not belong to this employee")
	}
	claimedLifecycle, _ := claimed["lifecycle"].(string)
	return s.write(employeeID, map[string]any{
		"verified_binding": marshalJSONOr(map[string]any{"binding_id": bindingID, "verified": true}, "{}"),
	}, claimedLifecycle)
}

func asErr(err error, target any) bool {
	if err == nil {
		return false
	}
	if e, ok := err.(*sqlite.Error); ok {
		p, _ := target.(**sqlite.Error)
		*p = e
		return true
	}
	return false
}

// ---- TaskStore (store.py:204-298) ----

type TaskStore struct{ db *DB }

func NewTaskStore(db *DB) *TaskStore { return &TaskStore{db: db} }

// Create is idempotent: same task_id returns the existing row untouched
// (store.py:208-244; IntegrityError on the race returns the winner's row).
func (s *TaskStore) Create(task map[string]any) (map[string]any, error) {
	existing, err := s.Get(asString(task["task_id"]))
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}
	kind, _ := task["kind"].(string)
	objective, _ := task["objective"].(string)
	if asString(task["task_id"]) == "" || kind == "" || objective == "" {
		return nil, fmt.Errorf("task requires task_id, kind and objective")
	}
	scope := asString(task["operational_scope"])
	if scope == "" {
		scope = "shared"
	}
	requestedBy := asString(task["requested_by"])
	if requestedBy == "" {
		requestedBy = "owner"
	}
	status := asString(task["status"])
	if status == "" {
		status = "created"
	}
	correlation := asString(task["correlation_id"])
	if correlation == "" {
		correlation = asString(task["task_id"])
	}
	var payload any
	if task["payload"] != nil {
		payload = marshalJSONOr(task["payload"], "{}")
	}
	ts := Now()
	err = s.db.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(
			"INSERT INTO tasks (task_id, kind, objective, operational_scope, requested_by, assigned_employee_id, status, correlation_id, created_at, payload, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			asString(task["task_id"]), kind, objective, scope, requestedBy,
			task["assigned_employee_id"], status, correlation, ts, payload, ts,
		)
		return err
	})
	if err != nil {
		var se *sqlite.Error
		if asErr(err, &se) && (se.Code() == 1555 || se.Code() == 19) {
			existing, err = s.Get(asString(task["task_id"]))
			if err != nil {
				return nil, err
			}
			if existing != nil {
				return existing, nil
			}
		}
		return nil, err
	}
	return s.Get(asString(task["task_id"]))
}

func asString(v any) string { s, _ := v.(string); return s }

func (s *TaskStore) Get(taskID string) (map[string]any, error) {
	found, err := s.db.QueryOne("SELECT * FROM tasks WHERE task_id = ?", taskID)
	if err != nil {
		return nil, err
	}
	return found, nil
}

// Transition is store.py:251-265: atomic CAS; exact error strings.
func (s *TaskStore) Transition(taskID, newStatus string) (map[string]any, error) {
	task, err := s.Get(taskID)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, storageErrorf("unknown task: %s", taskID)
	}
	current, _ := task["status"].(string)
	if !TaskTransitions[current][newStatus] {
		return nil, storageErrorf("illegal transition %s -> %s", current, newStatus)
	}
	res, err := s.db.db.Exec(
		"UPDATE tasks SET status = ?, updated_at = ? WHERE task_id = ? AND status = ?",
		newStatus, Now(), taskID, current,
	)
	if err != nil {
		return nil, err
	}
	if affected, _ := res.RowsAffected(); affected != 1 {
		return nil, storageErrorf("stale transition raced for %s", taskID)
	}
	return s.Get(taskID)
}

// Attach is store.py:267-298: atomic payload merge (+ optional CAS status move).
// G23-3a/3b: plans and verification verdicts live in the payload column.
func (s *TaskStore) Attach(taskID string, payloadPatch map[string]any, newStatus string) (map[string]any, error) {
	task, err := s.Get(taskID)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, storageErrorf("unknown task: %s", taskID)
	}
	current, _ := task["status"].(string)
	if newStatus != "" && !TaskTransitions[current][newStatus] {
		return nil, storageErrorf("illegal transition %s -> %s", current, newStatus)
	}
	merged := map[string]any{}
	if payloadRaw, _ := task["payload"].(string); payloadRaw != "" {
		_ = json.Unmarshal([]byte(payloadRaw), &merged)
	}
	for k, v := range payloadPatch {
		merged[k] = v
	}
	mergedJSON := marshalJSONOr(merged, "{}")
	var res sql.Result
	if newStatus != "" {
		res, err = s.db.db.Exec(
			"UPDATE tasks SET payload = ?, status = ?, updated_at = ? WHERE task_id = ? AND status = ?",
			mergedJSON, newStatus, Now(), taskID, current,
		)
	} else {
		res, err = s.db.db.Exec(
			"UPDATE tasks SET payload = ?, updated_at = ? WHERE task_id = ? AND status = ?",
			mergedJSON, Now(), taskID, current,
		)
	}
	if err != nil {
		return nil, err
	}
	if affected, _ := res.RowsAffected(); affected != 1 {
		return nil, storageErrorf("stale attach raced for %s", taskID)
	}
	return s.Get(taskID)
}

// ---- ApprovalStore (store.py:301-341) ----

type ApprovalStore struct{ db *DB }

func NewApprovalStore(db *DB) *ApprovalStore { return &ApprovalStore{db: db} }

func (s *ApprovalStore) Create(request map[string]any) (map[string]any, error) {
	scope := asString(request["operational_scope"])
	if scope == "" {
		scope = "shared"
	}
	err := s.db.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(
			"INSERT INTO approvals (request_id, task_id, requested_by, reason, operational_scope, status, created_at) VALUES (?, ?, ?, ?, ?, 'pending', ?)",
			asString(request["request_id"]), asString(request["task_id"]),
			asString(request["requested_by"]), asString(request["reason"]), scope, Now(),
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Get(asString(request["request_id"]))
}

func (s *ApprovalStore) Decide(requestID, decision, decidedBy string) (map[string]any, error) {
	if decision != "approved" && decision != "denied" {
		return nil, storageErrorf("invalid decision: %s", decision)
	}
	res, err := s.db.db.Exec(
		"UPDATE approvals SET status = ?, decided_by = ?, decided_at = ? WHERE request_id = ? AND status = 'pending'",
		decision, decidedBy, Now(), requestID,
	)
	if err != nil {
		return nil, err
	}
	if affected, _ := res.RowsAffected(); affected != 1 {
		return nil, storageErrorf("approval %s not pending", requestID)
	}
	return s.Get(requestID)
}

func (s *ApprovalStore) Get(requestID string) (map[string]any, error) {
	return s.db.QueryOne("SELECT * FROM approvals WHERE request_id = ?", requestID)
}

// ---- SettingsStore (store.py:344-366) — G22 app settings ----

type SettingsStore struct{ db *DB }

func NewSettingsStore(db *DB) *SettingsStore { return &SettingsStore{db: db} }

func (s *SettingsStore) Get(key string) (string, error) {
	row, err := s.db.QueryOne("SELECT value FROM app_settings WHERE key = ?", key)
	if err != nil {
		return "", err
	}
	if row == nil {
		return "", nil
	}
	return asString(row["value"]), nil
}

func (s *SettingsStore) Set(key, value string) error {
	return s.db.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(
			"INSERT OR REPLACE INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)",
			key, value, Now(),
		)
		return err
	})
}

// ---- AuditStore (store.py:369-395) ----

type AuditStore struct{ db *DB }

func NewAuditStore(db *DB) *AuditStore { return &AuditStore{db: db} }

// Append inserts OR REPLACEs an audit event. Sanitization is the CALLER's
// contract (nothing sensitive rides in detail); defaults mirror v1.
func (s *AuditStore) Append(event map[string]any) error {
	occurred := asString(event["occurred_at"])
	if occurred == "" {
		occurred = Now()
	}
	actor := asString(event["actor"])
	if actor == "" {
		actor = "system"
	}
	action := asString(event["action"])
	if action == "" {
		action = "event"
	}
	outcome := asString(event["outcome"])
	if outcome == "" {
		outcome = "allow"
	}
	detail := event["detail"]
	if detail == nil {
		detail = map[string]any{}
	}
	return s.db.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(
			"INSERT OR REPLACE INTO audit_events (event_id, occurred_at, actor, action, outcome, detail) VALUES (?, ?, ?, ?, ?, ?)",
			asString(event["event_id"]), occurred, actor, action, outcome, marshalJSONOr(detail, "{}"),
		)
		return err
	})
}

func (s *AuditStore) Count() (int, error) { return s.db.Count("audit_events") }
