package office

// GO-8 R5/R6: the G35-M economic discipline layer (capabilities/models.py)
// and the budget view (capabilities/budgets.py:23-72). Registry + router
// only — no model invocation; the charge IS the reservation; `None` budget
// means NOTHING, not unlimited.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"app/internal/pixel/collect"
	"app/internal/pixel/orgstore"
)

const ModelContract = "m1"

// RecordQualification is record_qualification (models.py:22-109).
func RecordQualification(db *orgstore.DB, responsibility, model, runtime string, quantization string,
	metrics map[string]any, datasetRef string, thresholds map[string]any,
	resourceMeasurements map[string]any, expiresAt string) (map[string]any, error) {
	tasks := orgstore.NewTaskStore(db)
	mins, _ := thresholds["min"].(map[string]any)
	maxs, _ := thresholds["max"].(map[string]any)
	// python iterates min-threshold dict order first, then max — reproduce the
	// failure-name pick deterministically with insertion order.
	sortedKeyList := func(m map[string]any) []string {
		keys := []string{}
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return keys
	}
	failedName := ""
	for _, name := range sortedKeyList(mins) {
		limit, _ := mins[name].(float64)
		v, ok := metrics[name].(float64)
		if !ok || v < limit {
			failedName = name
			break
		}
	}
	if failedName == "" {
		for _, name := range sortedKeyList(maxs) {
			limit, _ := maxs[name].(float64)
			v, ok := metrics[name].(float64)
			if !ok || v > limit {
				failedName = name
				break
			}
		}
	}
	sha := func(body string) string { return strings.TrimPrefix(orgstore.ShortHash(body, "g35qual."), "g35qual.") }
	if failedName != "" {
		body := map[string]any{
			"responsibility": responsibility, "model": model, "runtime": runtime,
			"quantization": quantization, "metrics": metrics, "dataset_ref": datasetRef,
			"thresholds":            thresholds,
			"resource_measurements": orAny(resourceMeasurements, map[string]any{}),
			"status":                "failed_thresholds", "expires_at": expiresAt,
			"contract": ModelContract,
		}
		qid := "g35qual." + sha(responsibility+"|"+model+"|failed")
		if row, _ := tasks.Get(qid); row == nil {
			if _, err := tasks.Create(map[string]any{
				"task_id": qid, "kind": "g35.qual",
				"objective":         fmt.Sprintf("qualification FAILED: %s for %s", model, responsibility),
				"operational_scope": "company", "requested_by": "owner",
				"status": "failed", "correlation_id": "model-qualification",
				"payload": map[string]any{"qualification": body},
			}); err != nil {
				return nil, err
			}
		}
		return map[string]any{"qualified": false, "reason": failedName + " below threshold"}, nil
	}
	body := map[string]any{
		"responsibility": responsibility, "model": model, "runtime": runtime,
		"quantization": quantization, "metrics": metrics, "dataset_ref": datasetRef,
		"thresholds":            thresholds,
		"resource_measurements": orAny(resourceMeasurements, map[string]any{}),
		"status":                "qualified", "expires_at": expiresAt,
		"contract": ModelContract,
	}
	qid := "g35qual." + sha(responsibility+"|"+model+"|pass")
	if row, _ := tasks.Get(qid); row == nil {
		if _, err := tasks.Create(map[string]any{
			"task_id": qid, "kind": "g35.qual",
			"objective":         fmt.Sprintf("qualification: %s for %s", model, responsibility),
			"operational_scope": "company", "requested_by": "owner",
			"status": "verified", "correlation_id": "model-qualification",
			"payload": map[string]any{"qualification": body},
		}); err != nil {
			return nil, err
		}
	}
	return map[string]any{"qualified": true, "qualification_id": qid}, nil
}

func orAny(v, def any) any {
	if v == nil {
		return def
	}
	return v
}

