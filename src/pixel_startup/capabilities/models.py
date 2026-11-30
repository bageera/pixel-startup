"""G35-M: economic discipline and qualified local inference policy.

Registry + router only — NO model is invoked here. Qualifications are
responsibility-specific (never a universal ranking); the tier ladder is
reuse -> deterministic -> qualified local -> CHO-exactly-authorized cloud ->
CHO review; `resource_budgets: None` means NOTHING is inferred (None is not
unlimited); every inference is charged to a durable usage ledger. Live Ollama
qualification is BLOCKED until an actual local model host is reachable.
"""

import hashlib
import json
from typing import Any

from pixel_startup.persistence.db import Database

CONTRACT = "m1"


def _sha(payload: str) -> str:
    return hashlib.sha256(payload.encode()).hexdigest()[:12]


def record_qualification(
    db: Database,
    responsibility: str,
    model: str,
    runtime: str,
    quantization: str | None,
    metrics: dict[str, Any],
    dataset_ref: str,
    thresholds: dict[str, Any],
    resource_measurements: dict[str, Any] | None = None,
    expires_at: str | None = None,
) -> dict[str, Any]:
    """One qualification per (responsibility, model, dataset). The held-out
    metrics must beat the PRE-DECLARED thresholds or the qualification is
    recorded as failed (failed quals exist as evidence, never as eligibility)."""
    from pixel_startup.persistence.store import TaskStore

    mins = thresholds.get("min") or {}
    maxs = thresholds.get("max") or {}
    for name, limit in mins.items():
        if name not in metrics or metrics[name] < limit:
            break
    else:
        for name, limit in maxs.items():
            if name not in metrics or metrics[name] > limit:
                break
        else:
            pass
    failed = any(
        (name not in metrics or metrics[name] < limit) for name, limit in mins.items()
    ) or any((name not in metrics or metrics[name] > limit) for name, limit in maxs.items())
    if failed:
        body = {
            "responsibility": responsibility,
            "model": model,
            "runtime": runtime,
            "quantization": quantization,
            "metrics": metrics,
            "dataset_ref": dataset_ref,
            "thresholds": thresholds,
            "resource_measurements": resource_measurements or {},
            "status": "failed_thresholds",
            "expires_at": expires_at,
            "contract": CONTRACT,
        }
        qid = "g35qual." + _sha(f"{responsibility}|{model}|failed")
        tasks = TaskStore(db)
        if tasks.get(qid) is None:
            tasks.create(
                {
                    "task_id": qid,
                    "kind": "g35.qual",
                    "objective": f"qualification FAILED: {model} for {responsibility}",
                    "operational_scope": "company",
                    "requested_by": "owner",
                    "status": "failed",
                    "correlation_id": "model-qualification",
                    "payload": {"qualification": body},
                }
            )
        return {"qualified": False, "reason": f"{name} below threshold"}
    qid = "g35qual." + _sha(f"{responsibility}|{model}|pass")
    body = {
        "responsibility": responsibility,
        "model": model,
        "runtime": runtime,
        "quantization": quantization,
        "metrics": metrics,
        "dataset_ref": dataset_ref,
        "thresholds": thresholds,
        "resource_measurements": resource_measurements or {},
        "status": "qualified",
        "expires_at": expires_at,
        "contract": CONTRACT,
    }
    tasks = TaskStore(db)
    if tasks.get(qid) is None:
        tasks.create(
            {
                "task_id": qid,
                "kind": "g35.qual",
                "objective": f"qualification: {model} for {responsibility}",
                "operational_scope": "company",
                "requested_by": "owner",
                "status": "verified",
                "correlation_id": "model-qualification",
                "payload": {"qualification": body},
            }
        )
    return {"qualified": True, "qualification_id": qid}


def qualified_model(
    db: Database, responsibility: str, today: str | None = None
) -> dict[str, Any] | None:
    """The CURRENTLY qualified model for ONE responsibility (expiry-aware)."""
    for row in db.conn.execute(
        "SELECT task_id, payload FROM tasks WHERE kind='g35.qual'"
    ).fetchall():
        try:
            block = (
                json.loads(row["payload"]) if isinstance(row["payload"], str) else row["payload"]
            )
        except (json.JSONDecodeError, ValueError):
            continue
        qual = block.get("qualification") or {}
        if qual.get("responsibility") != responsibility or qual.get("status") != "qualified":
            continue
        if expires := qual.get("expires_at"):
            if today and expires < today:
                continue  # expired: requires re-qualification
        return {
            "qualification_id": row["task_id"],
            **{k: qual[k] for k in ("model", "runtime", "quantization", "contract")},
        }
    return None


