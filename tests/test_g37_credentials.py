"""G37 credentials-reference + authority census pins.

E1: the office resolves nothing itself — catalog credential_refs name
authority labels only, and discovery flags an authority CHANGE (revocation)
instead of silently substituting.
E2: harness manifests may declare per-platform credential_authority slugs
(labels, validated; secret-shaped strings drop)."""

import re

from pixel_startup.capabilities.catalog import PROVIDER_CATALOG, credential_resolvers
from pixel_startup.capabilities.negotiation import resources_facet


def test_catalog_refs_carry_resolver_labels_not_values():
    mm = PROVIDER_CATALOG["comms.mattermost"]
    assert mm["credential_refs"][0]["resolver"] == "env"
    assert credential_resolvers("comms.mattermost") == ["env"]
    # email send leg rides sops-resolvable (label only), imap stays env
    assert credential_resolvers("comms.email") == ["sops"]
    assert credential_resolvers("email.imap") == ["env"]
    # unknown provider: honest empty
    assert credential_resolvers("does.not.exist") == []
    # every ref everywhere remains a NAME reference: allowed keys only, no value
    for entry in PROVIDER_CATALOG.values():
        for ref in entry.get("credential_refs") or []:
            assert set(ref) <= {"pattern", "kind", "resolver"}
            assert isinstance(ref.get("pattern"), str) and ref["pattern"]


def test_resources_facet_rides_authority_labels_only():
    rows = resources_facet(
        ["mattermost", "email"],
        authorities={"mattermost": "vaultwarden", "email": "env"},
    )
    by_name = {r["provider"]: r for r in rows}
    assert by_name["mattermost"]["credential_authority"] == "vaultwarden"
    assert by_name["email"]["credential_authority"] == "env"
    # unclaimed platform: the key rides as None (unclaimed, not invented)
    bare = resources_facet(["odoo"], authorities=None)
    assert bare[0]["credential_authority"] is None


def test_authority_slug_rejects_value_shapes():
    # the label contract: [a-z][a-z0-9_-]{0,23} — short lowercase slugs only.
    # An opaque secret value is either over-length or not the right charset.
    _slug = r"[a-z][a-z0-9_-]{0,23}"
    assert re.fullmatch(_slug, "vaultwarden")
    assert re.fullmatch(_slug, "env")
    assert not re.fullmatch(_slug, "some-super-secret-token-value-42")
    assert not re.fullmatch(_slug, "VW_BW_SESSION_TOKEN")  # not a lowercase slug
    assert not re.fullmatch(_slug, "Has-Upper")


def test_discovery_authority_change_flags_reauth(tmp_path):
    import json as _json
    import os as _os

    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
    from pixel_startup.capabilities.reconcile import discover_resources
    from pixel_startup.harnesses.hermes import HermesHomeAdapter
    from pixel_startup.persistence.db import Database
    from pixel_startup.persistence.store import AuditStore, TaskStore

    db = Database(tmp_path / "pix.db")
    db.migrate()
    audit = AuditStore(db)
    tasks = TaskStore(db)
    tasks.create(
        {
            "task_id": "task-disc-1",
            "kind": "g35.bootstrap",
            "objective": "discover resources",
            "operational_scope": "company",
            "requested_by": "owner",
            "assigned_employee_id": None,
            "status": "created",
            "correlation_id": "bootstrap",
            "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
        }
    )
    tasks.transition("task-disc-1", "authorized")

    home = tmp_path / "hermes-home"
    home.mkdir(exist_ok=True)
    (home / "gateway_state.json").write_text(
        _json.dumps(
            {
                "gateway_state": "running",
                "pid": _os.getpid(),
                "platforms": {
                    "mattermost": {"state": "connected", "credential_authority": "vaultwarden"}
                },
            }
        )
    )

    result = discover_resources(
        db, {"hermes": HermesHomeAdapter(hermes_home=str(home))}, audit, "task-disc-1"
    )
    assert result["resources"], result
    provider_id = result["resources"][0]["provider_id"]
    rec = ProviderLifecycleStore(db).get(provider_id)
    assert rec is not None
    assert rec["dimensions"]["credential_authority"] == "vaultwarden"
    assert not rec["dimensions"].get("authority_changed")


def test_discovery_flags_authority_change_not_substitution(tmp_path):
    import json as _json
    import os as _os

    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
    from pixel_startup.capabilities.reconcile import discover_resources
    from pixel_startup.harnesses.hermes import HermesHomeAdapter
    from pixel_startup.persistence.db import Database
    from pixel_startup.persistence.store import AuditStore, TaskStore

    db = Database(tmp_path / "pix.db")
    db.migrate()
    audit = AuditStore(db)
    tasks = TaskStore(db)
    tasks.create(
        {
            "task_id": "task-disc-2",
            "kind": "g35.bootstrap",
            "objective": "discover resources",
            "operational_scope": "company",
            "requested_by": "owner",
            "assigned_employee_id": None,
            "status": "created",
            "correlation_id": "bootstrap",
            "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
        }
    )
    tasks.transition("task-disc-2", "authorized")

    home = tmp_path / "hermes-home"
    home.mkdir(exist_ok=True)
    state = {"authority": "vaultwarden"}

    def adapter_for(authority: str) -> HermesHomeAdapter:
        (home / "gateway_state.json").write_text(
            _json.dumps(
                {
                    "gateway_state": "running",
                    "pid": _os.getpid(),
                    "platforms": {
                        "mattermost": {"state": "connected", "credential_authority": authority}
                    },
                }
            )
        )
        return HermesHomeAdapter(hermes_home=str(home))

    _ = state
    discover_resources(db, {"hermes": adapter_for("vaultwarden")}, audit, "task-disc-2")
    # a fresh AUTHORIZED row: a completed discover row never re-runs
    tasks.create(
        {
            "task_id": "task-disc-3",
            "kind": "g35.bootstrap",
            "objective": "discover resources",
            "operational_scope": "company",
            "requested_by": "owner",
            "assigned_employee_id": None,
            "status": "created",
            "correlation_id": "bootstrap",
            "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
        }
    )
    tasks.transition("task-disc-3", "authorized")
    result = discover_resources(db, {"hermes": adapter_for("env")}, audit, "task-disc-3")
    assert result["resources"], result
    provider_id = result["resources"][0]["provider_id"]
    rec = ProviderLifecycleStore(db).get(provider_id)
    assert rec is not None
    dims = rec["dimensions"]
    assert dims["authority_changed"] is True
    assert dims["authority_changed_from"] == "vaultwarden"
    # the record never pretends the swap was legitimate
    assert "credential_authority" in dims
