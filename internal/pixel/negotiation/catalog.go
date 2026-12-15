package negotiation

import (
	"encoding/json"
	"sort"
)

// Verbatim Go port of v1.8.x capabilities/catalog.py (G34-B versioned provider
// requirement catalog): what a provider family generally requires, WITHOUT
// qualifying anything. Credential references are ENV KEY NAMES only — the
// catalog never carries values, and availability checks look at key presence.

// CatalogVersion is CATALOG_VERSION.
const CatalogVersion = "1"

func _f(key, purpose string, required bool) map[string]any {
	return map[string]any{"key": key, "required": required, "purpose": purpose}
}

func credRef(pattern, resolver string) map[string]any {
	if resolver == "" {
		return map[string]any{"pattern": pattern, "kind": "env-name"}
	}
	return map[string]any{"pattern": pattern, "kind": "env-name", "resolver": resolver}
}

// ProviderCatalog is PROVIDER_CATALOG verbatim (10 families). Values are
// JSON-shaped (office_supported bools, lists of dicts) so views serialize
// exactly like the python dict.
var ProviderCatalog = map[string]map[string]any{
	"email.imap": {
		"type":                 "email",
		"office_supported":     true,
		"office_adapter":       "comms_email_read",
		"harness_executable":   false, // today: owner-path python adapter; harness path PENDING-B1
		"operation_categories": []any{"email.check", "email.read"},
		"required_config": []any{
			_f("EMAIL_IMAP_HOST", "IMAP hostname", true),
			_f("EMAIL_DOMAIN", "account domain", true),
		},
		"optional_config": []any{
			_f("EMAIL_IMAP_PORT", "IMAP port", false),
			_f("EMAIL_IMAP_TLS", "TLS off only for local/demo boxes", false),
		},
		"credential_refs":   []any{credRef("EMAIL_PASS_", "env")},
		"auth_methods":      []any{"password", "password-via-ssh"},
		"permission_scopes": []any{"mail.read"},
		"connectivity":      "network reach to EMAIL_IMAP_HOST",
		"verification":      "read-only INBOX list per account (BODY.PEEK-free header fetch)",
		"expected_evidence": []any{
			"per-account inbox summary",
			"authentication result (ok/refused)",
			"message count + newest subjects",
		},
		"known_limitations": []any{
			"IMAP4_SSL default; TLS-off is a local/demo knob",
			"per-account passwords live in env keys, never in messages",
			"outbound send not covered by the read path",
		},
	},
	"email.m365": {
		"type": "email", "office_supported": false,
		"operation_categories": []any{},
		"required_config": []any{
			_f("M365_TENANT", "tenant id", true),
			_f("M365_CLIENT_ID", "app client id", true),
		},
		"optional_config":   []any{},
		"credential_refs":   []any{credRef("M365_SECRET", "")},
		"auth_methods":      []any{"oauth2"},
		"permission_scopes": []any{"mail.read"},
		"connectivity":      "Microsoft Graph endpoint",
		"verification":      "not implemented in this repo",
		"expected_evidence": []any{},
		"known_limitations": []any{"no office adapter; harness may cover it natively"},
	},
	"email.gmail": {
		"type": "email", "office_supported": false,
		"operation_categories": []any{},
		"required_config":      []any{_f("GMAIL_CLIENT_ID", "oauth client id", true)},
		"optional_config":      []any{},
		"credential_refs":      []any{credRef("GMAIL_SECRET", "")},
		"auth_methods":         []any{"oauth2"},
		"permission_scopes":    []any{"mail.read"},
		"connectivity":         "Gmail API endpoint",
		"verification":         "not implemented in this repo",
		"expected_evidence":    []any{},
		"known_limitations":    []any{"no office adapter; harness may cover it natively"},
	},
	"inference.litellm": {
		"type": "model-routing", "office_supported": true, "office_adapter": "infra.litellm",
		"harness_executable":   false,
		"operation_categories": []any{"inference"},
		"required_config": []any{
			_f("LITELLM_URL", "LiteLLM endpoint", true),
			_f("LITELLM_TOKEN", "bearer token", true),
		},
		"optional_config":   []any{_f("LITELLM_MODEL", "default model", false)},
		"credential_refs":   []any{credRef("LITELLM_", "")},
		"auth_methods":      []any{"bearer"},
		"permission_scopes": []any{"inference.budget"},
		"connectivity":      "network reach to LITELLM_URL",
		"verification":      "health probe + models list",
		"expected_evidence": []any{"probe state", "model list"},
		"known_limitations": []any{"no task -> no inference (office invariant)"},
	},
	"comms.mattermost": {
		"type": "communication", "office_supported": true, "office_adapter": "mattermost",
		"harness_executable": false,
		// G35-G: read categories registered for context resolution; approvals
		// stay capability-exact per capability and one owner per capability
		"operation_categories": []any{
			"messaging.post", "messaging.history", "messaging.search", "messaging.thread",
		},
		"required_config": []any{
			_f("MATTERMOST_URL", "server url", true),
			_f("MATTERMOST_TOKEN", "bot token", true),
		},
		"optional_config":   []any{_f("MATTERMOST_CHANNELS", "channel allowlist", false)},
		"credential_refs":   []any{credRef("MATTERMOST_", "env")},
		"auth_methods":      []any{"bot-token"},
		"permission_scopes": []any{"comms.post"},
		"connectivity":      "network reach to MATTERMOST_URL",
		"verification":      "configured probe (channels known)",
		"expected_evidence": []any{"probe state"},
		"known_limitations": []any{"notification surface; never the approval decision"},
	},
	"comms.email": {
		"type": "communication", "office_supported": true, "office_adapter": "email",
		"harness_executable":   false, // send transport injects when live SMTP creds exist (B3)
		"operation_categories": []any{"email.compose", "email.send"},
		"required_config":      []any{},
		"optional_config":      []any{_f("SMTP_HOST", "SMTP server for the send leg", false)},
		"credential_refs":      []any{credRef("SMTP_", "sops")},
		"auth_methods":         []any{"password"},
		"permission_scopes":    []any{"email.send"},
		"connectivity":         "network reach to SMTP_HOST",
		"verification":         "compose-only until the owner approves a send",
		"expected_evidence":    []any{"draft row", "approval record"},
		"known_limitations":    []any{"external channel; sends stay approval-gated"},
	},
	"accounting.odoo": {
		"type": "accounting", "office_supported": false,
		"operation_categories": []any{},
		"required_config":      []any{_f("ODOO_URL", "instance url", true)},
		"optional_config":      []any{},
		"credential_refs":      []any{},
		"auth_methods":         []any{},
		"permission_scopes":    []any{},
		"connectivity":         "Odoo endpoint",
		"verification":         "not implemented in this repo",
		"expected_evidence":    []any{},
		"known_limitations":    []any{"settings field only; no adapter in-tree"},
	},
	"iot.home_assistant": {
		"type": "household", "office_supported": false,
		"operation_categories": []any{},
		"required_config": []any{
			_f("HOMEASSISTANT_URL", "instance url", true),
			_f("HOMEASSISTANT_TOKEN", "token", true),
		},
		"optional_config":   []any{},
		"credential_refs":   []any{credRef("HOMEASSISTANT_", "")},
		"auth_methods":      []any{"bearer"},
		"permission_scopes": []any{},
		"connectivity":      "HA endpoint",
		"verification":      "not implemented in this repo",
		"expected_evidence": []any{},
		"known_limitations": []any{"settings fields only; no adapter in-tree"},
	},
	"secrets.vaultwarden": {
		"type": "credential-store", "office_supported": false,
		"operation_categories": []any{},
		"required_config":      []any{_f("VW_BASE_URL", "vaultwarden url", true)},
		"optional_config":      []any{},
		"credential_refs":      []any{},
		"auth_methods":         []any{"vault-client"},
		"permission_scopes":    []any{},
		"connectivity":         "Vaultwarden endpoint",
		"verification":         "not implemented in this repo (python client BLOCKED B2)",
		"expected_evidence":    []any{},
		"known_limitations":    []any{"BLOCKED without owner-provisioned client credentials"},
	},
}