def charge(
    db: Database, scope: str, tier: str, tokens: int, ref: str, policy: dict[str, Any] | None = None
) -> dict[str, Any]:
    """Every inference cost is durable evidence (M8); anything not measured
    stays unknown — we never fabricate an emission number. When a policy is
    supplied, the charge IS the reservation: the budget check happens at
    settlement, so distinct concurrent refs are serialized by SQLite and
    cannot overdraw the budget together."""
    from pixel_startup.persistence.store import TaskStore

    if policy and tier == "local" and policy.get("local_token_budget") is not None:
        room = int(policy["local_token_budget"]) - _spent(db, scope, "local")
        if tokens > room:
            return {"charged": False, "reason": f"budget exceeded: needs {tokens}, room {room}"}
    uid = "usage." + _sha(f"{ref}|{tier}|{tokens}|{scope}")
    tasks = TaskStore(db)
    if tasks.get(uid) is not None:
        return {"charged": True, "usage_id": uid, "already_settled": True}
    tasks.create(
        {
            "task_id": uid,
            "kind": "g35.usage",
            "objective": f"{tier} usage: {tokens} tokens ({scope})",
            "operational_scope": scope,
            "requested_by": "system.routing",
            "status": "verified",
            "correlation_id": "usage-ledger",
            "payload": {
                "usage": {"tier": tier, "tokens": tokens, "scope": scope, "measured": True}
            },
        }
    )
    return {"charged": True, "usage_id": uid}


def _spent(db: Database, scope: str, tier: str) -> int:
    total = 0
    for row in db.conn.execute("SELECT payload FROM tasks WHERE kind='g35.usage'").fetchall():
        try:
            block = (
                json.loads(row["payload"]) if isinstance(row["payload"], str) else row["payload"]
            )
        except (json.JSONDecodeError, ValueError):
            continue
        usage = block.get("usage") or {}
        if usage.get("scope") == scope and usage.get("tier") == tier:
            total += usage.get("tokens", 0)
    return total


def route_semantic(
    db: Database,
    responsibility: str,
    scope: str,
    ref: str,
    escalation_granted: bool = False,
    budget_policy: dict[str, Any] | None = None,
    host_pressure: bool = False,
    deterministic_ready: bool = False,
    reuse_findings_ready: bool = False,
) -> dict[str, Any]:
    """The M5 ladder, decided from durable facts. Returns the tier DECISION;
    no model is invoked by this function (executors call qualified runtimes)."""
    if reuse_findings_ready:
        return {"tier": 0, "action": "reuse_existing_findings", "tokens": 0}
    if deterministic_ready:
        return {"tier": 1, "action": "deterministic_processing", "tokens": 0}
    if host_pressure:
        return {
            "tier": 2,
            "action": "deferred_backpressure",
            "reason": "local host under pressure; bounded deferral",
        }
    model = qualified_model(db, responsibility)
    if model is None:
        return {
            "tier": 4,
            "action": "cho_review",
            "reason": f"no currently qualified model for responsibility '{responsibility}'",
        }
    policy = budget_policy or {}
    if policy.get("resource_budgets") is None or policy.get("local_token_budget") is None:
        return {
            "tier": 4,
            "action": "cho_review",
            "reason": "resource_budgets is None: None means NOTHING, not unlimited (M6)",
        }
    tokens = int(policy["local_token_budget"]) - _spent(db, scope, "local")
    if tokens <= 0:
        return {
            "tier": 4,
            "action": "budget_exhausted_cho_review",
            "reason": "local token budget exhausted",
        }
    if escalation_granted:
        return {
            "tier": 3,
            "action": "authorized_cloud_escalation",
            "model": model["model"],
            "tokens_remaining": tokens,
        }
    return {"tier": 2, "action": "qualified_local_inference", **model, "tokens_remaining": tokens}
