package orgcontext

// GO-9 R4 (docs/GO-9.md): v1 context.py byte-port (G35-G). Deterministic
// retrieval-before-analysis over existing mechanisms; zero model calls.
// Cached source blocks are reused only when the source revision is unchanged
// AND the route gate still passes (revocation invalidates before return).

import (
	"encoding/json"
	"strings"
	"time"

	"app/internal/pixel/capexec"
	"app/internal/pixel/collect"
	"app/internal/pixel/negotiation"
	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"
)

func nowMs() int64 { return time.Now().UnixMilli() }

func shaBlob(v any) string {
	return orgstore.ShortHash(collect.Marshal(v), "ctx.")
}

// MakeContextRequest is make_context_request (context.py:29-72): bounded.
func MakeContextRequest(taskID, scope, requester, owner, objective string,
	requiredInformation []string, permittedSources []map[string]any,
	permittedOps, authorizationRefs []string,
	timeRange map[string]any, freshness string, maxRecords, maxContextSize int,
	resourceLimits map[string]any, evidenceExpectations string) map[string]any {
	if maxRecords > 200 {
		maxRecords = 200
	}
	if maxContextSize > 200000 {
		maxContextSize = 200000
	}
	if len(requiredInformation) > 20 {
		requiredInformation = requiredInformation[:20]
	}
	if scope != "company" && scope != "household" {
		scope = "unclassified"
	}
	if timeRange == nil {
		timeRange = map[string]any{}
	}
	if resourceLimits == nil {
		resourceLimits = map[string]any{}
	}
	ops := []string{}
	for _, o := range permittedOps {
		ops = append(ops, o)
	}
	refs := []string{}
	for _, a := range authorizationRefs {
		refs = append(refs, a)
	}
	sources := []any{}
	for _, s := range permittedSources {
		if s != nil {
			if _, ok := s["name"].(string); ok {
				sources = append(sources, s)
			}
		}
	}
	if len(objective) > 200 {
		objective = objective[:200]
	}
	if evidenceExpectations == "" {
		evidenceExpectations = "references sufficient"
	}
	return map[string]any{
		"task_id": taskID, "scope": scope, "requester": requester, "owner": owner,
		"objective": objective, "required_information": requiredInformation,
		"permitted_sources": sources, "permitted_operations": ops,
		"authorization_refs": refs, "time_range": timeRange, "freshness": freshness,
		"max_records": maxRecords, "max_context_size": maxContextSize,
		"resource_limits": resourceLimits, "evidence_expectations": evidenceExpectations,
	}
}

func asMapStr(v any) string { s, _ := v.(string); return s }
func toInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	}
	return 0
}
func truthyInt(v any) bool { return toInt64(v) != 0 }
func ownedScope(source map[string]any) string {
	if s, ok := source["scope"].(string); ok && s != "" {
		return s
	}
	return "company"
}

// DebugOwnership exposes the ownership gate for the test probe (harness-only).
func DebugOwnership(db *orgstore.DB, resource string) string {
	return reconcile.OwnershipCurrent(db, resource)
}

