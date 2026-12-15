package negotiation

// GO-9 R5 (docs/GO-9.md): v1 negotiation.py route_projection (687-796) — E3
// deterministic capability route over current facts, re-walking the negotiate
// gates WITHOUT persisting lifecycle rows. One accountable owner per task
// (the standing Owners policy); fallback candidates listed and never used
// without a separate owner decision; a recorded CHO decision is reused while
// valid (E4). Zero inference: nothing opens a model client.

import (
	"sort"
)

// RouteProjection is route_projection. harnessAdapters maps adapter-name →
// adapter (only manifest probing is needed here); presentEnv is the set of
// credential-key NAMES present in the environment; decisionRef resolves the
// recorded capability approval for (capability, scope) — reuse, never
// re-request. resourceRecords are the owner provider records (deterministic
// pick, owner-hosted first). repeat-safe.
func RouteProjection(requirement map[string]any, harnessAdapters map[string]any,
	presentEnv map[string]bool,
	decisionRef func(capability, scope string) string,
	resourceRecords []map[string]any) map[string]any {

	capability := asStrI(requirement["required_capability"])
	provider := asStrI(requirement["provider"])
	scope := asStrI(requirement["scope"])
	owner, hasOwner := Owners[capability]

	manifests, _ := ProbeManifests(harnessAdapters)

	// fallback CANDIDATES: other reachable harness manifests advertising the
	// capability. Sorted, deterministic, informational — no owner is invented.
	operations := func(m map[string]any) map[string]bool {
		ops := map[string]bool{}
		caps, _ := m["supported_capabilities"].([]any)
		for _, c := range caps {
			row, _ := c.(map[string]any)
			if row != nil && asStrI(row["operation"]) != "" {
				ops[asStrI(row["operation"])] = true
			}
		}
		return ops
	}
	candidates := []string{}
	names := make([]string, 0, len(manifests))
	for name := range manifests {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if hasOwner && name == owner {
			continue
		}
		if operations(manifests[name])[capability] && truthy(manifests[name]["current_availability"]) {
			candidates = append(candidates, name)
		}
	}

	// resource-side evidence for the family (deterministic pick, owner first)
	sortedRecords := append([]map[string]any(nil), resourceRecords...)
	sort.Slice(sortedRecords, func(i, j int) bool {
		return asStrI(sortedRecords[i]["provider_id"]) < asStrI(sortedRecords[j]["provider_id"])
	})
	sameFamily := []map[string]any{}
	for _, r := range sortedRecords {
		pid := asStrI(r["provider_id"])
		if provider != "" && projectionLastSegment(pid) == provider {
			sameFamily = append(sameFamily, r)
		}
	}
	var resource map[string]any
	for _, rec := range sameFamily {
		if hasOwner && projectionOwnerHosted(asStrI(rec["provider_id"]), owner) {
			resource = rec
			break
		}
	}
	if resource == nil && len(sameFamily) > 0 {
		resource = sameFamily[0]
	}

	ownerManifest := mapsNil()
	if owner != "" {
		manifest, _ := manifests[owner]
		ownerManifest = manifest
	}
	manifestSupport := !hasOwner ||
		(ownerManifest != nil && operations(ownerManifest)[capability])

	refs, _ := requirement["authorized_credential_refs"].([]any)
	needsCreds := false
	if provider != "" {
		needsCreds = projectionCatalogNeeds(provider)
	} else {
		needsCreds = len(refs) > 0
	}
	credentialReady := !needsCreds
	if needsCreds {
		credentialReady = true
		for _, r := range refs {
			if !presentEnv[asStrI(r)] {
				credentialReady = false
				break
			}
		}
	}

	dims := mapsNil()
	if resource != nil {
		if d, ok := resource["dimensions"].(map[string]any); ok {
			dims = d
		}
	}
	decision := map[string]any{}
	if NoApprovalRequired[capability] {
		decision = map[string]any{
			"authorized": true, "decision_ref": "policy:no-approval-required"}
	} else {
		ref := decisionRef(capability, scope)
		decision = map[string]any{
			"authorized": ref != "", "decision_ref": ref,
			"decision_reused": ref != "",
		}
	}
	result := Negotiate(requirement, manifests, presentEnv,
		func(c, s string) bool {
			return NoApprovalRequired[c] || decisionRef(c, s) != ""
		})

	var cho map[string]any
	switch {
	case len(sameFamily) > 1:
		ids := []string{}
		for _, r := range sameFamily {
			ids = append(ids, asStrI(r["provider_id"]))
		}
		sort.Strings(ids)
		cho = map[string]any{
			"reason":     "ambiguous resource ownership across harnesses",
			"candidates": ids,
		}
	case asStrI(result["result"]) == "authorization_required" && decision["authorized"] != true:
		cho = map[string]any{
			"reason":   "no approved grant for this scope",
			"decision": "grant " + capability + " for " + scope,
		}
	case asStrI(result["result"]) == "unknown":
		// unknown stays unknown — the CHO surface names the missing POLICY,
		// inventing neither an owner nor a capability
		cho = map[string]any{
			"reason":   "capability/provider unknown to the organization",
			"decision": "confirm policy for " + capability,
		}
	}

	resourceSupport := any(nil)
	if resource != nil {
		reported, _ := dims["operations_reported"].([]any)
		support := false
		for _, op := range reported {
			if asStrI(op) == capability {
				support = true
				break
			}
		}
		resourceSupport = support
	}
	verificationFreshness := "no_record"
	availability := any(nil)
	if resource != nil {
		verificationFreshness = asStrI(resource["state"])
	}
	if ownerManifest != nil {
		availability = ownerManifest["current_availability"]
	}
	missing := result["missing_requirements"]
	if missing == nil {
		missing = []any{}
	}
	return map[string]any{
		"requirement":          requirement,
		"result":               asStrI(result["result"]),
		"missing_requirements": missing,
		"owner":                owner, // execution authority; employee binding at dispatch
		"candidates":           candidates,
		"basis": map[string]any{
			"resource":  projectionResourceRef(resource, provider),
			"instance":  dims["instance_claimed"],
			"operation": capability, "scope": scope,
			"capability_support": map[string]any{
				"manifest": manifestSupport, "resource_record": resourceSupport,
			},
			"authorization":          decision,
			"credential_ready":       credentialReady,
			"verification_freshness": verificationFreshness,
			"availability":           availability,
			"resource_budgets":       nil, // no budget policy exists yet; add when it does
			"evidence_ref":           dims["evidence_ref"],
		},
		"cho_decision_required": cho,
		"note":                  "derived at request time from durable facts; repeat-safe",
	}
}

func projectionLastSegment(providerID string) string {
	for i := len(providerID) - 1; i >= 0; i-- {
		if providerID[i] == '.' {
			return providerID[i+1:]
		}
	}
	return providerID
}

// projectionOwnerHosted matches v1's `rec["provider_id"].startswith(f"g35d.{owner}.")`.
func projectionOwnerHosted(providerID, owner string) bool {
	return len(owner) > 0 && len(providerID) > 5+len(owner) &&
		providerID[:6+len(owner)] == "g35d."+owner+"."
}

// projectionCatalogNeeds is needs_creds: bool(catalog.entry(provider)) in v1
// (entry presence = the capability needs credentials).
func projectionCatalogNeeds(provider string) bool { return Entry(provider) != nil }

func mapsNil() map[string]any { return map[string]any{} }

// projectionResourceRef is `(resource or {}).get("provider_id") or provider or None`.
func projectionResourceRef(resource map[string]any, provider string) any {
	if resource != nil {
		if id := asStrI(resource["provider_id"]); id != "" {
			return id
		}
	}
	if provider != "" {
		return provider
	}
	return nil
}
