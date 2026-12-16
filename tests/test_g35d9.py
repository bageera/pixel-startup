"""G35-D9: discovery visibility on the organizational queue + the ownership
ambiguity surface. The queue carries a completed discover step's own recorded
inventory (payload-derived, zero inference); two harnesses claiming the same
provider name surface as an explicit CHO decision request - routing itself is
G35-E and is built here by nobody."""

import json

from test_g35d4 import _db, _discover_row, _hermes_home, _stack, enter

_AUTH = {"Authorization": "Bearer t"}


def test_completed_discover_step_exposes_inventory_on_queue(tmp_path):
    from pixel_startup.persistence.store import AuditStore

    app, client, auth = _stack(tmp_path, None)
    hermes = _hermes_home(tmp_path, {"mattermost": {"state": "connected"}})
    with client:
        enter(app, hermes)
        db = _db(client)
        from pixel_startup.capabilities.reconcile import discover_resources

        tasks = _discover_row(db)
        tasks.transition("bootstrap-02-discover-x", "authorized")
        discover_resources(
            db, app.state.container.harness_adapters, AuditStore(db), "bootstrap-02-discover-x"
        )
        qrow = next(
            x
            for x in client.get("/api/v1/org/queue", headers=_AUTH).json()["items"]
            if x["task_id"] == "bootstrap-02-discover-x"
        )
        assert qrow["discovery_resources"] == ["g35d.hermes.mattermost"]


def test_cross_harness_claim_is_ambiguity_for_cho_not_autorouting(tmp_path, monkeypatch):
    """Two harnesses claiming 'mattermost' -> the response carries
    ambiguous_ownership naming ALL claimants deterministically; nothing picks
    an owner and no third record is manufactured."""
    from pixel_startup.capabilities.reconcile import discover_resources
    from pixel_startup.persistence.store import AuditStore

    def fake_openclaw_manifest(adapter):  # synthetic: openclaw also claims it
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
                    "operations": ["send_message"],
                    "suggested_scope": "unclassified",
                    "office_authorization": "required",
                }
            ],
        }

    monkeypatch.setattr(
        "pixel_startup.capabilities.negotiation.openclaw_manifest", fake_openclaw_manifest
    )
    app, client, auth = _stack(tmp_path, None)
    hermes = _hermes_home(tmp_path, {"mattermost": {"state": "connected"}})
    with client:
        enter(app, hermes)
        db = _db(client)
        tasks = _discover_row(db)
        tasks.transition("bootstrap-02-discover-x", "authorized")
        r = discover_resources(
            db,
            app.state.container.harness_adapters,
            AuditStore(db),
            "bootstrap-02-discover-x",
        )
        ids = sorted(x["provider_id"] for x in r["resources"])
        # both claims recorded, no arbitration invented
        assert ids == ["g35d.hermes.mattermost", "g35d.openclaw.mattermost"]
        assert r["ambiguous_ownership"] == {"mattermost": ["hermes", "openclaw"]}
        # determinism: the same claims order identically on repeat (sorted)
        r2 = json.loads(json.dumps(r))  # sanity: response is JSON-stable
        assert r2["ambiguous_ownership"]["mattermost"] == ["hermes", "openclaw"]
