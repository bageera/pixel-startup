"""G34-B: versioned provider requirement catalog.

What a provider family generally requires, WITHOUT qualifying anything:
a catalog entry never establishes operational support (the memo's invariant).
`office_supported` is true only for adapters that actually exist in this tree;
everything else is listed so the office can name honest prerequisites and
surface conflicts against harness-reported requirements (G34-C reconcile).

Credential references are ENV KEY NAMES only — the catalog never carries
values, and availability checks look at key presence, never contents.
"""

from typing import Any

CATALOG_VERSION = "1"

# Field spec: {"key": env-name, "required": bool, "purpose": str}.
# Credential refs: {"pattern": KEY-glob-prefix, "kind": "env-name"} — names only.


def _f(key: str, purpose: str, required: bool = True) -> dict[str, Any]:
    return {"key": key, "required": required, "purpose": purpose}


def comms_channels() -> list[str]:
    """Selectable office-routed comms channels = the catalog's comms.* entries.
    Single source of truth: a new provider agnostically joins by adding its
    catalog entry (+ adapter registration); this office keeps no hardwired set."""
    return sorted(k.split(".", 1)[1] for k in PROVIDER_CATALOG if k.startswith("comms."))


def credential_resolvers(provider_id: str) -> list[str]:
    """G37-E1: the credential-AUTHORITY labels an entry's credential_refs
    declare (unique, sorted). Default 'env': the office never resolves values
    itself, only records which authority a reference names — resolution stays
    harness-side. Labels: env | harness | sops | vaultwarden | os."""
    row = PROVIDER_CATALOG.get(provider_id) or {}
    seen = {
        str(ref.get("resolver") or "env")
        for ref in row.get("credential_refs") or []
        if isinstance(ref, dict)
    }
    return sorted(seen)


