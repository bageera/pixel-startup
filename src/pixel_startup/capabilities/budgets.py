"""G35-K: company/household budgets, focus, work-life balance.

Everything is evidence-backed over EXISTING stores: FinanceStore signals
(distinguishing actuals from commitments from estimates), findings due dates,
pending CHO decisions, open configuration proposals and schedules. Nothing is
fabricated — an empty ledger is an honest empty section, never an invented
balance or runway.
"""

import json
from datetime import datetime, timezone
from typing import Any

from pixel_startup.persistence.db import Database


def _today(today: str | None) -> str:
    if today:
        return today
    return datetime.now(timezone.utc).strftime("%Y-%m-%d")


def budget_view(db: Database, scope: str, today: str | None = None) -> dict[str, Any]:
    """K2/K3: independently scoped budget awareness. kind detection comes from
    the financial signal types recorded during collection; amounts carry their
    basis (reported = actual/commitment, estimated = forecast/estimate)."""
    from pixel_startup.capabilities.financial import FinanceStore

    day = _today(today)
    finance = FinanceStore(db)
    signals = finance.all(scope) if scope in ("company", "household") else []
    sections: dict[str, Any] = {
        "scope": scope,
        "as_of": day,
        "operating_expenses": [],
        "vendor_commitments": [],
        "invoices_outstanding": [],
        "expected_receivables": [],
        "verified_revenue": [],
        "upcoming_renewals": [],
        "infrastructure_costs": [],
        "missing_information": [],
        "coverage": {"signals": len(signals), "basis_counts": {}},
    }
    basis_counts: dict[str, int] = {}
    for sig in signals:
        kind = sig.get("kind") or "unclassified"
        amount_basis = sig.get("amount_basis") or (
            "estimated" if sig.get("amount_cents") is None else "reported"
        )
        basis_counts[amount_basis] = basis_counts.get(amount_basis, 0) + 1
        entry = {
            "ref": sig["signal_id"],
            "amount_cents": sig.get("amount_cents"),
            "basis": amount_basis,  # actual/commitment vs estimate — never merged
            "counterparty": sig.get("counterparty") or "",
            "due_date": sig.get("due_date"),
            "verified": sig.get("status") == "confirmed",
        }
        if sig.get("verified"):
            pass  # verified flag computed below; keep entry simple
        if kind in ("invoice", "invoice_received"):
            sections["invoices_outstanding"].append(entry)
        elif kind == "receivable":
            sections["expected_receivables"].append(entry)
        elif kind in ("renewal", "subscription"):
            due = sig.get("due_date")
            if due and due >= day:
                sections["upcoming_renewals"].append(entry)
            else:
                sections["operating_expenses"].append(entry)
        elif kind in ("utility", "housing", "insurance", "transportation"):
            sections["operating_expenses"].append(entry)  # household-shaped
        elif kind in ("infrastructure",):
            sections["infrastructure_costs"].append(entry)
        else:
            sections["vendor_commitments"].append(entry)
        if kind == "revenue" and sig.get("status") == "confirmed":
            sections["verified_revenue"].append(entry)
    sections["coverage"]["basis_counts"] = basis_counts
    # honest gaps: what an office ledger would expect that has no records yet
    if not signals:
        sections["missing_information"] = [
            "no collected financial records for this scope yet: coverage is zero, not estimated"
        ]
    return sections


def organizational_focus(
    db: Database, scope: str = "company", today: str | None = None
) -> dict[str, Any]:
    """K4: priorities built from EXISTING evidence only — due findings,
    pending CHO decisions, awaiting-authorization proposals and recorded
    finance conflicts. External waiting rows are labeled external, not CHO
    failures; urgency is deterministic; no model is consulted."""
    from pixel_startup.capabilities.analysis import daily_report
    from pixel_startup.capabilities.schedules import scheduled_view

    day = _today(today)
    report = daily_report(db, scope=scope, today=day)
    focus: dict[str, Any] = {
        "scope": scope,
        "as_of": day,
        "urgent": report["urgent"],  # deterministic time projections
        "cho_decisions_pending": [],
        "configuration_awaiting_authorization": [],
        "financial_risks": [],
        "external_dependencies": [],
        "potential_savings": [],
        "model_usage": [],
    }
    for row in db.conn.execute(
        "SELECT task_id, objective FROM tasks WHERE kind='g35.decision' AND status='created'"
    ).fetchall():
        focus["cho_decisions_pending"].append(
            {"ref": row["task_id"], "summary": (row["objective"] or "")[:120]}
        )
    for row in db.conn.execute(
        "SELECT task_id, payload FROM tasks WHERE kind='g35.proposal' AND status='created'"
    ).fetchall():
        payload = json.loads(row["payload"]) if isinstance(row["payload"], str) else row["payload"]
        proposal = payload.get("proposal") or {}
        if proposal.get("status") == "awaiting_authorization":
            focus["configuration_awaiting_authorization"].append(
                {
                    "ref": row["task_id"],
                    "service": proposal.get("affected_service"),
                    "need": proposal.get("need"),
                }
            )
    focus["financial_risks"] = report["conflicts"]
    for sched in scheduled_view(db):
        if sched.get("revoked"):
            continue
        focus["external_dependencies"].append(
            {
                "ref": sched["schedule_id"],
                "name": sched["name"],
                "last_status": sched["last_occurrence_status"],
            }
        )
    return focus