// QualifiedModel is qualified_model (models.py:112-135; expiry-aware).
func QualifiedModel(db *orgstore.DB, responsibility, today string) map[string]any {
	rows, _ := db.Query("SELECT task_id, payload FROM tasks WHERE kind='g35.qual'")
	for _, row := range rows {
		var block map[string]any
		if err := jsonUnmarshal(asString(row["payload"]), &block); err != nil {
			continue
		}
		qual, _ := block["qualification"].(map[string]any)
		if qual == nil || asString(qual["responsibility"]) != responsibility ||
			asString(qual["status"]) != "qualified" {
			continue
		}
		if expires := asString(qual["expires_at"]); expires != "" && today != "" && expires < today {
			continue // expired: requires re-qualification
		}
		out := map[string]any{"qualification_id": row["task_id"]}
		for _, k := range []string{"model", "runtime", "quantization", "contract"} {
			out[k] = qual[k]
		}
		return out
	}
	return nil
}

// toInt decodes the driver's numeric vocabulary.
func toInt(v any) int {
	switch n := v.(type) {
	case int64:
		return int(n)
	case int:
		return n
	case float64:
		return int(n)
	}
	return 0
}

func localBudget(policy map[string]any) int {
	if policy == nil {
		return 0
	}
	return toInt(policy["local_token_budget"])
}

func nowMillis() int64 { return time.Now().UnixMilli() }

// reservedSpend is the conservative room numerator: measured usage PLUS
// unsettled reservations (pending/active; expired ones release). Reservations
// count against the budget but are NEVER rendered as measured usage (GO-9 R1).
func reservedSpend(db *orgstore.DB, scope string, nowMS int64) int {
	rows, _ := db.Query(`SELECT payload FROM tasks WHERE kind IN ('g35.usage','g35.reservation')`)
	total := 0
	for _, row := range rows {
		var block map[string]any
		if json.Unmarshal([]byte(asString(row["payload"])), &block) != nil {
			continue
		}
		if usage, ok := block["usage"].(map[string]any); ok &&
			asString(usage["scope"]) == scope && asString(usage["tier"]) == "local" {
			total += toInt(usage["tokens"])
			continue
		}
		res, ok := block["reservation"].(map[string]any)
		if !ok || asString(res["scope"]) != scope || asString(res["tier"]) != "local" {
			continue
		}
		state := asString(res["state"])
		if state == "settled" && toInt(res["released"]) == 1 {
			continue // settled rows transferred into measured usage
		}
		if state != "pending" && state != "active" {
			continue
		}
		if expires := toInt(res["expires_at"]); expires != 0 && nowMS >= int64(expires) {
			continue // expired: released without consumption evidence
		}
		// uncertain (active) and pending alike consume room conservatively
		total += toInt(res["tokens"])
	}
	return total
}

// reservedSpendTx is the in-txn twin of reservedSpend: the gate read inside
// the BEGIN IMMEDIATE.
func reservedSpendTx(tx *sql.Tx, scope string) int {
	rows, err := orgstore.TxQuery(tx,
		`SELECT payload FROM tasks WHERE kind IN ('g35.usage','g35.reservation')`)
	if err != nil {
		return 0
	}
	total := 0
	for _, row := range rows {
		var block map[string]any
		if json.Unmarshal([]byte(asString(row["payload"])), &block) != nil {
			continue
		}
		if usage, ok := block["usage"].(map[string]any); ok &&
			asString(usage["scope"]) == scope && asString(usage["tier"]) == "local" {
			total += toInt(usage["tokens"])
			continue
		}
		res, ok := block["reservation"].(map[string]any)
		if !ok || asString(res["scope"]) != scope || asString(res["tier"]) != "local" {
			continue
		}
		state := asString(res["state"])
		if state != "pending" && state != "active" {
			continue
		}
		if expires := toInt(res["expires_at"]); expires != 0 && nowMillis() >= int64(expires) {
			continue
		}
		total += toInt(res["tokens"])
	}
	return total
}

