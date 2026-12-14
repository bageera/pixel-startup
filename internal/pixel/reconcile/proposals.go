package reconcile

// Verbatim Go port of v1.8.x capabilities/proposals.py (G35-I): harness-
// assisted configuration proposals are ATTACHMENTS to the existing g35.gap /
// g35.decision substrate — no second proposal store. A proposal only exists
// for a DEMONSTRATED need (the matching gap row or recorded evidence must
// exist) and never assumes one service's credentials authorize another
// service's relay.

import (
	"fmt"
	"strings"

	"app/internal/pixel/orgstore"
)

// DemonstratedNeeds is DEMONSTRATED_NEEDS (proposals.py:15-105) verbatim —
// I2 acceptance fixture: partial maturity is normal and useful.
var DemonstratedNeeds = map[string]map[string]any{
	"openproject_smtp": {
		"gap_capability":   "smtp",
		"gap_claim":        "openproject",
		"affected_service": "openproject",
		"need":             "OpenProject outbound notifications require SMTP delivery",
		"alternative":      "poll OpenProject API in-app (already working) until SMTP exists",
		"prerequisites":    []any{"compatible SMTP service identity", "owner-approved credential ref"},
		"configuration": map[string]any{
			"smtp_host_from": "existing office email infrastructure (candidate)",
			"identity":       "application identity (NOT a personal mailbox)",
			"env_names":      []any{"OPENPROJECT_SMTP_HOST", "OPENPROJECT_SMTP_PORT"},
		},
		"benefit":      "timely outbound notifications from the already-working API",
		"owner":        "CHO (administrative config) or Rundeck job if authorized",
		"approvals":    []any{"configuration", "credential_reference"},
		"verification": "provider record claims smtp available after restart-inclusive discovery",
		"credential_boundary": "personal mailbox credentials never authorize application relay;" +
			" a dedicated application identity must be approved separately",
	},
	"mattermost_existing_teams": {
		"gap_capability":   nil, // teams exist; need = scoped channels/identity
		"affected_service": "mattermost",
		"need":             "operational channels + scoped bot identity on the EXISTING team",
		"alternative":      "CHO reads Mattermost directly",
		"prerequisites":    []any{"team ownership decision (F6)", "bot identity approval"},
		"configuration": map[string]any{
			"create_channels": "cho-approved only",
			"bot":             "existing harness identity",
		},
		"benefit":             "task coordination without a parallel chat system",
		"owner":               "CHO",
		"approvals":           []any{"provisioning", "messaging.post"},
		"verification":        "record dims teams_reported + ownership markers",
		"credential_boundary": "channel creation needs an explicit provisioning decision",
	},
	"email_financial_context": {
		"gap_capability":      nil,
		"affected_service":    "email",
		"need":                "financial signal extraction rides existing collection checkpoints",
		"alternative":         "manual entry",
		"prerequisites":       []any{"enabled collection policy", "email.read grant"},
		"configuration":       map[string]any{"use": "FinanceStore over collection records"},
		"benefit":             "invoices/obligations identified without new providers",
		"owner":               "office",
		"approvals":           []any{},
		"verification":        "financial signals recorded with source_refs",
		"credential_boundary": "no new credentials",
	},
	"document_extraction_reuse": {
		"gap_capability":      nil,
		"affected_service":    "paperless",
		"need":                "reuse existing document extraction before re-reading raw documents",
		"alternative":         "re-extraction is wasteful and refused",
		"prerequisites":       []any{"document store exists (honest missing today)"},
		"configuration":       map[string]any{"use": "existing extraction when the store exists"},
		"benefit":             "no repeated interpretation of raw documents",
		"owner":               "office",
		"approvals":           []any{},
		"verification":        "source revision aware (G35-H)",
		"credential_boundary": "none",
	},
	"historical_memory_retrieval": {
		"gap_capability":   nil,
		"affected_service": "chromadb",
		"need":             "authorized historical findings inform new work",
		"alternative":      "start analysis fresh (more expensive)",
		"prerequisites":    []any{"knowledge.read approval", "permitted-operation declaration"},
		"configuration": map[string]any{
			"use": "approval-gated retrieval; similarity is NOT correctness"},
		"benefit":             "reuse prior verified work",
		"owner":               "CHO",
		"approvals":           []any{"knowledge.read"},
		"verification":        "provenance + verification state carried with each item",
		"credential_boundary": "no credential indexing, ever",
	},
	"existing_recurring_automation": {
		"gap_capability":   nil,
		"affected_service": "rundeck",
		"need":             "avoid duplicate schedulers for the same organizational work",
		"alternative":      "duplicate office scheduler (refused)",
		"prerequisites":    []any{"schedule discovery (G35-J/J6)", "standing authorization"},
		"configuration": map[string]any{
			"use": "office schedules reference existing jobs where discovered"},
		"benefit":             "one owner per organizational objective",
		"owner":               "CHO",
		"approvals":           []any{"schedule"},
		"verification":        "occurrence rows correlate across systems",
		"credential_boundary": "none",
	},
}

