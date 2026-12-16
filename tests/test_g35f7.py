"""G35-F7: shared service boundaries — Paperless/Nextcloud/ChromaDB/Rundeck/
LiteLLM/email-delivery shaped records. Shared INFRASTRUCTURE never implies
shared records, credentials, or permissions: ownership context and capability
grants are separate decisions (scope-exact, independently revocable), and
OpenProject records stay within their established ownership."""

import os

from test_g35d4 import OpenClawOffline, _hermes_home

SHARED = {
    "paperless": {
        "state": "connected",
        "operations": ["search_documents", "read_document"],
        "capabilities": {"document_store": "available"},
    },
    "openproject": {
        "state": "connected",
        "operations": ["read_work_packages"],
        "capabilities": {"api_access": "available", "project_management": "available"},
    },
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
    app.state.container.harness_adapters["hermes"] = _hermes_home(tmp_path, SHARED)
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


def _records(db):
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    store = ProviderLifecycleStore(db)
    return {r["provider_id"]: r for r in store.all() if r["provider_id"].startswith("g35d.hermes.")}


def test_shared_infra_ownership_and_grants_are_separate_decisions(tmp_path):
    """The shared document store first-owned by company; moving its ownership
    to household is an explicit CHO correction. Capability grants stay
    scope-exact and independently revocable; NOTHING combines 'shared infra'
    with 'shared permissions' - household ownership does not authorize a
    company capability, and a company grant does not follow the new owner."""
    from pixel_startup.capabilities.executor import (
        capability_decision_ref,
        grant_capability_approval,
        revoke_capability_approval,
    )
    from pixel_startup.capabilities.reconcile import (
        ownership_correction,
        ownership_current,
        ownership_decision,
    )

    db = _db(tmp_path)
    _discovered(db, tmp_path, "f7-row")
    paperless = "g35d.hermes.paperless"
    assert paperless in _records(db)
    assert ownership_decision(db, paperless, "company") is not None
    assert ownership_decision(db, paperless, "household") is None  # no dual owners
    assert ownership_correction(db, paperless, "household") is not None
    assert ownership_current(db, paperless) == "household"
    # separate capability grant for company-purpose use (its own decision)
    grant_capability_approval(db, "document.read", "company", "owner")
    assert capability_decision_ref(db, "document.read", "company") is not None
    assert capability_decision_ref(db, "document.read", "household") is None
    # independent revocation: company grant gone, ownership untouched
    assert revoke_capability_approval(db, "document.read", "company") == 1
    assert capability_decision_ref(db, "document.read", "company") is None
    assert ownership_current(db, paperless) == "household"


def test_route_over_shared_infra_follows_capability_grants_only(tmp_path, monkeypatch):
    """Routing consults capability approvals (purpose+scope) — ownership
    context never substitutes for authorization, and resource identity stays
    in the basis so the CHO always sees what would be touched."""
    from pixel_startup.capabilities.executor import (
        capability_decision_ref,
        grant_capability_approval,
    )
    from pixel_startup.capabilities.negotiation import route_projection
    from pixel_startup.harnesses.hermes import HermesHomeAdapter

    db = _db(tmp_path)
    _discovered(db, tmp_path, "f7-row")
    recs = _records(db)
    grant_capability_approval(db, "document.read", "company", "owner")
    monkeypatch.setattr(
        "pixel_startup.capabilities.negotiation.hermes_manifest",
        lambda adapter: {"harness": "hermes", "current_availability": True},
    )
    hermes = HermesHomeAdapter(hermes_home=str(tmp_path / "hermes-home"))
    r = route_projection(
        {
            "negotiation_id": "negot.f7",
            "required_capability": "document.read",
            "provider": "paperless",
            "scope": "company",
            "authorized_credential_refs": [],
        },
        harness_adapters={"openclaw": OpenClawOffline(), "hermes": hermes},
        present_env=set(),
        decision_ref=lambda c, s: capability_decision_ref(db, c, s),
        resource_records=list(recs.values()),
    )
    assert r["basis"]["authorization"]["authorized"] is True
    assert r["basis"]["resource"] == "g35d.hermes.paperless"
    assert r["result"] == "unknown"  # paperless is a g35d record, not a catalog provider
    # authorization flip on a capability-only route: grant -> authorized;
    # revoked -> the route demands a CHO decision again
    _revoke(db, "document.read", "company")
    r2 = route_projection(
        {
            "negotiation_id": "negot.f7b",
            "required_capability": "document.read",
            "provider": "",
            "scope": "company",
            "authorized_credential_refs": [],
        },
        harness_adapters={"openclaw": OpenClawOffline(), "hermes": hermes},
        present_env=set(),
        decision_ref=lambda c, s: capability_decision_ref(db, c, s),
        resource_records=list(recs.values()),
    )
    assert r2["basis"]["authorization"]["authorized"] is False
    assert r2["cho_decision_required"]["decision"] == "grant document.read for company"


def _revoke(db, capability, scope):
    from pixel_startup.capabilities.executor import revoke_capability_approval

    return revoke_capability_approval(db, capability, scope)


def test_openproject_records_stay_in_their_ownership(tmp_path):
    from pixel_startup.capabilities.executor import capability_decision_ref
    from pixel_startup.capabilities.reconcile import ownership_decision

    db = _db(tmp_path)
    _discovered(db, tmp_path, "f7-row-2")
    op = "g35d.hermes.openproject"
    assert op in _records(db)
    records = _records(db)
    assert records[op]["scope"] == "company"  # record scope column never moves
    ownership_decision(db, op, "company")
    assert capability_decision_ref(db, f"ownership.{op}", "company") is not None
    assert capability_decision_ref(db, f"ownership.{op}", "household") is None
