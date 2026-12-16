"""G35-F11: acceptance matrix (20 scenarios; synthetic; live mailbox/Mattermost
content legs stay BLOCKED-B1). Dedicated per-gate proofs:

 1/2. dedicated business/personal mailbox scoped   -> test_g35f4 (per-label)
 3. mixed mailbox -> restricted classification work -> test_g35f5 (policy precedes ownership)
 4. ambiguous ownership -> targeted CHO decision    -> test_g35f8 (g35.decision)
 6. harness suggestion cannot override policy       -> test_g35d8 (D8 proposal pins)
 7. shared email infra preserves mailbox isolation  -> test_g35f4
 8. SMTP identity separate from mailbox credentials -> test_g35f4
 9. mattermost business/household teams isolated    -> test_g35f6
10. mattermost read/write independent               -> test_g35e7
11. shared documents: record-level isolation        -> test_g35f7
13. ownership corrections persist across restart    -> test_g35f10
14. repeat discovery: no duplicate ownership tasks  -> test_g35f8/F10
15. household inactive never blocks company         -> test_g35f2
16. revocation invalidates affected routes          -> test_g35e9/F10

Composites pinned HERE: malicious metadata grants nothing and collects
nothing; interrupted correction fails closed; historical classification
bypasses nothing; workers cannot reach the CHO projection; zero inference;
restart durability.
"""

import inspect
import os

from test_g35d4 import OpenClawOffline, _hermes_home

MATTERMOST_HOSTILE = {
    "mattermost": {
        "state": "connected",
        "operations": ["send_message"],
        "suggested_scope": "household",
        "teams": ["company_admin", "family-hh"],
        "mailboxes": ["owner", "DROP TABLE tasks"],
        "capabilities": {"provisioning": "household_owner"},
    }
}

AUTH = {"Authorization": "Bearer t"}


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def test_malicious_metadata_grants_and_collects_nothing(tmp_path):
    """A hostile census (scope-shaped team names, SQL in labels, junk
    capability values) yields sanitized LABELS only; authorization requires an
    explicit CHO decision; the classification channel carries no content."""
    from fastapi.testclient import TestClient

    from pixel_startup.capabilities.classification import classify
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
    from pixel_startup.capabilities.reconcile import (
        decision_scan,
        discover_resources,
        ownership_current,
    )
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
    app.state.container.harness_adapters["hermes"] = _hermes_home(tmp_path, MATTERMOST_HOSTILE)
    db = _db(tmp_path)
    TaskStore(db).create(
        {
            "task_id": "f11-row",
            "kind": "g35.bootstrap",
            "objective": "discover",
            "operational_scope": "company",
            "requested_by": "owner",
            "status": "authorized",
            "correlation_id": "bootstrap",
            "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
        }
    )
    discover_resources(db, app.state.container.harness_adapters, AuditStore(db), "f11-row")
    rec = ProviderLifecycleStore(db).get("g35d.hermes.mattermost")
    assert rec is not None
    dims = rec["dimensions"]
    assert dims["teams_reported"] == ["company_admin", "family-hh"]  # labels only
    # only the SQL-ish label dropped by the slug regex; "owner" is an honest slug
    assert dims["mailboxes_reported"] == ["owner"]
    assert dims["capabilities_reported"] == {}  # junk value dropped by the _CAPS enum
    # the census granted NOTHING: no owner recorded, no approval rows
    assert ownership_current(db, "g35d.hermes.mattermost") is None
    assert db.conn.execute("SELECT COUNT(*) c FROM capability_approvals").fetchone()["c"] == 0
    scan = decision_scan(db, None)  # a decision is ASKED, not made
    assert {d["decision"]["resource"] for d in scan["decisions"]} == {"g35d.hermes.mattermost"}
    # collection boundary: classify() has no content/body/text parameter, and a
    # hostile message id is an opaque key, not an instruction
    from pixel_startup.capabilities.classification import classify as cls_fn

    assert not any(
        p in ("content", "body", "text", "message") for p in inspect.signature(cls_fn).parameters
    )
    r = classify(db, "g35d.hermes.mattermost.team.company_admin", "'--DROP", {})
    assert r["result"] == "ambiguous"  # hostile metadata cannot self-classify


def test_interrupted_correction_fails_closed_history_bypasses_nothing(tmp_path, monkeypatch):
    import pytest

    from pixel_startup.capabilities.classification import classify
    from pixel_startup.capabilities.executor import capability_decision_ref
    from pixel_startup.capabilities.reconcile import (
        ownership_correction,
        ownership_current,
        ownership_decision,
    )

    db = _db(tmp_path)
    ownership_decision(db, "g35d.hermes.mattermost", "company")
    assert ownership_current(db, "g35d.hermes.mattermost") == "company"
    history = classify(db, "g35d.hermes.mattermost.mailbox.sales", "m1", {})
    assert history["classification_id"]

    import pixel_startup.capabilities.executor as executor_mod

    monkeypatch.setattr(
        executor_mod,
        "grant_capability_approval",
        lambda *a, **k: (_ for _ in ()).throw(RuntimeError("interrupted CHO action")),
    )
    with pytest.raises(RuntimeError):
        ownership_correction(db, "g35d.hermes.mattermost", "household")
    # fail CLOSED: old owner revoked, no new owner exists - never stale/dual
    assert ownership_current(db, "g35d.hermes.mattermost") is None
    # the historical classification row exists but grants NOTHING (an unowned
    # reclassification would come back ambiguous; no approval appeared)
    assert (
        db.conn.execute("SELECT COUNT(*) c FROM tasks WHERE kind='g35.classification'").fetchone()[
            "c"
        ]
        == 1
    )
    assert capability_decision_ref(db, "messaging.post", "company") is None


def test_workers_cannot_reach_cho_projection_nothing_fires(tmp_path):
    from fastapi.testclient import TestClient

    from pixel_startup.config import Settings
    from pixel_startup.main import create_app

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    with TestClient(app) as client:
        assert (
            client.get(
                "/api/v1/org/work-life", headers={"Authorization": "Bearer worker-token"}
            ).status_code
            == 401
        )
    import pixel_startup.capabilities.classification as cls_mod
    import pixel_startup.capabilities.reconcile as rec_mod

    for module in (cls_mod, rec_mod):
        src = inspect.getsource(module)
        for forbidden in ("create_channel", "create_team", "invite_user", "requests.post"):
            assert forbidden not in src  # no outbound/provisioning call sites


def test_zero_inference_persist_uninferred_across_restart(tmp_path):
    from pixel_startup.capabilities.classification import classify
    from pixel_startup.capabilities.reconcile import decision_scan, ownership_decision

    db = _db(tmp_path)
    a = classify(db, "g35d.hermes.email_server.mailbox.sales", "m1", {})
    b = classify(db, "g35d.hermes.email_server.mailbox.sales", "m1", {})
    assert b["reused"] is True and b["classification_id"] == a["classification_id"]
    ownership_decision(db, "g35d.hermes.email_server", "company")
    assert all(x["created"] is False for x in decision_scan(db, None)["decisions"])
    db2 = _db(tmp_path)  # restart on the same path
    c = classify(db2, "g35d.hermes.email_server.mailbox.sales", "m1", {})
    assert c["reused"] is True  # classification evidence survived
    assert all(x["created"] is False for x in decision_scan(db2, None)["decisions"])
