"""G34-C/G34-D: bidirectional negotiation + provider lifecycle.

Four contracts (memo §5):
- capability manifest  — what a harness reports it can do (honest, per adapter)
- requirement manifest — what the office asks for (organization-scoped)
- negotiation result   — 9-state answer + sanitized diagnostics; repeat-safe
- execution envelope   — authorized request fields (validated at the execute route)

Lifecycle (memo §6): ten states, seven independent dimensions (presence,
capability support, configuration, credential availability, authorization,
verification freshness, operational health) — never one online/offline flag.
Persisted in provider_records (migration 8); verified history survives restart;
transitions validated against a legality map.
"""

import hashlib
import json
import os
import re
import secrets
import time
from typing import Any, Callable

from pixel_startup.capabilities import catalog

RESULT_STATES = (
    "supported",
    "unsupported",
    "configuration_required",
    "authorization_required",
    "credential_reference_unavailable",
    "connectivity_blocked",
    "incompatible",
    "unknown",
    "ready_for_verification",
)

LIFECYCLE_STATES = (
    "owner_reported",
    "discovered",
    "configuration_required",
    "authorization_required",
    "configured_unverified",
    "verification_pending",
    "verified",
    "degraded",
    "unavailable",
    "revoked",
)

LIFECYCLE_TRANSITIONS: dict[str, set[str]] = {
    "owner_reported": {"discovered", "configuration_required", "unavailable", "revoked"},
    "discovered": {"configuration_required", "authorization_required", "unavailable", "revoked"},
    "configuration_required": {
        "authorization_required",
        "configured_unverified",
        "verification_pending",
        "unavailable",
        "revoked",
    },
    "authorization_required": {
        "verification_pending",
        "configured_unverified",
        "unavailable",
        "revoked",
    },
    "configured_unverified": {"verification_pending", "verified", "unavailable", "revoked"},
    "verification_pending": {"verified", "configuration_required", "unavailable", "revoked"},
    "verified": {"degraded", "configured_unverified", "unavailable", "revoked"},
    "degraded": {"verified", "unavailable", "revoked"},
    "unavailable": {
        "discovered",
        "configuration_required",
        "verification_pending",
        "verified",
        "revoked",
    },
    "revoked": set(),
}

_CRED_NAME = re.compile(r"^[A-Z][A-Z0-9_]{0,63}$")

# G37-E2: harness-declared credential-authority label (slug). Short lowercase
# slugs only — the length cap and charset reject value/secret-shaped strings,
# so a credential VALUE can never ride the authority channel.
_AUTHORITY_SLUG = re.compile(r"[a-z][a-z0-9_-]{0,23}")


def _now_iso() -> str:
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def legal_path(from_state: str, target: str) -> list[str]:
    """Shortest legal transition path through the lifecycle graph."""
    if target == from_state:
        return []
    edges: list[str] = [target]
    cur = target
    while cur != from_state:
        prior = next((s for s, nxt in LIFECYCLE_TRANSITIONS.items() if cur in nxt), None)
        if prior is None:
            raise ValueError(f"no legal path to {target} from {from_state} (via {cur})")
        edges.append(prior)
        cur = prior
        if len(edges) > len(LIFECYCLE_STATES) + 1:
            raise ValueError(f"no legal path to {target} from {from_state}")
    edges.reverse()
    return edges[1:]  # drop the from_state itself


def _audit_event(audit: Any, action: str, detail: dict[str, Any]) -> None:
    """AuditStore.append wrapper; sanitized detail only (no values, ever)."""
    audit.append(
        {
            "event_id": f"negot.{secrets.token_hex(6)}",
            "actor": "negotiation",
            "action": action,
            "outcome": str(detail.get("result", "info")),
            "detail": json.dumps(detail, sort_keys=True),
        }
    )


# capability -> executing authority (one capability, one execution authority)
_OWNERS: dict[str, str | None] = {
    "email.send": "openclaw",
    "messaging.post": "openclaw",
    "task.execute": "openclaw",
    "email.check": None,  # office-executed read path (owner session / python adapter)
    "email.read": None,
    # G35-G: read capabilities registered for context resolution (G4) -
    # retrieval rides the SAME one-owner policy; approvals stay capability-exact
    "messaging.history": "openclaw",
    "messaging.search": "openclaw",
    "project.read": "openclaw",
    "documents.read": "openclaw",
    "accounting.read": "openclaw",
    "knowledge.read": "openclaw",
}


