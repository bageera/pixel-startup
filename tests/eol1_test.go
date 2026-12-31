package tests

// EOL-1A battery (docs/EOL-1.md): dynamically discovered mailbox identities.
// The facet is ADDITIVE — the cross-language negotiation golden in this
// package must stay green with these keys present (rule: mailbox identity
// rides a facet no golden'd surface consumes).

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"app/internal/pixel/collect"
	"app/internal/pixel/negotiation"
)

func eolHermesProbe(online bool) map[string]any {
	return map[string]any{
		"online":                     online,
		"gateway":                    map[string]any{"state": "running", "pid": 1},
		"platforms":                  []any{"openproject", "mattermost", "mail2", "calendar"},
		"platform_operations":        map[string]any{"openproject": []any{"imap.list"}},
		"platform_scope_suggestions": map[string]any{"openproject": "company"},
		"platform_instances":         map[string]any{"openproject": "acme"},
		"platform_capabilities": map[string]any{
			"openproject": map[string]any{"imap": "available", "smtp": "missing"},
			"mattermost":  map[string]any{"messaging.post": "available"},
		},
		"platform_mailboxes": map[string]any{"openproject": []any{}},
		"platform_mailbox_labels": map[string]any{
			"openproject": []any{"ops@acme", "ops@acme", "B@d", "   ", "!!!"},
			"mattermost":  []any{map[string]any{"id": "Ops-1", "label": "Ops Desk"}},
			"mail2":       []any{"ops@acme"},
		},
		"platform_teams":                  map[string]any{},
		"platform_credential_authorities": map[string]any{"openproject": "sops"},
		"sessions":                        []any{},
		"profiles":                        []any{"default"},
	}
}

// 1A-c1 identity rows: stable id, harness, platform, label, authority,
// capabilities, availability, freshness — label never the identity; native
// declared ids win (sanitized); identical labels across platforms stay
// distinct; duplicate labels dedupe; unusable labels never fabricate identity.
func TestEOL1A_MailboxIdentityRows(t *testing.T) {
	rows := negotiation.MailboxIdentities("hermes", eolHermesProbe(true))
	if len(rows) != 4 {
		t.Fatalf("want 4 rows (b-d, two ops-acme scoped per platform, native ops-1): %v", rows)
	}
	got := map[string]map[string]any{}
	for _, raw := range rows {
		m := raw.(map[string]any)
		got[asString(m["identity"])] = m
	}
	// identical labels across different platforms are DIFFERENT resources
	l1 := got["mbx.openproject.ops-acme"]
	l2 := got["mbx.mail2.ops-acme"]
	if l1 == nil || l2 == nil {
		t.Fatalf("missing scoped identities: %v", got)
	}
	if asString(l1["label"]) != "ops@acme" || asString(l1["label"]) == asString(l1["identity"]) {
		t.Fatalf("label not carried separately from identity: %v", l1)
	}
	if asString(l1["harness"]) != "hermes" || asString(l1["availability"]) != "connected" ||
		asString(l1["evidence_freshness"]) != "probed at negotiation time" {
		t.Fatalf("row contract fields: %v", l1)
	}
	if asString(l1["credential_authority"]) != "sops" {
		t.Fatalf("authority label: %v", l1)
	}
	if l2["credential_authority"] != nil {
		t.Fatalf("absent authority stays nil (never invented): %v", l2)
	}
	caps := l1["capabilities"].(map[string]any)
	if asString(caps["imap"]) != "available" || asString(caps["smtp"]) != "missing" {
		t.Fatalf("sanitized capabilities: %v", caps)
	}
	// native declared id wins; sanitized
	if n := got["mbx.mattermost.ops-1"]; n == nil || asString(n["label"]) != "Ops Desk" {
		t.Fatalf("native-id precedence: %v", n)
	}
	// usable-but-nonslug label derives an identity ("B@d" stays a resource)
	if _, ok := got["mbx.openproject.b-d"]; !ok {
		t.Fatalf("usable label missing: %v", got)
	}
	// determinism: same probe → identical rows
	if !reflect.DeepEqual(negotiation.MailboxIdentities("hermes", eolHermesProbe(true)), rows) {
		t.Fatalf("facet not deterministic")
	}
}

// 1A-c2 honesty: offline gateway / empty reports observe zero mailboxes and
// invent none.
func TestEOL1A_GatewayOfflineNoIdentities(t *testing.T) {
	if rows := negotiation.MailboxIdentities("hermes", eolHermesProbe(false)); len(rows) != 0 {
		t.Fatalf("offline gateway must observe nothing: %v", rows)
	}
	empty := eolHermesProbe(true)
	empty["platform_mailbox_labels"] = map[string]any{}
	empty["platform_mailboxes"] = map[string]any{}
	if rows := negotiation.MailboxIdentities("hermes", empty); len(rows) != 0 {
		t.Fatalf("no reported mailboxes must yield zero rows: %v", rows)
	}
}

