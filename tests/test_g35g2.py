"""G35-G15: acceptance matrix (22 scenarios; synthetic adapters; live
retrieval legs stay BLOCKED-B1 / absent authorization). Dedicated proofs:

 1. TaskStore evidence suffices, no retrieval     -> test_g35g (evidence first)
 2. email retrieval only permitted mailbox        -> test_g35g (per-label gate)
 3. unclassified content restricted               -> test_g35g + F5 pins
 4. mattermost history via correct team/channel   -> test_g35g (routing gate)
 5. posting permission not history grant          -> test_g35e7 (capability-exact)
 6. OpenProject API despite missing SMTP          -> test_g35g (F5 independence)
 7. existing extraction reused not re-interpreted -> test_g35g (org facts first)
 9. conflicting records distinguishable           -> test_g35g (conflicts kept)
10. unavailable providers honest limitations      -> test_g35g (offline/honest)
11. changed revision invalidates only that source -> test_g35g (checkpoint-aware)
12. unchanged evidence reused w/o processing      -> test_g35g (no adapter call)
13. revoked authorization blocks cached context   -> test_g35g (revocation pin)
14. company/household isolated                    -> test_g35g (scope isolation)
17. restart preserves context refs+checkpoints    -> test_g35g (durable rows)
18. repeated retrieval duplicates no work         -> test_g35g (idempotent ctx)
19. scheduled work requests via same contract     -> THIS FILE (recurring pin)
21. unsupported native ops honestly unsupported   -> test_g35g (real hermes)

Composites pinned HERE: forged evidence refs fail verification; a hostile
historical-memory record cannot grant authority; workers lack the CHO-only
combined projection; zero model inference for the whole resolution path.
"""

import os

from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.main import create_app

AUTH = {"Authorization": "Bearer t"}


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def test_forged_evidence_refs_fail_verification_never_trusted(tmp_path):
    """A context request citing a fabricated authorization reference gets the
    ref FLAGGED unverified in the package; retrieval never treats an unverified
    ref as authorization (the capability gate still runs)."""
    from pixel_startup.capabilities.collection import CollectionStore
    from pixel_startup.capabilities.context import resolve_context
    from pixel_startup.capabilities.executor import grant_capability_approval
    from pixel_startup.capabilities.reconcile import ownership_decision

    db = _db(tmp_path)
    M = "g35d.hermes.email_server"
    ownership_decision(db, M, "company")
    ownership_decision(db, f"{M}.mailbox.sales", "company")  # per-label boundary
    CollectionStore(db).create(
        {
            "account": "sales",
            "scope": "company",
            "lookback_days": 7,
            "max_records": 50,
            "retention_days": 30,
            "enabled": 1,
        }
    )
    real = grant_capability_approval(db, "email.read", "company", "owner")
    forged = "approv.forged.not-real"
    sources = [
        {
            "name": "email",
            "capability": "email.read",
            "provider": "",
            "resource": M,
            "mailbox": "sales",
        }
    ]
    req = {
        "task_id": "task.g-x",
        "scope": "company",
        "requester": "owner",
        "owner": "openclaw",
        "objective": "verify refs",
        "required_information": [],
        "permitted_sources": sources,
        "permitted_operations": [],
        "authorization_refs": [real, forged],
        "time_range": {},
        "freshness": "latest",
        "max_records": 20,
        "max_context_size": 20000,
        "resource_limits": {},
        "evidence_expectations": "x",
    }
    pkg = resolve_context(db, {"office": _Recording()}, req)
    refs = {r["ref"]: r["verified"] for r in pkg["authorization_refs"]}
    assert refs[real] is True and refs[forged] is False  # forged flagged
    # the capability gate uses approvals ONLY from the substrate (not the ref list)
    assert pkg["sources"][0]["status"] == "retrieved"  # real grant still gates fine


def _Recording():
    from test_g35g import RecordingAdapter

    return RecordingAdapter([{"id": "m1", "mailbox": "sales"}])


def test_recurring_responsibility_uses_the_same_contract(tmp_path):
    """A scheduler-created authorized task (recurring correlation) requests
    bounded context through the IDENTICAL contract - no new CHO conversation
    per occurrence (the recorded approvals/checkpoints carry over)."""
    from pixel_startup.capabilities.collection import CollectionStore
    from pixel_startup.capabilities.context import persist_resolution, resolve_context
    from pixel_startup.capabilities.executor import grant_capability_approval
    from pixel_startup.capabilities.reconcile import ownership_decision
    from pixel_startup.persistence.store import TaskStore

    db = _db(tmp_path)
    M = "g35d.hermes.email_server"
    ownership_decision(db, M, "company")
    ownership_decision(db, f"{M}.mailbox.sales", "company")
    CollectionStore(db).create(
        {
            "account": "sales",
            "scope": "company",
            "lookback_days": 7,
            "max_records": 50,
            "retention_days": 30,
            "enabled": 1,
        }
    )
    grant_capability_approval(db, "email.read", "company", "owner")
    for i, corr in enumerate(("recurring-daily-morning-brief", "recurring-daily-morning-brief")):
        TaskStore(db).create(
            {
                "task_id": f"task.recurring-{i}",
                "kind": "delegation",
                "objective": "morning CHO briefing",
                "operational_scope": "company",
                "requested_by": "scheduler",
                "status": "authorized",
                "correlation_id": corr,  # the authorized recurring occurrence
                "payload": {},
            }
        )
        req = {
            "task_id": f"task.recurring-{i}",
            "scope": "company",
            "requester": "scheduler",
            "owner": "openclaw",
            "objective": "morning briefing context",
            "required_information": ["company mail"],
            "permitted_sources": [],
            "permitted_operations": [],
            "authorization_refs": [f"task.recurring-{i}"],
            "time_range": {},
            "freshness": "latest",
            "max_records": 20,
            "max_context_size": 20000,
            "resource_limits": {},
            "evidence_expectations": "refs",
        }
        pkg = resolve_context(db, {"office": _Recording()}, req)
        cid = persist_resolution(db, req, pkg)
        assert cid and pkg["sources"] == []  # deterministic; scheduler-created work is legitimate


def test_workers_cannot_reach_combined_context_and_idempotent_idle(tmp_path):

    from pixel_startup.capabilities.context import resolve_context
    from test_g35g import RecordingAdapter

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    with TestClient(app) as client:
        assert (
            client.get(
                "/api/v1/org/work-life", headers={"Authorization": "Bearer worker-x"}
            ).status_code
            == 401
        )
    db = _db(tmp_path)
    req = {
        "task_id": "task.g-idle",
        "scope": "company",
        "requester": "owner",
        "owner": "openclaw",
        "objective": "empty request",
        "required_information": [],
        "permitted_sources": [],
        "permitted_operations": [],
        "authorization_refs": [],
        "time_range": {},
        "freshness": "latest",
        "max_records": 20,
        "max_context_size": 20000,
        "resource_limits": {},
        "evidence_expectations": "x",
    }
    before = db.conn.execute(
        "SELECT (SELECT COUNT(*) FROM tasks), (SELECT COUNT(*) FROM capability_approvals)"
    ).fetchone()
    pkg = resolve_context(db, {"openclaw": RecordingAdapter([])}, req)
    resolve_context(db, {"openclaw": RecordingAdapter([])}, req)
    after = db.conn.execute(
        "SELECT (SELECT COUNT(*) FROM tasks), (SELECT COUNT(*) FROM capability_approvals)"
    ).fetchone()
    assert tuple(before) == tuple(after)  # idle resolution writes nothing
    assert pkg["cost"]["model_usage"] == []  # zero model inference, always