def derive_lifecycle(dimensions: dict[str, Any]) -> str:
    """Single state from independent dimensions; the dimensions stay authoritative."""
    if dimensions.get("revoked"):
        return "revoked"
    if dimensions.get("presence") is False:
        return "unavailable"  # known-offline; absence of the key is 'unknown', not offline
    if "presence" not in dimensions:
        return "owner_reported"
    if not dimensions.get("capability_support"):
        return (
            "discovered"
            if dimensions.get("configuration") or dimensions.get("credential_availability")
            else "owner_reported"
        )
    if not dimensions.get("configuration"):
        return "configuration_required"
    if not dimensions.get("credential_availability"):
        return "configuration_required"
    if not dimensions.get("authorization"):
        return "authorization_required"
    if not dimensions.get("verification_freshness"):
        return (
            "verification_pending"
            if dimensions.get("verification_dispatched")
            else "configured_unverified"
        )
    if not dimensions.get("health"):
        return "degraded"
    return "verified"


class ProviderLifecycleStore:
    """Provider lifecycle persistence (migration 8); verified history survives restart."""

    def __init__(self, db) -> None:
        self.db = db

    def all(self) -> list[dict[str, Any]]:
        rows = [
            dict(r)
            for r in self.db.conn.execute(
                "SELECT provider_id, category, implementation, state, endpoint, scope,"
                " dimensions, verification, updated_at FROM provider_records ORDER BY provider_id"
            ).fetchall()
        ]
        for row in rows:
            row["dimensions"] = json.loads(row.get("dimensions") or "{}")
            row["verification"] = json.loads(row.get("verification") or "{}")
        return rows

    def get(self, provider_id: str) -> dict[str, Any] | None:
        for row in self.all():
            if row["provider_id"] == provider_id:
                return row
        return None

    def create(
        self,
        provider_id: str,
        *,
        category: str = "provider_lifecycle",
        implementation: str = "python",
        scope: str = "company",
        dimensions: dict[str, Any] | None = None,
    ) -> str:
        self.db.conn.execute(
            "INSERT OR IGNORE INTO provider_records (provider_id, category, implementation,"
            " state, scope, dimensions, verification, updated_at) VALUES (?,?,?,?,?,?,?,?)",
            (
                provider_id,
                category,
                implementation,
                "owner_reported",
                scope,
                json.dumps(dimensions or {}, sort_keys=True),
                json.dumps({}, sort_keys=True),
                _now_iso(),
            ),
        )
        return provider_id

    def transition(
        self,
        provider_id: str,
        state: str,
        *,
        dimensions: dict[str, Any] | None = None,
        verification: dict[str, Any] | None = None,
    ) -> str:
        """Validated transition; evidence columns are MERGED, never erased."""
        prev = self.get(provider_id)
        if prev is None:
            raise ValueError(f"unknown provider record: {provider_id}")
        if state != prev["state"] and state not in LIFECYCLE_TRANSITIONS.get(prev["state"], set()):
            raise ValueError(f"illegal provider transition {prev['state']} -> {state}")
        merged_dims = {**prev["dimensions"], **(dimensions or {})}
        verify = verification if verification is not None else prev["verification"]
        self.db.conn.execute(
            "UPDATE provider_records SET state=?, dimensions=?, verification=?, updated_at=?"
            " WHERE provider_id=?",
            (
                state,
                json.dumps(merged_dims, sort_keys=True),
                json.dumps(verify, sort_keys=True),
                _now_iso(),
                provider_id,
            ),
        )
        return state


# D2 resource facet: harness-reported provider identifiers are service names
# in lowercase snake_case exactly like the platform names they derive from -
# anything key/value shaped (a credential key name, a secret string) is not a
# service name and is refused instead of surfaced.
_RESOURCE_NAME = re.compile(r"^[a-z][a-z0-9_]{0,63}$")


