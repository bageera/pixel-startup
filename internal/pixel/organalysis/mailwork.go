package organalysis

// EOL-1E/1F/1G (docs/EOL-1.md): email operational loop reconcile.
// Collected evidence (collection_records, already deduped by identity) —>
// classification (existing machinery, never message-influenced policy) —>
// findings on stable analysis identities —> proposed organizational tasks.
// Deterministic end to end, idempotent under repeats and restarts; zero
// inference: a finding never authorizes execution, and residual semantic work
// stays model_authorized=false until a CHO decision opens it (EOL-1F/1G).

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"app/internal/pixel/collect"
	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"
)

// analysisContract is this loop's analysis policy version (RecordFinding).
const analysisContract = "eol1"

// MailPolicy is the classification policy (CHO-curated restricted/irrelevant
// mailbox lists). Empty today: curation rides the existing proposals/config
// machinery when introduced; the policy version is part of every identity.
func MailPolicy() map[string]any { return map[string]any{} }

// financialKinds is detect_kind's closed set (byte-parity DetectKind).
func financialKinds() map[string]bool {
	return map[string]bool{
		"invoice_received": true, "payment_reminder": true, "purchase_receipt": true,
		"refund": true, "renewal_notice": true, "quote_estimate": true,
		"insurance_claim": true,
	}
}

// ReconcileMail walks collected records for an authorized scope and produces
// idempotent findings + proposals. Only non-financial kinds under a recorded
// ownership decision propose work; ambiguous mailboxes surface as pending CHO
// decisions instead (classification rows are the durable record).
func ReconcileMail(db *orgstore.DB, scope string, audit *orgstore.AuditStore) map[string]any {
	made := map[string]any{
		"classified": int64(0), "findings_created": int64(0), "findings_reused": int64(0),
		"proposals_created": int64(0), "proposals_updated": int64(0),
		"pending_decisions": int64(0), "skipped": int64(0),
	}
	rows, err := db.Query(
		"SELECT * FROM collection_records WHERE account IN"+
			" (SELECT account FROM collection_policies WHERE scope = ? AND enabled = 1)"+
			" ORDER BY collected_at, message_id", scope)
	if err != nil {
		return nil
	}
	tasks := orgstore.NewTaskStore(db)
	made["scope"] = scope
	walk(db, rows, scope, tasks, audit, made)
	return made
}

func walk(db *orgstore.DB, rows []map[string]any, scope string, tasks *orgstore.TaskStore,
	audit *orgstore.AuditStore, made map[string]any) map[string]any {
	bump := func(key string) { made[key] = made[key].(int64) + 1 }
	for _, r := range rows {
		identity := asStrA(r["account"])
		messageID := asStrA(r["message_id"])
		subject := asStrA(r["subject"])
		from := asStrA(r["from_addr"])
		cls := reconcile.Classify(db, identity, messageID, MailPolicy(), audit)
		if cls == nil {
			bump("skipped")
			continue
		}
		bump("classified")
		result, _ := cls["result"].(string)
		if result != "company" && result != "household" {
			// ambiguous: CHO decision required — never auto-scoped (EOL-1F)
			bump("pending_decisions")
			continue
		}
		kind := collect.DetectTriageKind(subject)
		financial := financialKinds()[kind]
		// source revision: content identity (id|subject|from) — a changed
		// message invalidates ONLY its finding (ReuseFindings semantics)
		rev := orgstore.ShortHash(messageID+"|"+subject+"|"+from, "")
		fnd := RecordFinding(db, "mail:"+identity, result,
			[]string{identity + "@" + rev}, "mail."+kind, map[string]any{
				"mailbox":         identity,
				"message_id":      messageID,
				"subject_bound":   clipStrA(subject, 120),
				"triage_kind":     kind,
				"classification":  cls["classification_id"],
				"collected_scope": scope,
			}, analysisContract)
		if fnd == nil {
			bump("skipped")
			continue
		}
		if reused, _ := fnd["reused"].(bool); reused {
			bump("findings_reused")
		} else {
			bump("findings_created")
		}
		if financial {
			continue // financial signals reconcile via the finance store
		}
		// proposed task: correlated by recorded sender (stable in-schema);
		// snapshot thread ids upgrade via a record column when the store
		// grows one (ledger ceiling, EOL-1E)
		correlation := "mail:sender." + orgstore.ShortHash(from, "")
		proposalID := "task." + orgstore.ShortHash(identity+"|"+correlation, "")
		proposed, _ := tasks.Get(proposalID)
		ref := map[string]any{"message_id": messageID}
		if proposed == nil {
			if _, err := tasks.Create(map[string]any{
				"task_id":           proposalID,
				"kind":              "g35.proposal",
				"objective":         fmt.Sprintf("%s proposal for %s", kind, identity),
				"operational_scope": result,
				"requested_by":      "system.mailwork",
				"status":            "created", // a finding authorizes NOTHING
				"correlation_id":    correlation,
				"payload": map[string]any{"proposal": map[string]any{
					"origin":      fnd["finding_id"],
					"mailbox":     identity,
					"harness":     platformOf(identity),
					"triage_kind": kind,
					"scope":       result,
					"thread":      correlation,
					"messages":    []any{ref},
					"proposed":    true,
				}},
			}); err != nil {
				bump("skipped")
				continue
			}
			bump("proposals_created")
			continue
		}
		// correlated correspondence updates the EXISTING work (EOL-1E-c2)
		var block map[string]any
		_ = json.Unmarshal([]byte(asStrA(proposed["payload"])), &block)
		proposal, _ := block["proposal"].(map[string]any)
		if proposal == nil {
			continue
		}
		known := false
		msgs, _ := proposal["messages"].([]any)
		for _, m := range msgs {
			if mm, _ := m.(map[string]any); mm != nil && asStrA(mm["message_id"]) == messageID {
				known = true
				break
			}
		}
		if !known {
			proposal["messages"] = append(msgs, ref)
			if _, err := tasks.Attach(proposalID, map[string]any{"proposal": proposal}, ""); err != nil {
				bump("skipped")
				continue
			}
		}
		bump("proposals_updated")
	}
	return made
}

