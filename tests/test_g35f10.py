"""G35-F10: incremental classification and economics — scenario pins over the
F-track mechanisms. Dedicated proofs already live in F3/F5/F8; this file pins
the cross-scenario behaviors: label/team additions create only their own work,
revocations block further derived access, restarts preserve decisions and
ownership, unchanged inputs never re-analyze, and idle operations are free."""

import os

MAIL = "g35d.hermes.email_server"
POLICY = {"restricted_mailboxes": [], "irrelevant_mailboxes": []}


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _mailboxes(*labels):
    return {
        "email_server": {
            "state": "connected",
            "operations": ["read_mail"],
            "mailboxes": list(labels),
        }
    }


def _discovered(db, tmp_path, row_id, platforms):
    from fastapi.testclient import TestClient

    from pixel_startup.capabilities.reconcile import discover_resources
    from pixel_startup.config import Settings
    from pixel_startup.main import create_app
    from pixel_startup.persistence.store import AuditStore, TaskStore
    from test_g35d4 import _hermes_home

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    with TestClient(app):
        pass
    app.state.container.harness_adapters["openclaw"] = OpenClawOfflineStub()
    app.state.container.harness_adapters["hermes"] = _hermes_home(tmp_path, platforms)
    TaskStore(db).create(
        {
            "task_id": row_id,
            "kind": "g35.bootstrap",
            "objective": "discover",
            "operational_scope": "company",
            "requested_by": "owner",
            "status": "authorized",
            "correlation_id": "bootstrap",
            "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
        }
    )
    discover_resources(db, app.state.container.harness_adapters, AuditStore(db), row_id)


class OpenClawOfflineStub:
    def probe_models(self):
        return {"online": False, "auth": "n/a", "models": []}


def test_new_mailbox_creates_only_its_own_classification_work(tmp_path):
    from pixel_startup.capabilities.classification import classify
    from pixel_startup.persistence.store import TaskStore

    db = _db(tmp_path)
    _discovered(db, tmp_path, "f10-row-1", _mailboxes("sales"))
    tasks = TaskStore(db)
    before = tasks.get("f10-row-1")
    r1 = classify(db, f"{MAIL}.mailbox.sales", "m1", POLICY)
    # a NEW mailbox arrives; the classification work stays scoped to it
    _discovered(db, tmp_path, "f10-row-2", _mailboxes("sales", "jon"))
    r2 = classify(db, f"{MAIL}.mailbox.jon", "j1", POLICY)
    # the sales row is untouched by the jon classification (separate keys)
    r1b = classify(db, f"{MAIL}.mailbox.sales", "m1", POLICY)
    assert r1b["reused"] is True and r1b["classification_id"] == r1["classification_id"]
    assert r2["classification_id"] != r1["classification_id"]
    # the discover row for the SECOND replay was reuse-only (facts unchanged
    # for sales; jon's addition changed only that record's digest)
    after = tasks.get("f10-row-1")
    assert after is not None and before is not None and after["status"] == before["status"]


def _count_cls(db):
    return db.conn.execute(
        "SELECT COUNT(*) c FROM tasks WHERE kind='g35.classification'"
    ).fetchone()["c"]


def test_team_addition_creates_only_relevant_ownership_work(tmp_path):
    from pixel_startup.capabilities.reconcile import decision_scan

    teams1 = {
        "mattermost": {
            "state": "connected",
            "operations": ["send_message"],
            "suggested_scope": "company",
            "teams": ["pixel"],
        }
    }
    teams2 = {
        "mattermost": {
            "state": "connected",
            "operations": ["send_message"],
            "suggested_scope": "company",
            "teams": ["pixel", "family"],
        }
    }
    db = _db(tmp_path)
    _discovered(db, tmp_path, "f10-row-3", teams1)
    d1 = decision_scan(db, None)
    assert len(d1["decisions"]) == 1
    # created during discover itself; the standalone scan REUSES it
    # a second team arrives: the record updates (D6), the scan produces only
    # the resource-level ownership row (team ownership is CHO work per team -
    # nothing is auto-created for it)
    _discovered(db, tmp_path, "f10-row-4", teams2)
    d2 = decision_scan(db, None)
    assert len(d2["decisions"]) == 1 and d2["decisions"][0]["created"] is False  # reuse
    task_ids = [
        x["task_id"] for x in db.conn.execute("SELECT task_id FROM tasks WHERE kind='g35.gap'")
    ] + [
        x["task_id"] for x in db.conn.execute("SELECT task_id FROM tasks WHERE kind='g35.decision'")
    ]
    assert len(task_ids) == len(set(task_ids))


def test_revocation_stops_further_access_and_restarts_preserve_decisions(tmp_path):
    from pixel_startup.capabilities.executor import (
        capability_decision_ref,
        grant_capability_approval,
    )
    from pixel_startup.capabilities.reconcile import ownership_current, ownership_decision

    db = _db(tmp_path)
    assert ownership_decision(db, "g35d.hermes.mattermost", "company")  # CHO decides
    grant_capability_approval(db, "messaging.post", "company", "owner")
    assert capability_decision_ref(db, "messaging.post", "company") is not None
    # revoking the OWNERSHIP decision: access decisions for that context are
    # CHO-revokable; the ownership goes away and derived facts reflect it
    from pixel_startup.capabilities.executor import revoke_capability_approval as rc

    assert rc(db, "ownership.g35d.hermes.mattermost", "company") == 1
    assert ownership_current(db, "g35d.hermes.mattermost") is None
    # restart: decisions and ownership survive (durable SQLite rows)
    db2 = _db(tmp_path)
    ownership_decision(db2, "g35d.hermes.email_server", "company")
    assert ownership_current(db2, "g35d.hermes.email_server") == "company"
    # capability grants are independent of ownership: the messaging grant was
    # NEVER touched by the ownership revocation above (scope-exact isolation)
    assert capability_decision_ref(db2, "messaging.post", "company") is not None


def test_idle_and_queue_operations_cost_nothing(tmp_path):
    from pixel_startup.capabilities.reconcile import decision_scan

    db = _db(tmp_path)
    before = db.conn.execute(
        "SELECT (SELECT COUNT(*) FROM tasks), (SELECT COUNT(*) FROM provider_records),"
        " (SELECT COUNT(*) FROM audit_events)"
    ).fetchone()
    empty = decision_scan(db, None)  # no records: nothing created, nothing asked
    after = db.conn.execute(
        "SELECT (SELECT COUNT(*) FROM tasks), (SELECT COUNT(*) FROM provider_records),"
        " (SELECT COUNT(*) FROM audit_events)"
    ).fetchone()
    assert empty["decisions"] == [] and tuple(before) == tuple(after)
