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

    home = tmp_path / "hermes-home"
    home.mkdir(exist_ok=True)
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

    def _authorized_row(task_id: str) -> None:
        tasks.create(
            {
                "task_id": task_id,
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
        tasks.transition(task_id, "authorized")

    def _body(authority: str) -> str:
        import json as _j
        import os as _o

        return _j.dumps(
            {
                "gateway_state": "running",
                "pid": _o.getpid(),
                "platforms": {
                    "mattermost": {"state": "connected", "credential_authority": authority}
                },
            }
        )

    _authorized_row("task-disc-2")
    discover_resources(db, {"hermes": adapter_for("vaultwarden")}, audit, "task-disc-2")
    # a fresh AUTHORIZED row: a completed discover row never re-runs
    _authorized_row("task-disc-3")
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
    # G37 closure: execution eligibility is INVALIDATED — lifecycle state
    # unavailable (legally reachable from any state, with a full recovery
    # walk) and authorization reverts to required.
    assert rec["state"] == "unavailable"
    assert dims["authorization"] is False

    # same authority re-asserted on a later authorized census: the flag
    # clears explicitly (recovered/revalidated), the binding is reusable.
    _authorized_row("task-disc-4")
    discover_resources(db, {"hermes": adapter_for("env")}, audit, "task-disc-4")
    rec = ProviderLifecycleStore(db).get(provider_id)
    assert rec is not None
    assert rec["dimensions"]["authority_changed"] is False
    assert rec["dimensions"]["credential_authority"] == "env"



def test_facet_drops_value_shaped_authority_labels():
    # closure verify 1: authority identifiers cannot carry secret values — the
    # shared chokepoint drops anything that is not a short lowercase slug.
    rows = resources_facet(
        ["mattermost"],
        authorities={"mattermost": "some-super-secret-token-value-42"},
    )
    assert rows[0]["credential_authority"] is None  # dropped, never stored
    ok = resources_facet(
        ["mattermost"],
        authorities={"mattermost": "vaultwarden"},
    )
    assert ok[0]["credential_authority"] == "vaultwarden"


def test_unclaimed_vs_declared_absence_distinct():
    # closure verify 4: None = unclaimed awareness; "none" = the harness
    # explicitly declares no external authority. Different data, and the
    # declared absence surfaces in the census while unclaimed does not.
    rows = resources_facet(["odoo", "mattermost"], authorities={"mattermost": "none"})
    by_name = {r["provider"]: r for r in rows}
    assert by_name["odoo"]["credential_authority"] is None
    assert by_name["mattermost"]["credential_authority"] == "none"


def test_rotation_within_authority_revalidates_targeted(tmp_path):
    """Closure verify 3+5: same authority, changed credential facts — the
    affected record refreshes; unrelated bindings stay byte-identical."""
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

    def _authorized_row(task_id: str) -> None:
        tasks.create(
            {
                "task_id": task_id,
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
        tasks.transition(task_id, "authorized")

    home = tmp_path / "hermes-home"
    home.mkdir(exist_ok=True)

    def _run(task_id: str, mm_caps: dict | None) -> dict:
        platforms: dict = {
            "mattermost": {"state": "connected", "credential_authority": "vaultwarden"},
            "odoo": {"state": "connected", "credential_authority": "env"},
        }
        if mm_caps is not None:
            platforms["mattermost"]["capabilities"] = mm_caps
        (home / "gateway_state.json").write_text(
            _json.dumps(
                {
                    "gateway_state": "running",
                    "pid": _os.getpid(),
                    "platforms": platforms,
                }
            )
        )
        _authorized_row(task_id)
        return discover_resources(
            db, {"hermes": HermesHomeAdapter(hermes_home=str(home))}, audit, task_id
        )

    store = ProviderLifecycleStore(db)
    _run("task-rot-1", None)
    mm = store.get("g35d.hermes.mattermost")
    odoo = store.get("g35d.hermes.odoo")
    assert mm and odoo
    mm_facts = mm["dimensions"]["facts_hash"]
    odoo_dims = dict(odoo["dimensions"])

    # rotation evidence rides the E5 capability facet (credentials -> available)
    _run("task-rot-2", {"credentials": "available"})
    mm2 = store.get("g35d.hermes.mattermost")
    odoo2 = store.get("g35d.hermes.odoo")
    assert mm2 and odoo2
    assert mm2["dimensions"]["facts_hash"] != mm_facts  # targeted refresh happened
    assert mm2["dimensions"]["authority_changed"] is False  # same authority: no flag
    assert odoo2["dimensions"]["facts_hash"] == odoo_dims["facts_hash"]
    assert odoo2["dimensions"] == odoo_dims  # unrelated binding byte-identical