// MailProposals projects mail proposals for the CHO surface: company and
// household sections from RECORDED scope data only (no household activation).
func MailProposals(db *orgstore.DB) []map[string]any {
	rows, _ := db.Query(
		"SELECT task_id, objective, operational_scope, status, correlation_id, payload" +
			" FROM tasks WHERE kind = 'g35.proposal' ORDER BY created_at, task_id")
	out := []map[string]any{}
	for _, row := range rows {
		var block map[string]any
		if json.Unmarshal([]byte(asStrA(row["payload"])), &block) != nil {
			continue
		}
		proposal, _ := block["proposal"].(map[string]any)
		if proposal == nil {
			continue
		}
		out = append(out, map[string]any{
			"id":          row["task_id"],
			"objective":   row["objective"],
			"harness":     proposal["harness"],
			"kind":        proposal["triage_kind"],
			"mailbox":     proposal["mailbox"],
			"scope":       row["operational_scope"],
			"status":      row["status"],
			"thread":      proposal["thread"],
			"message_ids": proposal["messages"],
		})
	}
	return out
}

// MailFocusItems renders proposals as focus items (additive; zero when no
// proposals exist, so every golden'd projection is untouched).
func MailFocusItems(db *orgstore.DB) []any {
	items := []any{}
	for _, p := range MailProposals(db) {
		if p["status"] != "created" {
			continue
		}
		items = append(items, map[string]any{
			"id":    fmt.Sprintf("att-mail-%s", p["id"]),
			"type":  "mail_proposal",
			"title": fmt.Sprintf("%s: %s", p["kind"], p["mailbox"]),
			"reason": fmt.Sprintf("collected evidence proposes work (%s); CHO decision opens or declines it",
				p["id"]),
			"urgency":          "undated",
			"impact":           "",
			"responsibility":   "cho",
			"bucket":           "cho_decision",
			"confidence":       0.6,
			"actionable":       true,
			"suggested_action": fmt.Sprintf("accept, defer, or dismiss the mail proposal %s", p["id"]),
			"source_ref":       p["id"],
			"mail_scope":       p["scope"],
		})
	}
	sort.Slice(items, func(i, j int) bool {
		a, _ := items[i].(map[string]any)
		b, _ := items[j].(map[string]any)
		return fmt.Sprint(a["id"]) < fmt.Sprint(b["id"])
	})
	return items
}

// AssessOccurrence executes ONE scheduled mail assessment occurrence:
// standing authorization re-verified, deterministic reconcile, evidence
// attached to the occurrence; a repeat dispatch of the same occurrence is a
// refusal, never a duplicate (EOL-1G-c1).
func AssessOccurrence(db *orgstore.DB, occurrenceID string, audit *orgstore.AuditStore) map[string]any {
	tasks := orgstore.NewTaskStore(db)
	occ, err := tasks.Get(occurrenceID)
	if err != nil || occ == nil {
		return map[string]any{"dispatched": false, "reason": "unknown occurrence"}
	}
	if asStrA(occ["status"]) != "created" {
		return map[string]any{"dispatched": false,
			"reason": fmt.Sprintf("occurrence already %s (single dispatch)", occ["status"])}
	}
	var payload map[string]any
	_ = json.Unmarshal([]byte(asStrA(occ["payload"])), &payload)
	block, _ := payload["occurrence"].(map[string]any)
	if block == nil {
		return map[string]any{"dispatched": false, "reason": "not an occurrence row"}
	}
	verified, _ := reconcile.VerifyAuthRefs(db, []string{asStrA(block["standing_authorization_ref"])})[0]["verified"].(bool)
	if !verified {
		return map[string]any{"dispatched": false, "reason": "standing authorization missing"}
	}
	if _, err := tasks.Transition(occurrenceID, "authorized"); err != nil {
		return map[string]any{"dispatched": false, "reason": err.Error()}
	}
	if _, err := tasks.Transition(occurrenceID, "dispatched"); err != nil {
		return map[string]any{"dispatched": false, "reason": err.Error()}
	}
	if _, err := tasks.Transition(occurrenceID, "running"); err != nil {
		return map[string]any{"dispatched": false, "reason": err.Error()}
	}
	scope := asStrA(occ["operational_scope"])
	if scope == "" {
		scope = "company"
	}
	made := map[string]any{"scope": scope}
	for k, v := range ReconcileMail(db, scope, audit) {
		made[k] = v
	}
	if _, err := tasks.Attach(occurrenceID, map[string]any{"assessment": made}, "completed"); err != nil {
		return map[string]any{"dispatched": true, "completed": false, "reason": err.Error()}
	}
	return map[string]any{"dispatched": true, "completed": true, "assessment": made}
}

// platformOf returns the identity's platform segment (its own stable
// provenance contract); the responsible harness label rides the manifest
// facet, and the proposal records what the platform is, not who claimed it.
func platformOf(identity string) string {
	rest, ok := strings.CutPrefix(identity, "mbx.")
	if !ok {
		return identity
	}
	if platform, _, found := strings.Cut(rest, "."); found {
		return platform
	}
	return rest
}

func clipStrA(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
