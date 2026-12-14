package pixel

// GO-3 route family (docs/GO-3.md R1-R3): api/reconcile.py ports. Auth
// follows the v1 wiring: require_auth on every route (same helper the
// delegation routes use). The POST /api/v1/org/discover route rides
// negotiation.py — GO-5 (docs/GO-3.md scope note).

import (
	"app/internal/pixel/reconcile"

	web "go.laravel.com/web"
)

// GET /api/v1/org/queue (require_auth)
func OrgQueue(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	db := orgDB()
	if db == nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(map[string]any{
		"items":     reconcile.QueueView(db),
		"scheduled": reconcile.ScheduledView(db),
		"policy":    reconcile.QueuePolicy,
	})
}

// GET /api/v1/org/work-life (require_auth) — F9 CHO-ONLY projection
func OrgWorkLife(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	db := orgDB()
	if db == nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(map[string]any{
		"contract_version": "f9.v1",
		"audience":         "cho-only",
		"sections":         reconcile.CrossDomainProjection(db),
		"policy":           reconcile.WorkLifePolicy,
	})
}

// POST /api/v1/tasks/{task_id}/reconcile (require_auth)
func TaskReconcile(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	db := orgDB()
	if db == nil {
		return httpEnvelope(500, "internal error")
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	if body == nil {
		body = map[string]any{}
	}
	out := reconcile.ObserveExecution(db,
		r.PathValue("task_id"),
		asString(body["native_state"]),
		body["native_execution_id"],
		body["evidence_ref"],
	)
	return web.JSON(out)
}
