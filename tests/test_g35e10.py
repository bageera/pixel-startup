"""G35-E10: acceptance matrix (synthetic qualification; live legs stay
BLOCKED-B1). Each scenario's dedicated proof:

 1. one authorized harness routes      -> test_g35e3 (ready_for_verification)
 2. two harnesses, same op             -> test_g35e3 (policy owner + candidate)
 3. two instances, same provider       -> test_g35e2 (independent records)
 4. unauthorized harness advertises    -> test_g35e3 (excluded, unknown)
 5. preferred harness unavailable      -> THIS FILE (fallback candidate visible)
 6. uncertain prior execution          -> THIS FILE (routing never writes; side
    effects reconcile in the C-H1 track, test_g35d0)
 7. partially operational provider     -> test_g35e5 (independent states)
 8. API available, SMTP missing        -> test_g35e6 (gap without downgrade)
 9. SMTP infra = candidate dependency  -> test_g35e6 (candidate_resources)
10. gap task visible and durable       -> test_g35e8 (queue) + test_g35e6
11. repeat discovery: no duplicates    -> test_g35e6 (deterministic id reuse)
12. mattermost read/write independent  -> test_g35e7 (capability-exact grants)
13. business/household isolated        -> test_g35e9 (scope-exact approvals)
14. revocation invalidates routes      -> test_g35e9 (derived flip + history)
15. restart preserves valid routing    -> THIS FILE (composite, one data dir)
16. unchanged routing = zero inference -> test_g35e3 (byte-identical repeat)
"""

from test_g35d4 import OpenClawOffline, _hermes_home


class _OnlineOpenclaw:
    def probe_models(self):
        return {"state": "running", "auth": "ok", "models": ["m"], "config_revision": None}


def _db(tmp_path):
    import os

    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _requirement(nid="negot.e10"):
    return {
        "negotiation_id": nid,
        "required_capability": "task.execute",
        "provider": "",
        "scope": "company",
        "authorized_credential_refs": [],
    }


def _route(tmp_path, openclaw=None, decision_ref=None, requirement=None):
    from pixel_startup.capabilities.negotiation import route_projection

    hermes = _hermes_home(tmp_path, {"mattermost": {"state": "connected"}})
    decision = decision_ref or (lambda c, s: "approv.task.execute.company.x")
    return route_projection(
        requirement or _requirement(),
        harness_adapters={"openclaw": openclaw or OpenClawOffline(), "hermes": hermes},
        present_env=set(),
        decision_ref=decision,
    )


def test_preferred_unavailable_fallback_visible_never_used(tmp_path, monkeypatch):
    """Policy owner offline -> connectivity_blocked; the second harness
    advertising the op appears as a LISTED candidate. The route stays with the
    offline owner - no silent failover to an unaccountable harness."""
    monkeypatch.setattr(
        "pixel_startup.capabilities.negotiation.hermes_manifest",
        lambda adapter: {
            "harness": "hermes",
            "current_availability": True,
            "supported_capabilities": [{"operation": "task.execute"}],
        },
    )
    r = _route(tmp_path, openclaw=OpenClawOffline())
    assert r["owner"] == "openclaw"  # policy owner unchanged
    assert r["result"] == "connectivity_blocked"
    assert r["candidates"] == ["hermes"]  # fallback is INFORMATIONAL


def test_routing_never_writes_side_effects_or_rows(tmp_path):
    """Scenario 6: route derivation performs ZERO writes - uncertain prior
    executions are reconciled by the C-H1 track only (never by routing)."""
    from fastapi.testclient import TestClient

    from pixel_startup.config import Settings
    from pixel_startup.main import create_app

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    with TestClient(app):
        pass
    db = _db(tmp_path)
    before = db.conn.execute(
        "SELECT (SELECT COUNT(*) FROM tasks), (SELECT COUNT(*) FROM provider_records),"
        " (SELECT COUNT(*) FROM audit_events)"
    ).fetchone()
    r1 = _route(tmp_path, decision_ref=lambda c, s: None)
    r2 = _route(tmp_path, decision_ref=lambda c, s: None)
    after = db.conn.execute(
        "SELECT (SELECT COUNT(*) FROM tasks), (SELECT COUNT(*) FROM provider_records),"
        " (SELECT COUNT(*) FROM audit_events)"
    ).fetchone()
    assert tuple(before) == tuple(after)  # idle routing writes nothing
    assert r2["result"] == r1["result"]


def test_restart_preserves_decisions_records_and_routes(tmp_path):
    """Scenario 15: grants, lifecycle records and re-derived routes survive a
    full office restart on the same data dir."""
    import json as _json

    from fastapi.testclient import TestClient

    from pixel_startup.capabilities.executor import (
        capability_decision_ref,
        grant_capability_approval,
    )
    from pixel_startup.config import Settings
    from pixel_startup.main import create_app

    grant_capability_approval(_db(tmp_path), "task.execute", "company", "owner")

    def _route_after_restart(nid: str):
        app = create_app(
            Settings(
                pixel_data_dir=str(tmp_path / "data"),
                pixel_api_token="t",
                pixel_session_secret="s",
            )
        )
        with TestClient(app):
            pass
        db = _db(tmp_path)
        decision_ref = lambda c, s: capability_decision_ref(db, c, s)  # noqa: E731
        return _route(
            tmp_path,
            openclaw=_OnlineOpenclaw(),
            decision_ref=decision_ref,
            requirement=_requirement(nid),
        ), db

    r1, _ = _route_after_restart("negot.e10-a")
    assert r1["result"] == "ready_for_verification", r1
    ref = r1["basis"]["authorization"]["decision_ref"]
    assert ref and r1["basis"]["authorization"]["decision_reused"]

    # restart: NEW app, SAME data dir -> decisions and records persist
    r2, db2 = _route_after_restart("negot.e10-a-restart")
    assert r2["result"] == "ready_for_verification"
    assert r2["basis"]["authorization"]["decision_ref"] == ref  # SAME decision reused
    # the route facts are identical modulo the per-call negotiation id
    a1, a2 = _json.loads(_json.dumps(r1)), _json.loads(_json.dumps(r2))
    a1["requirement"].pop("negotiation_id")
    a2["requirement"].pop("negotiation_id")
    assert a1 == a2
