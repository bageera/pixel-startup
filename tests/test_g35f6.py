"""G35-F6: Mattermost organizational boundaries — team labels are identity
evidence only; ownership is per-team; channel/team NAMES never imply
authorization; business and household teams stay isolated; instance ownership
never grants team access; no provisioning anywhere (E7 pins hold)."""

import os

from test_g35d4 import OpenClawOffline, _hermes_home

MATTERMOST = {
    "mattermost": {
        "state": "connected",
        "operations": ["read_channels", "read_history", "search", "send_message"],
        "instance": "main",
        "teams": ["pixel", "family", "company_ish_decoy"],
    }
}


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _discovered(db, tmp_path, row_id):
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
    with TestClient(app):
        pass
    app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
    app.state.container.harness_adapters["hermes"] = _hermes_home(tmp_path, MATTERMOST)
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
    return app, db


def test_team_labels_recorded_with_junk_dropped(tmp_path):
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    db = _db(tmp_path)
    _discovered(db, tmp_path, "f6-row")
    rec = ProviderLifecycleStore(db).get("g35d.hermes.mattermost")
    assert rec is not None
    assert rec["dimensions"]["teams_reported"] == ["company_ish_decoy", "family", "pixel"]


def test_team_ownership_is_per_team_and_never_name_inferred(tmp_path):
    from pixel_startup.capabilities.executor import capability_decision_ref
    from pixel_startup.capabilities.reconcile import ownership_decision

    db = _db(tmp_path)
    res = "g35d.hermes.mattermost"
    ownership_decision(db, res, "company")  # the INSTANCE is company-owned
    pixel = ownership_decision(db, f"{res}.team.pixel", "company")
    family = ownership_decision(db, f"{res}.team.family", "household")
    assert pixel and family and pixel != family
    # instance ownership grants NOTHING at team level...
    assert capability_decision_ref(db, f"{res}.team.company_ish_decoy", "company") is None
    # ...and a NAME is never authorization: the decoy team named like the
    # company scope has no decision and stays unauthorized until the CHO acts
    # (there is no code path granting from names - only ownership_decision).