def resources_facet(
    platforms: list[str] | None,
    operations: dict[str, list[str]] | None = None,
    scope_suggestions: dict[str, str] | None = None,
    instances: dict[str, str] | None = None,
    capabilities: dict[str, dict[str, str]] | None = None,
    mailboxes: dict[str, list[str]] | None = None,
    teams: dict[str, list[str]] | None = None,
    authorities: dict[str, str] | None = None,
) -> list[dict[str, Any]]:
    """D2: harness-reported existing-resource facet (owner §4) from connected
    platform names. Each entry is the harness's own claim that a service is
    configured; credential status, operations and suggested scope are unknown
    until the harness reports them - discovery invents nothing and carries no
    values (raw credentials live harness-side only). D7: harness-claimed
    available operations ride as AWARENESS (names only, sanitized). D8: scope
    suggestions ride as PROPOSALS only - suggesting a scope never applies it
    (organizational scope of the record stays company; household additionally
    needs the CHO's household decision)."""
    op_map = operations or {}
    scope_map = scope_suggestions or {}
    instance_map = instances or {}
    caps_map = capabilities or {}
    mailbox_map = mailboxes or {}
    team_map = teams or {}
    authority_map = authorities or {}
    return [
        {
            "provider": name,
            "configuration": "present",
            "credential_status": "unknown",
            "verification": "unverified",
            "operations": sorted(op_map.get(name) or []),
            "suggested_scope": scope_map.get(name, "unclassified"),  # proposal only
            # E2: harness-claimed instance discriminator (evidence; None =
            # unclaimed). Records are never merged on provider name alone.
            "instance": instance_map.get(name),
            # E5: per-capability maturity claims (independent states)
            "capabilities": dict(sorted((caps_map.get(name) or {}).items())),
            # F4: harness-reported mailbox labels (slugs; label evidence only)
            "mailboxes": sorted(mailbox_map.get(name) or []),
            # F6: harness-reported team labels (slugs; never authorization)
            "teams": sorted(team_map.get(name) or []),
            # G37-E2: harness-declared credential-authority label (slug;
            # never a value, never authorization). Validated here at the
            # shared chokepoint: a secret-shaped or oversized label drops to
            # None (unclaimed) instead of riding. Explicit "none" = the
            # harness declares no external authority — distinct from None=unclaimed.
            "credential_authority": (
                claimed
                if isinstance((claimed := authority_map.get(name)), str)
                and _AUTHORITY_SLUG.fullmatch(claimed)
                else None
            ),
            "office_authorization": "required",
        }
        for name in (platforms or [])
        if isinstance(name, str) and _RESOURCE_NAME.match(name)
    ]


def _config_revision(fields: list[tuple[str, bool]]) -> str:
    """D0 C-H3: nonsecret configuration revision = sha1 over sorted
    (ENV KEY NAME, presence) pairs. Never hashes or carries values."""
    return hashlib.sha1(json.dumps(sorted(fields), separators=(",", ":")).encode()).hexdigest()[:10]


def _nonsecret_revision(reported: Any) -> str | None:
    """D3 boundary: an acceptable harness-reported change indicator is a short
    LABEL (<=24 chars of [A-Za-z0-9._-]). Credential VALUES are typically long
    opaque strings; anything past that must never ride into persisted evidence
    verbatim — the revision derives from KEY NAME presence instead.
    v1.8.0 RC: credential-shaped label words (password/secret/token/passwd/
    apikey and obvious placeholder passwords) also drop — the residual
    'charset-valid label-word secret' gap from G35-N is closed for the known
    shapes; the field still never carries values (digest path)."""
    if (
        isinstance(reported, str)
        and re.fullmatch(r"[A-Za-z0-9._-]{1,24}", reported)
        and not re.search(r"pass\w*|secret|token|apikey|key$", reported, re.IGNORECASE)
        and not re.fullmatch(r"changeme\d*", reported, re.IGNORECASE)
    ):
        return reported
    return None


def _harness_config_revision(harness_manifest: dict[str, Any]) -> str:
    # A harness may report its own nonsecret change indicator (D2 facet).
    # Otherwise the revision derives from required-configuration KEY NAMES
    # and presence only - never from values.
    reported = _nonsecret_revision(harness_manifest.get("config_revision"))
    if reported:
        return reported
    fields = [
        (c["key"], bool(c.get("present")))
        for c in (harness_manifest.get("required_configuration") or [])
        if isinstance(c, dict) and c.get("key")
    ]
    return _config_revision(fields)


