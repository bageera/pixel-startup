package negotiation

// EOL-1A (docs/EOL-1.md): dynamically discovered mailbox identities — an
// ADDITIVE manifest facet. No golden'd surface consumes it: Negotiate reads
// supported_capabilities/current_availability/resources and DiscoverResources
// reads manifest resources entries; neither reads the "mailboxes" manifest
// key. Renders over ANY harness probe that carries the platform_* vocabulary,
// so future harnesses qualify by probe shape, not by a hermes branch.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ponytail: identity is label-derived (slugified) until a harness declares a
// native mailbox id (map-shaped entries take precedence); a gateway contract
// upgrade is the path to rename-stable ids. The ceiling is recorded in the
// EOL-1A ledger (criterion 3), not hidden.
var mailboxSlugRe = regexp.MustCompile(`[^a-z0-9_-]+`)

func mailboxSlug(label string) string {
	s := mailboxSlugRe.ReplaceAllString(strings.ToLower(label), "-")
	s = strings.Trim(s, "-")
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

func mailboxProbeVocab(probe map[string]any, key string) map[string]any {
	m, _ := probe[key].(map[string]any)
	return m
}

// MailboxIdentities renders one identity row per OBSERVED mailbox from a
// harness probe. Zero rows when the harness reports none or the gateway is
// offline — nothing is fabricated. Authority labels and capability states
// are the harness's own report; they are never office-verified facts
// (EOL-1B: labels alone establish nothing).
func MailboxIdentities(harness string, probe map[string]any) []any {
	if !truthy(probe["online"]) {
		return []any{}
	}
	platforms, _ := probe["platforms"].([]any)
	if len(platforms) == 0 {
		return []any{}
	}
	caps := mailboxProbeVocab(probe, "platform_capabilities")
	auths := mailboxProbeVocab(probe, "platform_credential_authorities")
	labels := mailboxProbeVocab(probe, "platform_mailbox_labels")
	slugs := mailboxProbeVocab(probe, "platform_mailboxes")

	seen := map[string]bool{}
	rows := []map[string]any{}
	for _, raw := range platforms {
		platform := asStrI(raw)
		if platform == "" {
			continue
		}
		authority := any(nil)
		if a, ok := auths[platform].(string); ok && a != "" {
			authority = a
		}
		// sanitized capability display, sorted keys (ResourcesFacet convention)
		capSet := cloneMapAny(caps[platform])
		capKeys := make([]string, 0, len(capSet))
		for k := range capSet {
			capKeys = append(capKeys, k)
		}
		sort.Strings(capKeys)
		sortedCaps := map[string]any{}
		for _, k := range capKeys {
			sortedCaps[k] = capSet[k]
		}
		// Display labels are the primary observation (they are what the
		// gateway reports; slug-filtered mailbox lists stay v1-parity);
		// the filtered slug list is the fallback for probes of the narrow
		// vocabulary.
		entries := asList(labels[platform])
		if len(entries) == 0 {
			entries = asList(slugs[platform])
		}
		for _, mb := range entries {
			label, nativeID := "", ""
			switch v := mb.(type) {
			case string:
				label = strings.TrimSpace(v)
			case map[string]any:
				label = strings.TrimSpace(asStrI(v["label"]))
				nativeID = strings.TrimSpace(asStrI(v["id"]))
			}
			if label == "" && nativeID == "" {
				continue
			}
			slug := mailboxSlug(nativeID) // harness-declared id wins (sanitized)
			if slug == "" && label != "" {
				slug = mailboxSlug(label)
				if slug == "" {
					continue // an unusable label never fabricates identity
				}
			}
			if slug == "" {
				continue
			}
			identity := fmt.Sprintf("mbx.%s.%s", platform, slug)
			if seen[identity] {
				continue
			}
			seen[identity] = true
			rows = append(rows, map[string]any{
				"identity":             identity,
				"harness":              harness,
				"platform":             platform,
				"label":                label,
				"credential_authority": authority,
				"capabilities":         sortedCaps,
				"availability":         "connected",
				"evidence_freshness":   "probed at negotiation time",
			})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		return asStrI(rows[i]["identity"]) < asStrI(rows[j]["identity"])
	})
	out := make([]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, r)
	}
	return out
}
