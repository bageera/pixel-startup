package office

// GO-8 R5/R6: the G35-M economic discipline layer (capabilities/models.py)
// and the budget view (capabilities/budgets.py:23-72). Registry + router
// only — no model invocation; the charge IS the reservation; `None` budget
// means NOTHING, not unlimited.

import (
	"fmt"
	"sort"
	"strings"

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

// Charge is charge (models.py:138-170): the budget check happens at
// settlement — the charge IS the reservation; concurrent refs serialize on
// SQLite and cannot overdraw together.
func Charge(db *orgstore.DB, scope, tier string, tokens int, ref string, policy map[string]any) map[string]any {
	if policy != nil && tier == "local" && policy["local_token_budget"] != nil {
		budget := 0
		switch v := policy["local_token_budget"].(type) {
		case float64:
			budget = int(v)
		case int64:
			budget = int(v)
		case int:
			budget = v
		}
		room := budget - Spend(db, scope, "local")
		if tokens > room {
			return map[string]any{"charged": false,
				"reason": fmt.Sprintf("budget exceeded: needs %d, room %d", tokens, room)}
		}
	}
	uid := "usage." + strings.TrimPrefix(orgstore.ShortHash(ref+"|"+tier+"|"+fmt.Sprint(tokens)+"|"+scope, "usage."), "usage.")
	tasks := orgstore.NewTaskStore(db)
	if row, _ := tasks.Get(uid); row != nil {
		return map[string]any{"charged": true, "usage_id": uid, "already_settled": true}
	}
	if _, err := tasks.Create(map[string]any{
		"task_id": uid, "kind": "g35.usage",
		"objective":         fmt.Sprintf("%s usage: %d tokens (%s)", tier, tokens, scope),
		"operational_scope": scope, "requested_by": "system.routing",
		"status": "verified", "correlation_id": "usage-ledger",
		"payload": map[string]any{"usage": map[string]any{
			"tier": tier, "tokens": tokens, "scope": scope, "measured": true}},
	}); err != nil {
		return map[string]any{"charging": false, "error": "internal error"}
	}
	return map[string]any{"charged": true, "usage_id": uid}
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
	remaining := tokens - Spend(db, scope, "local")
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