def _provider_revision(
    requirement: dict[str, Any],
    present_env: set[str],
    harness_manifests: dict[str, dict[str, Any]],
) -> str:
    """Nonsecret per-provider revision: the provider's catalog-required env
    KEY NAMES + matched credential-ref patterns (presence-keyed), combined
    with each harness manifest's change indicator. Values never enter."""
    provider = str(requirement.get("provider") or "")
    fields: list[tuple[str, bool]] = []
    entry = catalog.entry(provider)
    if entry:
        for f in entry.get("required_config", []) or []:
            if isinstance(f, dict) and f.get("key"):
                fields.append((f["key"], f["key"] in present_env))
        for ref in entry.get("credential_refs", []) or []:
            pattern = ref.get("pattern") if isinstance(ref, dict) else None
            if not pattern:
                continue
            try:
                rx = re.compile(pattern)
            except re.error:
                continue
            for key in present_env:
                if rx.match(key):
                    fields.append((key, True))
    for hname in sorted(harness_manifests):
        fields.append(
            (f"harness:{hname}:{_harness_config_revision(harness_manifests[hname])}", True)
        )
    return _config_revision(fields)


def openclaw_manifest(adapter: Any) -> dict[str, Any]:
    """Capability manifest for the OpenClaw harness, probed fresh each call."""
    probe = adapter.probe_models()
    online = probe.get("state") == "running"
    manifest = {
        "harness": "openclaw",
        "supported_capabilities": [
            {
                "operation": "task.execute",
                "native_surface": "POST /v1/chat/completions (OpenAI-compatible, single-turn)",
                "executed": online,
            }
        ],
        # gateway-side integrations discoverable only live -> unknown stays unknown
        "supported_providers": [],
        "native_operations": ["task.execute"],
        "current_availability": online,
        "required_permissions": ["inference.budget"],
        "required_configuration": [
            {
                "key": "OPENCLAW_GATEWAY_URL",
                "present": bool(os.environ.get("OPENCLAW_GATEWAY_URL")),
            },
            {
                "key": "OPENCLAW_GATEWAY_TOKEN",
                "present": bool(os.environ.get("OPENCLAW_GATEWAY_TOKEN")),
            },
        ],
        "verification_support": "gateway health probe + single-turn echo",
        # D2 resource facets: the gateway's documented HTTP surface lists models
        # only; integrations/credentials are discoverable by the harness itself
        # (live legs) - nothing is reported or invented here.
        "discovery_status": "not_reported",
        "resources": [],
        "evidence_and_freshness": {
            "probe": {k: probe.get(k) for k in ("state", "error")},
            "freshness": "probed at negotiation time",
        },
    }
    revision = _nonsecret_revision(probe.get("config_revision"))
    if revision:
        manifest["config_revision"] = revision  # D0 C-H3: harness-reported, nonsecret label
    return manifest


def hermes_manifest(adapter: Any) -> dict[str, Any]:
    probe = adapter.probe()
    online = bool(probe.get("online"))
    manifest = {
        "harness": "hermes",
        "supported_capabilities": [
            {
                "operation": "presence.probe",
                "native_surface": "gateway health + session census",
                "executed": online,
            },
            {
                "operation": "task.execute",
                "native_surface": None,
                "executed": False,
                "note": "hermes answers task.submit: unsupported (documented B-blocker).",
            },
        ],
        "supported_providers": [],
        "native_operations": ["presence.probe", "health.summary"],
        "current_availability": online,
        "required_permissions": [],
        "required_configuration": [],
        "verification_support": "health probe only",
        "evidence_and_freshness": {
            "probe": {k: probe.get(k) for k in ("online", "checked_at")},
            "freshness": "probed at negotiation time",
        },
    }
    # D2: harness-reported existing resources = connected gateway platforms.
    # Claims are trusted only while the gateway state is readable AND running -
    # gateway_state.json persists after death, so a stopped gateway's stale
    # platform claims must not read as fresh evidence. Offline stays honestly
    # unavailable rather than presenting a (possibly stale) census.
    manifest["discovery_status"] = (
        "complete" if probe.get("gateway", {}).get("state") == "running" else "unavailable"
    )
    manifest["resources"] = (
        resources_facet(
            probe.get("platforms"),
            probe.get("platform_operations"),
            probe.get("platform_scope_suggestions"),
            probe.get("platform_instances"),
            probe.get("platform_capabilities"),
            probe.get("platform_mailboxes"),
            probe.get("platform_teams"),
            probe.get("platform_credential_authorities"),
        )
        if manifest["discovery_status"] == "complete"
        else []
    )
    revision = _nonsecret_revision(probe.get("config_revision"))
    if revision:
        manifest["config_revision"] = revision  # D0 C-H3: harness-reported, nonsecret label
    return manifest


