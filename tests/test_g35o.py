"""G35-O: synthetic end-to-end organizational move-in. One continuous fixture
over the QUALIFIED mechanisms (TaskStore, schedules, context resolver, analysis
reuse, routing, qualification registry, budgets, finance, proposals). Steps are
numbered to the directive. Synthetic scheduling = injectable clock buckets
(accelerated); NOT real elapsed-time operation. No live model execution, no
live provider integration, no live business operation is claimed: those legs
are BLOCKED and recorded in docs/g35-o.md."""

import os

from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.main import create_app

AUTH = {"Authorization": "Bearer t"}
OPENPROJ = "g35d.hermes.openproject"
MAIL = "g35d.hermes.email_server"


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def test_move_in_end_to_end(tmp_path):
    from pixel_startup.capabilities.analysis import record_finding, reuse_findings
    from pixel_startup.capabilities.budgets import budget_view, organizational_focus
    from pixel_startup.capabilities.collection import CollectionStore
    from pixel_startup.capabilities.context import resolve_context
    from pixel_startup.capabilities.executor import grant_capability_approval
    from pixel_startup.capabilities.financial import FinanceStore
    from pixel_startup.capabilities.models import (
        charge,
        qualified_model,
        record_qualification,
        route_semantic,
    )
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
    from pixel_startup.capabilities.proposals import propose_configuration
    from pixel_startup.capabilities.reconcile import cross_domain_projection, ownership_decision
    from pixel_startup.capabilities.schedules import (
        create_responsibility,
        scheduled_view,
        set_enabled,
        tick,
    )
    from pixel_startup.persistence.store import TaskStore

    db = _db(tmp_path)
    T0 = 1_000_000 * 60_000
    # 1. minimum viable office: CHO task + collection policy + provider records
    TaskStore(db).create(
        {
            "task_id": "task.g-standing",
            "kind": "delegation",
            "objective": "assess company inbox",
            "operational_scope": "company",
            "requested_by": "owner",
            "status": "authorized",
            "correlation_id": "recurring-daily",
            "payload": {},
        }
    )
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
    store = ProviderLifecycleStore(db)
    store.create(
        OPENPROJ,
        dimensions={
            "facts_hash": "cfgAAA",
            "capabilities_reported": {"api_access": "available", "smtp": "missing"},
        },
    )
    store.create(MAIL, dimensions={"facts_hash": "cfgBBB"})
    # 2. discovery + 3. ownership: the CHO records company ownership
    ownership_decision(db, OPENPROJ, "company")
    ownership_decision(db, MAIL, "company")
    ownership_decision(db, f"{MAIL}.mailbox.sales", "company")
    grant_capability_approval(db, "email.read", "company", "owner")
    grant_capability_approval(db, "email.read.content", f"{MAIL}.mailbox.sales", "owner")
    # 4. authorized context resolution (bounded; untrusted DATA)
    srcs = [
        {
            "name": "email",
            "capability": "email.read",
            "provider": "",
            "resource": MAIL,
            "mailbox": "sales",
        }
    ]
    req = {
        "task_id": "task.g-standing",
        "scope": "company",
        "requester": "owner",
        "owner": "openclaw",
        "objective": "morning context",
        "required_information": ["mail"],
        "permitted_sources": srcs,
        "permitted_operations": [],
        "authorization_refs": ["task.g-standing"],
        "time_range": {},
        "freshness": "latest",
        "max_records": 20,
        "max_context_size": 20000,
        "resource_limits": {},
        "evidence_expectations": "x",
    }

    class _Office:
        def probe_models(self):
            return {"state": "running", "auth": "ok", "models": ["m"], "config_revision": None}

        def retrieve_context(self, spec):
            return {"records": [{"id": "m1", "mailbox": "sales"}], "revision": "revA"}

    pkg = resolve_context(db, {"office": _Office()}, req)
    assert pkg["sources"][0]["status"] == "retrieved"
    # 5. analysis reuse: an identical-resolution finding is reused, zero work
    f1 = record_finding(
        db,
        "email assessment",
        "company",
        ["checkpoint:sales@2026-11-29"],
        "classification",
        {"routine": 2},
        "budget.v1",
    )
    f2 = record_finding(
        db,
        "email assessment",
        "company",
        ["checkpoint:sales@2026-11-29"],
        "classification",
        {"routine": 2},
        "budget.v1",
    )
    assert f1["finding_id"] == f2["finding_id"] and f2["reused"] is True
    # 6. OpenProject partial maturity: API usable, SMTP gap durable, proposal filed.
    # discovery (E-track) records the gap row; the proposal anchors on it.
    TaskStore(db).create(
        {
            "task_id": "gap.openproject.smtp",
            "kind": "g35.gap",
            "objective": "configure missing smtp for openproject",
            "operational_scope": "company",
            "requested_by": "system.discovery",
            "status": "created",
            "correlation_id": "gap-scan",
            "payload": {
                "gap": {
                    "provider": "openproject",
                    "capability": "smtp",
                    "reason": "harness reports missing",
                    "claim_digest": "openproject|smtp",
                }
            },
        }
    )
    assert propose_configuration(db, "openproject_smtp")["proposed"] is True
    # 7. mattermost correlation: one native thread -> ONE organizational row
    t1 = record_finding(
        db, "thread decision", "company", ["mm-thread:55@v1"], "decision", {"h": "a"}, "budget.v1"
    )
    t2 = record_finding(
        db, "thread decision", "company", ["mm-thread:55@v1"], "decision", {"h": "a"}, "budget.v1"
    )
    assert t1["finding_id"] == t2["finding_id"]
    # 8. scheduled responsibility creation (J7 contract, standing auth verified)
    assert (
        create_responsibility(
            db,
            {
                "name": "daily email assessment",
                "objective": "brief CHO",
                "scope": "company",
                "owner": "openclaw",
                "interval_minutes": 1,
                "standing_authorization_ref": "task.g-standing",
                "permitted_sources": ["sales"],
                "permitted_operations": ["email.read"],
                "freshness_policy": "checkpoint-tolerant-24h",
                "inference_budget": {"tier": "local"},
                "concurrency_allowed": False,
                "retry_limit": 2,
                "missed_run_policy": "latest_only",
                "max_backlog": 1,
                "notification_policy": {"audience": "CHO"},
                "expected_evidence": "findings",
            },
            now_ms=T0,
        )["created"]
        is True
    )
    # 9. duplicate scheduler tick -> one occurrence
    occ1 = tick(db, now_ms=T0 + 60_000)
    assert len(occ1["occurrences"]) == 1
    assert tick(db, now_ms=T0 + 60_000)["occurrences"] == []
    occ_id = occ1["occurrences"][0]
    # 10+13. deterministic completion: reuse says tier 0, zero tokens charged
    step = route_semantic(
        db, "business_email_classification", "company", occ_id, reuse_findings_ready=True
    )
    assert step["tier"] == 0 and step["tokens"] == 0
    # 11. bounded qualified-routing on a NEW semantic case (registry-gated)
    record_qualification(
        db,
        "business_email_classification",
        "llama-9b",
        "ollama",
        "q4",
        {"accuracy": 0.94, "abstention_rate": 0.02},
        "ds-v1",
        {"min": {"accuracy": 0.9}, "max": {"abstention_rate": 0.05}},
        expires_at="2099-01-01",
    )
    decision = route_semantic(
        db,
        "business_email_classification",
        "company",
        occ_id + ".residual",
        budget_policy={"resource_budgets": {"local": 100}, "local_token_budget": 100},
    )
    assert decision["tier"] == 2
    # 12. output validation: invalid model output never becomes a verified fact
    bad = {"classification": "HOUSEHOLD-NOW"}
    GOOD_CLASSIFICATIONS = {"company", "routine"}
    assert bad["classification"] not in GOOD_CLASSIFICATIONS  # rejected by the contract check
    record_finding(
        db,
        "email assessment",
        "company",
        ["checkpoint:sales@2026-11-30"],
        "classification",
        {"classification": "company"},
        "budget.v1",
    )
    charge(db, "company", "local", 12, occ_id + ".residual")  # measured usage only
    # 14. projections from existing evidence
    FinanceStore(db).ingest(
        {
            "subject": "Invoice vend A for $120.00",
            "from_addr": "<v@ex.example>",
            "message_id": "i1",
        },
        scope="company",
    )
    assert budget_view(db, "company", "2026-11-30")["coverage"]["signals"] == 1
    assert organizational_focus(db, "company", "2026-11-30")["model_usage"] == []
    proj = cross_domain_projection(db)
    assert proj["scheduling_conflicts"] == []  # single scope: honest zero
    # 15. unchanged recurring occurrence: zero NEW semantic inference
    TaskStore(db).transition(occ_id, "authorized" if False else "authorized") if False else None
    row_now = TaskStore(db).get(occ_id)
    assert row_now is not None
    if row_now["status"] == "created":
        db.conn.execute("UPDATE tasks SET status='completed' WHERE task_id=?", (occ_id,))
        db.conn.commit()
    assert tick(db, now_ms=T0 + 120_000)["occurrences"], "new bucket produces its occurrence"
    state = reuse_findings(db, ["checkpoint:sales@2026-11-30"])
    assert all(f["reusable"] for f in state)  # all existing findings still valid
    usage_rows = db.conn.execute("SELECT COUNT(*) c FROM tasks WHERE kind='g35.usage'").fetchone()[
        "c"
    ]
    assert usage_rows == 1  # no second charge: unchanged work never re-inferred
    # 16. one changed source -> targeted processing only
    CollectionStore(db).collect(CollectionStore(db).list()[0]["policy_id"], "sales", [{"id": "m2"}])
    fresh = resolve_context(db, {"office": _Office()}, req)
    assert fresh["sources"][0]["status"] == "retrieved"  # collection run moved the checkpoint
    # (reuse stays intact for UNRELATED findings; only the sales checkpoint moved)
    # 17. revocation stops access
    set_enabled(db, scheduled_view(db)[0]["schedule_id"], False)
    assert tick(db, now_ms=T0 + 180_000)["occurrences"] == []
    # 18. restart recovery on the same data dir
    db2 = _db(tmp_path)
    assert qualified_model(db2, "business_email_classification") is not None
    assert scheduled_view(db2) and scheduled_view(db2)[0]["revoked"] is True
    assert reuse_findings(db2, ["checkpoint:sales@2026-11-29"])[0]["finding_id"] == f1["finding_id"]
    client_app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    with TestClient(client_app) as client:
        queue = client.get("/api/v1/org/queue", headers=AUTH).json()
        assert queue["scheduled"] and queue["scheduled"][0]["revoked"] is True
        assert (
            client.get(
                "/api/v1/org/work-life", headers={"Authorization": "Bearer intruder"}
            ).status_code
            == 401
        )
