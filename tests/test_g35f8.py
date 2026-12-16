"""G35-F8: CHO configuration decisions — unresolved ownership surfaces through
existing projections as TARGETED, idempotent decision rows (kind g35.decision,
deterministic id) instead of a repeated questionnaire; a recorded ownership
decision ENDS the pending state without re-asking; queue rows carry the
decision payload; decision rows are never dispatched."""

import os

from test_g35d4 import OpenClawOffline, _hermes_home

MATTERMOST_PROPOSED = {  # D8 harness scope suggestions -> pending CHO decisions
    "mattermost": {
        "state": "connected",
        "operations": ["send_message"],
        "suggested_scope": "company",
    },
    "familywiki": {"state": "connected", "operations": ["read"], "suggested_scope": "household"},
    "randomthing": {"state": "connected", "operations": ["ping"]},  # no proposal
}

_AUTH = {"Authorization": "Bearer t"}


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _discovered_app(tmp_path, row_id):
    """Contextmanager over ONE lifespan: discovered office -> (client, db)."""
    from contextlib import contextmanager

    @contextmanager
    def _run():
        from fastapi.testclient import TestClient

        from pixel_startup.capabilities.reconcile import discover_resources
        from pixel_startup.config import Settings
        from pixel_startup.main import create_app
        from pixel_startup.persistence.store import AuditStore, TaskStore

        app = create_app(
            Settings(
                pixel_data_dir=str(tmp_path / "data"),
                pixel_api_token="t",
                pixel_session_secret="s",
            )
        )
        with TestClient(app) as client:
            app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
            app.state.container.harness_adapters["hermes"] = _hermes_home(
                tmp_path, MATTERMOST_PROPOSED
            )
            db = _db(tmp_path)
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
            r = discover_resources(db, app.state.container.harness_adapters, AuditStore(db), row_id)
            yield client, db, r

    return _run()


def test_targeted_decision_rows_are_idempotent_and_resolve(tmp_path):
    from pixel_startup.capabilities.reconcile import decision_scan, ownership_decision

    with _discovered_app(tmp_path, "f8-row") as (client, db, r):
        ids = sorted(d["decision"]["resource"] for d in r["decisions"])
        assert ids == ["g35d.hermes.familywiki", "g35d.hermes.mattermost"]
        assert "g35d.hermes.randomthing" not in ids  # no proposal -> no decision work
        questions = {
            d["decision"]["resource"]: d["decision"]["suggested_question"] for d in r["decisions"]
        }
        assert "owns" in questions["g35d.hermes.mattermost"]  # ONE targeted question
        db2 = _db(tmp_path)
        r2 = decision_scan(db2, None)
        assert sorted(x["decision"]["resource"] for x in r2["decisions"]) == ids
        assert all(x["created"] is False for x in r2["decisions"])  # replay reuses
        # the CHO decides -> the pending state ENDS without re-asking
        ownership_decision(db, "g35d.hermes.mattermost", "company")
        r3 = decision_scan(db2, None)
        assert sorted(x["decision"]["resource"] for x in r3["decisions"]) == [
            "g35d.hermes.familywiki"
        ]
        task_ids = [
            x["task_id"]
            for x in db.conn.execute(
                "SELECT task_id FROM tasks WHERE kind='g35.decision'"
            ).fetchall()
        ]
        assert len(task_ids) == len(set(task_ids))  # never duplicated


def test_decision_rows_visible_on_queue_and_never_dispatched(tmp_path):
    with _discovered_app(tmp_path, "f8-row-2") as (client, db, r):
        items = client.get("/api/v1/org/queue", headers=_AUTH).json()["items"]
        drows = [x for x in items if x["kind"] == "g35.decision"]
        assert len(drows) == 2
        d = drows[0]["decision"]
        assert d["kind"] == "ownership" and d["proposed_scope"] in ("company", "household")
        assert d["note"].startswith("record scope stays unchanged")
        assert drows[0]["required_action"]
        # decision rows sit at 'created' forever until the CHO acts; nothing
        # dispatches them: no native execution, no uncertainty artifacts
        assert drows[0].get("native_execution_id") in (None, "")