def probe_manifests(
    adapters: Any | None,
) -> tuple[dict[str, dict[str, Any]], dict[str, str]]:
    """Probe each harness's manifest builder (live evidence, zero inference).
    A failed probe is an honest fact: the exception NAME goes to errors and an
    availability stub (probe_error marker) stays in the map; callers that want
    live evidence only filter entries carrying "probe_error". Builders resolve
    at call time so tests can monkeypatch the manifest functions."""
    builders = {"openclaw": openclaw_manifest, "hermes": hermes_manifest}
    manifests: dict[str, dict[str, Any]] = {}
    errors: dict[str, str] = {}
    for name, adapter in (adapters or {}).items():
        builder = builders.get(name)
        if builder is None:
            continue
        try:
            manifests[name] = builder(adapter)
        except Exception as exc:  # noqa: BLE001 - probe failure is an honest fact
            errors[name] = type(exc).__name__
            manifests[name] = {
                "harness": name,
                "current_availability": False,
                "probe_error": type(exc).__name__,
            }
    return manifests, errors


def requirement_manifest(body: dict[str, Any]) -> dict[str, Any]:
    """Office -> harness: the organizational requirement (validated shape)."""
    if not isinstance(body, dict):
        raise ValueError("requirement must be an object")
    capability = str(body.get("required_capability") or "").strip()
    if not capability:
        raise ValueError("required_capability is mandatory")
    negotiation_id = str(body.get("negotiation_id") or "").strip()
    if not negotiation_id:
        negotiation_id = f"negot.{capability.replace('.', '-')}.{secrets.token_hex(4)}"
    elif not re.match(r"^[a-zA-Z0-9._-]{3,80}$", negotiation_id):
        raise ValueError("negotiation_id must be [a-zA-Z0-9._-] (3..80)")
    provider = str(body.get("provider") or "").strip()
    scope = body.get("scope") if body.get("scope") in ("company", "household") else "company"
    credential_refs = body.get("authorized_credential_refs") or []
    if not isinstance(credential_refs, list):
        raise ValueError("authorized_credential_refs must be a list")
    for ref in credential_refs:
        if not isinstance(ref, str) or not _CRED_NAME.match(ref):
            raise ValueError("credential references must be ENV KEY NAMES only (no values)")
    return {
        "negotiation_id": negotiation_id,
        "organization": str(body.get("organization") or "pixel startup")[:120],
        "scope": scope,
        "business_objective": str(body.get("business_objective") or "")[:200],
        "required_capability": capability,
        "provider": provider,
        "available_config_refs": [
            str(r) for r in (body.get("available_config_refs") or []) if isinstance(r, str)
        ],
        "authorized_credential_refs": [str(r) for r in credential_refs],
        "policy": str(body.get("policy") or "read-only by default")[:200],
        "resource_budget": str(body.get("resource_budget") or "no inference"),
        "expected_evidence": str(body.get("expected_evidence") or "")[:200],
        "approval_reference": str(body.get("approval_reference") or "")[:120],
    }


