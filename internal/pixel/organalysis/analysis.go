package organalysis

// GO-9 R3 (docs/GO-9.md): v1 analysis.py byte-port (G35-H). Findings are
// TaskStore rows (kind g35.finding) keyed by stable analysis identity
// (purpose + scope + source identities + their revisions + policy + contract
// "h1") — never the environment fingerprint. Identical evidence reuses;
// a changed source revision invalidates ONLY findings that recorded it.
// Semantic residuals become bounded work packages; they never run a model.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"app/internal/pixel/collect"
	"app/internal/pixel/negotiation"
	"app/internal/pixel/orgcontext"
	"app/internal/pixel/orgstore"
)

// ContractVersion is CONTRACT_VERSION (analysis.py:20).
const ContractVersion = "h1"

// SourceRevision is _source_revision (analysis.py:27-49): PRE-CALL source
// revision keyed by provider facts_hash, caller-declared "@rev", or a label
// suffixed "<provider|label>" identity.
func SourceRevision(db *orgstore.DB, key string) string {
	if containsRune(key, '|') {
		provider, label := splitFirst(key, "|")
		rec, _ := negotiation.NewLifecycleStore(db).Get(provider)
		if rec == nil {
			return "missing"
		}
		dims, _ := rec["dimensions"].(map[string]any)
		if dims == nil {
			return "missing"
		}
		return asStrA(dims["facts_hash"]) + ":" + label
	}
	if containsRune(key, '@') {
		// identity@rev — caller-declared CONTENT revision (H0)
		_, rev := splitFirst(key, "@")
		return rev
	}
	rec, _ := negotiation.NewLifecycleStore(db).Get(key)
	if rec != nil {
		dims, _ := rec["dimensions"].(map[string]any)
		if dims != nil {
			return asStrA(dims["facts_hash"])
		}
	}
	return "external"
}

// AnalysisID is analysis_id (analysis.py:50-70): short_hash "find." over the
// python-dumps identity blob (sorted keys via collect.Marshal).
func AnalysisID(db *orgstore.DB, purpose, scope string, sources []string, policyVersion string) string {
	sorted := append([]string(nil), sources...)
	sort.Strings(sorted)
	revs := map[string]any{}
	for _, k := range sorted {
		revs[k] = SourceRevision(db, k)
	}
	if policyVersion == "" {
		policyVersion = "v0"
	}
	blob := collect.Marshal(map[string]any{
		"purpose": purpose, "scope": scope, "sources": revs,
		"policy": policyVersion, "contract": ContractVersion,
	})
	return orgstore.ShortHash(blob, "find.")
}

// RecordFinding is record_finding (analysis.py:71-117). Authorization is the
// CALLER's gate — a finding stores provenance, it grants nothing.
func RecordFinding(db *orgstore.DB, purpose, scope string, sources []string,
	kind string, payload map[string]any, policyVersion string) map[string]any {
	fid := AnalysisID(db, purpose, scope, sources, policyVersion)
	if policyVersion == "" {
		policyVersion = "v0"
	}
	tasks := orgstore.NewTaskStore(db)
	sorted := append([]string(nil), sources...)
	sort.Strings(sorted)
	revs := map[string]any{}
	for _, k := range sorted {
		revs[k] = SourceRevision(db, k)
	}
	basis := "provider_record"
	for _, k := range sorted {
		if containsRune(k, '@') {
			basis = "caller_declared"
			break
		}
	}
	srcs := []any{}
	for k, v := range revs {
		srcs = append(srcs, map[string]any{
			"key": k, "revision": v, "revision_basis": basis})
	}
	block := map[string]any{
		"analysis_id": fid, "purpose": purpose, "kind": kind,
		"payload": payload, "sources": srcs,
		"policy_version": policyVersion, "contract": ContractVersion, "stale": false,
	}
	if existing, _ := tasks.Get(fid); existing == nil {
		if _, err := tasks.Create(map[string]any{
			"task_id": fid, "kind": "g35.finding",
			"objective":         kind + " for " + purpose,
			"operational_scope": scope, "requested_by": "system.analysis",
			"status": "created", "correlation_id": "analysis",
			"payload": map[string]any{"finding": block},
		}); err != nil {
			return nil
		}
		return map[string]any{"finding_id": fid, "reused": false}
	}
	return map[string]any{"finding_id": fid, "reused": true}
}

