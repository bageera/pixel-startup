"""G35-C: organizational <-> harness execution reconciliation.

Extends the existing TaskStore (CAS) + audit_events substrate — no second
task store, no scheduler. Native harness states map onto existing
organizational transitions; unknown or stale observations never change
verified or terminal organizational state (CAS refuses, the observation is
still auditted). Uncertain dispatch outcomes are reconciled before any new
side-effecting dispatch of the same task.
"""

from __future__ import annotations

import json
from typing import Any

from fastapi import APIRouter, Depends, Request

from pixel_startup.persistence.db import Database
from pixel_startup.persistence.store import StorageError, TaskStore
from pixel_startup.security.auth import require_auth

router = APIRouter()

# C3: native harness state -> organizational transition target (or None = observation only).
# All targets are legal moves in TASK_TRANSITIONS from the states in the FROM set;
# anything unmapped is treated as unknown/stale and changes nothing.
NATIVE_STATE_MAP: dict[str, str | None] = {
    "accepted": "authorized",  # accepted but not dispatched (queued harness-side)
    "dispatch_refused": "blocked",
    "dispatched": "running",  # dispatch acknowledged
    "running": "running",  # self-move: progress ping, evidence merge only
    "waiting": "waiting",
    "completed": "completed",  # native execution completed; evidence pending verify
    "failed": "failed",
    "unavailable": "blocked",  # harness unavailable
    "intentionally_cancelled": "cancelled",  # the CHO's own cancel, echoed back
    # "pending"/"unknown"/anything-unlisted -> None: observation recorded, state untouched
}

# C7: deterministic, zero-inference CHO guidance per organizational status
_REQUIRED_ACTION: dict[str, str] = {
    "created": "accept (RUN/OFFER/accept) or ignore",
    "planning": "review the submitted plan",
    "authorized": "no action; awaiting dispatch",
    "dispatched": "no action; harness has the task",
    "running": "no action; awaiting harness completion",
    "waiting": "unblock the harness dependency then resume",
    "blocked": "clear the blocker or cancel the task",
    "completed": "verify against organizational evidence (or reject)",
    "verified": "no action; done",
    "failed": "decide: re-dispatch with a fresh request_key or abandon",
    "cancelled": "no action; intentionally closed",
}


@router.get("/api/v1/org/queue")
async def org_queue(request: Request, _auth: str = Depends(require_auth)) -> Any:
    db = request.app.state.container.providers["db"]
    return {
        "items": queue_view(db),
        "policy": "deterministic reconciliation over TASK_TRANSITIONS; zero inference",
    }


@router.post("/api/v1/tasks/{task_id}/reconcile")
async def reconcile_route(
    task_id: str, request: Request, _auth: str = Depends(require_auth)
) -> Any:
    try:
        body = await request.json()
    except ValueError:
        body: dict = {}
    db = request.app.state.container.providers["db"]
    return observe_execution(
        db,
        task_id,
        native_state=str(body.get("native_state", "")),
        native_execution_id=body.get("native_execution_id"),
        evidence_ref=body.get("evidence_ref"),
    )


def observe_execution(
    db: Database,
    task_id: str,
    native_state: str,
    native_execution_id: str | None = None,
    evidence_ref: str | None = None,
) -> dict:
    """C2/C3: durable observation + mapped transition. Stale/unknown observations
    are auditted and change nothing; concurrent reconciliation serializes on the
    TaskStore CAS (one winner, others recorded as already-reconciled)."""
    from pixel_startup.capabilities.delegation import _audit
    from pixel_startup.persistence.store import AuditStore

    audit = AuditStore(db)
    tasks = TaskStore(db)
    row = tasks.get(task_id)
    if row is None:
        return {"task_id": task_id, "reconciled": False, "reason": "unknown task"}
    target = NATIVE_STATE_MAP.get(native_state)
    evidence = {
        "task_id": task_id,
        "native_state": native_state,
        **({"native_execution_id": native_execution_id} if native_execution_id else {}),
        **({"evidence_ref": evidence_ref} if evidence_ref else {}),
    }
    if target is None:  # unknown/stale native state: auditted, state untouched
        _audit(
            audit,
            task_id,
            json.dumps({**evidence, "outcome": "observed, not mapped"}),
            "info",
        )
        return {**evidence, "reconciled": False, "reason": f"unknown native state '{native_state}'"}
    try:
        if row["status"] == target:
            tasks.attach(task_id, {"last_native_state": native_state})
            out = {
                **evidence,
                "reconciled": True,
                "transition": None,
                "reason": "already in target state",
            }
        else:
            tasks.attach(task_id, {"last_native_state": native_state}, new_status=target)
            out = {**evidence, "reconciled": True, "transition": f"{row['status']} -> {target}"}
    except StorageError as exc:  # CAS lost: stale observation can NEVER regress state
        out = {**evidence, "reconciled": False, "reason": f"stale observation refused: {exc}"}
    _audit(audit, task_id, json.dumps(out), "info")
    return out


# ponytail: the uncertain-dispatch gate is structural, not a function —
# _dispatch_task only ever dispatches created/planning/blocked rows, so an
# already-dispatched (uncertain) task can never be re-dispatched from the same
# request; reconcile via observe_execution() first.


def queue_view(db: Database) -> list[dict]:
    """C7: one CHO-readable queue row per non-terminal task (+ failed/cancelled
    last 10). Deterministic SQL + dict lookups; zero inference."""
    employees = {
        r["employee_id"]: r["harness"]
        for r in db.conn.execute("SELECT employee_id, harness FROM employees").fetchall()
    }
    out: list[dict] = []
    for r in db.conn.execute(
        "SELECT t.task_id, t.kind, t.status, t.assigned_employee_id, t.updated_at, t.objective,"
        " json_extract(t.payload, '$.blocker') AS blocker,"
        " json_extract(t.payload, '$.blocked_reason') AS blocked_reason,"
        " json_extract(t.payload, '$.last_native_state') AS last_native_state,"
        " json_extract(t.payload, '$.remote_id') AS remote_id"
        " FROM tasks t WHERE t.status NOT IN ('verified')"
        " ORDER BY t.updated_at DESC LIMIT 20"
    ).fetchall():
        last = db.conn.execute(
            "SELECT occurred_at, outcome, detail FROM audit_events WHERE detail LIKE ?"
            " AND action = 'delegation'"
            " ORDER BY occurred_at DESC, event_id DESC LIMIT 1",
            (f'%"{r["task_id"]}"%',),
        ).fetchone()
        progress = json.loads(last["detail"]) if last and last["detail"].startswith("{") else {}
        out.append(
            {
                "task_id": r["task_id"],
                "kind": r["kind"],
                "status": r["status"],
                "objective": (r["objective"] or "")[:160],
                "harness": employees.get(r["assigned_employee_id"], "none"),
                "native_execution_id": r["remote_id"] or progress.get("remote_id"),
                "last_native_state": r["last_native_state"] or progress.get("native_state"),
                "last_observed_at": last["occurred_at"] if last else None,
                "blocker": r["blocker"],
                "required_action": _REQUIRED_ACTION.get(r["status"], "cho_attention"),
            }
        )
    return out