def negotiate(
    requirement: dict[str, Any],
    *,
    harnesses: dict[str, dict[str, Any]],
    present_env: set[str],
    approvals: Callable[[str, str], bool],
) -> dict[str, Any]:
    """Requirement + catalog + manifests -> one result; pure over current facts."""
    capability = requirement["required_capability"]
    provider = requirement["provider"]
    conflicts: list[str] = []
    cat = catalog.entry(provider) if provider else None
    if provider and cat is None:
        return _result(
            "unknown", requirement, ["provider not in catalog; unknown stays unknown"], conflicts
        )
    owner = _OWNERS.get(capability)
    missing = catalog.missing_config(provider, present_env) if provider else []
    if owner is not None:
        manifest = harnesses.get(owner)
        if manifest is None:
            return _result("unknown", requirement, [f"harness '{owner}' not registered"], conflicts)
        if not manifest.get("current_availability"):
            return _result(
                "connectivity_blocked",
                requirement,
                [f"harness '{owner}' probe offline; no invented availability"]
                + [
                    f"missing required config: {', '.join(missing)}"
                    if missing
                    else "gateway credentials absent"
                ],
                conflicts,
            )
        ops = {c["operation"] for c in manifest.get("supported_capabilities", [])}
        if capability not in ops:
            return _result(
                "unsupported",
                requirement,
                [f"harness '{owner}' does not list required operation '{capability}'"],
                conflicts,
            )
    if cat is not None and owner is None and not cat.get("office_supported"):
        return _result(
            "unsupported",
            requirement,
            ["office-executed capability needs an office adapter; provider has none"],
            conflicts,
        )
    if missing:
        return _result(
            "configuration_required",
            requirement,
            [f"missing required config: {', '.join(missing)}"],
            conflicts,
        )
    if provider and cat is not None:
        allowed = catalog.credential_key_names(provider)
        refs = requirement["authorized_credential_refs"]
        bad_pattern = [
            ref for ref in refs if allowed and not any(ref.startswith(p) for p in allowed)
        ]
        if allowed and bad_pattern:
            return _result(
                "credential_reference_unavailable",
                requirement,
                [f"credential refs outside provider contract: {', '.join(bad_pattern[:4])}"],
                conflicts,
            )
        unprovisioned = [ref for ref in refs if ref not in present_env]
        if allowed and not refs:
            return _result(
                "credential_reference_unavailable",
                requirement,
                [f"no authorized credential reference matching {', '.join(allowed)}*"],
                conflicts,
            )
        if unprovisioned:
            return _result(
                "credential_reference_unavailable",
                requirement,
                [f"credential refs not provisioned: {', '.join(unprovisioned[:4])}"],
                conflicts,
            )
    if not approvals(capability, requirement["scope"]):
        return _result(
            "authorization_required",
            requirement,
            ["no approved capability grant for this scope"],
            conflicts,
        )
    return _result("ready_for_verification", requirement, [], conflicts)


def _result(
    state: str,
    requirement: dict[str, Any],
    diagnostics: list[str],
    conflicts: list[str],
) -> dict[str, Any]:
    assert state in RESULT_STATES
    return {
        "result": state,
        "missing_requirements": diagnostics,
        "catalog_conflicts": conflicts,
        "requirement": requirement,
        "note": "repeat-safe: same facts -> same result",
    }


# negotiation result -> lifecycle state (legal transitions are checked in the store)
_RESULT_STATE: dict[str, str] = {
    "ready_for_verification": "configured_unverified",
    "configuration_required": "configuration_required",
    "credential_reference_unavailable": "configuration_required",
    "authorization_required": "authorization_required",
    "connectivity_blocked": "unavailable",
    "unsupported": "discovered",
    "unknown": "discovered",
    "supported": "discovered",
    "incompatible": "discovered",
}

_NO_APPROVAL_REQUIRED = ("email.check", "email.read")


