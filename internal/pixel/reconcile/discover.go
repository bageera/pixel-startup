package reconcile

// Verbatim Go port of reconcile.py's G-ownership + discovery family
// (reconcile.py:171-674): ownership_current/decision/correction (F3),
// dependency_scan (E6), decision_scan (F8), discover_resources (D4) and the
// bootstrap-discover step gate. Uses negotiation's lifecycle store + probes
// and capexec's approval verbs (already GO-2 qualified).

import (
	"os"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"app/internal/pixel/capexec"
	"app/internal/pixel/negotiation"
	"app/internal/pixel/orgstore"
)

const bootstrapDiscoverStep = 2

// identity returns the configured CHO identity for approval attribution.
func identity() string {
	v := strings.TrimSpace(os.Getenv("CHO_IDENTITY"))
	if v == "" {
		return "owner"
	}
	return v
}

func nowISO() string { return negotiation.NowISO() }

// OwnershipCurrent is F3: the recorded-and-valid owner scope of a resource.
func OwnershipCurrent(db *orgstore.DB, resource string) string {
	row, _ := db.QueryOne(
		"SELECT scope FROM capability_approvals WHERE capability = ? AND status = 'approved' LIMIT 1",
		fmt.Sprintf("ownership.%s", resource))
	return asStr(row["scope"])
}

// OwnershipDecision is F3: ONE owner per resource. Repeat decisions with the
// same scope REUSE the recorded decision; a conflicting scope returns None.
func OwnershipDecision(db *orgstore.DB, resource, scope, requestedBy string, audit bool) string {
	auditStore := orgstore.NewAuditStore(db)
	capability := fmt.Sprintf("ownership.%s", resource)
	if ref, err := capexec.CapabilityDecisionRef(db, capability, scope); err == nil && ref != "" {
		return ref
	}
	if OwnershipCurrent(db, resource) != "" {
		return "" // conflict: a different owner scope is recorded
	}
	ref, err := capexec.GrantCapabilityApproval(db, capability, scope, requestedBy)
	if err != nil {
		return ""
	}
	if audit {
		capexec.TaskAudit(auditStore, fmt.Sprintf("ownership.%s", resource),
			marshalJSONC(map[string]any{"resource": resource, "scope": scope, "outcome": "ownership decided"}), "info")
	}
	return ref
}

// OwnershipCorrection is F3: revoke the old owner decision, grant the new one.
func OwnershipCorrection(db *orgstore.DB, resource, newScope string, audit bool) string {
	auditStore := orgstore.NewAuditStore(db)
	capability := fmt.Sprintf("ownership.%s", resource)
	old := OwnershipCurrent(db, resource)
	if old == newScope {
		if ref, err := capexec.CapabilityDecisionRef(db, capability, newScope); err == nil {
			return ref
		}
		return ""
	}
	if approvedRef(db, capability) != "" {
		_, _ = capexec.RevokeCapabilityApproval(db, capability, old)
	}
	ref, err := capexec.GrantCapabilityApproval(db, capability, newScope, identity())
	if err != nil {
		return ""
	}
	if audit {
		capexec.TaskAudit(auditStore, fmt.Sprintf("ownership.%s", resource),
			marshalJSONC(map[string]any{
				"resource": resource, "old_scope": old, "scope": newScope,
				"outcome": "ownership corrected",
			}), "info")
	}
	return ref
}

func approvedRef(db *orgstore.DB, capability string) string {
	row, _ := db.QueryOne(
		"SELECT approval_id FROM capability_approvals WHERE capability = ? AND status = 'approved' LIMIT 1",
		capability)
	if row == nil {
		return ""
	}
	return asStr(row["approval_id"])
}

