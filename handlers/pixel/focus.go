package pixel

// GO-8 R6 (docs/GO-8.md): the G34-L/M focus surface
// (capabilities/focus.py:26-225): attention projection + accept-as-task.

import (
	pixelauth "app/internal/pixel"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"app/internal/pixel/organalysis"
	"app/internal/pixel/orgstore"

	web "go.laravel.com/web"
)

const attentionCap = 10

func focusItem(itype, title, reason, responsibility, bucket, suggested, sourceRef string,
	urgency string, confidence float64, actionable bool) map[string]any {
	idSource := sourceRef
	if idSource == "" {
		idSource = fmt.Sprintf("rand%s", fmt.Sprintf("%x", md5.Sum([]byte(title+reason)))[:8])
	}
	return map[string]any{
		"id": "att-" + itype + "-" + idSource, "type": itype, "title": title,
		"reason": reason, "urgency": urgency, "impact": "",
		"responsibility": responsibility, "bucket": bucket,
		"confidence": confidence, "actionable": actionable,
		"suggested_action": suggested, "source_ref": sourceRef,
	}
}

// BuildFocus is build_focus (focus.py:61-177).
func BuildFocus(db *orgstore.DB, scope, today string) map[string]any {
	items := []any{}
	// financial signals: confirmed invoices + renewals (Go's finance store
	// decodes rows already)
	if sigs, _ := db.Query(
		"SELECT * FROM financial_signals WHERE scope = ? ORDER BY created_at", scope); sigs != nil {
		for _, s := range sigs {
			amount := toAmount(s["amount_cents"])
			switch asString(s["kind"]) {
			case "invoice_received":
				if amount < 0 {
					continue
				}
				verified := asString(s["verification"]) == "confirmed_obligation" ||
					asString(s["verification"]) == "confirmed_payment"
				counterparty := orString(s["counterparty"], "unknown vendor")
				title := fmt.Sprintf("%s: %.2f %s", counterparty, float64(amount)/100,
					orString(s["currency"], "?"))
				reason := fmt.Sprintf("invoice reported by email; evidence %s (%s)",
					asString(s["signal_id"]), orString(s["verification"], "reported"))
				// v1 bucket: any counterparty present → vendor dependency
				bucket := "cho_decision"
				if cp := asString(s["counterparty"]); cp != "" && cp != "unknown vendor" {
					bucket = "vendor_dependency"
				} else if cp == "unknown vendor" {
					bucket = "vendor_dependency"
				}
				body := focusItem("financial_obligation", title, reason, counterparty,
					bucket,
					stringChoice(verified, "invoice already confirmed; nothing further",
						"review this invoice and confirm it as an obligation (or reject it)"),
					asString(s["signal_id"]),
					stringChoiceOrEmpty(asString(s["due_date"]) != "", "dated", "undated"),
					toFloat(s["confidence"]), !verified)
				body["impact"] = fmt.Sprintf("%.2f %s", float64(amount)/100,
					orString(s["currency"], "?"))
				items = append(items, body)
			case "renewal_notice":
				counterparty := orString(s["counterparty"], "unknown vendor")
				items = append(items, focusItem("renewal",
					fmt.Sprintf("%s: contract renewal terms", counterparty),
					fmt.Sprintf("renewal signal %s from email", asString(s["signal_id"])),
					counterparty, "vendor_dependency",
					"ask the chief to prepare a renewal summary",
					asString(s["signal_id"]), "undated", toFloat(s["confidence"]), false))
			}
		}
	}
	// pending approvals (bounded)
	if apps, _ := db.Query(
		"SELECT * FROM approvals WHERE status = 'pending' ORDER BY created_at LIMIT ?", attentionCap); apps != nil {
		for _, a := range apps {
			items = append(items, focusItem("pending_approval",
				fmt.Sprintf("approval %s waiting", asString(a["request_id"])),
				fmt.Sprintf("%s (task %s)", orString(a["reason"], ""),
					asString(a["task_id"])),
				"cho", "cho_decision",
				"decide this approval in the governance surface",
				asString(a["request_id"]), "dated", 1.0, false))
		}
	}
	// providers stuck on a prerequisite
	if provs, _ := db.Query("SELECT provider_id, state FROM provider_lifecycles"); provs != nil {
		for _, p := range provs {
			state := asString(p["state"])
			switch state {
			case "configuration_required", "authorization_required",
				"credential_reference_unavailable":
				items = append(items, focusItem("missing_prerequisite",
					fmt.Sprintf("%s is %s", asString(p["provider_id"]),
						strings.ReplaceAll(state, "_", " ")),
					"provider cannot be used until its prerequisite is supplied",
					"owner", "missing_prereq",
					"supply the missing configuration or credential reference",
					asString(p["provider_id"]), "undated", 1.0, false))
			}
		}
	}
	// overdue G31 commitments (today-scoped)
	if today != "" {
		rows, _ := db.Query(
			"SELECT id, title, due_at, owner_role FROM graph_nodes"+
				" WHERE kind = 'commitment' AND status = 'active' AND due_at IS NOT NULL"+
				" AND due_at < ? AND scope = ? ORDER BY due_at LIMIT ?", today, scope, attentionCap)
		for _, c := range rows {
			items = append(items, focusItem("overdue_commitment",
				fmt.Sprintf("%s (due %s)", asString(c["title"]), asString(c["due_at"])),
				"G31 commitment passed its due date without completion",
				orString(c["owner_role"], "cho"), "cho_decision",
				"complete it, reschedule it, or accept the slip",
				asString(c["id"]), "dated", 1.0, false))
		}
	}
	// EOL-1F: mail-derived proposals ride the SAME attention ranking —
	// additive; zero items when no proposals exist (all pins untouched)
	items = append(items, organalysis.MailFocusItems(db)...)
	rank := map[string]int{"cho_decision": 0, "missing_prereq": 1, "vendor_dependency": 2}
	sortBy(items, func(a, b map[string]any) bool {
		ra, rb := rank[a["bucket"].(string)], rank[b["bucket"].(string)]
		if ra == rb {
			if (a["urgency"] != "dated") == (b["urgency"] != "dated") {
				return toFloat(a["confidence"]) > toFloat(b["confidence"])
			}
			return a["urgency"] == "dated"
		}
		return ra < rb
	})
	truncated := len(items) - attentionCap
	if truncated < 0 {
		truncated = 0
	}
	if len(items) > attentionCap {
		items = items[:attentionCap]
	}
	return map[string]any{
		"items": items, "more": truncated,
		"policy": "decisions first, then dated, then confidence; external vendors are " +
			"dependencies, never CHO failures",
	}
}