def route_projection(
    requirement: dict[str, Any],
    *,
    harness_adapters: dict[str, Any],
    present_env: set[str],
    decision_ref: Callable[[str, str], str | None],
    resource_records: list[dict[str, Any]] | None = None,
) -> dict[str, Any]:
    """E3: deterministic capability route over current facts, re-walking the
    negotiate gates WITHOUT persisting lifecycle rows. One accountable owner
    per task (the standing _OWNERS policy); fallback candidates are listed
    and never used without a separate owner decision; a recorded CHO decision
    is reused while valid (E4) instead of being re-requested. Zero inference:
    nothing on this path opens a model client.
    ponytail: basis fields recompute 4 one-line gate facts (ops/creds/fresh/
    availability) instead of refactoring negotiate to expose intermediates —
    drift risk acknowledged; refactor when a second consumer needs the gates."""
    capability = requirement["required_capability"]
    provider = requirement["provider"]
    scope = requirement["scope"]
    owner = _OWNERS.get(capability)
    manifests, _probe_errors = probe_manifests(harness_adapters or {})
    # fallback CANDIDATES: other reachable harness manifests advertising the
    # operation. Sorted, deterministic, informational - no owner is invented.
    candidates: list[str] = []
    for name, manifest in sorted(manifests.items()):
        if name == owner:
            continue
        ops = {
            c.get("operation")
            for c in (manifest.get("supported_capabilities") or [])
            if isinstance(c, dict)
        }
        if capability in ops and manifest.get("current_availability"):
            candidates.append(name)
    # resource-side evidence for the family (deterministic pick, owner first)
    records = sorted(resource_records or [], key=lambda r: r["provider_id"])
    same_family = [r for r in records if provider and r["provider_id"].split(".")[-1] == provider]
    resource = None
    for rec in same_family:
        if owner and rec["provider_id"].startswith(f"g35d.{owner}."):
            resource = rec
            break
    if resource is None and same_family:
        resource = same_family[0]
    owner_manifest = manifests.get(owner) if owner else None
    manifest_support = owner is None or (
        owner_manifest is not None
        and capability
        in {
            c.get("operation")
            for c in (owner_manifest.get("supported_capabilities") or [])
            if isinstance(c, dict)
        }
    )
    refs = requirement.get("authorized_credential_refs") or []
    needs_creds = bool(catalog.entry(provider or "")) if provider else bool(refs)
    credential_ready = (not needs_creds) or all(r in present_env for r in refs)
    dims = (resource or {}).get("dimensions") or {}
    if capability in _NO_APPROVAL_REQUIRED:
        decision = {"authorized": True, "decision_ref": "policy:no-approval-required"}
    else:
        ref = decision_ref(str(capability or ""), str(scope or ""))
        decision = {
            "authorized": ref is not None,
            "decision_ref": ref,
            "decision_reused": ref is not None,
        }
    result = negotiate(
        requirement,
        harnesses=manifests,
        present_env=present_env,
        approvals=lambda c, s: c in _NO_APPROVAL_REQUIRED or decision_ref(c, s) is not None,
    )
    cho: dict[str, Any] | None = None
    if len(same_family) > 1:
        cho = {
            "reason": "ambiguous resource ownership across harnesses",
            "candidates": sorted(r["provider_id"] for r in same_family),
        }
    elif result["result"] == "authorization_required" and not decision["authorized"]:
        cho = {
            "reason": "no approved grant for this scope",
            "decision": f"grant {capability} for {scope}",
        }
    elif result["result"] == "unknown":
        # unknown stays unknown - the CHO surface names the missing POLICY,
        # inventing neither an owner nor a capability
        cho = {
            "reason": "capability/provider unknown to the organization",
            "decision": f"confirm policy for {capability}",
        }
    return {
        "requirement": requirement,
        "result": result["result"],
        "missing_requirements": result["missing_requirements"],
        "owner": owner,  # responsible execution authority (employee binding at dispatch)
        "candidates": candidates,  # never used without a separate owner decision
        "basis": {
            "resource": (resource or {}).get("provider_id") or provider or None,
            "instance": dims.get("instance_claimed"),
            "operation": capability,
            "scope": scope,
            "capability_support": {
                "manifest": manifest_support,
                "resource_record": capability in (dims.get("operations_reported") or [])
                if resource
                else None,
            },
            "authorization": decision,
            "credential_ready": credential_ready,
            "verification_freshness": (resource or {}).get("state") if resource else "no_record",
            "availability": (owner_manifest or {}).get("current_availability") if owner else None,
            "resource_budgets": None,  # no budget policy exists yet; add when it does
            "evidence_ref": dims.get("evidence_ref") if resource else None,
        },
        "cho_decision_required": cho,
        "note": "derived at request time from durable facts; repeat-safe",
    }