// DependencyScan is E6: cross-service dependency awareness over DISCOVERED
// evidence. Gap tasks only where a resource CLAIMS 'missing' — deterministic
// ids make repeated discovery reuse the same task (E10 #11). The scan never
// performs configuration or sends test messages; credential reuse is NOT
// implied across resources.
func DependencyScan(db *orgstore.DB, audit *orgstore.AuditStore) map[string]any {
	tasks := orgstore.NewTaskStore(db)
	store := negotiation.NewLifecycleStore(db)
	records, _ := store.All()
	filtered := []map[string]any{}
	for _, p := range records {
		if strings.HasPrefix(asStr(p["provider_id"]), "g35d.") {
			filtered = append(filtered, p)
		}
	}
	sort.Slice(filtered, func(i, j int) bool {
		return asStr(filtered[i]["provider_id"]) < asStr(filtered[j]["provider_id"])
	})
	available := map[string][]map[string]any{}
	for _, rec := range filtered {
		dims := cloneAny(rec["dimensions"])
		reported := cloneAny(dims["capabilities_reported"])
		for cap, state := range reported {
			if asStr(state) == "available" {
				available[cap] = append(available[cap], rec)
			}
		}
	}
	gaps := []any{}
	for _, rec := range filtered {
		dims := cloneAny(rec["dimensions"])
		reported := cloneAny(dims["capabilities_reported"])
		caps := make([]string, 0, len(reported))
		for c := range reported {
			caps = append(caps, c)
		}
		sort.Strings(caps)
		providerID := asStr(rec["provider_id"])
		for _, cap := range caps {
			if asStr(reported[cap]) != "missing" {
				continue
			}
			candidates := []any{}
			for _, c := range available[cap] {
				if asStr(c["provider_id"]) != providerID {
					cdims := cloneAny(c["dimensions"])
					candidates = append(candidates, map[string]any{
						"provider_id":  c["provider_id"],
						"instance":     cdims["instance_claimed"],
						"evidence_ref": cdims["evidence_ref"],
					})
				}
			}
			digest := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s", providerID, cap, asStr(rec["scope"]))))
			gapID := "task." + hex.EncodeToString(digest[:])[:12]
			payloadGap := map[string]any{
				"required_capability": cap,
				"resource":            providerID,
				"instance_claimed":    dims["instance_claimed"],
				"candidate_resources": candidates,
				"credential_refs":     []any{}, // decided at configuration (G35-I/J), names only
				"authorization":       "required: execution-owner capability grant",
				"verification":        "outbound notification verification AFTER configuration (G35-I/J)",
				"note":                "configuration changes and test messages are NOT performed by this scan; candidate credentials do NOT imply relay authorization",
				"evidence_ref":        dims["evidence_ref"],
				"scope":               rec["scope"],
			}
			outcome := "reused"
			existing, _ := tasks.Get(gapID)
			if existing == nil {
				if _, err := tasks.Create(map[string]any{
					"task_id": gapID, "kind": "g35.gap",
					"objective":         fmt.Sprintf("configure %s for %s", cap, providerID),
					"operational_scope": rec["scope"], "requested_by": "system.discovery",
					"assigned_employee_id": nil, "status": "created",
					"correlation_id": "dependency-scan",
					"payload":        map[string]any{"gap": payloadGap},
				}); err == nil {
					outcome = "created"
				} else {
					continue
				}
			} else {
				_, _ = tasks.Attach(gapID, map[string]any{"gap_seen_at": orgstore.Now()}, "")
			}
			_ = audit.Append(map[string]any{
				"event_id":    fmt.Sprintf("gap.%s", gapID),
				"occurred_at": orgstore.Now(), "actor": "dependency_scan",
				"action": "dependency.scan", "outcome": outcome,
				"detail": MarshalSortedKeys(map[string]any{"task_id": gapID, "gap": payloadGap}),
			})
			gaps = append(gaps, map[string]any{
				"task_id": gapID, "created": outcome == "created", "gap": payloadGap})
		}
	}
	return map[string]any{"gaps": gaps}
}

// MarshalSortedKeys is json.dumps(..., sort_keys=True) shape.
func MarshalSortedKeys(v any) string { return negotiation.MarshalSorted(v) }