// Charge is charge (models.py:138-170) corrected GO-9 R1: the budget check and
// the settlement row insert happen inside ONE BEGIN IMMEDIATE transaction
// (v1 read spend outside the write txn — the registered TOCTOU). The insert
// is the measured settlement only; reservations are a separate surface.
func Charge(db *orgstore.DB, scope, tier string, tokens int, ref string, policy map[string]any) map[string]any {
	uid := "usage." + strings.TrimPrefix(orgstore.ShortHash(ref+"|"+tier+"|"+fmt.Sprint(tokens)+"|"+scope, "usage."), "usage.")
	if row, _ := orgstore.NewTaskStore(db).Get(uid); row != nil {
		return map[string]any{"charged": true, "usage_id": uid, "already_settled": true}
	}
	policed := policy != nil && tier == "local" && policy["local_token_budget"] != nil
	refused := false
	refusedRoom := 0
	err := db.Tx(func(tx *sql.Tx) error {
		if policed {
			room := localBudget(policy) - reservedSpendTx(tx, scope)
			if tokens > room {
				refused = true
				refusedRoom = room
				return nil
			}
		}
		rows, qerr := orgstore.TxQuery(tx, `SELECT task_id FROM tasks WHERE task_id = ?`, uid)
		if qerr != nil {
			return qerr
		}
		if len(rows) > 0 {
			return nil // idempotent: the measurement already settled
		}
		_, werr := tx.Exec(
			`INSERT INTO tasks (task_id, kind, objective, operational_scope, requested_by,
			 status, correlation_id, payload, created_at, updated_at)
			 VALUES (?, 'g35.usage', ?, ?, 'system.routing', 'verified', 'usage-ledger', ?, ?, ?)`,
			uid,
			fmt.Sprintf("%s usage: %d tokens (%s)", tier, tokens, scope),
			scope,
			collect.Marshal(map[string]any{"usage": map[string]any{
				"tier": tier, "tokens": tokens, "scope": scope, "measured": true}}),
			orgstore.Now(), orgstore.Now())
		return werr
	})
	if err != nil {
		return map[string]any{"charged": false, "error": "internal error: " + err.Error()}
	}
	if refused {
		return map[string]any{"charged": false,
			"reason": fmt.Sprintf("budget exceeded: needs %d, room %d", tokens, refusedRoom)}
	}
	if row, _ := orgstore.NewTaskStore(db).Get(uid); row == nil {
		return map[string]any{"charged": false, "error": "internal error"}
	}
	return map[string]any{"charged": true, "usage_id": uid}
}

// Reserve atomically claims budget room BEFORE execution (GO-9 R1): the check
// and the g35.reservation insert share one BEGIN IMMEDIATE transaction, so
// two simultaneous reservations cannot both pass the gate.
func Reserve(db *orgstore.DB, scope, tier string, tokens int, ref string,
	policy map[string]any, nowMS, ttlMS int64) map[string]any {
	rid := "res." + strings.TrimPrefix(
		orgstore.ShortHash(ref+"|"+tier+"|"+fmt.Sprint(tokens)+"|"+scope, "res."), "res.")
	tasks := orgstore.NewTaskStore(db)
	if row, _ := tasks.Get(rid); row != nil {
		var block map[string]any
		_ = json.Unmarshal([]byte(asString(row["payload"])), &block)
		if res, _ := block["reservation"].(map[string]any); res != nil &&
			asString(res["state"]) == "pending" {
			return map[string]any{"reserved": true, "reservation_id": rid, "already_reserved": true}
		}
		return map[string]any{"reserved": false, "reservation_id": rid,
			"reason": "reservation already consumed"}
	}
	out := map[string]any{"reserved": false}
	err := db.Tx(func(tx *sql.Tx) error {
		if policy != nil && tier == "local" && policy["local_token_budget"] != nil {
			room := localBudget(policy) - reservedSpendTx(tx, scope)
			if tokens > room {
				out["reason"] = fmt.Sprintf("budget exceeded: needs %d, room %d", tokens, room)
				return nil
			}
		}
		_, werr := tx.Exec(
			`INSERT INTO tasks (task_id, kind, objective, operational_scope, requested_by,
			 status, correlation_id, payload, created_at, updated_at)
			 VALUES (?, 'g35.reservation', ?, ?, 'system.routing', 'created', 'budget-reservation', ?, ?, ?)`,
			rid,
			fmt.Sprintf("%s reservation: %d tokens (%s)", tier, tokens, scope),
			scope,
			collect.Marshal(map[string]any{"reservation": map[string]any{
				"tier": tier, "tokens": tokens, "scope": scope, "ref": ref,
				"state": "pending", "created_at": nowMS, "expires_at": nowMS + ttlMS,
			}}),
			orgstore.Now(), orgstore.Now())
		if werr != nil {
			return werr
		}
		out["reserved"] = true
		out["reservation_id"] = rid
		return nil
	})
	if err != nil {
		return map[string]any{"reserved": false, "error": "internal error: " + err.Error()}
	}
	if !out["reserved"].(bool) {
		return map[string]any{"reserved": false, "reason": out["reason"]}
	}
	return out
}