def make_negotiator(db, audit, harness_adapters: dict[str, Any]):
    """Container provider: probe manifests fresh, negotiate, persist, update lifecycle."""
    store = ProviderLifecycleStore(db)

    def approvals_for(capability: str, scope: str) -> bool:
        if capability in _NO_APPROVAL_REQUIRED:
            return True
        rows = db.conn.execute(
            "SELECT 1 FROM capability_approvals WHERE capability=? AND scope=?"
            " AND status='approved' LIMIT 1",
            (capability, scope),
        ).fetchall()
        return bool(rows)

    def run(body: dict[str, Any], requested_by: str) -> dict[str, Any]:
        requirement = requirement_manifest(body)
        harnesses = {}
        openclaw = harness_adapters.get("openclaw")
        hermes = harness_adapters.get("hermes")
        if openclaw is not None:
            harnesses["openclaw"] = openclaw_manifest(openclaw)
        if hermes is not None:
            harnesses["hermes"] = hermes_manifest(hermes)
        present_env = {key for key in os.environ if _CRED_NAME.match(key)}
        result = negotiate(
            requirement,
            harnesses=harnesses,
            present_env=present_env,
            approvals=approvals_for,
        )
        db.conn.execute(
            "INSERT OR REPLACE INTO federation_negotiations (negotiation_id, capability,"
            " provider, harness, requirement, result, requested_by, created_at)"
            " VALUES (?,?,?,?,?,?,?,?)",
            (
                requirement["negotiation_id"],
                requirement["required_capability"],
                requirement["provider"],
                result["result"],
                json.dumps(requirement, sort_keys=True),
                json.dumps(result, sort_keys=True),
                requested_by,
                _now_iso(),
            ),
        )
        # 9-state result -> lifecycle transition (walk the legal graph path).
        provider_id = f"g34.{requirement['provider'] or requirement['required_capability']}"
        state = _RESULT_STATE[result["result"]]
        store.create(provider_id, scope=requirement["scope"])
        prev = store.get(provider_id)
        assert prev is not None  # create() guarantees the row
        # D0 C-H3: nonsecret revision evidence. A changed revision (key
        # presence change or harness-reported change indicator) invalidates
        # the provider's existing verification WITHOUT regenerating any
        # bootstrap task (stable identity, changing evidence freshness are
        # separate concerns) and without erasing evidence history.
        revision = _provider_revision(requirement, present_env, harnesses)
        prev_dims = prev["dimensions"]
        prev_ver = prev["verification"]
        old_rev = prev_ver.get("config_revision")
        dims = {
            "capability_support": result["result"] != "unknown",
            "configuration": result["result"]
            not in ("configuration_required", "credential_reference_unavailable"),
            "credential_availability": result["result"] != "credential_reference_unavailable",
            "authorization": result["result"] != "authorization_required",
            "presence": any(h.get("current_availability") for h in harnesses.values()),
            "checked_at": _now_iso(),
        }
        verification_patch: dict[str, Any] | None = None
        if old_rev and old_rev != revision and prev_dims.get("verification_freshness"):
            dims["verification_freshness"] = False  # evidence now stale
            verification_patch = {
                **prev_ver,
                "config_revision": revision,
                "stale_reason": f"nonsecret configuration revision changed {old_rev} -> {revision}",
                "stale_events": [
                    *(prev_ver.get("stale_events") or []),
                    {"from": old_rev, "to": revision, "at": _now_iso()},
                ],
            }
        cur = prev["state"]
        target_state = (
            "configured_unverified" if verification_patch and cur == "verified" else state
        )
        walked = (
            [target_state]
            if target_state in LIFECYCLE_TRANSITIONS.get(cur, set())
            else legal_path(cur, target_state)
        )
        if walked:
            for step in walked:
                store.transition(
                    provider_id,
                    step,
                    dimensions=dims if step == target_state else None,
                    verification=verification_patch if step == target_state else None,
                )
        else:
            # same-state repeat (or no legal move): persist dims and any
            # staleness patch now - evidence merge, never erase
            store.transition(
                provider_id,
                cur,
                dimensions=dims,
                **({"verification": verification_patch} if verification_patch else {}),
            )
        _audit_event(
            audit,
            action="federation.negotiate",
            detail={"negotiation_id": requirement["negotiation_id"], "result": result["result"]},
        )
        return {"negotiation_id": requirement["negotiation_id"], **result}

    return run