// DecisionScan is F8: unresolved ownership becomes TARGETED CHO decisions —
// one idempotent g35.decision row per discovered resource whose scope
// suggestion proposes company/household and whose ownership is unrecorded.
func DecisionScan(db *orgstore.DB, audit *orgstore.AuditStore) map[string]any {
	_ = audit
	tasks := orgstore.NewTaskStore(db)
	store := negotiation.NewLifecycleStore(db)
	records, _ := store.All()
	filtered := []map[string]any{}
	for _, r := range records {
		if strings.HasPrefix(asStr(r["provider_id"]), "g35d.") {
			filtered = append(filtered, r)
		}
	}
	sort.Slice(filtered, func(i, j int) bool {
		return asStr(filtered[i]["provider_id"]) < asStr(filtered[j]["provider_id"])
	})
	pending := []any{}
	for _, rec := range filtered {
		providerID := asStr(rec["provider_id"])
		dims := cloneAny(rec["dimensions"])
		proposal := asStr(dims["suggested_scope_proposal"])
		if proposal == "" {
			proposal = "unclassified"
		}
		if proposal != "company" && proposal != "household" {
			continue // unclassified proposals create no decision work
		}
		if OwnershipCurrent(db, providerID) != "" {
			continue // decided; do not re-ask while facts are unchanged
		}
		digest := sha256.Sum256([]byte(fmt.Sprintf("%s|ownership", providerID)))
		did := "task." + hex.EncodeToString(digest[:])[:12]
		payloadDecision := map[string]any{
			"kind": "ownership", "resource": providerID,
			"instance":           dims["instance_claimed"],
			"proposed_scope":     proposal, // harness suggestion remains a proposal
			"suggested_question": fmt.Sprintf("Which organization owns %s?", providerID),
			"note":               "record scope stays unchanged until the CHO decides (F3)",
			"evidence_ref":       dims["evidence_ref"],
			"scope":              rec["scope"],
		}
		outcome := "reused"
		existing, _ := tasks.Get(did)
		if existing == nil {
			if _, err := tasks.Create(map[string]any{
				"task_id": did, "kind": "g35.decision",
				"objective":         fmt.Sprintf("decide owner of %s", providerID),
				"operational_scope": rec["scope"], "requested_by": "system.discovery",
				"assigned_employee_id": nil, "status": "created",
				"correlation_id": "decision-scan",
				"payload":        map[string]any{"decision": payloadDecision},
			}); err == nil {
				outcome = "created"
			} else {
				continue
			}
		} else {
			_, _ = tasks.Attach(did, map[string]any{"decision_seen_at": orgstore.Now()}, "")
		}
		pending = append(pending, map[string]any{
			"task_id": did, "created": outcome == "created", "decision": payloadDecision})
	}
	return map[string]any{"decisions": pending}
}

// FactsDigest is _facts_digest (D6/G35-M): canonical nonsecret fact set.
// Serialization is byte-exact python json.dumps(facts) — default separators
// (", " items, '": "' keys), ensure_ascii escaping, str(None)="None" in the
// f-string interpolations — so digests match v1 for identical claims.
func FactsDigest(entry map[string]any) string {
	ops := []string{}
	for _, o := range asListAny(entry["operations"]) {
		ops = append(ops, asStr(o))
	}
	sort.Strings(ops)
	caps := sortedAnyMap(entry["capabilities"])
	mailboxes := []string{}
	for _, m := range asListAny(entry["mailboxes"]) {
		mailboxes = append(mailboxes, asStr(m))
	}
	sort.Strings(mailboxes)
	teams := []string{}
	for _, t := range asListAny(entry["teams"]) {
		teams = append(teams, asStr(t))
	}
	sort.Strings(teams)
	facts := []string{
		"provider:" + pyStr(entry["provider"]),
		"config:" + pyStr(entry["configuration"]),
		"credential:" + pyStr(entry["credential_status"]),
		"scope:" + pyStr(entry["suggested_scope"]),
		"instance:" + pyStr(entry["instance"]), // E2: identity evidence
		"authorization:" + pyStr(entry["office_authorization"]),
		"ops:" + strings.Join(ops, ","),
		// E5: per-capability maturity claims
		"caps:" + pyJSON(caps),
		"mailboxes:" + strings.Join(mailboxes, ","), // F4
		"teams:" + strings.Join(teams, ","),         // F6
		// G37-E2: the credential authority is part of the fact set — a changed
		// authority is a genuinely changed claim (re-authorization, never a
		// silent no-op reuse).
		"authority:" + pyStr(entry["credential_authority"]),
	}
	h := sha1.Sum([]byte(pyJSON(facts)))
	return hex.EncodeToString(h[:])[:10]
}

