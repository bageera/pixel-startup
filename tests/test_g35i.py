"""G35-I: configuration proposals qualification — discover before proposing,
partial maturity preserved, credential boundaries explicit, external
resolution reconciled without repetition, and every I6 demo need produces
exactly one durable proposal (or an honest refusal)."""

import json
import os

OPENPROJ = "g35d.hermes.openproject"


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _seed_openproject_smtp_gap(db):
    """The E-track discovery shape: openproject record with smtp missing/unknown
    produces ONE g35.gap row claiming the smtp gap."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    store = ProviderLifecycleStore(db)
    store.create(
        OPENPROJ,
        dimensions={
            "facts_hash": "cfgAAA",
            "capabilities_reported": {
                "api_access": "available",
                "project_management": "available",
                "crm": "available",
                "smtp": "missing",
            },
        },
    )
    gap_payload = {
        "gap": {
            "provider": "openproject",
            "capability": "smtp",
            "reason": "harness reports missing/unknown",
            "claim_digest": "openproject|smtp",
        }
    }
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore as _S

    _ = _S
    from pixel_startup.persistence.store import TaskStore

    TaskStore(db).create(
        {
            "task_id": "gap.openproject.smtp",
            "kind": "g35.gap",
            "objective": "configure missing smtp for openproject",
            "operational_scope": "company",
            "requested_by": "system.discovery",
            "status": "created",
            "correlation_id": "gap-scan",
            "payload": gap_payload,
        }
    )


def _proposal(db, pid="proposal.openproject_smtp"):
    from pixel_startup.persistence.store import TaskStore

    row = TaskStore(db).get(pid)
    assert row is not None
    payload = json.loads(row["payload"]) if isinstance(row["payload"], str) else row["payload"]
    return payload["proposal"]


def test_smtp_proposal_requires_the_demonstrated_gap_and_carries_the_boundary(tmp_path):
    from pixel_startup.capabilities.proposals import propose_configuration

    db = _db(tmp_path)
    refused = propose_configuration(db, "openproject_smtp")
    assert refused["proposed"] is False  # no gap recorded: no proposal, no invention
    _seed_openproject_smtp_gap(db)
    ok = propose_configuration(db, "openproject_smtp")
    assert ok["proposed"] is True
    p = _proposal(db)
    assert p["status"] == "awaiting_authorization"
    assert p["affected_service"] == "openproject"
    assert (
        "personal mailbox credentials never authorize application relay" in p["credential_boundary"]
    )
    assert p["proposed_configuration"]["identity"].startswith("application identity")
    assert p["verification_plan"].startswith("provider record claims smtp available")
    # API/partial usability is PRESERVED (I2): proposal never suggests replacement
    assert "already-working API" in p["alternatives"] or "already working" in p["alternatives"]
    # rerun: ONE durable proposal, reused
    assert propose_configuration(db, "openproject_smtp")["proposed"] is True
    rows = db.conn.execute("SELECT COUNT(*) c FROM tasks WHERE kind='g35.proposal'").fetchone()["c"]
    assert rows == 1


def test_external_resolution_reconciled_once_never_repeated(tmp_path):
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
    from pixel_startup.capabilities.proposals import propose_configuration, reconcile_external

    db = _db(tmp_path)
    _seed_openproject_smtp_gap(db)
    propose_configuration(db, "openproject_smtp")
    # the CHO configures SMTP OUTSIDE Pixel Startup; discovery updates the record
    store = ProviderLifecycleStore(db)
    store.transition(
        OPENPROJ,
        "discovered",
        dimensions={"capabilities_reported": {"smtp": "available"}, "facts_hash": "cfgAAB"},
    )
    r1 = reconcile_external(db, OPENPROJ, "smtp")
    assert r1["resolved"] is True
    p = _proposal(db)
    assert p["status"] == "resolved_external"
    assert p["resolution_evidence"]["facts_hash"] == "cfgAAB"
    r2 = reconcile_external(db, OPENPROJ, "smtp")
    assert r2["resolved"] is False and "never repeat" in r2["reason"]
    # reconcile refuses without an actual capability claim (honest)
    r3 = reconcile_external(db, OPENPROJ, "smtp2")
    assert r3["resolved"] is False


def test_demo_needs_produce_one_proposal_each_or_honest_refusal(tmp_path):
    from pixel_startup.capabilities.proposals import DEMONSTRATED_NEEDS, propose_configuration

    db = _db(tmp_path)
    _seed_openproject_smtp_gap(db)
    results = {need: propose_configuration(db, need) for need in DEMONSTRATED_NEEDS}
    # all six I6 demonstrable needs produce durable proposals except SMTP's
    # non-gap needs anchor on decision questions; nothing refuses here because
    # their evidence is the record/decision substrate created above
    for need, r in results.items():
        assert r["proposed"] is True, need
    rows = db.conn.execute("SELECT COUNT(*) c FROM tasks WHERE kind='g35.proposal'").fetchone()["c"]
    assert rows == len(DEMONSTRATED_NEEDS)
    assert all(
        x["objective"]
        for x in db.conn.execute("SELECT objective FROM tasks WHERE kind='g35.proposal'").fetchall()
    )
    # and an unknown need never invents anything
    assert propose_configuration(db, "buy_a_ferrari")["proposed"] is False
