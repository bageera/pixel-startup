package pixel

// GO-1 route family port (docs/GO-1.md R15-R20) over app/internal/pixel/orgstore:
// readiness + bootstrap (capabilities/bootstrap.py), office state read model +
// reconcile-candidates + onboard (api/office_state.py), and the v1 login rate
// limit (office_compat.py:33-34 + guard). Response shapes and SQL are the v1
// contracts; observations/providers reflect the slice's EMPTY harness registry
// honestly (adapters are GO-2).

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	web "go.laravel.com/web"

	pixelauth "app/internal/pixel"
	"app/internal/pixel/orgstore"
)

func asString(v any) string { s, _ := v.(string); return s }

func asInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	}
	return 0
}

func orgDB() *orgstore.DB {
	d, err := orgstore.Default()
	if err != nil {
		// a broken org store is a server fault; the envelope hides nothing
		// more than v1's 500 (opaque "internal error")
		return nil
	}
	return d
}

// ---- GET /api/v1/org/readiness (require_auth) — bootstrap.py:60-140 ----

func requireAuth(r *web.Request) bool {
	_, ok := pixelauth.LoadSettings().RequireAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName))
	return ok
}

func unauth() *web.Response {
	return web.JSON(pixelauth.ErrorEnvelope(401, "authentication required")).WithStatus(401)
}

func OrgReadiness(r *web.Request) *web.Response {
	if !requireAuth(r) {
		return unauth()
	}
	d := orgDB()
	if d == nil {
		return web.JSON(pixelauth.ErrorEnvelope(500, "internal error")).WithStatus(500)
	}
	out, err := orgReadiness(d)
	if err != nil {
		return web.JSON(pixelauth.ErrorEnvelope(500, "internal error")).WithStatus(500)
	}
	return web.JSON(out)
}

func orgReadiness(d *orgstore.DB) (map[string]any, error) {
	employees, err := d.Query(
		"SELECT employee_id, harness, verified_binding, authorization_context FROM employees")
	if err != nil {
		return nil, err
	}
	var bound []map[string]any
	for _, e := range employees {
		if truthy(e["verified_binding"]) && (asString(e["harness"]) == "hermes" || asString(e["harness"]) == "openclaw") {
			bound = append(bound, e)
		}
	}
	harnessSet := map[string]bool{}
	for _, e := range bound {
		harnessSet[asString(e["harness"])] = true
	}
	harnesses := make([]string, 0, len(harnessSet))
	for h := range harnessSet {
		harnesses = append(harnesses, h)
	}
	sort.Strings(harnesses)
	grants := false
	for _, e := range bound {
		acRaw, _ := e["authorization_context"].(string)
		if strings.Contains(acRaw, fmt.Sprintf("delegate.%s.task", asString(e["harness"]))) {
			grants = true
		}
	}
	policies, err := d.Count("collection_policies")
	if err != nil {
		return nil, err
	}
	signals, err := d.Count("financial_signals")
	if err != nil {
		return nil, err
	}
	goalRow, err := d.QueryOne(
		"SELECT COUNT(*) AS n FROM graph_nodes WHERE kind = 'goal' AND scope = 'company' AND status = 'active'")
	if err != nil {
		return nil, err
	}
	goals := 0
	if goalRow != nil {
		goals = int(asInt64(goalRow["n"]))
	}
	startupRaw, err := d.QueryOne("SELECT value FROM app_settings WHERE key = 'startup'")
	if err != nil {
		return nil, err
	}
	var channels []string
	if startupRaw != nil {
		var startup map[string]any
		if err := json.Unmarshal([]byte(asString(startupRaw["value"])), &startup); err == nil {
			if raw, _ := startup["chief_channels"].([]any); raw != nil {
				for _, c := range raw {
					if s := asString(c); s != "" {
						channels = append(channels, s)
					}
				}
			}
		}
	}
	// C5: structural readiness vs LIVE availability — env KEY-NAME presence only.
	liveBlockers := map[string]string{}
	for _, h := range harnesses {
		if h == "openclaw" {
			if os.Getenv("OPENCLAW_GATEWAY_URL") == "" {
				liveBlockers["openclaw"] = "B1: OPENCLAW_GATEWAY_URL not provisioned"
			} else if os.Getenv("OPENCLAW_GATEWAY_TOKEN") == "" {
				liveBlockers["openclaw"] = "B1: OPENCLAW_GATEWAY_TOKEN not provisioned"
			}
		}
		if h == "hermes" && os.Getenv("HERMES_HOME") == "" {
			liveBlockers["hermes"] = "B5: HERMES_HOME not set (harness home unknown)"
		}
	}
	readyToDiscover := len(bound) > 0 || len(channels) > 0
	boundDetail := map[string]any{"bound_harnesses": harnesses, "chief_channels": channels}
	if bound == nil {
		boundDetail["bound_harnesses"] = []string{}
	}
	executeDetail := map[string]any{
		"bound_workers": len(bound),
		"note":          "live dispatch stays BLOCKED-B1 until gateway credentials exist",
		"live_blockers": liveBlockers,
	}
	return map[string]any{
		"ready_to_plan":            true,
		"ready_to_plan_note":       "structural: TaskStore + plan/review/verify gates exist",
		"ready_to_discover":        readyToDiscover,
		"ready_to_discover_detail": boundDetail,
		"ready_to_execute":         len(bound) > 0 && grants,
		"ready_to_execute_detail":  executeDetail,
		"ready_to_reconcile":       policies > 0 || signals > 0,
		"ready_to_reconcile_detail": map[string]any{
			"collection_policies": policies,
			"financial_signals":   signals,
			"input_evidence":      "availability of input evidence is separate from subsystem readiness",
		},
		"company_goals": goals,
		"minimum_viable": "a configured CHO (this session), an email account and a" +
			" registered harness — never a claim of verified provider access",
	}, nil
}

