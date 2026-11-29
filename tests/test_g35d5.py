"""G35-D5: discovery evidence is durable — restart-surviving, merge-never-erase,
and anchored by a task evidence_ref pointing back at the authorized row."""

import json
import os

from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.harnesses.hermes import HermesHomeAdapter
from pixel_startup.main import create_app
from pixel_startup.persistence.db import Database
from pixel_startup.persistence.store import AuditStore, TaskStore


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


def _authorized_discover_row(db, tasks: TaskStore, task_id: str):
    tasks.create(
        {
            "task_id": task_id,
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
    # created AS authorized = the CHO's manual authorization is already on record


def _auth():
    return {"Authorization": "Bearer t"}


def test_restart_preserves_discovery_evidence(tmp_path):
    """E23 discipline for discovery: provider_records live in SQLite, so a
    full office restart keeps every record, dims and evidence_ref intact."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    data_dir = tmp_path / "data"
    settings = Settings(pixel_data_dir=str(data_dir), pixel_api_token="t", pixel_session_secret="s")
    hermes = _hermes_home(tmp_path, {"mattermost": {"state": "connected"}})
    db_path = None
    app = create_app(settings)
    with TestClient(app) as client:
        app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
        app.state.container.harness_adapters["hermes"] = hermes
        db_path = str(app.state.container.providers["db"].path)
        db = Database(db_path)
        tasks = TaskStore(db)
        _authorized_discover_row(db, tasks, "bootstrap-02-d-a")
        client.post(
            "/api/v1/org/discover", headers=_auth(), json={"task_id": "bootstrap-02-d-a"}
        ).json()
    # office fully down here; a brand-new process reopens the same data dir
    app2 = create_app(settings)
    with TestClient(app2) as client2:
        store = ProviderLifecycleStore(Database(db_path))
        rec = store.get("g35d.hermes.mattermost")
        assert rec is not None
        assert rec["state"] == "discovered" and rec["scope"] == "company"
        dims = rec["dimensions"]
        assert dims["evidence_ref"] == "task:bootstrap-02-d-a"
        assert dims["suggested_scope_proposal"] == "unclassified"
        assert client2.get("/api/v1/org/queue", headers=_auth()).status_code == 200


def test_changed_census_merges_and_never_erases(tmp_path):
    """A platform that vanishes keeps its record (absence is not deletion
    evidence); a new platform lands as its own record — history intact."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    first = _hermes_home(tmp_path, {"mattermost": {"state": "connected"}})
    with TestClient(app):
        app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
        app.state.container.harness_adapters["hermes"] = first
        db = Database(str(app.state.container.providers["db"].path))
        tasks = TaskStore(db)
        _authorized_discover_row(db, tasks, "bootstrap-02-d-b")
        audit = AuditStore(db)
        from pixel_startup.capabilities.reconcile import discover_resources

        r1 = discover_resources(db, app.state.container.harness_adapters, audit, "bootstrap-02-d-b")
        assert [x["resource"] for x in r1["resources"]] == ["mattermost"]
        first_checked = ProviderLifecycleStore(db).get("g35d.hermes.mattermost")
        assert first_checked is not None
        original_checked_at = first_checked["dimensions"]["checked_at"]
        # census changes: mattermost disconnects, paperless connects — the
        # platform file the harness reports is the ONLY source of change
        second = _hermes_home(tmp_path, {"paperless": {"state": "connected"}})
        app.state.container.harness_adapters["hermes"] = second
        _authorized_discover_row(db, tasks, "bootstrap-02-d-c")
        r2 = discover_resources(db, app.state.container.harness_adapters, audit, "bootstrap-02-d-c")
        assert [x["resource"] for x in r2["resources"]] == ["paperless"]
        store = ProviderLifecycleStore(db)
        mattermost = store.get("g35d.hermes.mattermost")
        paperless = store.get("g35d.hermes.paperless")
        assert mattermost is not None and paperless is not None
        # evidence merge, never erase: the vanished claim keeps its record and
        # its original checked_at (a later reconciliation decides its fate)
        assert mattermost["dimensions"]["checked_at"] == original_checked_at
        assert paperless["dimensions"]["evidence_ref"] == "task:bootstrap-02-d-c"
