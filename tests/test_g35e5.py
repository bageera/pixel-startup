"""G35-E5: partial service maturity - independent per-capability states on one
resource. Fixture: OpenProject-shaped claims (api access available, project
management available, partial CRM, SMTP unknown, outbound notifications
unverified). Missing SMTP never downgrades working API capabilities; absent
claims stay unknown (never inferred from missing fields); junk states drop."""

import os

from test_g35d4 import OpenClawOffline, _hermes_home

OPENPROJECT = {
    "openproject": {
        "state": "connected",
        "operations": ["read_work_packages", "read_projects", "create_work_package"],
        "capabilities": {
            "api_access": "available",
            "project_management": "available",
            "crm": "available",
            "smtp": "unknown",
            "outbound_notifications": "unverified",
        },
    }
}


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _app(tmp_path):
    from pixel_startup.config import Settings
    from pixel_startup.main import create_app

    return create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )


def test_partial_maturity_states_stay_independent(tmp_path):
    """The resource records ALL claimed capability states; smtp unknown and
    notifications unverified coexist with api_access available - nothing is
    downgraded or inferred from the missing configuration."""
    from fastapi.testclient import TestClient

    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
    from test_g35d4 import _stack, enter  # noqa: F401 (_stack/enter wired below)

    app = _app(tmp_path)
    with TestClient(app):
        pass  # lifespan: replaces default adapters; wire stubs AFTER startup
    app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
    app.state.container.harness_adapters["hermes"] = _hermes_home(tmp_path, OPENPROJECT)
    db = _db(tmp_path)
    from pixel_startup.capabilities.reconcile import discover_resources
    from pixel_startup.persistence.store import AuditStore, TaskStore

    tasks = TaskStore(db)
    tasks.create(
        {
            "task_id": "e5-row",
            "kind": "g35.bootstrap",
            "objective": "discover",
            "operational_scope": "company",
            "requested_by": "owner",
            "status": "authorized",
            "correlation_id": "bootstrap",
            "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
        }
    )
    r = discover_resources(db, app.state.container.harness_adapters, AuditStore(db), "e5-row")
    rec = ProviderLifecycleStore(db).get("g35d.hermes.openproject")
    assert rec is not None
    caps = rec["dimensions"]["capabilities_reported"]
    assert caps == {
        "api_access": "available",
        "crm": "available",
        "outbound_notifications": "unverified",
        "project_management": "available",
        "smtp": "unknown",
    }
    assert rec["state"] == "discovered"  # partially operational is still a resource
    assert rec["dimensions"]["operations_reported"][0] == "create_work_package"
    assert [x["provider_id"] for x in r["resources"]] == ["g35d.hermes.openproject"]


def test_junk_capability_states_are_dropped(tmp_path):
    """Only the fixed enum {available, missing, unknown, unverified} with
    lowercase dotted names passes; junk values cannot smuggle through."""

    hermes = _hermes_home(
        tmp_path,
        {
            "openproject": {
                "state": "connected",
                "capabilities": {
                    "api_access": "available",
                    "SECRET_TOKEN": "available",
                    "smtp config": "missing",
                    "smtp": "HARD-CODED=value",
                },
            }
        },
    )
    m = hermes.probe()
    adapter = type("A", (), {"probe": staticmethod(lambda: m)})()
    from pixel_startup.capabilities.negotiation import hermes_manifest as hm

    manifest = hm(adapter)
    caps = manifest["resources"][0]["capabilities"]
    assert caps == {"api_access": "available"}
    blob = str(manifest)
    assert "SECRET_TOKEN" not in blob and "HARD-CODED" not in blob and "smtp config" not in blob