// DispatchReservation consumes a reservation for exactly one authorized
// dispatch: pending → active (uncertain until settled). A second dispatch is
// refused (double-spend prevention).
func DispatchReservation(db *orgstore.DB, reservationID string, nowMS int64) map[string]any {
	tasks := orgstore.NewTaskStore(db)
	row, _ := tasks.Get(reservationID)
	if row == nil {
		return map[string]any{"dispatched": false, "reason": "unknown reservation"}
	}
	var block map[string]any
	_ = json.Unmarshal([]byte(asString(row["payload"])), &block)
	res, _ := block["reservation"].(map[string]any)
	if res == nil {
		return map[string]any{"dispatched": false, "reason": "malformed reservation"}
	}
	state := asString(res["state"])
	if state == "active" || state == "settled" {
		return map[string]any{"dispatched": false, "reason": "reservation already consumed"}
	}
	if state == "cancelled" {
		return map[string]any{"dispatched": false, "reason": "reservation cancelled"}
	}
	res["state"] = "active"
	res["dispatched_at"] = nowMS
	if _, err := tasks.Attach(reservationID, map[string]any{"reservation": res}, ""); err != nil {
		return map[string]any{"dispatched": false, "reason": "internal error: " + err.Error()}
	}
	return map[string]any{"dispatched": true, "reservation_id": reservationID}
}

// SettleReservation transitions the reservation into its idempotent measured
// settlement (the usage row IS measured consumption; the reservation stops
// consuming room). Uncertain outcomes stay unsettled: the reservation
// remains active and keeps consuming room conservatively until cancellation
// (forbidden for actives) or reconciliation expiry.
func SettleReservation(db *orgstore.DB, reservationID, ref, scope, tier string,
	tokens int, nowMS int64) map[string]any {
	tasks := orgstore.NewTaskStore(db)
	row, _ := tasks.Get(reservationID)
	if row == nil {
		return map[string]any{"settled": false, "reason": "unknown reservation"}
	}
	var block map[string]any
	_ = json.Unmarshal([]byte(asString(row["payload"])), &block)
	res, _ := block["reservation"].(map[string]any)
	if res == nil {
		return map[string]any{"settled": false, "reason": "malformed reservation"}
	}
	if asString(res["state"]) == "settled" {
		return map[string]any{"settled": true, "reservation_id": reservationID,
			"already_settled": true}
	}
	if asString(res["state"]) == "cancelled" {
		return map[string]any{"settled": false, "reason": "reservation cancelled"}
	}
	if asString(res["state"]) != "active" {
		return map[string]any{"settled": false, "reason": "reservation not dispatched"}
	}
	if out := Charge(db, scope, tier, tokens, ref, nil); out["charged"] == true {
		res["state"] = "settled"
		res["settled_at"] = nowMS
		res["released"] = 1
		_, _ = tasks.Attach(reservationID, map[string]any{"reservation": res}, "")
		return map[string]any{"settled": true, "reservation_id": reservationID}
	}
	return map[string]any{"settled": false, "reason": "settlement failed"}
}

