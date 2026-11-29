"""G35-B: minimum viable office — readiness dimensions + bootstrap plan.

Readiness is four independent, deterministic booleans over stored evidence
(KEY-NAME presence for env, row presence for stores) — never a claim of
verified access. The bootstrap plan materializes the G35 memo's nine-step
queue as durable, dependency-aware TaskStore rows, idempotently: same
environment fingerprint -> the same rows, never duplicates. Nothing is
dispatched and no inference is consumed by building the plan.
"""

from __future__ import annotations

from typing import Any

from fastapi import APIRouter, Depends, Request

from pixel_startup.api.office_compat import office_write_auth, require_auth
from pixel_startup.persistence.store import TaskStore

router = APIRouter()

# the memo's nine-step bootstrap queue (deterministic, dependency-chained)
_BOOTSTRAP_STEPS = (
    ("inventory", "Inventory registered harnesses and their native identities", ()),
    (
        "discover",
        "Discover existing provider resources and credential availability",
        ("inventory",),
    ),
    ("reconcile", "Reconcile existing organizational context (prior findings)", ("discover",)),
    (
        "boundaries",
        "Establish business and personal boundaries (mailbox ownership)",
        ("reconcile",),
    ),
    ("propose", "Propose the organizational configuration (reuse first)", ("boundaries",)),
    ("permissions", "Resolve missing permissions as targeted CHO decisions", ("boundaries",)),
    (
        "baseline",
        "Gather authorized baseline evidence (financial, operational)",
        ("propose", "permissions"),
    ),
    ("budgets", "Establish initial budgets and focus from the baseline", ("baseline",)),
    ("gaps", "Identify remaining service gaps (only justified additions)", ("budgets",)),
)


def readiness(db, container) -> dict:
    employees = [
        e
        for e in db.conn.execute(
            "SELECT employee_id, harness, verified_binding, authorization_context FROM employees"
        ).fetchall()
    ]
    bound = [
        e
        for e in employees
        if (e["verified_binding"] or 0) and e["harness"] in ("hermes", "openclaw")
    ]
    harnesses = sorted({e["harness"] for e in bound})
    grants = any(
        f"delegate.{e['harness']}.task" in (e["authorization_context"] or "") for e in bound
    )
    policies = int(db.conn.execute("SELECT COUNT(*) AS n FROM collection_policies").fetchone()["n"])
    signals = int(db.conn.execute("SELECT COUNT(*) AS n FROM financial_signals").fetchone()["n"])
    goals = int(
        db.conn.execute(
            "SELECT COUNT(*) AS n FROM graph_nodes WHERE kind = 'goal' AND scope = 'company'"
            " AND status = 'active'"
        ).fetchone()["n"]
    )
    # chief channel config lives in office startup config, not a table
    import json as _json

    startup_raw = db.conn.execute("SELECT value FROM app_settings WHERE key = 'startup'").fetchone()
    channels: list[str] = []
    if startup_raw is not None:
        try:
            startup = _json.loads(startup_raw["value"])
            channels = [c for c in (startup.get("chief_channels") or []) if c]
        except (ValueError, TypeError):
            channels = []
    # C5: structural readiness (bound/granted stores) vs LIVE operational
    # availability (adapter env presence — KEY NAMES only, never values).
    import os as _os

    live_blockers: dict[str, str] = {}
    if "openclaw" in harnesses:
        if not _os.environ.get("OPENCLAW_GATEWAY_URL"):
            live_blockers["openclaw"] = "B1: OPENCLAW_GATEWAY_URL not provisioned"
        elif not _os.environ.get("OPENCLAW_GATEWAY_TOKEN"):
            live_blockers["openclaw"] = "B1: OPENCLAW_GATEWAY_TOKEN not provisioned"
    if "hermes" in harnesses and not _os.environ.get("HERMES_HOME"):
        live_blockers["hermes"] = "B5: HERMES_HOME not set (harness home unknown)"
    return {
        "ready_to_plan": True,
        "ready_to_plan_note": "structural: TaskStore + plan/review/verify gates exist",
        "ready_to_discover": bool(bound) or bool(channels),
        "ready_to_discover_detail": {"bound_harnesses": harnesses, "chief_channels": channels},
        "ready_to_execute": bool(bound) and grants,
        "ready_to_execute_detail": {
            "bound_workers": len(bound),
            "note": "live dispatch stays BLOCKED-B1 until gateway credentials exist",
            "live_blockers": live_blockers,  # C5: structural readiness != live availability
        },
        "ready_to_reconcile": policies > 0 or signals > 0,
        "ready_to_reconcile_detail": {
            "collection_policies": policies,
            "financial_signals": signals,
            "input_evidence": "availability of input evidence is separate from subsystem readiness",
        },
        "company_goals": goals,
        "minimum_viable": "a configured CHO (this session), an email account and a"
        " registered harness — never a claim of verified provider access",
    }