// ReuseFindings is reuse_findings (analysis.py:118-161): valid findings for
// the involved source set; a finding whose source revision changed becomes
// stale, NOT reused; the authorization revalidation callback stops reuse on
// revocation.
func ReuseFindings(db *orgstore.DB, sources []string,
	authorizationRef func(findingID string) bool) []map[string]any {
	keys := map[string]bool{}
	for _, s := range sources {
		keys[s] = true
	}
	rows, _ := db.Query("SELECT task_id, payload FROM tasks WHERE kind='g35.finding'")
	out := []map[string]any{}
	for _, row := range rows {
		var block map[string]any
		if json.Unmarshal([]byte(asStrA(row["payload"])), &block) != nil {
			continue
		}
		finding, ok := block["finding"].(map[string]any)
		if !ok {
			continue
		}
		srcs, _ := finding["sources"].([]any)
		involved := []string{}
		for _, s := range srcs {
			if m, ok := s.(map[string]any); ok {
				involved = append(involved, asStrA(m["key"]))
			}
		}
		overlap := false
		for _, k := range involved {
			if keys[k] {
				overlap = true
				break
			}
		}
		if !overlap {
			continue
		}
		current := map[string]any{}
		for _, s := range srcs {
			m, _ := s.(map[string]any)
			if m == nil {
				continue
			}
			key := asStrA(m["key"])
			if _, done := current[key]; !done {
				current[key] = SourceRevision(db, key)
			}
		}
		changed := false
		for _, s := range srcs {
			m, _ := s.(map[string]any)
			if m == nil {
				continue
			}
			key := asStrA(m["key"])
			if asStrA(m["revision"]) != asStrA(current[key]) {
				changed = true
				break
			}
		}
		authOK := true
		if authorizationRef != nil {
			authOK = authorizationRef(asStrA(row["task_id"]))
		}
		stale := truthyV(finding["stale"]) || changed || !authOK
		finding["stale"] = stale
		finding["reusable"] = !stale
		uncertainty := false
		for _, s := range srcs {
			if m, ok := s.(map[string]any); ok && asStrA(m["revision_basis"]) == "caller_declared" {
				uncertainty = true
				break
			}
		}
		item := map[string]any{}
		for k, v := range finding {
			item[k] = v
		}
		item["finding_id"] = asStrA(row["task_id"])
		item["sources_uncertainty"] = uncertainty
		out = append(out, item)
	}
	return out
}

// Invalidate is invalidate (analysis.py:162-184): mark findings that recorded
// source_key as obsolete; unaffected findings and history are untouched.
func Invalidate(db *orgstore.DB, sourceKey string) int {
	tasks := orgstore.NewTaskStore(db)
	rows, _ := db.Query("SELECT task_id, payload FROM tasks WHERE kind='g35.finding'")
	count := 0
	for _, row := range rows {
		var block map[string]any
		if json.Unmarshal([]byte(asStrA(row["payload"])), &block) != nil {
			continue
		}
		finding, ok := block["finding"].(map[string]any)
		if !ok {
			continue
		}
		srcs, _ := finding["sources"].([]any)
		involved := false
		for _, s := range srcs {
			if m, ok := s.(map[string]any); ok && asStrA(m["key"]) == sourceKey {
				involved = true
				break
			}
		}
		if !involved {
			continue
		}
		finding["stale"] = true
		finding["reusable"] = false
		_, _ = tasks.Attach(asStrA(row["task_id"]), map[string]any{"finding": finding}, "")
		count++
	}
	return count
}

