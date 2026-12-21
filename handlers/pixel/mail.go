package pixel

// EOL-1F (docs/EOL-1.md): CHO decisions on mail proposals. Accept/defer/
// dismiss ride the EXISTING TaskStore transition contract; correction rides
// the EXISTING classification correction. Acceptance authorizes the proposal
// in place — it never mints a twin, and a finding alone never authorized
// anything (a created proposal is not authorized work).

import (
	"encoding/json"
	"strings"

	pixelauth "app/internal/pixel"
	"app/internal/pixel/organalysis"
	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"

	web "go.laravel.com/web"
)

// decideMailProposal resolves one CHO decision on a g35.proposal row.
func decideMailProposal(db *orgstore.DB, r *web.Request, taskID string) (map[string]any, int) {
	var body map[string]any
	_ = r.JSONInto(&body)
	decision := strings.ToLower(orString(mapOfAny(body)["decision"], ""))
	tasks := orgstore.NewTaskStore(db)
	proposal, err := tasks.Get(taskID)
	if err != nil || proposal == nil || asString(proposal["kind"]) != "g35.proposal" {
		return map[string]any{"error": "unknown mail proposal"}, 404
	}
	switch decision {
	case "accept":
		row, terr := tasks.Transition(taskID, "authorized")
		if terr != nil {
			return map[string]any{"error": terr.Error()}, 400
		}
		return map[string]any{"decision": "accepted", "proposal": row,
			"next": "authorized work dispatches through the existing task machinery"}, 200
	case "defer":
		row, terr := tasks.Attach(taskID, map[string]any{"proposal": patchDeferred(proposal)}, "blocked")
		if terr != nil {
			return map[string]any{"error": terr.Error()}, 400
		}
		return map[string]any{"decision": "deferred", "proposal": row}, 200
	case "dismiss":
		row, terr := tasks.Transition(taskID, "cancelled")
		if terr != nil {
			return map[string]any{"error": terr.Error()}, 400
		}
		return map[string]any{"decision": "dismissed", "proposal": row}, 200
	case "correct":
		if body == nil {
			return map[string]any{"error": "correction body required"}, 400
		}
		out := reconcile.Correction(db,
			asString(mapOfAny(body)["mailbox"]), asString(mapOfAny(body)["message_id"]),
			asString(mapOfAny(body)["result"]), organalysis.MailPolicy(),
			orgstore.NewAuditStore(db))
		return map[string]any{"decision": "corrected", "correction": out}, 200
	default:
		return map[string]any{"error": "decision must be accept, defer, dismiss or correct"}, 400
	}
}

func patchDeferred(proposal map[string]any) map[string]any {
	var block map[string]any
	_ = json.Unmarshal([]byte(asString(proposal["payload"])), &block)
	proposalBlock, ok := block["proposal"].(map[string]any)
	if !ok {
		proposalBlock = map[string]any{}
	}
	proposalBlock["deferred"] = true
	return proposalBlock
}

// GET /api/v1/mail/proposals (require_auth): the CHO triage read surface —
// proposals from RECORDED scope data only; household rows appear because a
// recorded household ownership decision exists, never by claim.
func MailProposals(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	db := co()
	if db == nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(map[string]any{"proposals": organalysis.MailProposals(db)})
}

// POST /api/v1/mail/proposals/{task_id}/decision (office_write_auth) — the
// CHO decision verb set (accept/defer/dismiss/correct).
func MailProposalDecision(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	db := co()
	if db == nil {
		return httpEnvelope(500, "internal error")
	}
	out, status := decideMailProposal(db, r, r.PathValue("task_id"))
	return web.JSON(out).WithStatus(status)
}

func mapOfAny(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