// CancelReservation releases a PENDING reservation (owner decision). An
// active dispatch is uncertain expenditure — it may only leave via measured
// settlement or reconciliation expiry (sufficient evidence), never a plain
// cancel (GO-9 R1 mandate line).
func CancelReservation(db *orgstore.DB, reservationID string, nowMS int64) map[string]any {
	tasks := orgstore.NewTaskStore(db)
	row, _ := tasks.Get(reservationID)
	if row == nil {
		return map[string]any{"cancelled": false, "reason": "unknown reservation"}
	}
	var block map[string]any
	_ = json.Unmarshal([]byte(asString(row["payload"])), &block)
	res, _ := block["reservation"].(map[string]any)
	if res == nil {
		return map[string]any{"cancelled": false, "reason": "malformed reservation"}
	}
	state := asString(res["state"])
	if state == "settled" {
		return map[string]any{"cancelled": false,
			"reason": "already settled; release the measured row, not the evidence"}
	}
	if state == "cancelled" {
		return map[string]any{"cancelled": true, "reservation_id": reservationID,
			"already_cancelled": true}
	}
	if state == "active" {
		if expires := toInt(res["expires_at"]); expires != 0 && nowMS < int64(expires) {
			return map[string]any{"cancelled": false,
				"reason": "dispatched reservation carries uncertain liability; reconcile by settlement or expiry"}
		}
	}
	res["state"] = "cancelled"
	res["cancelled_at"] = nowMS
	_, _ = tasks.Attach(reservationID, map[string]any{"reservation": res}, "")
	return map[string]any{"cancelled": true, "reservation_id": reservationID}
}

// ReconcileUncertain walks reservations active past expiry and cancels them
// conservatively (crashed dispatches release their room; a REAL measured
// outcome would already have settled the row).
func ReconcileUncertain(db *orgstore.DB, nowMS int64) []string {
	rows, _ := db.Query("SELECT task_id, payload FROM tasks WHERE kind='g35.reservation'")
	out := []string{}
	for _, r := range rows {
		var block map[string]any
		if json.Unmarshal([]byte(asString(r["payload"])), &block) != nil {
			continue
		}
		res, _ := block["reservation"].(map[string]any)
		if res == nil || asString(res["state"]) != "active" {
			continue
		}
		if expires := toInt(res["expires_at"]); expires != 0 && nowMS >= int64(expires) {
			if c := CancelReservation(db, asString(r["task_id"]), nowMS); c["cancelled"] == true {
				out = append(out, asString(r["task_id"]))
			}
		}
	}
	return out
}

// Spend is _spent (models.py:173-185).
func Spend(db *orgstore.DB, scope, tier string) int {
	rows, _ := db.Query("SELECT payload FROM tasks WHERE kind='g35.usage'")
	total := 0
	for _, row := range rows {
		var block map[string]any
		if err := jsonUnmarshal(asString(row["payload"]), &block); err != nil {
			continue
		}
		usage, _ := block["usage"].(map[string]any)
		if usage == nil {
			continue
		}
		if asString(usage["scope"]) == scope && asString(usage["tier"]) == tier {
			switch v := usage["tokens"].(type) {
			case float64:
				total += int(v)
			case int:
				total += v
			}
		}
	}
	return total
}