// gapRow is _gap_row (proposals.py:108-123): the first g35.gap row whose
// payload blob contains both fragments (capability fragment optional).
func gapRow(db *orgstore.DB, claimFragment, capabilityFragment string) map[string]any {
	rows, _ := db.Query("SELECT task_id, payload FROM tasks WHERE kind='g35.gap' ORDER BY task_id")
	for _, row := range rows {
		block := parseMap(row["payload"])
		gap, ok := block["gap"].(map[string]any)
		if !ok {
			continue
		}
		blob := marshalJSONC(gap)
		if strings.Contains(blob, claimFragment) &&
			(capabilityFragment == "" || strings.Contains(blob, capabilityFragment)) {
			return map[string]any{"task_id": row["task_id"], "gap": gap}
		}
	}
	return nil
}

// ProposeConfiguration is propose_configuration (proposals.py:126-179):
// attach ONE deterministic proposal to the existing gap/decision row for a
// demonstrated need; refuse when there is no such need (no evidence, no
// proposal, no invented infrastructure).
func ProposeConfiguration(db *orgstore.DB, needID string) map[string]any {
	spec, ok := DemonstratedNeeds[needID]
	if !ok {
		return map[string]any{"proposed": false, "reason": "unknown need"}
	}
	anchor := ""
	if truthy(spec["gap_capability"]) {
		gap := gapRow(db, asStr(spec["gap_claim"]), asStr(spec["gap_capability"]))
		if gap == nil {
			return map[string]any{"proposed": false,
				"reason": "no demonstrated gap: nothing to configure (no evidence, no proposal)"}
		}
		anchor = asStr(gap["task_id"])
	} else {
		anchor = "decision." + needID // approval-type needs anchor on a decision question
	}
	proposal := map[string]any{
		"need_id":                needID,
		"affected_service":       spec["affected_service"],
		"need":                   spec["need"],
		"evidence":               VerifyAuthRefs(db, []string{anchor}),
		"alternatives":           spec["alternative"],
		"missing_prerequisites":  spec["prerequisites"],
		"proposed_configuration": spec["configuration"],
		"expected_benefit":       spec["benefit"],
		"execution_owner":        spec["owner"],
		"approval_requirements":  spec["approvals"],
		"verification_plan":      spec["verification"],
		"credential_boundary":    spec["credential_boundary"],
		"status":                 "awaiting_authorization",
	}
	block := map[string]any{"proposal": proposal}
	tasks := orgstore.NewTaskStore(db)
	pid := "proposal." + needID
	if row, err := tasks.Get(pid); err == nil && row == nil {
		if _, err := tasks.Create(map[string]any{
			"task_id":           pid,
			"kind":              "g35.proposal",
			"objective":         fmt.Sprintf("configure %s: %s", asStr(spec["affected_service"]), truncate(asStr(spec["need"]), 60)),
			"operational_scope": "company",
			"requested_by":      "office",
			"status":            "created",
			"correlation_id":    "configuration-proposal",
			"payload":           block,
		}); err != nil {
			return map[string]any{"proposed": false, "reason": err.Error()}
		}
	} else {
		if row != nil {
			_, _ = tasks.Attach(pid, block, "")
		}
	}
	return map[string]any{"proposed": true, "proposal_id": pid}
}

// ReconcileExternal is reconcile_external (proposals.py:182-217): a provider
// configured OUTSIDE Pixel Startup — its record now claims the capability,
// so the matching gap proposal is marked resolved_external with evidence and
// is NEVER re-proposed. (ProviderLifecycleStore.get is a plain read; the
// full lifecycle store + its views are GO-5.)
func ReconcileExternal(db *orgstore.DB, providerID, capability string) map[string]any {
	rec, _ := db.QueryOne("SELECT * FROM provider_records WHERE provider_id = ?", providerID)
	if rec == nil {
		return map[string]any{"resolved": false, "reason": "unknown provider record"}
	}
	dims := parseMap(rec["dimensions"])
	reported, _ := dims["capabilities_reported"].(map[string]any)
	if asStr(reported[capability]) != "available" {
		return map[string]any{"resolved": false, "reason": "capability not claimed available"}
	}
	parts := strings.Split(providerID, ".")
	suffix := parts[len(parts)-1]
	row, _ := db.QueryOne(
		"SELECT task_id, payload FROM tasks WHERE kind='g35.proposal'"+
			" AND json_extract(payload, '$.proposal.affected_service') = ?",
		suffix)
	if row == nil {
		return map[string]any{"resolved": false, "reason": "no proposal for this service"}
	}
	pid := asStr(row["task_id"])
	payload := parseMap(row["payload"])
	proposal, ok := payload["proposal"].(map[string]any)
	if !ok {
		return map[string]any{"resolved": false, "reason": "no proposal for this service"}
	}
	if asStr(proposal["status"]) == "resolved_external" {
		return map[string]any{"resolved": false,
			"reason": "already reconciled; never repeat completed configuration"}
	}
	proposal["status"] = "resolved_external"
	proposal["resolution_evidence"] = map[string]any{
		"provider":   providerID,
		"capability": capability,
		"facts_hash": dims["facts_hash"],
	}
	_, _ = orgstore.NewTaskStore(db).Attach(pid, map[string]any{"proposal": proposal}, "")
	return map[string]any{"resolved": true, "proposal_id": pid}
}
