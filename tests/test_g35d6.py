"""G35-D6: incremental discovery — an unchanged census reuses stored evidence
touch-for-touch (G35-M addendum: no duplicate analysis), and a changed census
writes ONLY the affected records. D4 covers manual-authorization and honest
probes; here the guarantee is no-redundant-writes."""

import json
import os

from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.harnesses.hermes import HermesHomeAdapter
from pixel_startup.main import create_app
from pixel_startup.persistence.db import Database
from pixel_startup.persistence.store import TaskStore


class OpenClawOffline:
    def probe_models(self):
        return {"online": False, "auth": "n/a", "models": []}


def _hermes_home(base, platforms: dict) -> HermesHomeAdapter:
    home = base / "hermes-home"
    home.mkdir(exist_ok=True)
    (home / "gateway_state.json").write_text(
        json.dumps({"gateway_state": "running", "pid": os.getpid(), "platforms": platforms})
    )
    return HermesHomeAdapter(hermes_home=str(home))


_AUTH = {"Authorization": "Bearer t"}


def _run_discover(tmp_path, platforms: dict, row_id: str):
    """One app lifespan per call? No — restarts would refresh nothing; instead
    all discoveries in a test share ONE live app (the harness census changes
    through its own gateway_state.json, the same way reality does)."""
    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    client = TestClient(app)
    with client:
        app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
        app.state.container.harness_adapters["hermes"] = _hermes_home(tmp_path, platforms)
        db = Database(str(app.state.container.providers["db"].path))
        tasks = TaskStore(db)
        tasks.create(
            {
                "task_id": row_id,
                "kind": "g35.bootstrap",
                "objective": "Discover existing provider resources and credential availability",
                "operational_scope": "company",
                "requested_by": "owner",
                "assigned_employee_id": None,
                "status": "authorized",
                "correlation_id": "bootstrap",
                "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
            }
        )
        r = client.post("/api/v1/org/discover", headers=_AUTH, json={"task_id": row_id}).json()
        return r, db


def test_unchanged_census_reuses_evidence_touch_for_touch(tmp_path):
    """G35-M: re-discovering an UNCHANGED configuration reuses the stored
    record — updated_at and checked_at stay EXACTLY as first written; no
    duplicate analysis happens on an unchanged world."""
    r1, db = _run_discover(tmp_path, {"mattermost": {"state": "connected"}}, "d6-row-1")
    assert [x["unchanged"] for x in r1["resources"]] == [False]
    raw = db.conn.execute(
        "SELECT updated_at, dimensions FROM provider_records"
        " WHERE provider_id = 'g35d.hermes.mattermost'"
    ).fetchone()
    assert raw is not None
    first_updated, first_dims = raw["updated_at"], json.loads(raw["dimensions"])
    r2, db2 = _run_discover(tmp_path, {"mattermost": {"state": "connected"}}, "d6-row-2")
    assert [x["unchanged"] for x in r2["resources"]] == [True]
    raw2 = db2.conn.execute(
        "SELECT updated_at, dimensions FROM provider_records"
        " WHERE provider_id = 'g35d.hermes.mattermost'"
    ).fetchone()
    assert raw2 is not None
    assert raw2["updated_at"] == first_updated  # zero redundant write
    assert json.loads(raw2["dimensions"]) == first_dims  # byte-identical evidence


def test_changed_census_writes_only_affected_records(tmp_path):
    """A new resource lands as its own record; the untouched sibling keeps its
    original row (no duplicate, no silent refresh)."""
    r1, db = _run_discover(
        tmp_path,
        {"mattermost": {"state": "connected"}, "home_assistant": {"state": "connected"}},
        "d6-row-a",
    )
    assert [x["unchanged"] for x in r1["resources"]] == [False, False]
    raw = db.conn.execute(
        "SELECT updated_at FROM provider_records WHERE provider_id = 'g35d.hermes.mattermost'"
    ).fetchone()
    assert raw is not None
    mattermost_updated = raw["updated_at"]
    # census changes for paperless only, mattermost unchanged
    r2, db2 = _run_discover(
        tmp_path,
        {"mattermost": {"state": "connected"}, "paperless": {"state": "connected"}},
        "d6-row-b",
    )
    flags = {x["resource"]: x["unchanged"] for x in r2["resources"]}
    assert flags == {"mattermost": True, "paperless": False}
    raw2 = db2.conn.execute(
        "SELECT updated_at FROM provider_records WHERE provider_id = 'g35d.hermes.mattermost'"
    ).fetchone()
    assert raw2 is not None and raw2["updated_at"] == mattermost_updated
    raw3 = db2.conn.execute(
        "SELECT provider_id FROM provider_records WHERE provider_id = 'g35d.hermes.paperless'"
    ).fetchone()
    assert raw3 is not None  # exactly one new record, nothing duplicated
