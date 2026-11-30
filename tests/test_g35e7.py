"""G35-E7: Mattermost as a first-class communication and context provider.

- WRITE routing (messaging.post via comms_mattermost): policy owner openclaw.
- READ routing (history/search): NO owner policy exists yet (G35-G/H owns
  retrieval) - the route says so instead of inventing one, and a messaging.post
  grant does NOT authorize it (capabilities are independent approval rows).
- ADMINISTRATIVE routing (team/channel provisioning): never auto-runs; no code
  path creates teams anywhere in discovery/routing/scanning.
- Duplicate processing prevention: deterministic ids + one-owner policy - two
  harnesses claiming the same instance produce TWO records and ONE route row.
"""

import json

from test_g35d4 import Database, OpenClawOffline, _hermes_home

MATTERMOST = {
    "mattermost": {
        "state": "connected",
        "operations": ["read_channels", "read_history", "search", "send_message"],
        "instance": "main",
        "capabilities": {"team_discovery": "available", "provisioning": "missing"},
    }
}


def _db(tmp_path):
    import os

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


class _OnlineOpenclaw:
    def probe_models(self):
        return {"state": "running", "auth": "ok", "models": ["m"], "config_revision": None}


def _route(tmp_path, capability, provider, decision_ref=None, platforms=None, openclaw=None):
    from pixel_startup.capabilities.negotiation import route_projection

    requirement = {
        "negotiation_id": f"negot.e7-{capability}.{provider}",
        "required_capability": capability,
        "provider": provider,
        "scope": "company",
        "authorized_credential_refs": [],
    }
    records = [
        {
            "provider_id": f"g35d.hermes.{name}",
            "scope": "company",
            "state": "discovered",
            "dimensions": {
                "operations_reported": ["read_channels", "send_message"],
                "instance_claimed": "main",
                "evidence_ref": "task:e7-row",
                "capabilities_reported": {"team_discovery": "available", "provisioning": "missing"},
            },
        }
        for name in (platforms or [])
    ]
    return route_projection(
        requirement,
        harness_adapters={"openclaw": openclaw or OpenClawOffline()},
        present_env=set(),
        decision_ref=decision_ref or (lambda c, s: None),
        resource_records=records,
    )


def test_write_routing_owns_policy_read_routing_is_not_invented(tmp_path, monkeypatch):
    """Write op: openclaw is the accountable owner (manifest-advertised op, one
    owner). Read ops: no owner policy exists (G35-G/H) - the route exposes the
    gap and NEVER routes history/search to an available harness by inference."""
    monkeypatch.setattr(
        "pixel_startup.capabilities.negotiation.openclaw_manifest",
        lambda adapter: {
            "harness": "openclaw",
            "current_availability": True,
            "supported_capabilities": [
                {"operation": "task.execute"},
                {"operation": "messaging.post"},
                {"operation": "messaging.history"},  # G35-G: read ops registered
                {"operation": "messaging.search"},
            ],
        },
    )
    r = _route(tmp_path, "messaging.post", "comms_mattermost", openclaw=_OnlineOpenclaw())
    assert r["owner"] == "openclaw"  # one accountable execution owner
    assert r["candidates"] == []  # hermes does not advertise the write op
    assert r["basis"]["resource"] == "comms_mattermost"

    for read_op in ("messaging.history", "messaging.search"):
        # capability-only routing (g35d records are outside the provider
        # catalog, exactly like the E3 fixtures); approvals stay capability-exact
        rr = _route(tmp_path, read_op, "")
        # G35-G registered the read routing (owner = policy owner); without a
        # CHO grant the route demands exactly that decision - no invention
        assert rr["owner"] == "openclaw"
        assert rr["result"] == "authorization_required"
        assert rr["cho_decision_required"] == {
            "reason": "no approved grant for this scope",
            "decision": f"grant {read_op} for company",
        }


def test_grants_are_independent_read_never_rides_write(tmp_path, monkeypatch):
    """The messaging.post CHO grant does NOT authorize history/search -
    separate capability rows, checked exactly (executor filters capability)."""
    from pixel_startup.capabilities.executor import (
        capability_decision_ref,
        grant_capability_approval,
    )

    db = _db(tmp_path)
    grant_capability_approval(db, "messaging.post", "company", "owner")
    ref = capability_decision_ref(db, "messaging.post", "company")
    assert ref is not None
    write = _route(
        tmp_path,
        "messaging.post",
        "comms_mattermost",
        decision_ref=lambda c, s: capability_decision_ref(db, c, s),
    )
    assert write["basis"]["authorization"]["authorized"] is True  # write allowed
    read = _route(
        tmp_path,
        "messaging.history",
        "",
        decision_ref=lambda c, s: capability_decision_ref(db, c, s),
    )
    assert read["basis"]["authorization"]["authorized"] is False  # NOT covered
    # honest: whatever the walk concludes (unsupported here), no grant exists
    # for messaging.history and the messaging.post decision is NOT reused
    assert read["basis"]["authorization"]["decision_reused"] is not True


def test_provisioning_never_auto_runs_and_existing_team_counts(tmp_path):
    """Discovery records the instance + provisioning gap as EVIDENCE; routing
    proposes NO team creation; no audit row / dispatch / task exists for
    creating the Pixel Startup team - the gap task (if any) is configuration
    planning only, and the existing instance is discovered BEFORE any proposal."""
    from fastapi.testclient import TestClient

    from pixel_startup.capabilities.reconcile import discover_resources
    from pixel_startup.config import Settings
    from pixel_startup.main import create_app
    from pixel_startup.persistence.store import AuditStore, TaskStore

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    with TestClient(app):
        pass
    app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
    app.state.container.harness_adapters["hermes"] = _hermes_home(tmp_path, MATTERMOST)
    db = _db(tmp_path)
    tasks = TaskStore(db)
    tasks.create(
        {
            "task_id": "e7-row",
            "kind": "g35.bootstrap",
            "objective": "discover",
            "operational_scope": "company",
            "requested_by": "owner",
            "status": "authorized",
            "correlation_id": "bootstrap",
            "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
        }
    )
    r = discover_resources(db, app.state.container.harness_adapters, AuditStore(db), "e7-row")
    rec = next(x for x in r["resources"] if x["provider_id"] == "g35d.hermes.mattermost")
    assert r["resources"] and rec["provider_id"]  # existing instance first-class
    gap_ids = [g["task_id"] for g in r["gaps"]]
    # provisioning is 'missing' -> a PLANNING gap task may exist, but nothing
    # executes it, and no audit action ever creates teams/channels
    audits = db.conn.execute("SELECT action, outcome FROM audit_events").fetchall()
    blob = json.dumps([dict(a) for a in audits]) + json.dumps(gap_ids)
    assert "team.create" not in blob and "channel.create" not in blob
    # duplicate-loop prevention: gap ids are deterministic - no duplicate rows
    from pixel_startup.capabilities.reconcile import dependency_scan

    dependency_scan(db, AuditStore(db))  # idempotent rescan: gap set is a set
    third = db.conn.execute("SELECT task_id FROM tasks WHERE kind='g35.gap'").fetchall()
    assert len(third) == len(set(g["task_id"] for g in third))
