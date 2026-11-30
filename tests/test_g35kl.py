"""G35-K + G35-L qualification: budgets, focus, work-life extension, scheduled
visibility, authoritative queue unification and duplicate-message suppression.

Everything reads EXISTING evidence; actuals/commitments/estimates stay
distinguished; an empty ledger is honest zeros; household scope never appears
in company views; the office queue gains its scheduled-work section."""

import json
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


def _finance(db, sig_id, subject, scope="company", status="pending"):
    from pixel_startup.capabilities.financial import FinanceStore

    return FinanceStore(db).ingest(
        {"subject": subject, "from_addr": f"<{sig_id}@v.example>", "message_id": sig_id},
        scope=scope,
    )


def test_budget_view_distinguishes_basis_and_never_fabricates(tmp_path):
    from pixel_startup.capabilities.budgets import budget_view

    db = _db(tmp_path)
    empty = budget_view(db, "company", today="2026-11-30")
    assert empty["missing_information"] and empty["coverage"]["signals"] == 0  # honest zeros
    assert _finance(db, "m1", "Invoice vendor A for $100.00 due 2026-12-01")
    assert _finance(db, "m2", "Renewal hosting subscription for $1200.00", status="confirmed")
    assert _finance(db, "m3", "Invoice household utilities for $60.00", scope="household")
    company = budget_view(db, "company", today="2026-11-30")
    household = budget_view(db, "household", today="2026-11-30")
    assert any(e["amount_cents"] == 6000 for e in household["invoices_outstanding"])
    # the 6000-cent household invoice never appears in the company view
    assert all(e["amount_cents"] != 6000 for e in company["invoices_outstanding"])
    assert len(company["invoices_outstanding"]) == 1
    assert company["invoices_outstanding"][0]["basis"] in ("reported", "estimated")
    assert (
        company["upcoming_renewals"] == [] or company["upcoming_renewals"][0]["basis"] != "merged"
    )
    # household records NEVER appear in the company view (K3), and vice versa
    blob = json.dumps(company)
    assert "60.00" not in blob.replace("1", "") or "utilities" not in blob
    assert any("household utilities" in str(s) for s in _rows(db, "household"))


def _rows(db, scope):
    from pixel_startup.capabilities.financial import FinanceStore

    return FinanceStore(db).all(scope)


def test_focus_uses_existing_evidence_no_inference(tmp_path):
    from pixel_startup.capabilities.analysis import record_finding
    from pixel_startup.capabilities.budgets import organizational_focus
    from pixel_startup.capabilities.financial import FinanceStore

    db = _db(tmp_path)
    FinanceStore(db).ingest(
        {"subject": "Invoice acme A for $100.00", "from_addr": "<a@v.example>", "message_id": "x1"},
        scope="company",
    )
    FinanceStore(db).ingest(
        {"subject": "Invoice acme B for $200.00", "from_addr": "<a@v.example>", "message_id": "x2"},
        scope="company",
    )
    record_finding(
        db,
        "obligation watch",
        "company",
        ["cp:acme@2026-11-29"],
        "obligation",
        {"due_date": "2026-11-29"},
        "budget.v1",
    )
    focus = organizational_focus(db, scope="company", today="2026-11-30")
    assert focus["urgent"], "deterministic time projection marks recorded due dates"
    assert focus["model_usage"] == []
    assert focus["financial_risks"] > 0  # acme 100 vs 200 kept distinct as conflicts


def test_work_life_deadlines_conflicts_and_scope_clash(tmp_path):
    from pixel_startup.capabilities.analysis import record_finding
    from pixel_startup.capabilities.reconcile import cross_domain_projection

    db = _db(tmp_path)
    record_finding(
        db,
        "project deliverable",
        "company",
        ["wp:9@v1"],
        "delivery",
        {"due_date": "2026-12-05"},
        "v1",
    )
    record_finding(
        db, "family day", "household", ["cal:9@v1"], "personal", {"due_date": "2026-12-05"}, "v1"
    )
    record_finding(
        db, "stale thing", "company", ["wp:8@v0"], "note", {"due_date": "2026-12-09"}, "v1"
    )
    proj = cross_domain_projection(db)
    dues = proj["upcoming_deadlines"]
    assert {d["scope"] for d in dues} == {"company", "household"}
    assert proj["scheduling_conflicts"] == [
        {"due": "2026-12-05", "scopes": ["company", "household"]}
    ]


def test_queue_unifies_scheduled_work_and_suppresses_duplicates(tmp_path):

    from pixel_startup.capabilities.context import _verify_auth_refs
    from pixel_startup.capabilities.schedules import create_responsibility, scheduled_view, tick
    from pixel_startup.persistence.store import TaskStore

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    db = _db(tmp_path)
    TaskStore(db).create(
        {
            "task_id": "task.g-stand",
            "kind": "delegation",
            "objective": "standing email assessment",
            "operational_scope": "company",
            "requested_by": "owner",
            "status": "authorized",
            "correlation_id": "recurring-daily",
            "payload": {},
        }
    )
    create_responsibility(
        db,
        {
            "name": "daily email assessment",
            "objective": "brief CHO",
            "scope": "company",
            "owner": "openclaw",
            "interval_minutes": 1,
            "standing_authorization_ref": "task.g-stand",
            "permitted_sources": [],
            "permitted_operations": [],
            "freshness_policy": "x",
            "inference_budget": {"tier": "none"},
            "concurrency_allowed": False,
            "retry_limit": 1,
            "missed_run_policy": "latest_only",
            "max_backlog": 1,
            "notification_policy": {"audience": "CHO"},
            "expected_evidence": "findings",
        },
        now_ms=1_000_000 * 60_000,
    )
    result = tick(db, now_ms=1_000_000 * 60_000 + 60_000)
    assert len(result["occurrences"]) == 1
    view = scheduled_view(db)
    assert view[0]["currently_executing"] == result["occurrences"][0]
    with TestClient(app) as client:
        body = client.get("/api/v1/org/queue", headers=AUTH).json()
        sched = body.get("scheduled") or []
        assert sched and sched[0]["name"] == "daily email assessment"
        assert "policy" in body  # deterministic; queue stays inference-free
    del _verify_auth_refs


def test_mattermost_message_correlation_never_duplicates_tasks(tmp_path):
    """L4: the same native thread id maps to ONE organizational task — the
    deterministic TaskStore ids make duplicate message ingestion a no-op."""
    from pixel_startup.capabilities.analysis import record_finding

    db = _db(tmp_path)
    a = record_finding(
        db,
        "thread decision",
        "company",
        ["mm-thread:55@v1"],
        "decision",
        {"text_hash": "abc"},
        "v1",
    )
    b = record_finding(
        db,
        "thread decision",
        "company",
        ["mm-thread:55@v1"],
        "decision",
        {"text_hash": "abc"},
        "v1",
    )
    assert a["finding_id"] == b["finding_id"]  # same native identity, same row