PROVIDER_CATALOG: dict[str, dict[str, Any]] = {
    "email.imap": {
        "type": "email",
        "office_supported": True,
        "office_adapter": "comms_email_read",
        "harness_executable": False,  # today: owner-path python adapter; harness path PENDING-B1
        "operation_categories": ["email.check", "email.read"],
        "required_config": [
            _f("EMAIL_IMAP_HOST", "IMAP hostname"),
            _f("EMAIL_DOMAIN", "account domain"),
        ],
        "optional_config": [
            _f("EMAIL_IMAP_PORT", "IMAP port", required=False),
            _f("EMAIL_IMAP_TLS", "TLS off only for local/demo boxes", required=False),
        ],
        "credential_refs": [
            {"pattern": "EMAIL_PASS_", "kind": "env-name", "resolver": "env"}
        ],
        "auth_methods": ["password", "password-via-ssh"],
        "permission_scopes": ["mail.read"],
        "connectivity": "network reach to EMAIL_IMAP_HOST",
        "verification": "read-only INBOX list per account (BODY.PEEK-free header fetch)",
        "expected_evidence": [
            "per-account inbox summary",
            "authentication result (ok/refused)",
            "message count + newest subjects",
        ],
        "known_limitations": [
            "IMAP4_SSL default; TLS-off is a local/demo knob",
            "per-account passwords live in env keys, never in messages",
            "outbound send not covered by the read path",
        ],
    },
    "email.m365": {
        "type": "email",
        "office_supported": False,
        "operation_categories": [],
        "required_config": [_f("M365_TENANT", "tenant id"), _f("M365_CLIENT_ID", "app client id")],
        "optional_config": [],
        "credential_refs": [{"pattern": "M365_SECRET", "kind": "env-name"}],
        "auth_methods": ["oauth2"],
        "permission_scopes": ["mail.read"],
        "connectivity": "Microsoft Graph endpoint",
        "verification": "not implemented in this repo",
        "expected_evidence": [],
        "known_limitations": ["no office adapter; harness may cover it natively"],
    },
    "email.gmail": {
        "type": "email",
        "office_supported": False,
        "operation_categories": [],
        "required_config": [_f("GMAIL_CLIENT_ID", "oauth client id")],
        "optional_config": [],
        "credential_refs": [{"pattern": "GMAIL_SECRET", "kind": "env-name"}],
        "auth_methods": ["oauth2"],
        "permission_scopes": ["mail.read"],
        "connectivity": "Gmail API endpoint",
        "verification": "not implemented in this repo",
        "expected_evidence": [],
        "known_limitations": ["no office adapter; harness may cover it natively"],
    },
    "inference.litellm": {
        "type": "model-routing",
        "office_supported": True,
        "office_adapter": "infra.litellm",
        "harness_executable": False,
        "operation_categories": ["inference"],
        "required_config": [
            _f("LITELLM_URL", "LiteLLM endpoint"),
            _f("LITELLM_TOKEN", "bearer token", required=True),
        ],
        "optional_config": [_f("LITELLM_MODEL", "default model", required=False)],
        "credential_refs": [{"pattern": "LITELLM_", "kind": "env-name"}],
        "auth_methods": ["bearer"],
        "permission_scopes": ["inference.budget"],
        "connectivity": "network reach to LITELLM_URL",
        "verification": "health probe + models list",
        "expected_evidence": ["probe state", "model list"],
        "known_limitations": ["no task -> no inference (office invariant)"],
    },
    "comms.mattermost": {
        "type": "communication",
        "office_supported": True,
        "office_adapter": "mattermost",
        "harness_executable": False,
        # G35-G: read categories registered for context resolution; approvals
        # stay capability-exact per capability and one owner per capability
        "operation_categories": [
            "messaging.post",
            "messaging.history",
            "messaging.search",
            "messaging.thread",
        ],
        "required_config": [
            _f("MATTERMOST_URL", "server url"),
            _f("MATTERMOST_TOKEN", "bot token", required=True),
        ],
        "optional_config": [_f("MATTERMOST_CHANNELS", "channel allowlist", required=False)],
        "credential_refs": [
            {"pattern": "MATTERMOST_", "kind": "env-name", "resolver": "env"},
        ],
        "auth_methods": ["bot-token"],
        "permission_scopes": ["comms.post"],
        "connectivity": "network reach to MATTERMOST_URL",
        "verification": "configured probe (channels known)",
        "expected_evidence": ["probe state"],
        "known_limitations": ["notification surface; never the approval decision"],
    },
    "comms.email": {
        "type": "communication",
        "office_supported": True,
        "office_adapter": "email",
        "harness_executable": False,  # send transport injects when live SMTP creds exist (B3)
        "operation_categories": ["email.compose", "email.send"],
        "required_config": [],
        "optional_config": [
            _f("SMTP_HOST", "SMTP server for the send leg", required=False),
        ],
        "credential_refs": [
            {"pattern": "SMTP_", "kind": "env-name", "resolver": "sops"}
        ],
        "auth_methods": ["password"],
        "permission_scopes": ["email.send"],
        "connectivity": "network reach to SMTP_HOST",
        "verification": "compose-only until the owner approves a send",
        "expected_evidence": ["draft row", "approval record"],
        "known_limitations": ["external channel; sends stay approval-gated"],
    },
    "accounting.odoo": {
        "type": "accounting",
        "office_supported": False,
        "operation_categories": [],
        "required_config": [_f("ODOO_URL", "instance url")],
        "optional_config": [],
        "credential_refs": [],
        "auth_methods": [],
        "permission_scopes": [],
        "connectivity": "Odoo endpoint",
        "verification": "not implemented in this repo",
        "expected_evidence": [],
        "known_limitations": ["settings field only; no adapter in-tree"],
    },
    "iot.home_assistant": {
        "type": "household",
        "office_supported": False,
        "operation_categories": [],
        "required_config": [
            _f("HOMEASSISTANT_URL", "instance url"),
            _f("HOMEASSISTANT_TOKEN", "token", required=True),
        ],
        "optional_config": [],
        "credential_refs": [{"pattern": "HOMEASSISTANT_", "kind": "env-name"}],
        "auth_methods": ["bearer"],
        "permission_scopes": [],
        "connectivity": "HA endpoint",
        "verification": "not implemented in this repo",
        "expected_evidence": [],
        "known_limitations": ["settings fields only; no adapter in-tree"],
    },
    "secrets.vaultwarden": {
        "type": "credential-store",
        "office_supported": False,
        "operation_categories": [],
        "required_config": [_f("VW_BASE_URL", "vaultwarden url")],
        "optional_config": [],
        "credential_refs": [],
        "auth_methods": ["vault-client"],
        "permission_scopes": [],
        "connectivity": "Vaultwarden endpoint",
        "verification": "not implemented in this repo (python client BLOCKED B2)",
        "expected_evidence": [],
        "known_limitations": ["BLOCKED without owner-provisioned client credentials"],
    },
}

_MISSING = object()


def entry(provider: str) -> dict[str, Any] | None:
    return PROVIDER_CATALOG.get(provider)


def missing_config(provider: str, present_env_names: set[str]) -> list[str]:
    """Required config/env keys NOT present. Names only, never values."""
    row = PROVIDER_CATALOG.get(provider)
    if row is None:
        return []
    return [f["key"] for f in row.get("required_config", []) if f["key"] not in present_env_names]


def credential_key_names(provider: str) -> list[str]:
    """Allowed credential-reference NAME prefixes for the provider."""
    row = PROVIDER_CATALOG.get(provider)
    if row is None:
        return []
    return [ref["pattern"] for ref in row.get("credential_refs", [])]