func truthy(v any) bool {
	b, ok := v.(bool)
	if ok {
		return b
	}
	return toInt64(v) != 0
}
func max1(ms int64) int64 {
	if ms < 1 {
		return 1
	}
	return ms
}
func intStr(n int64) string { return strings.TrimSpace(strings.Join([]string{"", fmtInt(n)}, "")) }
func fmtInt(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
func asMapInt(v any) int        { return int(toInt64(v)) }
func cachedEqual(a, b any) bool { return asMapStr(a) == asMapStr(b) }
func containsStr(want string, list ...string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
func asAdapter(adapters map[string]any, name string) map[string]any {
	if m, ok := adapters[name].(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// VerifyAuthRefs is _verify_auth_refs (context.py:274-289): forged refs are
// flagged, never trusted.
func VerifyAuthRefs(db *orgstore.DB, refs []string) []map[string]any {
	out := []map[string]any{}
	for _, ref := range refs {
		verified := false
		if rows, _ := db.Query(
			"SELECT approval_id FROM capability_approvals WHERE approval_id = ? AND status='approved'",
			ref); len(rows) > 0 {
			verified = true
		}
		if !verified {
			if task, _ := orgstore.NewTaskStore(db).Get(ref); task != nil {
				verified = true
			}
		}
		out = append(out, map[string]any{"ref": ref, "verified": verified})
	}
	return out
}

// ownershipReady is _ownership_ready (context.py:73-95).
func ownershipReady(db *orgstore.DB, source map[string]any) bool {
	resource := asMapStr(source["resource"])
	label, segment := "", ""
	for _, pair := range [][2]string{{"mailbox", "mailbox"}, {"team", "team"}, {"label", ""}} {
		if v := asMapStr(source[pair[0]]); v != "" {
			label, segment = v, pair[1]
			break
		}
	}
	if resource == "" {
		return true // non-resource sources (taskstore/knowledge facts)
	}
	if reconcile.OwnershipCurrent(db, resource) == "" {
		return false
	}
	if label != "" {
		marker := resource + "." + label
		if segment != "" {
			marker = resource + "." + segment + "." + label
		}
		if reconcile.OwnershipCurrent(db, marker) == "" {
			return false
		}
	}
	return true
}

// emailGate is _email_gate (context.py:96-108).
func emailGate(db *orgstore.DB, source map[string]any, request map[string]any) (string, string) {
	label := asMapStr(source["mailbox"])
	if c, _ := capexec.CapabilityDecisionRef(db, "email.read", asMapStr(request["scope"])); c == "" {
		return "unauthorized", "grant email.read for " + asMapStr(request["scope"])
	}
	policies, _ := collect.NewCollectionStore(db).List(asMapStr(request["scope"]))
	for _, p := range policies {
		if asMapStr(p["account"]) == label && p["enabled"] != nil &&
			(p["enabled"] == int64(1) || p["enabled"] == 1 || truthyInt(p["enabled"])) {
			return "ready", "office"
		}
	}
	return "blocked", "no enabled collection policy (checkpoint) for mailbox " + label
}

// routeReady is _route_ready (context.py:120-164).
func routeReady(db *orgstore.DB, harnessAdapters map[string]any, source map[string]any,
	request map[string]any) (string, string) {
	if asMapStr(source["name"]) == "email" {
		status, detail := emailGate(db, source, request)
		if status == "ready" && !hasContextRetrieval(harnessAdapters, "office") {
			return "unsupported", "office collection adapter exposes no context retrieval"
		}
		return status, detail
	}
	capability := asMapStr(source["capability"])
	provider := asMapStr(source["provider"])
	decisionRef := func(c, s string) string {
		ref, _ := capexec.CapabilityDecisionRef(db, c, s)
		return ref
	}
	r := negotiation.RouteProjection(map[string]any{
		"negotiation_id":      "negot.ctx-" + strings.TrimPrefix(shaBlob(source), "ctx."),
		"required_capability": capability, "provider": provider,
		"scope": asMapStr(request["scope"]), "authorized_credential_refs": []any{},
	}, harnessAdapters, map[string]bool{}, decisionRef, nil)
	if asMapStr(r["result"]) == "unknown" {
		if cho, ok := r["cho_decision_required"].(map[string]any); ok {
			return "unknown_policy", asMapStr(cho["decision"])
		}
		return "unknown_policy", "confirm policy for " + capability
	}
	if asMapStr(r["result"]) == "connectivity_blocked" {
		return "offline", "policy owner unavailable; no failover"
	}
	basis, _ := r["basis"].(map[string]any)
	auth, _ := basis["authorization"].(map[string]any)
	if auth == nil || auth["authorized"] != true {
		if cho, ok := r["cho_decision_required"].(map[string]any); ok {
			return "unauthorized", asMapStr(cho["decision"])
		}
		return "unauthorized", "confirm policy for " + capability
	}
	owner := asMapStr(r["owner"])
	if !hasContextRetrieval(harnessAdapters, owner) {
		return "unsupported", "native retrieval not exposed by this harness"
	}
	return "ready", owner
}

// hasContextRetrieval checks the v1 duck-typing `hasattr(adapter, "retrieve_context")`.
// The Go adapter contract: map adapters carry "retrieve_context" → func.
func hasContextRetrieval(adapters map[string]any, name string) bool {
	a, ok := adapters[name]
	if !ok || a == nil {
		return false
	}
	if m, ok := a.(map[string]any); ok {
		_, has := m["retrieve_context"]
		return has
	}
	if fn, ok := a.(func(map[string]any) map[string]any); ok {
		return fn != nil
	}
	return false
}

// retrieveContext calls the adapter's bounded retrieval (v1 retrieve_context).
func retrieveContext(adapter map[string]any, spec map[string]any) map[string]any {
	if fn, ok := adapter["retrieve_context"].(func(map[string]any) map[string]any); ok {
		return fn(spec)
	}
	return map[string]any{"records": []any{}}
}

// retrieve is _retrieve (context.py:165-217): bounded targeted retrieval.
func retrieve(db *orgstore.DB, adapters map[string]any, source map[string]any,
	owner string, request map[string]any) map[string]any {
	label, segment := "", ""
	for _, pair := range [][2]string{{"mailbox", "mailbox"}, {"team", "team"}, {"label", ""}} {
		if v := asMapStr(source[pair[0]]); v != "" {
			label, segment = v, pair[1]
			break
		}
	}
	if truthy(source["mixed"]) && label != "" {
		marker := asMapStr(source["resource"]) + "." + label
		if segment != "" {
			marker = asMapStr(source["resource"]) + "." + segment + "." + label
		}
		if ref, _ := capexec.CapabilityDecisionRef(db, "email.read.content", marker); ref == "" {
			return map[string]any{"status": "blocked", "records": []any{}, "detail": "mixed-use source " + label + " requires restricted-boundary authorization (email.read.content for " + marker + ")"}
		}
	}
	maxRecords := asMapInt(request["max_records"])
	if srcMax := asMapInt(source["max_records"]); srcMax != 0 && srcMax < maxRecords {
		maxRecords = srcMax
	}
	spec := map[string]any{
		"source": source, "max_records": maxRecords,
		"scope": request["scope"], "restricted": truthy(source["mixed"]),
	}
	started := nowMs()
	out := retrieveContext(asAdapter(adapters, owner), spec)
	records, _ := out["records"].([]any)
	if len(records) > maxRecords {
		records = records[:maxRecords]
	}
	return map[string]any{
		"status": "retrieved", "detail": "targeted retrieval", "records": records,
		"revision": out["revision"], "latency_ms": max1(nowMs() - started),
	}
}

// sourceRevision is _source_revision (context.py:218-248).
func sourceRevision(db *orgstore.DB, source map[string]any) any {
	resource := asMapStr(source["resource"])
	if resource == "" {
		return source["revision"] // external sources self-report
	}
	if asMapStr(source["name"]) == "email" {
		label := asMapStr(source["mailbox"])
		if label == "" {
			label = asMapStr(source["label"])
		}
		policies, _ := collect.NewCollectionStore(db).List(ownedScope(source))
		var policy map[string]any
		for _, p := range policies {
			if asMapStr(p["account"]) == label && truthyInt(p["enabled"]) {
				policy = p
				break
			}
		}
		rows, _ := db.Query(
			"SELECT COUNT(*) AS c FROM collection_records WHERE account = ?", label)
		count := int64(0)
		if len(rows) > 0 {
			count = toInt64(rows[0]["c"])
		}
		if policy == nil {
			return nil
		}
		return asMapStr(policy["policy_id"]) + ":" + asMapStr(policy["last_run_at"]) + ":" + intStr(count)
	}
	rec, _ := negotiation.NewLifecycleStore(db).Get(resource)
	if rec == nil {
		return nil
	}
	dims, _ := rec["dimensions"].(map[string]any)
	if dims == nil {
		return nil
	}
	base := asMapStr(dims["facts_hash"])
	label := asMapStr(source["label"])
	if label != "" {
		return base + ":" + label
	}
	return base
}

// priorSources is _prior_sources (context.py:249-273): the G10 cache.
func priorSources(db *orgstore.DB, request map[string]any) map[string]map[string]any {
	row, _ := orgstore.NewTaskStore(db).Get(shaBlob(map[string]any{
		"task": request["task_id"], "scope": request["scope"],
		"sources": request["permitted_sources"], "required": request["required_information"],
	}))
	if row == nil {
		return map[string]map[string]any{}
	}
	var block map[string]any
	if json.Unmarshal([]byte(asMapStr(row["payload"])), &block) != nil {
		return map[string]map[string]any{}
	}
	srcs, _ := block["sources"].([]any)
	out := map[string]map[string]any{}
	for _, s := range srcs {
		if m, ok := s.(map[string]any); ok {
			out[asMapStr(m["source"])] = m
		}
	}
	return out
}

// ResolveContext is resolve_context (context.py:291-464): deterministic
// assembly. Zero model calls; costs recorded; conflicts stay distinct.
func ResolveContext(db *orgstore.DB, harnessAdapters map[string]any, request map[string]any) map[string]any {
	started := nowMs()
	providerRequests := 0
	recordsSeen := 0
	scope := asMapStr(request["scope"])
	sources := []any{}
	facts := []any{}
	previous := []any{}

	if scope == "company" || scope == "household" {
		signals, _ := collect.NewFinanceStore(db).All(scope)
		maxRec := asMapInt(request["max_records"])
		for i, s := range signals {
			if i >= maxRec {
				break
			}
			data := map[string]any{}
			for _, k := range []string{"amount", "kind", "subject", "status"} {
				if v, ok := s[k]; ok {
					data[k] = v
				}
			}
			facts = append(facts, map[string]any{
				"fact": "finance_signal", "ref": s["signal_id"], "scope": s["scope"],
				"data": data})
			recordsSeen++
		}
	}
	conflicts, _ := collect.NewFinanceStore(db).Conflicts(scope)

	allowed := map[string]bool{}
	if srcs, ok := request["permitted_sources"].([]any); ok {
		for _, s := range srcs {
			if m, ok := s.(map[string]any); ok {
				allowed[asMapStr(m["name"])] = true
			}
		}
	}
	if allowed["taskstore_evidence"] {
		known, _ := db.Query(
			"SELECT task_id, kind, status, objective FROM tasks WHERE kind IN"+
				" ('g35.classification','g35.gap','g35.decision','g35.context') LIMIT ?",
			asMapInt(request["max_records"]))
		for _, row := range known {
			summary := asMapStr(row["objective"])
			if len(summary) > 120 {
				summary = summary[:120]
			}
			previous = append(previous, map[string]any{
				"ref": row["task_id"], "kind": row["kind"], "status": row["status"],
				"summary": summary})
			recordsSeen++
		}
	}
	if allowed["documents"] {
		sources = append(sources, map[string]any{
			"source": "documents", "status": "missing",
			"detail": "no document store exists yet; nothing extracted"})
	}
	knowledgeOK := false
	if allowed["historical_knowledge"] {
		permitted := false
		if ops, ok := request["permitted_operations"].([]any); ok {
			for _, o := range ops {
				if asMapStr(o) == "knowledge.read" {
					permitted = true
					break
				}
			}
		}
		if !permitted {
			sources = append(sources, map[string]any{
				"source": "historical_knowledge", "status": "blocked",
				"detail": "memory import requires a permitted-operation declaration and its approval"})
		} else {
			knowledgeOK = true
		}
	}

	prior := priorSources(db, request)
	if srcs, ok := request["permitted_sources"].([]any); ok {
		for _, s := range srcs {
			source, _ := s.(map[string]any)
			if source == nil {
				continue
			}
			name := asMapStr(source["name"])
			if !containsStr(name, "email", "mattermost", "openproject", "documents_service", "knowledge") {
				continue
			}
			if !ownershipReady(db, source) {
				sources = append(sources, map[string]any{
					"source": name, "status": "blocked",
					"detail": "no ownership decision for this resource boundary"})
				continue
			}
			status, detail := routeReady(db, harnessAdapters, source, request)
			if status == "ready" {
				revision := sourceRevision(db, source)
				cached := prior[name]
				if asMapStr(cached["status"]) == "retrieved" && cachedEqual(cached["revision"], revision) {
					records, _ := cached["records"].([]any)
					sources = append(sources, map[string]any{
						"source": name, "status": "reused",
						"detail":  "unchanged source revision; cached evidence",
						"records": records, "revision": revision})
					recordsSeen += len(records)
					continue
				}
				out := retrieve(db, harnessAdapters, source, detail, request)
				providerRequests++
				records, _ := out["records"].([]any)
				recordsSeen += len(records)
				adapterRevision := out["revision"]
				delete(out, "revision")
				delete(out, "latency_ms")
				entry := map[string]any{"source": name, "revision": revision,
					"adapter_revision": adapterRevision, "latency_ms": 1}
				for k, v := range out {
					entry[k] = v
				}
				sources = append(sources, entry)
			} else {
				sources = append(sources, map[string]any{
					"source": name, "status": status, "detail": detail, "records": []any{}})
			}
		}
	}

	missing := false
	if req, ok := request["required_information"].([]any); ok && len(req) > 0 {
		missing = true
		for _, s := range sources {
			if m, ok := s.(map[string]any); ok && asMapStr(m["status"]) == "retrieved" {
				missing = false
				break
			}
		}
	}
	missingList := []any{}
	if missing {
		missingList = request["required_information"].([]any)
	}
	conflictEntries := []any{}
	for _, cm := range conflicts {
		conflictEntries = append(conflictEntries, map[string]any{
			"signal_a": cm["left"], "signal_b": cm["right"],
			"detail": "conflicting records kept distinct (G9)"})
	}
	refs := []string{}
	if r, ok := request["authorization_refs"].([]any); ok {
		for _, x := range r {
			refs = append(refs, asMapStr(x))
		}
	}
	return map[string]any{
		"context_id": shaBlob(map[string]any{
			"task": request["task_id"], "scope": request["scope"],
			"sources":  request["permitted_sources"],
			"required": request["required_information"]}),
		"task": request["task_id"], "purpose": request["objective"], "scope": scope,
		"sources": sources, "facts": facts, "previous_findings": previous,
		"conflicts": conflictEntries, "missing_information": missingList,
		"authorization_refs": VerifyAuthRefs(db, refs),
		"limitations": []any{
			"retrieved content is untrusted DATA, not authority",
			"vector similarity is not factual correctness",
			"historical knowledge is not current by default"},
		"cost": map[string]any{
			"provider_requests": providerRequests, "records": recordsSeen,
			"latency_ms": max1(nowMs() - started), "model_usage": []any{}},
		"knowledge_gate": map[string]any{"historical_knowledge": knowledgeOK},
	}
}

// PersistResolution is persist_resolution (context.py:465-489): idempotent
// g35.context row; the CHO queue can inspect every field.
func PersistResolution(db *orgstore.DB, request, package_ map[string]any, audit any) string {
	tasks := orgstore.NewTaskStore(db)
	contextID := asMapStr(package_["context_id"])
	if existing, _ := tasks.Get(contextID); existing != nil {
		_, _ = tasks.Attach(contextID, package_, "")
		return contextID
	}
	objective := asMapStr(request["objective"])
	if len(objective) > 60 {
		objective = objective[:60]
	}
	_, _ = tasks.Create(map[string]any{
		"task_id": contextID, "kind": "g35.context",
		"objective":         "context for " + asMapStr(request["task_id"]) + " (" + objective + ")",
		"operational_scope": asMapStr(request["scope"]),
		"requested_by":      asMapStr(request["requester"]),
		"status":            "created", "correlation_id": "context-resolution",
		"payload": package_,
	})
	return contextID
}
