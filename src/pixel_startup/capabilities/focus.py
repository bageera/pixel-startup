"""G34-L: organizational focus engine + G34-M acceptance loop.

Turns authorized evidence into explainable attention items ranked by explicit
policy — NOT an inbox summary. Every item carries its reason, the separate
ranking dimensions (urgency / impact / responsibility / confidence /
actionability), and a suggested action that stays a suggestion until the CHO
accepts it. Accepting a suggestion creates a durable task row (G34-M office
leg); the harness dispatch leg stays behind the existing B1-gated path.
External counterparties are dependencies, never CHO failures.
"""

from __future__ import annotations

import secrets
from datetime import date
from typing import Any

from fastapi import APIRouter, Depends, HTTPException, Request

from pixel_startup.api.office_compat import office_write_auth, require_auth
from pixel_startup.capabilities.financial import FinanceStore
from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
from pixel_startup.persistence.db import _now
from pixel_startup.persistence.store import TaskStore

router = APIRouter()

ATTENTION_CAP = 10  # bounded like every other projection


def _item(
    itype: str,
    title: str,
    reason: str,
    responsibility: str,
    bucket: str,
    *,
    urgency: str = "undated",
    impact: str = "",
    confidence: float = 0.0,
    actionable: bool = False,
    suggested: str = "",
    source_ref: str = "",
) -> dict:
    return {
        "id": f"att-{itype}-{source_ref or secrets.token_hex(4)}",
        "type": itype,
        "title": title,
        "reason": reason,
        "urgency": urgency,
        "impact": impact,
        "responsibility": responsibility,
        "bucket": bucket,  # cho_decision | vendor_dependency | missing_prereq
        "confidence": confidence,
        "actionable": actionable,
        "suggested_action": suggested,
        "source_ref": source_ref,
    }


