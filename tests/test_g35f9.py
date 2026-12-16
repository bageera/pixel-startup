"""G35-F9: cross-domain projection contract (CHO-only).

The projection aggregates existing TaskStore rows into scope-tagged summaries;
household rows are exposed ONLY through this CHO credential-gated contract
(workers have no consumer of it); company rows likewise stay out of any
household-only view; deadlines/conflicts are honestly empty (no data source;
prioritization stays G35-K); the whole projection is zero inference.
"""

import os

from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.main import create_app

_AUTH = {"Authorization": "Bearer t"}


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _app(tmp_path):
    return create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )


def _seed(db):
    from pixel_startup.persistence.store import TaskStore

    tasks = TaskStore(db)
    rows = [
        ("company", "g35.gap", "configure smtp for g35d.hermes.openproject", "created"),
        ("household", "g35.decision", "decide owner of g35d.hermes.familywiki", "created"),
        ("company", "delegation", "draft the release notes", "authorized"),
        ("household", "delegation", "renew family calendar subscription", "authorized"),
        ("company", "g35.bootstrap", "verified bootstrap step", "verified"),
    ]
    for i, (scope, kind, objective, status) in enumerate(rows):
        tasks.create(
            {
                "task_id": f"task.f9-{i}",
                "kind": kind,
                "objective": objective,
                "operational_scope": scope,
                "requested_by": "owner",
                "status": status,
                "correlation_id": "f9",
                "payload": {},
            }
        )


def test_contract_shape_and_scope_tagged_aggregates(tmp_path):
    app = _app(tmp_path)
    db = _db(tmp_path)
    _seed(db)
    with TestClient(app) as client:
        body = client.get("/api/v1/org/work-life", headers=_AUTH).json()
        assert body["audience"] == "cho-only" and body["contract_version"] == "f9.v1"
        s = body["sections"]
        assert {e["scope"] for e in s["business_commitments"]} == {"company"}
        assert {e["scope"] for e in s["household_commitments"]} == {"household"}
        assert len(s["pending_decisions"]) == 1  # household decision, CHO-targeted
        assert {e["scope"] for e in s["pending_decisions"]} == {"household"}
        # verified/terminal rows are NOT commitments
        assert all(e["ref"] != "task.f9-4" for e in s["business_commitments"])
        # honest zeros: no data sources yet (G35-K owns prioritization)
        assert s["upcoming_deadlines"] == [] and s["scheduling_conflicts"] == []


def test_projection_requires_the_cho_credential(tmp_path):
    app = _app(tmp_path)
    with TestClient(app) as client:
        assert client.get("/api/v1/org/work-life").status_code == 401  # fail closed
        assert (
            client.get(
                "/api/v1/org/work-life", headers={"Authorization": "Bearer wrong"}
            ).status_code
            == 401
        )
        assert client.get("/api/v1/org/work-life", headers=_AUTH).status_code == 200


def test_worker_surfaces_never_contain_cross_domain_content(tmp_path):
    """Queue rows are metadata; the household cross-domain summary exists solely
    behind the CHO route - there is no worker endpoint or payload that embeds
    household summaries (single route, credential-gated)."""
    from pixel_startup.capabilities.reconcile import router

    app = _app(tmp_path)
    db = _db(tmp_path)
    _seed(db)
    with TestClient(app) as client:
        queue = client.get("/api/v1/org/queue", headers=_AUTH).json()["items"]
        assert all("sections" not in x for x in queue)  # metadata projection only
        worklife = [
            r.path  # type: ignore[attr-defined] # APIRoute always has .path
            for r in router.routes
            if hasattr(r, "path") and "work-life" in getattr(r, "path", "")
        ]
        assert worklife == ["/api/v1/org/work-life"]  # single CHO-only route