// RouteSemantic is the M5 ladder (models.py:188-239). Decides the tier; no
// model is invoked here (executors call qualified runtimes).
func RouteSemantic(db *orgstore.DB, responsibility, scope, ref string,
	escalationGranted bool, budgetPolicy map[string]any, hostPressure, deterministicReady, reuseFindingsReady bool) map[string]any {
	if reuseFindingsReady {
		return map[string]any{"tier": 0, "action": "reuse_existing_findings", "tokens": 0}
	}
	if deterministicReady {
		return map[string]any{"tier": 1, "action": "deterministic_processing", "tokens": 0}
	}
	if hostPressure {
		return map[string]any{"tier": 2, "action": "deferred_backpressure",
			"reason": "local host under pressure; bounded deferral"}
	}
	model := QualifiedModel(db, responsibility, "")
	if model == nil {
		return map[string]any{"tier": 4, "action": "cho_review",
			"reason": fmt.Sprintf("no currently qualified model for responsibility '%s'", responsibility)}
	}
	policy := budgetPolicy
	if policy == nil {
		policy = map[string]any{}
	}
	if policy["resource_budgets"] == nil || policy["local_token_budget"] == nil {
		return map[string]any{"tier": 4, "action": "cho_review",
			"reason": "resource_budgets is None: None means NOTHING, not unlimited (M6)"}
	}
	tokens := 0
	switch v := policy["local_token_budget"].(type) {
	case float64:
		tokens = int(v)
	case int64:
		tokens = int(v)
	case int:
		tokens = v
	}
	remaining := tokens - reservedSpend(db, scope, nowMillis())
	if remaining <= 0 {
		return map[string]any{"tier": 4, "action": "budget_exhausted_cho_review",
			"reason": "local token budget exhausted"}
	}
	if escalationGranted {
		return map[string]any{"tier": 3, "action": "authorized_cloud_escalation",
			"model": model["model"], "tokens_remaining": remaining}
	}
	out := map[string]any{"tier": 2, "action": "qualified_local_inference",
		"tokens_remaining": remaining}
	for _, k := range []string{"qualification_id", "runtime", "quantization", "contract"} {
		out[k] = model[k]
	}
	return out
}

// BudgetView is budget_view (budgets.py:23-72) over the finance store.
func BudgetView(signals []map[string]any, scope, today string) map[string]any {
	sections := map[string]any{
		"scope": scope, "as_of": today,
		"operating_expenses":   []any{},
		"vendor_commitments":   []any{},
		"invoices_outstanding": []any{},
		"expected_receivables": []any{},
		"verified_revenue":     []any{},
		"upcoming_renewals":    []any{},
		"infrastructure_costs": []any{},
		"missing_information":  []any{},
		"coverage":             map[string]any{"signals": int64(len(signals)), "basis_counts": map[string]any{}},
	}
	basisCounts := map[string]any{}
	invoices := []any{}
	vendors := []any{}
	for _, sig := range signals {
		kind := asString(sig["kind"])
		if kind == "" {
			kind = "unclassified"
		}
		basis := asString(sig["amount_basis"])
		if basis == "" {
			if sig["amount_cents"] == nil {
				basis = "estimated"
			} else {
				basis = "reported"
			}
		}
		switch v := basisCounts[basis].(type) {
		case int64:
			basisCounts[basis] = v + 1
		case int:
			basisCounts[basis] = v + 1
		default:
			basisCounts[basis] = 1
		}
		entry := map[string]any{
			"ref": sig["signal_id"], "amount_cents": sig["amount_cents"], "basis": basis,
			"counterparty": asString(sig["counterparty"]), "due_date": sig["due_date"],
			// v1 verbatim: budget_view reads sig["status"], a column the
			// financial_signals table never carries — verified stays False
			"verified": sig["status"] == "confirmed",
		}
		if kind == "invoice_received" {
			invoices = append(invoices, entry)
		} else {
			vendors = append(vendors, entry)
		}
	}
	sections["invoices_outstanding"] = invoices
	sections["vendor_commitments"] = vendors
	sections["coverage"] = map[string]any{
		"signals": int64(len(signals)), "basis_counts": basisCounts}
	if len(signals) == 0 {
		sections["missing_information"] = []any{
			"no collected financial records for this scope yet: coverage is zero, not estimated"}
	}
	return sections
}