// DailyReport is daily_report (analysis.py:185-234): assembled FROM existing
// findings with ZERO analysis; urgency by recorded due date; FinanceStore
// conflicts counted; analysis_repeated is false by construction.
func DailyReport(db *orgstore.DB, scope, today string) map[string]any {
	rows, _ := db.Query("SELECT task_id, payload FROM tasks WHERE kind='g35.finding'")
	items := []any{}
	stale := []any{}
	urgent := []any{}
	for _, row := range rows {
		var block map[string]any
		if json.Unmarshal([]byte(asStrA(row["payload"])), &block) != nil {
			continue
		}
		finding, ok := block["finding"].(map[string]any)
		if !ok {
			continue
		}
		_, isStale := finding["stale"]
		entry := map[string]any{
			"finding_id": asStrA(row["task_id"]),
			"kind":       finding["kind"],
			"purpose":    finding["purpose"],
			"stale":      isStale && truthyV(finding["stale"]),
		}
		if entry["stale"] == true {
			stale = append(stale, entry)
		} else {
			items = append(items, entry)
		}
		payloadBlock, _ := finding["payload"].(map[string]any)
		due := ""
		if payloadBlock != nil {
			due = asStrA(payloadBlock["due_date"])
		}
		if due != "" && today != "" && entry["stale"] != true && due <= today {
			urgent = append(urgent, map[string]any{
				"finding_id": asStrA(row["task_id"]), "due": due,
				"reason": "due at or before today (deterministic time projection)"})
		}
	}
	conflicts, _ := collect.NewFinanceStore(db).Conflicts(scope)
	n := 0
	if conflicts != nil {
		n = len(conflicts)
	}
	return map[string]any{
		"report_version": ContractVersion, "scope": scope,
		"generated_at": orgstore.Now(),
		"findings":     items, "stale_findings": stale, "urgent": urgent,
		"conflicts": n, "analysis_repeated": false, "model_usage": []any{},
	}
}

// ResidualWork is residual_work (analysis.py:235-279): a bounded package for
// semantic work that cannot be resolved deterministically — it neither runs a
// model nor creates verified facts (model authorization is G35-M's decision).
func ResidualWork(db *orgstore.DB, purpose, scope string, evidenceRefs []string,
	expectedOutput, validation string) map[string]any {
	rid := "resid." + digestHex(purpose + "|" + scope + "|" + dumpsList(evidenceRefs))[:12]
	body := map[string]any{
		"purpose": purpose, "scope": scope,
		"evidence":         orgcontext.VerifyAuthRefs(db, evidenceRefs),
		"expected_output":  expectedOutput,
		"validation":       validation,
		"model_authorized": false, // never implicit; G35-M budget policy needed
	}
	tasks := orgstore.NewTaskStore(db)
	if existing, _ := tasks.Get(rid); existing == nil {
		if _, err := tasks.Create(map[string]any{
			"task_id": rid, "kind": "g35.residual",
			"objective":         "semantic residual: " + purpose,
			"operational_scope": scope, "requested_by": "system.analysis",
			"status": "created", "correlation_id": "residual-work",
			"payload": map[string]any{"residual": body},
		}); err != nil {
			return nil
		}
		return map[string]any{"residual_id": rid, "created": true}
	}
	return map[string]any{"residual_id": rid, "created": false}
}

func asStrA(v any) string { s, _ := v.(string); return s }
func containsRune(s string, r rune) bool {
	for _, c := range s {
		if c == r {
			return true
		}
	}
	return false
}
func splitFirst(s, sep string) (string, string) {
	for i := 0; i < len(s); i++ {
		if string(s[i]) == sep {
			return s[:i], s[i+1:]
		}
	}
	return s, ""
}
func truthyV(v any) bool {
	b, ok := v.(bool)
	if ok {
		return b
	}
	return false
}

func digestHex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func sortedCopy(list []string) []string {
	out := append([]string(nil), list...)
	sort.Strings(out)
	return out
}

// dumpsList is json.dumps(sorted(evidence_refs)) — collect.Marshal already
// sorts map keys; lists keep order, so sort explicitly.
func dumpsList(list []string) string {
	return collect.Marshal(sortedCopy(list))
}