// pyJSON renders python json.dumps(bytes, separators default, ensure_ascii):
// '["a", {"k": "v"}]' with \uXXXX for anything outside 0x20..0x7e.
func pyJSON(v any) string {
	switch t := v.(type) {
	case string:
		return `"` + pyQuote(t) + `"`
	case nil:
		return "null"
	case bool:
		if t {
			return "true"
		}
		return "false"
	case int64:
		return fmt.Sprint(t)
	case int:
		return fmt.Sprint(t)
	case float64:
		return fmt.Sprint(t)
	case []any:
		parts := make([]string, 0, len(t))
		for _, e := range t {
			parts = append(parts, pyJSON(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case []string:
		parts := make([]string, 0, len(t))
		for _, e := range t {
			parts = append(parts, pyJSON(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		pairs := make([]string, 0, len(keys))
		for _, k := range keys {
			pairs = append(pairs, `"`+pyQuote(k)+`": `+pyJSON(t[k]))
		}
		return "{" + strings.Join(pairs, ", ") + "}"
	default:
		return "null"
	}
}

// pyQuote escapes exactly like python json.dumps(ensure_ascii=True).
func pyQuote(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString("\\n")
		case '\r':
			b.WriteString("\\r")
		case '\t':
			b.WriteString("\\t")
		case '\b':
			b.WriteString("\\b")
		case '\f':
			b.WriteString("\\f")
		default:
			if r < 0x20 || r > 0x7e {
				if r > 0xffff { // astral planes: python emits surrogate pairs
					q := r - 0x10000
					hi := 0xd800 + (q >> 10)
					lo := 0xdc00 + (q & 0x3ff)
					fmt.Fprintf(&b, `\u%04x\u%04x`, hi, lo)
				} else {
					fmt.Fprintf(&b, `\u%04x`, r)
				}
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// DiscoverResources is discover_resources (D4): deterministic office-executed
// resource discovery, ONLY on an authorized bootstrap discover row. Probes
// harness manifests fresh, persists claims through the lifecycle, and
// completes the row as office-executed local work. Zero inference.
func DiscoverResources(db *orgstore.DB, adapters map[string]any, audit *orgstore.AuditStore,
	taskID, requestedBy string) map[string]any {
	tasks := orgstore.NewTaskStore(db)
	row, _ := tasks.Get(taskID)
	if row == nil || asStr(row["kind"]) != "g35.bootstrap" {
		return map[string]any{
			"discovered": false, "reason": "not a bootstrap row", "task_id": taskID}
	}
	payload := parseMap(row["payload"])
	if payload["step"] == nil || toFloat(payload["step"]) != float64(bootstrapDiscoverStep) {
		return map[string]any{
			"discovered": false,
			"reason":     "only the bootstrap discover step executes here",
			"task_id":    taskID,
		}
	}
	if asStr(row["status"]) != "authorized" {
		return map[string]any{
			"discovered": false,
			"reason": fmt.Sprintf("row is '%s', not 'authorized'; discovery respects"+
				" manual authorization and never auto-runs", asStr(row["status"])),
			"task_id": taskID,
		}
	}
	probed, probeErrors := negotiation.ProbeManifests(adapters)
	manifests := map[string]map[string]any{}
	for name, m := range probed {
		if m["probe_error"] == nil {
			manifests[name] = m
		}
	}
	store := negotiation.NewLifecycleStore(db)
	dimensionKeys := []string{"presence", "capability_support", "configuration",
		"authorization", "credential_availability"}
	// D9: two harnesses claiming the SAME provider is an ownership ambiguity.
	claims := map[string][]string{}
	for harnessName, manifest := range manifests {
		for _, raw := range asListAny(manifest["resources"]) {
			if entry, ok := raw.(map[string]any); ok {
				p := asStr(entry["provider"])
				claims[p] = append(claims[p], harnessName)
			}
		}
	}
	ambiguous := map[string]any{}
	for p, harnesses := range claims {
		if len(harnesses) > 1 {
			sort.Strings(harnesses)
			ambiguous[p] = harnesses
		}
	}
	discovered := []any{}
	names := make([]string, 0, len(manifests))
	for name := range manifests {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, harnessName := range names {
		manifest := manifests[harnessName]
		for _, raw := range asListAny(manifest["resources"]) {
			entry, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			providerID := fmt.Sprintf("g35d.%s.%s", harnessName, asStr(entry["provider"]))
			dims := map[string]any{
				"presence":                true,  // harness-reported claim, not office-verified
				"capability_support":      false, // operations unknown until reported
				"configuration":           true,  // connected = configured claim
				"authorization":           false, // organizational authorization required
				"credential_availability": false, // unknown until harness reports it
				"checked_at":              orgstore.Now(),
				// D5: durable correlation — the authorized row that produced it
				"evidence_ref":               fmt.Sprintf("task:%s", taskID),
				"suggested_scope_proposal":   asStr(entry["suggested_scope"]), // D8: proposal only
				"instance_claimed":           entry["instance"],
				"office_authorization":       entry["office_authorization"],
				"credential_status_reported": entry["credential_status"],
				"operations_reported":        entry["operations"],
				// E5: per-capability maturity claims (independent states)
				"capabilities_reported": sortedAnyMap(entry["capabilities"]),
				// F4/F6: harness-reported identity labels (no addresses, no auth)
				"mailboxes_reported": entry["mailboxes"],
				"teams_reported":     entry["teams"],
				// G37-E2: credential-authority label only; none = unclaimed
				"credential_authority": authorityClaimed(entry),
			}
			_, _ = store.Create(providerID, "company", nil)
			prev, _ := store.Get(providerID)
			prevAuthority := any(nil)
			if prev != nil {
				prevAuthority = cloneAny(prev["dimensions"])["credential_authority"]
			}
			newAuthority := dims["credential_authority"]
			pa, paOK := prevAuthority.(string)
			na, naOK := newAuthority.(string)
			if paOK && pa != "" && naOK && na != "" && pa != na {
				// G37-E1: a changed authority INVALIDATES execution eligibility
				// until the CHO reauthorizes — lifecycle to "unavailable"
				// (legally reachable from every state), never silent substitution.
				dims["authority_changed"] = true
				dims["authority_changed_from"] = prevAuthority
				dims["authorization"] = false
			} else if paOK && pa != "" && naOK && na != "" && pa == na {
				// same authority re-asserted: the stale flag clears explicitly
				dims["authority_changed"] = false
			}
			_ = dimensionKeys
			digest := FactsDigest(entry)
			state := negotiation.DeriveLifecycle(factDims(dims, dimensionKeys))
			if b, ok := dims["authority_changed"].(bool); ok && b && state != "unavailable" {
				state = "unavailable" // legality-guarded override
			}
			dims["facts_hash"] = digest
			prevHash := ""
			prevFlag := any(nil)
			if prev != nil {
				pd := cloneAny(prev["dimensions"])
				prevHash = asStr(pd["facts_hash"])
				prevFlag = pd["authority_changed"]
			}
			unchanged := prev != nil && prevHash == digest
			staleFlag := unchanged && (prevFlag == true) && (dims["authority_changed"] == false)
			if !unchanged || staleFlag {
				_, _ = store.Transition(providerID, state, dims, nil)
			}
			discovered = append(discovered, map[string]any{
				"provider_id": providerID, "resource": entry["provider"],
				"harness": harnessName, "state": state, "unchanged": unchanged,
			})
		}
	}
	harnessSummary := map[string]any{}
	for name, manifest := range manifests {
		harnessSummary[name] = map[string]any{
			"discovery_status": manifest["discovery_status"],
			"resource_count":   len(asListAny(manifest["resources"])),
		}
	}
	ids := []any{}
	for _, d := range discovered {
		ids = append(ids, d.(map[string]any)["provider_id"])
	}
	probeErrorsJSON := map[string]any{}
	for k, v := range probeErrors {
		probeErrorsJSON[k] = v
	}
	result := map[string]any{
		"task_id": taskID, "discovered": true, "office_executed": true,
		"resources":           discovered,
		"ambiguous_ownership": ambiguous,
		"harnesses":           harnessSummary,
		"probe_errors":        probeErrorsJSON,
		"note": "deterministic office-side discovery; no conversation content read," +
			" no teams/channels created, no credential values",
	}
	// office-executed local work through the standard organizational walk
	_, _ = tasks.Transition(taskID, "dispatched")
	_, _ = tasks.Transition(taskID, "running")
	_, _ = tasks.Attach(taskID, map[string]any{
		"discovery": map[string]any{
			"resources": ids, "harnesses": harnessSummary,
			"probe_errors": probeErrorsJSON, "office_executed": true,
			"checked_at": orgstore.Now(), "requested_by": requestedBy,
		},
	}, "")
	_, _ = tasks.Transition(taskID, "completed")
	capexec.TaskAudit(audit, taskID, marshalJSONC(map[string]any{
		"discovered": ids, "outcome": "discovered"}), "info")
	result["gaps"] = DependencyScan(db, audit)["gaps"]
	result["decisions"] = DecisionScan(db, audit)["decisions"]
	return result
}

func authorityClaimed(entry map[string]any) any {
	if s, ok := entry["credential_authority"].(string); ok {
		return s
	}
	return nil
}

// factDims slices the derivation's dimension keys (python dict comprehension).
func factDims(dims map[string]any, keys []string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		out[k] = dims[k]
	}
	return out
}

func toFloat(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int64:
		return float64(t)
	default:
		return -1
	}
}

func sortedAnyMap(raw any) map[string]any {
	in, ok := raw.(map[string]any)
	if !ok {
		return map[string]any{}
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := map[string]any{}
	for _, k := range keys {
		out[k] = in[k]
	}
	return out
}

func asListAny(v any) []any {
	l, _ := v.([]any)
	return l
}

// cloneAny copies a map received as any.
func cloneAny(raw any) map[string]any {
	out := map[string]any{}
	if m, ok := raw.(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}