// 1A-c4 probe surface: labels ride an ADDITIVE key; platform_mailboxes stays
// slug-filtered (v1 byte parity).
func TestEOL1A_HermesProbeSurface(t *testing.T) {
	home := t.TempDir()
	gw := map[string]any{
		"gateway_state": "running", "pid": os.Getpid(),
		"platforms": map[string]any{
			"openproject": map[string]any{
				"state": "connected", "operations": []any{"imap.list"},
				"mailboxes":            []any{"ops@acme", "B@d", "  ", "ops@acme"},
				"capabilities":         map[string]any{"imap": "available"},
				"credential_authority": "sops",
			},
		},
	}
	writeJSON(t, filepath.Join(home, "gateway_state.json"), gw)
	writeJSON(t, filepath.Join(home, "runtime", "active_sessions.json"),
		map[string]any{"entries": []any{}})
	t.Setenv("HERMES_HOME", home)
	probe := (&negotiation.HermesHomeAdapter{Home: home}).Probe()
	if kept := probe["platform_mailboxes"].(map[string]any)["openproject"].([]any); len(kept) != 0 {
		t.Fatalf("platform_mailboxes parity broken: %v", kept)
	}
	labels := probe["platform_mailbox_labels"].(map[string]any)["openproject"].([]any)
	if len(labels) != 3 || asString(labels[0]) != "B@d" ||
		asString(labels[1]) != "ops@acme" || asString(labels[2]) != "ops@acme" {
		t.Fatalf("labels: %v", labels)
	}
	// the label probe carries the raw report; the facet dedupes by identity
	rows := negotiation.MailboxIdentities("hermes", probe)
	if len(rows) != 2 {
		t.Fatalf("dedupe via identity: %v", rows)
	}
	if asString(rows[0].(map[string]any)["identity"]) != "mbx.openproject.b-d" ||
		asString(rows[1].(map[string]any)["identity"]) != "mbx.openproject.ops-acme" {
		t.Fatalf("sorted identities: %v", rows)
	}
}

// 1A-c5 manifest exposure: per-harness mailboxes key rides the live
// harness-manifests route (additive), offline gateway → honest empty.
func TestEOL1A_ManifestRouteExposure(t *testing.T) {
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")
	auth := bearer("tok-test")

	home := t.TempDir()
	gw := map[string]any{
		"gateway_state": "running", "pid": os.Getpid(),
		"platforms": map[string]any{
			"openproject": map[string]any{
				"state": "connected", "operations": []any{"imap.list"},
				"mailboxes":            []any{"ops@acme"},
				"capabilities":         map[string]any{"imap": "available"},
				"credential_authority": "sops",
			},
		},
	}
	writeJSON(t, filepath.Join(home, "gateway_state.json"), gw)
	writeJSON(t, filepath.Join(home, "runtime", "active_sessions.json"),
		map[string]any{"entries": []any{}})
	t.Setenv("HERMES_HOME", home)

	got := do(t, h, "GET", "/api/v1/federation/harness-manifests", auth, nil)
	if got.status != 200 {
		t.Fatalf("manifests: %d %s", got.status, got.body)
	}
	for _, raw := range jsonBody(t, got)["manifests"].([]any) {
		m := raw.(map[string]any)
		switch asString(m["harness"]) {
		case "hermes":
			rows := m["mailboxes"].([]any)
			if len(rows) != 1 {
				t.Fatalf("hermes mailboxes facet: %v", m["mailboxes"])
			}
			row := rows[0].(map[string]any)
			if asString(row["identity"]) != "mbx.openproject.ops-acme" ||
				asString(row["credential_authority"]) != "sops" {
				t.Fatalf("facet row: %v", row)
			}
		case "openclaw":
			if m["mailboxes"] == nil || len(m["mailboxes"].([]any)) != 0 {
				t.Fatalf("no-vocabulary harness must render honest emptiness: %v", m["mailboxes"])
			}
		}
	}

	// offline (dead-pid) gateway → the manifest's own discovery gate keeps
	// identities empty alongside resources.
	gw["pid"] = 2147480000
	writeJSON(t, filepath.Join(home, "gateway_state.json"), gw)
	got = do(t, h, "GET", "/api/v1/federation/harness-manifests", auth, nil)
	for _, raw := range jsonBody(t, got)["manifests"].([]any) {
		m := raw.(map[string]any)
		if asString(m["harness"]) == "hermes" && len(m["mailboxes"].([]any)) != 0 {
			t.Fatalf("offline gateway must observe nothing: %v", m["mailboxes"])
		}
	}
}

// 1A-c6 legacy compatibility: the env account table is retained unchanged;
// the harness surface never upgrades or fabricates a legacy configured row.
func TestEOL1A_LegacyEnvAccountsIntact(t *testing.T) {
	authAdapter := collect.EmailInboxAdapter{}
	t.Setenv("EMAIL_PASSWORD", "")
	t.Setenv("EMAIL_IMAP_HOST", "")
	accounts := authAdapter.Accounts()
	if len(accounts) != 14 {
		t.Fatalf("2.2.x account table rows: %d", len(accounts))
	}
	for _, row := range accounts {
		if configured, ok := row["configured"].(bool); !ok || configured {
			t.Fatalf("cleared env must leave rows unconfigured: %v", row)
		}
		keys := map[string]bool{}
		for k := range row {
			keys[k] = true
		}
		if !reflect.DeepEqual(keys, map[string]bool{"id": true, "address": true, "category": true, "configured": true}) {
			t.Fatalf("legacy row shape: %v", row)
		}
	}
	t.Setenv("EMAIL_PASSWORD", "sentinel")
	accounts = authAdapter.Accounts()
	var configuredCount int
	for _, row := range accounts {
		if configured, ok := row["configured"].(bool); ok && configured {
			configuredCount++
		}
	}
	if configuredCount != 1 {
		t.Fatalf("owner account env presence: %d", configuredCount)
	}
	// harness reporting nothing must not mint configured accounts
	home := t.TempDir()
	writeJSON(t, filepath.Join(home, "gateway_state.json"),
		map[string]any{"gateway_state": "running", "pid": os.Getpid(),
			"platforms": map[string]any{}})
	writeJSON(t, filepath.Join(home, "runtime", "active_sessions.json"),
		map[string]any{"entries": []any{}})
	t.Setenv("HERMES_HOME", home)
	if after := authAdapter.Accounts(); len(after) != 14 {
		t.Fatalf("harness with zero mailboxes minted accounts: %d", len(after))
	}
}
