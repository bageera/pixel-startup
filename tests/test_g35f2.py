"""G35-F2 + F3: organizational scope lifecycle and resource ownership.

F2: company / household / unclassified / shared are distinct lifecycle states.
Household activation is a standalone idempotent CHO decision (revocable) that
NEVER gates company onboarding, and scope states are independent of discovery/
classification/verification ordering.
F3: ownership decisions reuse the discovered identity evidence; harness scope
suggestions stay proposals; decisions are idempotent per resource (no silent
dual ownership), corrections revoke-then-grant with audit, and the record's
scope column never moves automatically.
"""

import os

from test_g35d4 import OpenClawOffline, _hermes_home


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _hermes(tmp_path, platforms):
    return _hermes_home(tmp_path, platforms)


def test_household_lifecycle_is_independent_of_company_onboarding(tmp_path):
    from fastapi.testclient import TestClient

    from pixel_startup.capabilities.executor import (
        activate_household,
        household_active,
        revoke_capability_approval,
    )
    from pixel_startup.config import Settings
    from pixel_startup.main import create_app

    db = _db(tmp_path)
    assert not household_active(db)  # inactive by default (CHO-not-yet)
    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
    app.state.container.harness_adapters["hermes"] = _hermes(tmp_path, {})
    with TestClient(app) as client:
        assert not household_active(db)
        # company onboarding runs WITHOUT any household decision
        b1 = client.post("/api/v1/org/bootstrap", headers={"Authorization": "Bearer t"}).json()
        assert len(b1["created"]) == 9
        b2 = client.post("/api/v1/org/bootstrap", headers={"Authorization": "Bearer t"}).json()
        assert b2["created"] == [] and b2["reused"] == 9  # replay: still unblocked
    # activation is a pure decision: idempotent, revocable, discovery-free
    a1 = activate_household(db, "owner")
    a2 = activate_household(db, "owner")
    assert a1 == a2 and household_active(db)
    assert revoke_capability_approval(db, "scope.activation", "household") == 1
    assert not household_active(db)


def test_ownership_decisions_are_idempotent_and_correctable(tmp_path):

    from pixel_startup.capabilities.executor import capability_decision_ref
    from pixel_startup.capabilities.reconcile import (
        ownership_correction,
        ownership_current,
        ownership_decision,
    )
    from pixel_startup.persistence.store import AuditStore

    db = _db(tmp_path)
    audit = AuditStore(db)
    ref1 = ownership_decision(db, "g35d.hermes.mattermost", "company", audit=audit)
    ref2 = ownership_decision(db, "g35d.hermes.mattermost", "company", audit=audit)
    assert ref1 == ref2  # decision reuse: no repeated question
    # a SECOND proposed owner scope is refused - one accountable owner
    assert ownership_decision(db, "g35d.hermes.mattermost", "household", audit=audit) is None
    # explicit CHO correction: revoke old, grant new, audit both
    ok = ownership_correction(db, "g35d.hermes.mattermost", "household", audit=audit)
    assert ok is not None
    assert ownership_current(db, "g35d.hermes.mattermost") == "household"
    assert capability_decision_ref(db, "ownership.g35d.hermes.mattermost", "company") is None
    details = [e["detail"] for e in db.conn.execute("SELECT detail FROM audit_events").fetchall()]
    assert any("ownership" in d for d in details)