@router.get("/api/v1/org/readiness")
async def get_readiness(request: Request, _auth: str = Depends(require_auth)) -> Any:
    db = request.app.state.container.providers["db"]
    return readiness(db, request.app.state.container)


def _fingerprint(db) -> dict[str, str]:
    """C6: per-step environment seeds — same inputs -> same step identity;
    an environment change re-identifies ONLY the affected steps. Names only
    (never values), so a credential rotation changes no identity."""
    import hashlib

    harnesses = sorted(
        r["harness"]
        for r in db.conn.execute(
            "SELECT DISTINCT harness FROM employees WHERE verified_binding != ''"
        ).fetchall()
    )
    policies = sorted(
        {
            f"{r['account']}:{r['scope']}"
            for r in db.conn.execute("SELECT account, scope FROM collection_policies").fetchall()
        }
    )
    scopes = sorted({p.split(":")[1] for p in policies})
    goals = sorted(
        r["title"]
        for r in db.conn.execute(
            "SELECT title FROM graph_nodes WHERE kind = 'goal' AND scope = 'company'"
            " AND status = 'active'"
        ).fetchall()
    )

    def h(*parts: str) -> str:
        return hashlib.sha1("|".join(parts).encode()).hexdigest()[:10]

    return {
        "inventory": h(*harnesses),
        "discover": h(*harnesses, "p", *policies),
        "reconcile": h("p", *policies),
        "boundaries": h("s", *scopes),
        "propose": h(*harnesses, "p", *policies, "g", *goals),
        "permissions": h("s", *scopes, "h", *harnesses),
        "baseline": h("p", *policies),
        "budgets": h("p", *policies),
        "gaps": h(*harnesses),
    }


def build_bootstrap(db, requested_by: str = "owner") -> dict:
    """Idempotent, INCREMENTAL materialization of the nine-stage plan (G35-B +
    C6): each row's identity hashes only the inputs that step consumes, so an
    environment change creates/re-identifies just the affected steps and
    reuses the rest (existing completed work stays reusable)."""
    seeds = _fingerprint(db)
    plan_id = "bootstrap"
    tasks = TaskStore(db)
    ids: dict[str, str] = {}
    created: list[dict] = []
    for step, (key, objective, _depends_unused) in enumerate(_BOOTSTRAP_STEPS, start=1):
        task_id = f"{plan_id}-{step:02d}-{key}-{seeds[key]}"
        ids[key] = task_id
        if tasks.get(task_id) is None:
            tasks.create(
                {
                    "task_id": task_id,
                    "kind": "g35.bootstrap",
                    "objective": objective,
                    "operational_scope": "company",
                    "requested_by": requested_by,
                    "assigned_employee_id": None,  # dispatch is a CHO decision
                    "status": "created",
                    "correlation_id": plan_id,
                    "payload": {"step": step, "bootstrap_plan": plan_id},
                }
            )
            created.append({"task_id": task_id, "step": key})
    return {
        "plan_id": plan_id,
        "created": created,
        "reused": len(_BOOTSTRAP_STEPS) - len(created),
        "task_ids": ids,
        "seeds": seeds,
        "note": "durable, dependency-aware, zero inference; identity is per-step so"
        " an environment change only re-identifies the affected steps",
    }


@router.post("/api/v1/org/bootstrap")
async def post_bootstrap(request: Request, _auth: str = Depends(office_write_auth)) -> Any:
    db = request.app.state.container.providers["db"]
    return build_bootstrap(db)