// GET /api/v1/org/focus (422 on unknown scope).
func OrgFocus(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	scope := orString(graphQueryParam(r, "scope"), "company")
	if scope != "company" && scope != "household" {
		return web.JSON(map[string]any{"error": "scope must be company or household"}).WithStatus(422)
	}
	return web.JSON(BuildFocus(co(), scope, dateToday()))
}

// POST /api/v1/org/focus/{item_id}/accept (office_write_auth).
func OrgFocusAccept(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	_ = body
	focus := BuildFocus(co(), "company", dateToday())
	itemID := r.PathValue("item_id")
	var item map[string]any
	for _, it := range focus["items"].([]any) {
		if m, _ := it.(map[string]any); asString(m["id"]) == itemID {
			item = m
			break
		}
	}
	if item == nil {
		return web.JSON(map[string]any{"error": "unknown or non-actionable suggestion; acceptance changes nothing"}).WithStatus(400)
	}
	// EOL-1F additive branch: mail proposals decide IN PLACE (the proposal
	// task already exists; acceptance authorizes IT, it never mints a twin).
	// v1 focus items never carry type mail_proposal, so the v1 path is
	// byte-unchanged.
	if asString(item["type"]) == "mail_proposal" {
		out, status := decideMailProposal(co(), r, asString(item["source_ref"]))
		return web.JSON(out).WithStatus(status)
	}
	if item["actionable"] != true {
		return web.JSON(map[string]any{"error": "unknown or non-actionable suggestion; acceptance changes nothing"}).WithStatus(400)
	}
	sum := md5.Sum([]byte(itemID))
	taskID := "focus-" + hex.EncodeToString(sum[:])[:10]
	tasks := orgstore.NewTaskStore(co())
	row, err := tasks.Create(map[string]any{
		"task_id": taskID, "kind": "g34.focus",
		"objective": item["suggested_action"], "requested_by": "owner",
		"assigned_employee_id": "mail_runner", "status": "created",
		"correlation_id": "focus-" + asString(item["id"]),
		"payload": map[string]any{"source_ref": item["source_ref"],
			"bucket": item["bucket"]},
	})
	if err != nil {
		return web.JSON(map[string]any{"error": "internal error"}).WithStatus(500)
	}
	return web.JSON(map[string]any{"task": row,
		"next":        "dispatch through the chief (RUN protocol); evidence returns to the board",
		"accepted_at": time.Now().UTC().Format("2006-01-02T15:04:05Z")})
}

// dateToday is date.today().isoformat() in the app's local zone (v1 parity).
func dateToday() string { return todayLocal().Format("2006-01-02") }

func mapi(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func stringChoiceOrEmpty(cond bool, a, b string) string { return mapi(cond, a, b) }

func stringChoice(cond bool, a, b string) string { return mapi(cond, a, b) }

func toFloat(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int64:
		return float64(t)
	default:
		return 0
	}
}

func sortBy(items []any, less func(a, b map[string]any) bool) {
	// stable insertion sort (ATTENTION_CAP-bounded; python sort stability)
	for i := 1; i < len(items); i++ {
		for j := i; j > 0; j-- {
			a, _ := items[j].(map[string]any)
			b, _ := items[j-1].(map[string]any)
			if a != nil && b != nil && less(a, b) {
				items[j], items[j-1] = items[j-1], items[j]
			} else {
				break
			}
		}
	}
}