func truthy(v any) bool { return v != nil && v != "" && v != false }

// ---- POST /api/v1/org/bootstrap (office_write_auth) — bootstrap.py:142-197 ----

var bootstrapSteps = []struct{ key, objective string }{
	{"inventory", "Inventory registered harnesses and their native identities"},
	{"discover", "Discover existing provider resources and credential availability"},
	{"reconcile", "Reconcile existing organizational context (prior findings)"},
	{"boundaries", "Establish business and personal boundaries (mailbox ownership)"},
	{"propose", "Propose the organizational configuration (reuse first)"},
	{"permissions", "Resolve missing permissions as targeted CHO decisions"},
	{"baseline", "Gather authorized baseline evidence (financial, operational)"},
	{"budgets", "Establish initial budgets and focus from the baseline"},
	{"gaps", "Identify remaining service gaps (only justified additions)"},
}

func bootstrapFingerprint(d *orgstore.DB) (map[string]string, error) {
	harnessSet := map[string]bool{}
	harnessRows, err := d.Query("SELECT DISTINCT harness FROM employees WHERE verified_binding != ''")
	if err != nil {
		return nil, err
	} // includes NULL check via SQL != ''
	for _, r := range harnessRows {
		h := asString(r["harness"])
		if h != "" {
			harnessSet[h] = true
		}
	}
	harnesses := sortedKeys(harnessSet)
	policies, err := d.Query("SELECT account, scope FROM collection_policies")
	if err != nil {
		return nil, err
	}
	policySet := map[string]bool{}
	scopeSet := map[string]bool{}
	for _, r := range policies {
		policySet[asString(r["account"])+":"+asString(r["scope"])] = true
	}
	policyList := sortedKeys(policySet)
	for _, p := range policyList {
		scopeSet[p[strings.Index(p, ":")+1:]] = true
	}
	scopes := sortedKeys(scopeSet)
	goalRows, err := d.Query(
		"SELECT title FROM graph_nodes WHERE kind = 'goal' AND scope = 'company' AND status = 'active'")
	if err != nil {
		return nil, err
	}
	goals := make([]string, 0, len(goalRows))
	for _, r := range goalRows {
		if t := asString(r["title"]); t != "" {
			goals = append(goals, t)
		}
	}
	sort.Strings(goals)
	sha := func(parts ...string) string {
		sum := sha1.Sum([]byte(strings.Join(parts, "|")))
		return hex.EncodeToString(sum[:])[:10]
	}
	return map[string]string{
		"inventory":   sha(harnesses...),
		"discover":    sha(append(append([]string{}, harnesses...), append([]string{"p"}, policyList...)...)...),
		"reconcile":   sha(append([]string{"p"}, policyList...)...),
		"boundaries":  sha(append([]string{"s"}, scopes...)...),
		"propose":     sha(append(append(append(append([]string{}, harnesses...), []string{"p"}...), policyList...), append([]string{"g"}, goals...)...)...),
		"permissions": sha(append(append([]string{"s"}, scopes...), append([]string{"h"}, harnesses...)...)...),
		"baseline":    sha(append([]string{"p"}, policyList...)...),
		"budgets":     sha(append([]string{"p"}, policyList...)...),
		"gaps":        sha(harnesses...),
	}, nil
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func OrgBootstrap(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	d := orgDB()
	if d == nil {
		return web.JSON(pixelauth.ErrorEnvelope(500, "internal error")).WithStatus(500)
	}
	out, err := orgBootstrap(d)
	if err != nil {
		return web.JSON(pixelauth.ErrorEnvelope(500, "internal error")).WithStatus(500)
	}
	return web.JSON(out)
}

func orgBootstrap(d *orgstore.DB) (map[string]any, error) {
	seeds, err := bootstrapFingerprint(d)
	if err != nil {
		return nil, err
	}
	tasks := orgstore.NewTaskStore(d)
	created := []map[string]any{}
	taskIDs := map[string]string{}
	for step, bs := range bootstrapSteps {
		stepNo := step + 1
		taskID := fmt.Sprintf("bootstrap-%02d-%s-%s", stepNo, bs.key, seeds[bs.key])
		taskIDs[bs.key] = taskID
		existing, err := tasks.Get(taskID)
		if err != nil {
			return nil, err
		}
		if existing == nil {
			createdRow, err := tasks.Create(map[string]any{
				"task_id":              taskID,
				"kind":                 "g35.bootstrap",
				"objective":            bs.objective,
				"operational_scope":    "company",
				"requested_by":         "owner",
				"assigned_employee_id": nil, // dispatch is a CHO decision
				"status":               "created",
				"correlation_id":       "bootstrap",
				"payload":              map[string]any{"step": stepNo, "bootstrap_plan": "bootstrap"},
			})
			if err != nil {
				return nil, err
			}
			_ = createdRow
			created = append(created, map[string]any{"task_id": taskID, "step": bs.key})
		}
	}
	if created == nil {
		created = []map[string]any{}
	}
	return map[string]any{
		"plan_id":  "bootstrap",
		"created":  created,
		"reused":   len(bootstrapSteps) - len(created),
		"task_ids": taskIDs,
		"seeds":    seeds,
		"note": "durable, dependency-aware, zero inference; identity is per-step so" +
			" an environment change only re-identifies the affected steps",
	}, nil
}

// ---- GET /api/v1/office/state (PUBLIC) — office_state.py:130-280 ----

func OfficeState(_ *web.Request) *web.Response {
	d := orgDB()
	if d == nil {
		return web.JSON(pixelauth.ErrorEnvelope(500, "internal error")).WithStatus(500)
	}
	out, err := orgOfficeState(d)
	if err != nil {
		return web.JSON(pixelauth.ErrorEnvelope(500, "internal error")).WithStatus(500)
	}
	return web.JSON(out)
}

func orgOfficeState(d *orgstore.DB) (map[string]any, error) {
	employeesRaw, err := orgstore.NewEmployeeStore(d).All()
	if err != nil {
		return nil, err
	}
	employees := []map[string]any{}
	for _, e := range employeesRaw {
		vb, _ := e["verified_binding"].(map[string]any)
		grants, _ := e["authorization_context"].([]any)
		grantFound := false
		for _, g := range grants {
			if asString(g) == fmt.Sprintf("delegate.%s.task", asString(e["harness"])) {
				grantFound = true
			}
		}
		hasBinding := vb != nil && asString(vb["binding_id"]) != "" && grantFound
		row := map[string]any{
			"employee_id":      e["employee_id"],
			"display_name":     e["display_name"],
			"sprite_id":        e["sprite_id"],
			"kind":             e["kind"],
			"lifecycle":        e["lifecycle"],
			"harness":          e["harness"],
			"binding_verified": vb != nil,
		}
		if hasBinding {
			row["binding_id"] = vb["binding_id"]
		}
		employees = append(employees, row)
	}
	countRows, err := d.Query("SELECT status, COUNT(*) AS n FROM tasks GROUP BY status")
	if err != nil {
		return nil, err
	}
	taskCounts := map[string]any{}
	for _, r := range countRows {
		taskCounts[asString(r["status"])] = asInt64(r["n"])
	}
	activeTasks, err := d.Query(
		"SELECT task_id, kind, status, assigned_employee_id, updated_at FROM tasks" +
			" WHERE status IN ('dispatched', 'running', 'waiting') ORDER BY updated_at DESC LIMIT 10")
	if err != nil {
		return nil, err
	}
	active := []map[string]any{}
	for _, r := range activeTasks {
		active = append(active, map[string]any{
			"task_id":     r["task_id"],
			"kind":        r["kind"],
			"status":      r["status"],
			"employee_id": r["assigned_employee_id"],
			"updated_at":  r["updated_at"],
		})
	}
	orgTasks, err := d.Query(
		"SELECT t.task_id, t.kind, t.status, t.assigned_employee_id, t.updated_at," +
			" t.objective, json_extract(t.payload, '$.blocker') AS blocker," +
			" json_extract(t.payload, '$.blocked_reason') AS blocked_reason" +
			" FROM tasks t WHERE t.status IN ('created', 'authorized', 'planning', 'blocked')" +
			" ORDER BY t.updated_at DESC LIMIT 10")
	if err != nil {
		return nil, err
	}
	organizational := []map[string]any{}
	for _, r := range orgTasks {
		objective := asString(r["objective"])
		if len(objective) > 160 {
			objective = objective[:160]
		}
		organizational = append(organizational, map[string]any{
			"task_id":        r["task_id"],
			"kind":           r["kind"],
			"status":         r["status"],
			"employee_id":    r["assigned_employee_id"],
			"updated_at":     r["updated_at"],
			"objective":      objective,
			"blocker":        r["blocker"],
			"blocked_reason": r["blocked_reason"],
		})
	}
	pendingApprovals := 0
	if row, err := d.QueryOne("SELECT COUNT(*) AS n FROM approvals WHERE status = 'pending'"); err == nil && row != nil {
		pendingApprovals = int(asInt64(row["n"]))
	}
	pendingCapabilities := 0
	if row, err := d.QueryOne("SELECT COUNT(*) AS n FROM capability_approvals WHERE status = 'pending'"); err == nil && row != nil {
		pendingCapabilities = int(asInt64(row["n"]))
	}
	providerRows, err := d.Query(
		"SELECT provider_id, category, state FROM provider_records ORDER BY provider_id")
	if err != nil {
		return nil, err
	}
	providers := []map[string]any{}
	for _, r := range providerRows {
		providers = append(providers, map[string]any{
			"provider_id": r["provider_id"], "category": r["category"], "state": r["state"],
		})
	}
	activityRows, err := d.Query(
		"SELECT occurred_at, actor, action, outcome FROM audit_events" +
			" ORDER BY occurred_at DESC, event_id DESC LIMIT 20")
	if err != nil {
		return nil, err
	}
	activity := []map[string]any{}
	for _, r := range activityRows {
		activity = append(activity, map[string]any{
			"occurred_at": r["occurred_at"], "actor": r["actor"],
			"action": r["action"], "outcome": r["outcome"],
		})
	}
	return map[string]any{
		"employees":    employees,
		"observations": []map[string]any{}, // harness adapters are GO-2; empty registry is honest
		"tasks": map[string]any{
			"counts":         taskCounts,
			"active":         active,
			"organizational": organizational,
		},
		"approvals": map[string]any{
			"pending_tasks":        pendingApprovals,
			"pending_capabilities": pendingCapabilities,
		},
		"providers":    providers,
		"activity":     activity,
		"generated_at": orgstore.Now(),
	}, nil
}

// ---- GET /api/v1/tasks/reconcile-candidates (require_auth) — office_state.py:282+ ----

func ReconcileCandidates(r *web.Request) *web.Response {
	if !requireAuth(r) {
		return unauth()
	}
	d := orgDB()
	if d == nil {
		return web.JSON(pixelauth.ErrorEnvelope(500, "internal error")).WithStatus(500)
	}
	rows, err := d.Query(
		"SELECT t.task_id, t.status, t.objective, t.updated_at FROM tasks t" +
			" WHERE t.status = 'cancelled' ORDER BY t.updated_at DESC LIMIT 50")
	if err != nil {
		return web.JSON(pixelauth.ErrorEnvelope(500, "internal error")).WithStatus(500)
	}
	out := []map[string]any{}
	for _, r := range rows {
		taskID := asString(r["task_id"])
		last, err := d.QueryOne(
			"SELECT outcome, detail FROM audit_events WHERE detail LIKE ?"+
				" AND outcome = 'deny' ORDER BY occurred_at DESC, event_id DESC LIMIT 1",
			"%\""+taskID+"\"%")
		if err != nil {
			continue
		}
		if last == nil {
			continue // no durable blocker evidence -> intentionally cancelled
		}
		detailJSON := asString(last["detail"])
		if !strings.Contains(detailJSON, "blocker") {
			continue
		}
		var detail map[string]any
		if err := json.Unmarshal([]byte(detailJSON), &detail); err != nil {
			continue
		}
		objective := asString(r["objective"])
		if len(objective) > 160 {
			objective = objective[:160]
		}
		out = append(out, map[string]any{
			"task_id":        taskID,
			"objective":      objective,
			"cancelled_at":   r["updated_at"],
			"blocker":        detail["blocker"],
			"blocked_reason": detail["reason"],
		})
	}
	if out == nil {
		out = []map[string]any{}
	}
	return web.JSON(out)
}

// ---- POST /api/v1/office/onboard (require_auth) — office_state.py:36-105 ----

func Onboard(r *web.Request) *web.Response {
	if !requireAuth(r) {
		return unauth()
	}
	d := orgDB()
	if d == nil {
		return web.JSON(pixelauth.ErrorEnvelope(500, "internal error")).WithStatus(500)
	}
	var body struct {
		EmployeeID        string   `json:"employee_id"`
		DisplayName       string   `json:"display_name"`
		Harness           string   `json:"harness"`
		NativeAgentID     string   `json:"native_agent_id"`
		HarnessInstanceID string   `json:"harness_instance_id"`
		SpriteID          string   `json:"sprite_id"`
		ProfileLabel      string   `json:"profile_label"`
		Grants            []string `json:"grants"`
	}
	_ = r.JSONInto(&body) // absent fields default like the pydantic model
	if body.EmployeeID == "" || len(body.EmployeeID) > 120 {
		return validationEnvelope("body.employee_id")
	}
	if body.DisplayName == "" || len(body.DisplayName) > 120 {
		return validationEnvelope("body.display_name")
	}
	if body.NativeAgentID == "" || len(body.NativeAgentID) > 160 {
		return validationEnvelope("body.native_agent_id")
	}
	if body.HarnessInstanceID == "" || len(body.HarnessInstanceID) > 160 {
		return validationEnvelope("body.harness_instance_id")
	}
	if body.Harness != "hermes" && body.Harness != "openclaw" {
		// v1 checks the harness BEFORE any store write (400, exact detail)
		return web.JSON(map[string]any{"error": map[string]any{
			"code": 400, "message": fmt.Sprintf("unsupported harness: %s", body.Harness),
		}}).WithStatus(400)
	}
	spriteID := body.SpriteID
	if spriteID == "" {
		spriteID = "char_2"
	}
	grants := body.Grants
	if grants == nil {
		grants = []string{fmt.Sprintf("delegate.%s.task", body.Harness)}
	}
	employees := orgstore.NewEmployeeStore(d)
	if err := employees.Upsert(map[string]any{
		"employee_id":           body.EmployeeID,
		"display_name":          body.DisplayName,
		"sprite_id":             spriteID,
		"harness":               body.Harness,
		"operational_scope":     "company",
		"authorization_context": grants,
		"lifecycle":             "registered",
		"asserted_id":           body.EmployeeID,
	}); err != nil {
		return storageConflict(err)
	}
	binding, err := employees.Bind(body.EmployeeID, body.Harness, body.NativeAgentID,
		body.HarnessInstanceID, body.ProfileLabel, "")
	if err != nil {
		return storageConflict(err)
	}
	bindingID := asString(binding["binding_id"])
	if _, err := employees.VerifyBinding(body.EmployeeID, bindingID); err != nil {
		return storageConflict(err)
	}
	active, err := employees.SetLifecycle(body.EmployeeID, "available")
	if err != nil {
		return storageConflict(err)
	}
	// presence: harness-adapter probe is GO-2; with an empty registry the
	// honest v1 answer is {"online": null}
	return web.JSON(map[string]any{
		"employee": map[string]any{
			"employee_id":      active["employee_id"],
			"display_name":     active["display_name"],
			"harness":          active["harness"],
			"lifecycle":        active["lifecycle"],
			"binding_verified": true,
		},
		"binding_id": bindingID,
		"presence":   map[string]any{"online": nil},
	})
}

// validationEnvelope reproduces v1's RequestValidationError render: 422 with
// locations only (input never echoed; detail text is pydantic-flavored).
func validationEnvelope(field string) *web.Response {
	return web.JSON(map[string]any{"error": map[string]any{
		"code": 422, "message": "validation failed",
		"detail": field + ": String should have at least 1 character",
	}}).WithStatus(422)
}

func storageConflict(err error) *web.Response {
	if orgstore.IsStorageError(err) {
		return web.JSON(map[string]any{"error": map[string]any{
			"code": 409, "message": err.Error(),
		}}).WithStatus(409)
	}
	return web.JSON(pixelauth.ErrorEnvelope(500, "internal error")).WithStatus(500)
}