// Entry is catalog.entry.
func Entry(provider string) map[string]any {
	return ProviderCatalog[provider]
}

// MissingConfig is catalog.missing_config: required keys NOT present.
// Names only, never values.
func MissingConfig(provider string, presentEnvNames map[string]bool) []string {
	row := ProviderCatalog[provider]
	if row == nil {
		return nil
	}
	missing := []string{}
	for _, raw := range asList(row["required_config"]) {
		f := raw.(map[string]any)
		if key := asStrI(f["key"]); key != "" && !presentEnvNames[key] {
			missing = append(missing, key)
		}
	}
	return missing
}

// CredentialKeyNames is catalog.credential_key_names: allowed prefix patterns.
func CredentialKeyNames(provider string) []string {
	row := ProviderCatalog[provider]
	if row == nil {
		return nil
	}
	names := []string{}
	for _, raw := range asList(row["credential_refs"]) {
		ref := raw.(map[string]any)
		if p := asStrI(ref["pattern"]); p != "" {
			names = append(names, p)
		}
	}
	return names
}

// CredentialResolvers is catalog.credential_resolvers (G37-E1): the authority
// labels an entry's credential_refs declare (unique, sorted; default "env").
func CredentialResolvers(providerID string) []string {
	row := ProviderCatalog[providerID]
	if row == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, raw := range asList(row["credential_refs"]) {
		ref := raw.(map[string]any)
		resolver := "env"
		if r := asStrI(ref["resolver"]); r != "" {
			resolver = r
		}
		seen[resolver] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func parseJSONMap(raw any) map[string]any {
	s, _ := raw.(string)
	if s == "" {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return map[string]any{}
	}
	return out
}

func cloneMapAny(raw any) map[string]any {
	out := map[string]any{}
	if m, ok := raw.(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// sortAny sorts []any of strings.
func sortAny(s []any) {
	sort.Slice(s, func(i, j int) bool { return asStrI(s[i]) < asStrI(s[j]) })
}

func asStrI(v any) string { s, _ := v.(string); return s }
