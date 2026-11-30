"""G35-E6: cross-service dependency awareness — a gap task exists ONLY where a
resource CLAIMS a capability 'missing' (unknown stays unknown, no invented
gap); candidates are other discovered resources claiming the capability
'available'; the durable g35.gap TaskStore row has a deterministic id so
repeated discovery REUSES it; the scan never configures, never sends test
messages, and candidate credentials never imply relay authorization."""

import os

from test_g35d4 import Database, OpenClawOffline, _hermes_home

OPENPROJECT_GAPS = {
    "openproject": {
        "state": "connected",
        "operations": ["read_work_packages"],
        "capabilities": {
            "api_access": "available",
            "project_management": "available",
            "smtp": "missing",
        },
    },
    "mailrelay": {
        "state": "connected",
        "operations": ["relay_smtp"],
        "capabilities": {"smtp": "available"},
    },
}

_OPENPROJECT_UNKNOWN = {
    "openproject": {
        "state": "connected",
        "operations": ["read_work_packages"],
        "capabilities": {"api_access": "available", "smtp": "unknown"},
    }
}


def _db(tmp_path):
    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _discover(tmp_path, platforms, row_id):
    from fastapi.testclient import TestClient

    from pixel_startup.capabilities.reconcile import discover_resources
    from pixel_startup.config import Settings
    from pixel_startup.main import create_app
    from pixel_startup.persistence.store import AuditStore

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    with TestClient(app):
        pass  # stubs wired AFTER lifespan (create_app replaces defaults)
    app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
    app.state.container.harness_adapters["hermes"] = _hermes_home(tmp_path, platforms)
    db = _db(tmp_path)
    from pixel_startup.persistence.store import TaskStore

    tasks = TaskStore(db)
    tasks.create(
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
    return r, db


def _gap_count(db, kind="g35.gap"):
    rows = db.conn.execute("SELECT task_id FROM tasks WHERE kind = ?", (kind,)).fetchall()
    return [r["task_id"] for r in rows]


def test_missing_capability_creates_durable_gap_task_with_candidate(tmp_path):
    r, db = _discover(tmp_path, OPENPROJECT_GAPS, "e6-row-1")
    gaps = r["gaps"]
    assert len(gaps) == 1
    gap = gaps[0]
    assert gap["gap"]["required_capability"] == "smtp"
    assert gap["gap"]["resource"] == "g35d.hermes.openproject"
    # existing-service-satisfies-missing-service: the mailrelay is THE candidate
    assert gap["gap"]["candidate_resources"] == [
        {
            "provider_id": "g35d.hermes.mailrelay",
            "instance": None,
            "evidence_ref": "task:e6-row-1",
        }
    ]
    assert gap["gap"]["credential_refs"] == []  # decided later (G35-I/J), names only
    assert "NOT performed" in gap["gap"]["note"] and "relay authorization" in gap["gap"]["note"]
    # durable TaskStore row with a deterministic id, visible like every other row
    from pixel_startup.persistence.store import TaskStore

    row = TaskStore(db).get(gap["task_id"])
    assert row is not None and row["kind"] == "g35.gap" and row["status"] == "created"
    gap_id = gap["task_id"]
    # replay: a SECOND discover (re-identified row) REUSES the same task
    r2, _ = _discover(tmp_path, OPENPROJECT_GAPS, "e6-row-2")
    assert len(r2["gaps"]) == 1
    assert r2["gaps"][0]["task_id"] == gap_id and r2["gaps"][0]["created"] is False
    assert _gap_count(db) == [gap_id]  # no duplicate gap tasks


def test_unknown_capability_creates_no_gap(tmp_path):
    """'unknown' (inaccessible config info) never invents a gap task."""
    r, db = _discover(tmp_path, _OPENPROJECT_UNKNOWN, "e6-row-u")
    assert r["gaps"] == []
    assert _gap_count(db) == []