def build_focus(db, scope: str = "company", today: date | None = None) -> dict:
    items: list[dict] = []
    finance = FinanceStore(db)
    for s in finance.all(scope):
        if s["kind"] == "invoice_received" and s["amount_cents"] is not None:
            verified = s["verification"] in ("confirmed_obligation", "confirmed_payment")
            items.append(
                _item(
                    "financial_obligation",
                    f"{s['counterparty']}: {s['amount_cents'] / 100:.2f} {s['currency'] or '?'}",
                    f"invoice reported by email; evidence {s['signal_id']} ({s['verification']})",
                    s["counterparty"] or "unknown vendor",
                    "vendor_dependency" if s["counterparty"] else "cho_decision",
                    urgency="dated" if s["due_date"] else "undated",
                    impact=f"{s['amount_cents'] / 100:.2f} {s['currency'] or '?'}",
                    confidence=float(s["confidence"]),
                    actionable=not verified,
                    suggested=(
                        "invoice already confirmed; nothing further"
                        if verified
                        else "review this invoice and confirm it as an obligation (or reject it)"
                    ),
                    source_ref=s["signal_id"],
                )
            )
        elif s["kind"] == "renewal_notice":
            items.append(
                _item(
                    "renewal",
                    f"{s['counterparty']}: contract renewal terms",
                    f"renewal signal {s['signal_id']} from email",
                    s["counterparty"] or "unknown vendor",
                    "vendor_dependency",
                    confidence=float(s["confidence"]),
                    suggested="ask the chief to prepare a renewal summary",
                    source_ref=s["signal_id"],
                )
            )

    pending_appr = [
        dict(a)
        for a in db.conn.execute(
            "SELECT * FROM approvals WHERE status = 'pending' ORDER BY created_at LIMIT ?",
            (ATTENTION_CAP,),
        ).fetchall()
    ]
    for a in pending_appr:
        items.append(
            _item(
                "pending_approval",
                f"approval {a['request_id']} waiting",
                f"{a['reason']} (task {a['task_id']})",
                "cho",
                "cho_decision",
                urgency="dated",
                confidence=1.0,
                actionable=False,  # decisions happen at the approval surface, not here
                suggested="decide this approval in the governance surface",
                source_ref=str(a["request_id"]),
            )
        )

    providers = ProviderLifecycleStore(db).all()
    for p in providers:
        if p["state"] in (
            "configuration_required",
            "authorization_required",
            "credential_reference_unavailable",
        ):
            items.append(
                _item(
                    "missing_prerequisite",
                    f"{p['provider_id']} is {p['state'].replace('_', ' ')}",
                    "provider cannot be used until its prerequisite is supplied",
                    "owner",
                    "missing_prereq",
                    confidence=1.0,
                    suggested="supply the missing configuration or credential reference",
                    source_ref=str(p["provider_id"]),
                )
            )

    # overdue CHO commitments from the G31 graph (responsibility/dependency models)
    if today is not None:
        iso = today.isoformat()
        rows = db.conn.execute(
            "SELECT id, title, due_at, owner_role FROM graph_nodes"
            " WHERE kind = 'commitment' AND status = 'active' AND due_at IS NOT NULL"
            " AND due_at < ? AND scope = ? ORDER BY due_at LIMIT ?",
            (iso, scope, ATTENTION_CAP),
        ).fetchall()
        for c in rows:
            items.append(
                _item(
                    "overdue_commitment",
                    f"{c['title']} (due {c['due_at']})",
                    "G31 commitment passed its due date without completion",
                    c["owner_role"] or "cho",
                    "cho_decision",
                    urgency="dated",
                    confidence=1.0,
                    suggested="complete it, reschedule it, or accept the slip",
                    source_ref=str(c["id"]),
                )
            )

    bucket_rank = {"cho_decision": 0, "missing_prereq": 1, "vendor_dependency": 2}
    items.sort(
        key=lambda i: (bucket_rank.get(i["bucket"], 9), i["urgency"] != "dated", -i["confidence"])
    )
    truncated = max(0, len(items) - ATTENTION_CAP)
    return {
        "items": items[:ATTENTION_CAP],
        "more": truncated,
        "policy": "decisions first, then dated, then confidence; external vendors are "
        "dependencies, never CHO failures",
    }


@router.get("/api/v1/org/focus")
async def focus(
    request: Request, scope: str = "company", _auth: str = Depends(require_auth)
) -> Any:
    if scope not in ("company", "household"):
        raise HTTPException(status_code=422, detail="scope must be company or household")
    return build_focus(request.app.state.container.providers["db"], scope, date.today())


@router.post("/api/v1/org/focus/{item_id}/accept")
async def accept_focus(
    request: Request, item_id: str, auth_method: str = Depends(office_write_auth)
) -> Any:
    """Accept a suggestion -> durable task row (the G34-M office leg)."""
    body = await request.json()
    if not isinstance(body, dict):
        body = {}
    db = request.app.state.container.providers["db"]
    focus = build_focus(db, "company", date.today())
    item = next((i for i in focus["items"] if i["id"] == item_id), None)
    if item is None or not item["actionable"]:
        raise HTTPException(
            status_code=400,
            detail="unknown or non-actionable suggestion; acceptance changes nothing",
        )
    tasks = TaskStore(db)
    import hashlib

    task_id = f"focus-{hashlib.md5(item_id.encode()).hexdigest()[:10]}"  # idempotent
    row = tasks.create(
        {
            "task_id": task_id,
            "kind": "g34.focus",
            "objective": item["suggested_action"],
            "requested_by": "owner",
            "assigned_employee_id": "mail_runner",  # the read-only workhorse
            "status": "created",
            "correlation_id": "focus-" + item["id"],
            "payload": {"source_ref": item["source_ref"], "bucket": item["bucket"]},
        }
    )
    return {
        "task": row,
        "next": "dispatch through the chief (RUN protocol); evidence returns to the board",
        "accepted_at": _now(),
    }
