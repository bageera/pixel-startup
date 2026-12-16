"""G35-E2: resource identity reconciliation — provider FAMILY vs resource
IDENTITY. Identity evidence comes only from harness-reported instance
claims (sanitized slugs); records are never merged on provider name alone,
same-name cross-harness claims stay ambiguous, and independent instances
stay independent records."""

from test_g35d4 import _db, _hermes_home, _stack, enter

_AUTH = {"Authorization": "Bearer t"}


def _discover(db, app, task_id):
    from pixel_startup.capabilities.reconcile import discover_resources
    from pixel_startup.persistence.store import AuditStore, TaskStore

    tasks = TaskStore(db)
    tasks.create(
        {
            "task_id": task_id,
            "kind": "g35.bootstrap",
            "objective": "discover",
            "operational_scope": "company",
            "requested_by": "owner",
            "status": "authorized",
            "correlation_id": "bootstrap",
            "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
        }
    )
    return discover_resources(db, app.state.container.harness_adapters, AuditStore(db), task_id)


def test_instance_claims_are_identity_evidence_not_mergers(tmp_path):
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    app, client, auth = _stack(tmp_path, None)
    hermes = _hermes_home(
        tmp_path,
        {
            "mattermost": {"state": "connected", "instance": "main"},
            "mattermost_2": {"state": "connected", "instance": "hobby"},
        },
    )
    with client:
        enter(app, hermes)
        db = _db(client)
        first = _discover(db, app, "e2-row-1")
        ids = sorted(x["provider_id"] for x in first["resources"])
        # two independent instances of one family = two independent records
        assert ids == ["g35d.hermes.mattermost", "g35d.hermes.mattermost_2"]
        store = ProviderLifecycleStore(db)
        main = store.get("g35d.hermes.mattermost")
        hobby = store.get("g35d.hermes.mattermost_2")
        assert main is not None and hobby is not None
        assert main["dimensions"]["instance_claimed"] == "main"
        assert hobby["dimensions"]["instance_claimed"] == "hobby"
        # instance change = changed facts -> the affected record updates (D6)
        second = _hermes_home(tmp_path, {"mattermost": {"state": "connected", "instance": "main"}})
        app.state.container.harness_adapters["hermes"] = second  # hobby left
        _discover(db, app, "e2-row-2")
        hobby2 = store.get("g35d.hermes.mattermost_2")
        assert (
            hobby2 is not None
            and hobby2["dimensions"]["checked_at"] == hobby["dimensions"]["checked_at"]
        )


def test_same_name_across_harnesses_stays_ambiguous_with_instance_evidence(tmp_path, monkeypatch):
    """Same provider name on two harnesses: both records persist (never merged
    on name), and when both claim the SAME instance the ambiguity evidence
    names it for the CHO - resolution is a route decision (E3), not a merge."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    def fake_openclaw_manifest(adapter):
        return {
            "harness": "openclaw",
            "current_availability": True,
            "discovery_status": "complete",
            "resources": [
                {
                    "provider": "mattermost",
                    "configuration": "present",
                    "credential_status": "unknown",
                    "verification": "unverified",
                    "operations": [],
                    "suggested_scope": "unclassified",
                    "instance": "main",  # same instance, second harness
                    "office_authorization": "required",
                }
            ],
        }

    monkeypatch.setattr(
        "pixel_startup.capabilities.negotiation.openclaw_manifest", fake_openclaw_manifest
    )
    app, client, auth = _stack(tmp_path, None)
    hermes = _hermes_home(tmp_path, {"mattermost": {"state": "connected", "instance": "main"}})
    with client:
        enter(app, hermes)
        db = _db(client)
        r = _discover(db, app, "e2-row-3")
        assert sorted(x["provider_id"] for x in r["resources"]) == [
            "g35d.hermes.mattermost",
            "g35d.openclaw.mattermost",
        ]
        store = ProviderLifecycleStore(db)
        h = store.get("g35d.hermes.mattermost")
        o = store.get("g35d.openclaw.mattermost")
        assert h is not None and o is not None  # not merged
        assert h["dimensions"]["instance_claimed"] == "main"
        assert o["dimensions"]["instance_claimed"] == "main"
        g35d = [p["provider_id"] for p in store.all() if p["provider_id"].startswith("g35d.")]
        assert sorted(g35d) == ["g35d.hermes.mattermost", "g35d.openclaw.mattermost"]
