"""G35-E8: organizational queue integration for E-track facts.

- Gap rows on the org queue carry the configuration dependency (payload
  extraction only): required capability, candidate resources, authorization
  requirement, verification plan. CHO decisions stay in the approvals table.
- The providers projection exposes available/missing capabilities and
  evidence freshness (checked_at) per resource.
- Worker activity is UNCHANGED by the existence of a configuration-gap task:
  gap rows sit at status 'created' and are never dispatched.
"""

import os
from contextlib import contextmanager

from test_g35d4 import Database, OpenClawOffline, _hermes_home

_AUTH = {"Authorization": "Bearer t"}

_OPENPROJECT = {
    "openproject": {
        "state": "connected",
        "operations": ["read_work_packages"],
        "capabilities": {"api_access": "available", "smtp": "missing"},
    },
    "mailrelay": {
        "state": "connected",
        "operations": ["relay_smtp"],
        "capabilities": {"smtp": "available"},
    },
}


def _db(tmp_path):
    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


@contextmanager
def _discovered_app(tmp_path, platforms, row_id):
    """Lifespan runs ONCE; discover inside it; yields the LIVE client (a
    second TestClient enter would re-run qualification and double-register
    the JS office provider)."""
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

    with TestClient(app) as client:
        app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
        app.state.container.harness_adapters["hermes"] = _hermes_home(tmp_path, platforms)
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
        discover_resources(db, app.state.container.harness_adapters, AuditStore(db), row_id)
        yield client, db


def test_gap_dependency_visible_on_org_queue(tmp_path):
    with _discovered_app(tmp_path, _OPENPROJECT, "e8-row") as (client, db):
        items = client.get("/api/v1/org/queue", headers=_AUTH).json()["items"]
        gap_row = next(x for x in items if x["kind"] == "g35.gap")
        gap = gap_row["gap"]
        assert gap["required_capability"] == "smtp"
        assert gap["resource"] == "g35d.hermes.openproject"
        assert gap["candidate_resources"][0]["provider_id"] == "g35d.hermes.mailrelay"
        assert gap["authorization"] == "required: execution-owner capability grant"
        assert "G35-I/J" in gap["verification"]  # verification plan stated
        assert gap_row["required_action"]  # status-derived, deterministic


def test_providers_projection_shows_capabilities_and_freshness(tmp_path):
    with _discovered_app(tmp_path, _OPENPROJECT, "e8-row-2") as (client, db):
        providers = client.get("/api/v1/providers", headers=_AUTH).json()["providers"]
        op = next(p for p in providers if p["provider_id"] == "g35d.hermes.openproject")
        caps = op["dimensions"]["capabilities_reported"]
        assert caps["api_access"] == "available" and caps["smtp"] == "missing"
        assert op["dimensions"]["checked_at"]  # evidence freshness visible
        assert op["dimensions"]["evidence_ref"] == "task:e8-row-2"


def test_gap_task_never_alters_worker_activity(tmp_path):
    with _discovered_app(tmp_path, _OPENPROJECT, "e8-row-3") as (client, db):
        first = client.post("/api/v1/org/bootstrap", headers=_AUTH).json()
        assert len(first["created"]) == 9  # fresh office: queue is built once
        replay = client.post("/api/v1/org/bootstrap", headers=_AUTH).json()
        assert replay["created"] == [] and replay["reused"] == 9  # gap row changed nothing
        audits = db.conn.execute("SELECT actor, action FROM audit_events").fetchall()
        gap_audits = [a for a in audits if "gap" in str(a["action"])]
        assert all(a["action"] == "dependency.scan" for a in gap_audits)  # scan only
        dispatched = [a for a in audits if "dispatch" in str(a["action"])]
        assert dispatched == []  # gap rows never cause dispatch work
