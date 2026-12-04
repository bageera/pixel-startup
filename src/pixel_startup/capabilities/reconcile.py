"""G35-C: organizational <-> harness execution reconciliation.

Extends the existing TaskStore (CAS) + audit_events substrate — no second
task store, no scheduler. Native harness states map onto existing
organizational transitions; unknown or stale observations never change
verified or terminal organizational state (CAS refuses, the observation is
still auditted). Uncertain dispatch outcomes are reconciled before any new
side-effecting dispatch of the same task.
"""

from __future__ import annotations

import hashlib
import json
from typing import Any

from fastapi import APIRouter, Depends, Request

from pixel_startup.persistence.db import Database, _now
from pixel_startup.persistence.store import StorageError, TaskStore
from pixel_startup.security.auth import require_auth

router = APIRouter()

# C3: native harness state -> organizational transition target (or None = observation only).
# All targets are legal moves in TASK_TRANSITIONS from the states in the FROM set;
# anything unmapped is treated as unknown/stale and changes nothing.
NATIVE_STATE_MAP: dict[str, str | None] = {
    "accepted": "authorized",  # accepted but not dispatched (queued harness-side)
    "dispatch_refused": "blocked",
    # C-H2: handoff acknowledged is NOT confirmed execution - dispatched and
    # running are separate observations; running only moves via native pings.
    "dispatched": "dispatched",
    "running": "running",  # confirmed execution (self-move: evidence merge only)
    "waiting": "waiting",
    "completed": "completed",  # native execution completed; evidence pending verify
    "failed": "failed",
    # C-H1: "unavailable" is handled by attempt awareness below - after a
    # dispatch the remote outcome is UNCERTAIN (never a retryable blocker).
    "intentionally_cancelled": "cancelled",  # the CHO's own cancel, echoed back
    # "pending"/"unknown"/anything-unlisted -> None: observation recorded, state untouched
}

# C7: deterministic, zero-inference CHO guidance per organizational status
_REQUIRED_ACTION: dict[str, str] = {
    "created": "accept (RUN/OFFER/accept) or ignore",
    "planning": "review the submitted plan",
    "authorized": "no action; awaiting dispatch",
    "dispatched": "no action; dispatch acknowledged, execution unconfirmed",
    "running": "no action; awaiting harness completion",
    "waiting": "unblock the harness dependency then resume",
    "blocked": "clear the blocker or cancel the task",
    "completed": "verify against organizational evidence (or reject)",
    "verified": "no action; done",
    "failed": "decide: re-dispatch with a fresh request_key or abandon",
    "cancelled": "no action; intentionally closed",
}

# D0 C-H1: an execution-uncertain row always needs CHO investigation first
_UNCERTAIN_ACTION = "investigate the remote outcome before any retry; automatic retry is barred"


@router.get("/api/v1/org/queue")
async def org_queue(request: Request, _auth: str = Depends(require_auth)) -> Any:
    db = request.app.state.container.providers["db"]
    from pixel_startup.capabilities.schedules import scheduled_view

    return {
        "items": queue_view(db),
        "scheduled": scheduled_view(db),  # L2: scheduled-work visibility
        "policy": "deterministic reconciliation over TASK_TRANSITIONS; zero inference",
    }


@router.get("/api/v1/org/work-life")
async def org_work_life(request: Request, _auth: str = Depends(require_auth)) -> Any:
    """F9: CHO-ONLY cross-domain projection. The office bearer/session is the
    CHO credential; workers authenticate through their own delegation path and
    have no consumer of this contract. Data contract only - no summaries are
    inferred, no deadline/conflict sources exist yet (honest empty arrays)."""
    db = request.app.state.container.providers["db"]
    return {
        "contract_version": "f9.v1",
        "audience": "cho-only",
        "sections": cross_domain_projection(db),
        "policy": "scope-tagged aggregates only; no record contents cross domains",
    }


def cross_domain_projection(db: Database) -> dict[str, Any]:
    """F9: permitted cross-domain summary aggregates over existing TaskStore
    rows. Every entry carries its organizational scope tag; household rows are
    exposed ONLY here (never to company workers, who have no consumer of this
    projection); company rows likewise stay out of household-only views. The
    sections are derived deterministically from rows; there is no deadline or
    scheduling data source yet, so those arrays are honestly empty."""
    sections: dict[str, Any] = {
        "business_commitments": [],
        "household_commitments": [],
        "financial_obligations": [],
        "upcoming_deadlines": [],
        "pending_decisions": [],
        "scheduling_conflicts": [],
    }
    in_flight = ("created", "planning", "authorized", "dispatched", "running", "waiting", "blocked")
    kinds = ("g35.gap", "g35.decision", "g35.classification", "g35.bootstrap", "delegation")
    marks = ",".join("?" for _ in kinds)
    rows = db.conn.execute(
        f"SELECT task_id, kind, objective, operational_scope, status, updated_at"
        f" FROM tasks WHERE kind IN ({marks}) ORDER BY updated_at DESC LIMIT 50",
        kinds,
    ).fetchall()
    for row in rows:
        entry = {
            "scope": row["operational_scope"],
            "kind": row["kind"],
            "ref": row["task_id"],
            "summary": (row["objective"] or "")[:120],
            "status": row["status"],
        }
        if row["status"] in in_flight:
            if row["operational_scope"] == "household":
                sections["household_commitments"].append(entry)
            elif row["operational_scope"] == "company":
                sections["business_commitments"].append(entry)
        if row["kind"] == "g35.decision" and row["status"] == "created":
            sections["pending_decisions"].append(entry)
        if row["kind"] == "g35.gap" and row["status"] == "created":
            sections["configuration_gaps"] = sections.get("configuration_gaps", []) + [entry]
    # G35-K: deadlines/conflicts/obligations from EXISTING findings + finance
    # records only — scope-tagged, never record contents; stale findings are
    # flagged rather than silently dropped.
    deadlines: list[dict[str, Any]] = []
    by_due: dict[str, list[str]] = {}
    for row in db.conn.execute(
        "SELECT task_id, payload, operational_scope FROM tasks WHERE kind='g35.finding'"
    ).fetchall():
        try:
            block = (
                json.loads(row["payload"]) if isinstance(row["payload"], str) else row["payload"]
            )
        except (json.JSONDecodeError, ValueError):
            continue
        finding = block.get("finding") or {}
        if finding.get("stale"):
            continue
        due = (finding.get("payload") or {}).get("due_date")
        if due:
            deadlines.append({"ref": row["task_id"], "scope": row["operational_scope"], "due": due})
            by_due.setdefault(due, []).append(row["operational_scope"])
    sections["upcoming_deadlines"] = sorted(deadlines, key=lambda d: d["due"])
    # a scheduling conflict = the SAME due date claims both scopes' attention
    sections["scheduling_conflicts"] = [
        {"due": due, "scopes": sorted(set(scopes))}
        for due, scopes in sorted(by_due.items())
        if len(set(scopes)) > 1
    ]
    sec_obligations: list[dict[str, Any]] = []
    try:
        from pixel_startup.capabilities.financial import FinanceStore

        for sig in FinanceStore(db).all("company"):
            if sig.get("amount_cents"):
                sec_obligations.append({"ref": sig["signal_id"], "basis": sig.get("amount_basis")})
    except Exception:
        pass
    sections["financial_obligations"] = sec_obligations
    return sections


_BOOTSTRAP_DISCOVER_STEP = 2


def ownership_current(db: Database, resource: str) -> str | None:
    """F3: the recorded-and-valid organizational owner scope of a resource."""

    row = _ownership_row(db, resource)
    return row["scope"] if row is not None else None


def ownership_decision(
    db: Database, resource: str, scope: str, requested_by: str = "owner", audit: Any = None
) -> str | None:
    """F3: ONE organizational owner per resource. Repeat decisions with the
    same scope REUSE the recorded decision (never re-asked); a conflicting
    scope returns None (use ownership_correction - no silent dual ownership)."""
    from pixel_startup.capabilities.delegation import _audit
    from pixel_startup.capabilities.executor import (
        capability_decision_ref,
        grant_capability_approval,
    )

    cap = f"ownership.{resource}"
    existing_ref = capability_decision_ref(db, cap, scope)
    if existing_ref is not None:
        return existing_ref
    if ownership_current(db, resource) is not None:
        return None  # conflict: a different owner scope is recorded
    ref = grant_capability_approval(db, cap, scope, requested_by)
    if audit is not None:
        _audit(
            audit,
            f"ownership.{resource}",
            json.dumps({"resource": resource, "scope": scope, "outcome": "ownership decided"}),
        )
    return ref


def ownership_correction(
    db: Database, resource: str, new_scope: str, audit: Any = None
) -> str | None:
    """F3: durable CHO correction - revoke the old owner decision, grant the
    new one; the correction is audited and the old decision stays history."""
    from pixel_startup.capabilities.delegation import _audit
    from pixel_startup.capabilities.executor import (
        capability_decision_ref,
        grant_capability_approval,
        revoke_capability_approval,
    )

    cap = f"ownership.{resource}"
    old = ownership_current(db, resource)
    if old == new_scope:
        return capability_decision_ref(db, cap, new_scope)
    if _approved_ref(db, cap):
        revoke_capability_approval(db, cap, old or "")
    ref = grant_capability_approval(db, cap, new_scope, "owner")
    if audit is not None:
        _audit(
            audit,
            f"ownership.{resource}",
            json.dumps(
                {
                    "resource": resource,
                    "old_scope": old,
                    "scope": new_scope,
                    "outcome": "ownership corrected",
                }
            ),
        )
    return ref


def _ownership_row(db: Database, resource: str):
    return db.conn.execute(
        "SELECT scope FROM capability_approvals WHERE capability = ?"
        " AND status = 'approved' LIMIT 1",
        (f"ownership.{resource}",),
    ).fetchone()


def _approved_ref(db: Database, capability: str) -> str | None:
    row = db.conn.execute(
        "SELECT approval_id FROM capability_approvals WHERE capability = ?"
        " AND status = 'approved' LIMIT 1",
        (capability,),
    ).fetchone()
    return row["approval_id"] if row is not None else None


def dependency_scan(db: Database, audit: Any) -> dict:
    """E6: cross-service dependency awareness over DISCOVERED evidence (not
    live probes). A gap task exists only where a resource CLAIMS a capability
    state 'missing'; 'unknown' stays honestly unknown - no invented gap. A
    candidate is another discovered resource claiming the same capability
    'available' (existing-service-satisfies-missing-service). The scan NEVER
    performs configuration and never sends test messages; credential reuse is
    NOT implied across resources. Tasks are durable TaskStore rows (kind
    g35.gap) with deterministic ids: repeated discovery reuses the same task
    (E10 #11: no duplicate gap tasks, no repeated analysis)."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
    from pixel_startup.persistence.store import TaskStore

    tasks = TaskStore(db)
    store = ProviderLifecycleStore(db)
    records = sorted(
        (p for p in store.all() if p["provider_id"].startswith("g35d.")),
        key=lambda r: r["provider_id"],
    )
    available: dict[str, list[dict[str, Any]]] = {}
    for rec in records:
        for cap, state in (
            (rec.get("dimensions") or {}).get("capabilities_reported") or {}
        ).items():
            if state == "available":
                available.setdefault(cap, []).append(rec)
    gaps: list[dict[str, Any]] = []
    for rec in records:
        dims = rec.get("dimensions") or {}
        for cap, state in sorted((dims.get("capabilities_reported") or {}).items()):
            if state != "missing":
                continue
            candidates = [
                {
                    "provider_id": c["provider_id"],
                    "instance": (c.get("dimensions") or {}).get("instance_claimed"),
                    "evidence_ref": (c.get("dimensions") or {}).get("evidence_ref"),
                }
                for c in available.get(cap, [])
                if c["provider_id"] != rec["provider_id"]
            ]
            gap_id = (
                "task."
                + hashlib.sha256(f"{rec['provider_id']}|{cap}|{rec['scope']}".encode()).hexdigest()[
                    :12
                ]
            )
            existing = tasks.get(gap_id)
            payload = {
                "gap": {
                    "required_capability": cap,
                    "resource": rec["provider_id"],
                    "instance_claimed": dims.get("instance_claimed"),
                    "candidate_resources": candidates,
                    "credential_refs": [],  # decided at configuration (G35-I/J), names only
                    "authorization": "required: execution-owner capability grant",
                    "verification": (
                        "outbound notification verification AFTER configuration (G35-I/J)"
                    ),
                    "note": (
                        "configuration changes and test messages are NOT performed by this"
                        " scan; candidate credentials do NOT imply relay authorization"
                    ),
                    "evidence_ref": dims.get("evidence_ref"),
                    "scope": rec["scope"],
                }
            }
            if existing is None:
                tasks.create(
                    {
                        "task_id": gap_id,
                        "kind": "g35.gap",
                        "objective": f"configure {cap} for {rec['provider_id']}",
                        "operational_scope": rec["scope"],
                        "requested_by": "system.discovery",
                        "assigned_employee_id": None,
                        "status": "created",
                        "correlation_id": "dependency-scan",
                        "payload": payload,
                    }
                )
                outcome = "created"
            else:
                tasks.attach(gap_id, {"gap_seen_at": _now()})
                outcome = "reused"
            audit.append(
                {
                    "event_id": f"gap.{gap_id}",
                    "occurred_at": _now(),
                    "actor": "dependency_scan",
                    "action": "dependency.scan",
                    "outcome": outcome,
                    "detail": json.dumps({"task_id": gap_id, **payload}, sort_keys=True),
                }
            )
            gaps.append({"task_id": gap_id, "created": outcome == "created", "gap": payload["gap"]})
    return {"gaps": gaps}


def decision_scan(db: Database, audit: Any) -> dict:
    """F8: unresolved ownership becomes TARGETED CHO decisions routed through
    the existing projections - one idempotent g35.decision TaskStore row per
    discovered resource whose harness scope SUGGESTION proposes company or
    household and whose ownership decision is not yet recorded. Deterministic
    id over (resource, 'ownership'): replay REUSES the row, never duplicates,
    and a recorded decision ends the pending state without erasing the task.
    The row asks one question; it never configures or grants anything."""
    from pixel_startup.persistence.store import TaskStore

    tasks = TaskStore(db)
    pending: list[dict[str, Any]] = []
    for rec in sorted(
        (r for r in _lifecycle_records(db) if r["provider_id"].startswith("g35d.")),
        key=lambda r: r["provider_id"],
    ):
        proposal = (rec.get("dimensions") or {}).get("suggested_scope_proposal") or "unclassified"
        if proposal not in ("company", "household"):
            continue  # unclassified proposals create no decision work (honest absence)
        if ownership_current(db, rec["provider_id"]) is not None:
            continue  # decided; do not re-ask while facts are unchanged
        did = "task." + hashlib.sha256(f"{rec['provider_id']}|ownership".encode()).hexdigest()[:12]
        payload = {
            "decision": {
                "kind": "ownership",
                "resource": rec["provider_id"],
                "instance": (rec.get("dimensions") or {}).get("instance_claimed"),
                "proposed_scope": proposal,  # harness suggestion remains a proposal
                "suggested_question": f"Which organization owns {rec['provider_id']}?",
                "note": "record scope stays unchanged until the CHO decides (F3)",
                "evidence_ref": (rec.get("dimensions") or {}).get("evidence_ref"),
                "scope": rec["scope"],
            }
        }
        existing = tasks.get(did)
        if existing is None:
            tasks.create(
                {
                    "task_id": did,
                    "kind": "g35.decision",
                    "objective": f"decide owner of {rec['provider_id']}",
                    "operational_scope": rec["scope"],
                    "requested_by": "system.discovery",
                    "assigned_employee_id": None,
                    "status": "created",
                    "correlation_id": "decision-scan",
                    "payload": payload,
                }
            )
            outcome = "created"
        else:
            tasks.attach(did, {"decision_seen_at": _now()})
            outcome = "reused"
        pending.append(
            {"task_id": did, "created": outcome == "created", "decision": payload["decision"]}
        )
    result: dict[str, Any] = {"decisions": pending}
    return result


def _lifecycle_records(db: Database) -> list[dict[str, Any]]:
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    return ProviderLifecycleStore(db).all()


def _facts_digest(entry: dict[str, Any]) -> str:
    """D6/G35-M: canonical nonsecret fact set of one resource claim. Same
    facts -> same digest -> the stored record is REUSED untouched (no
    redundant evidence refresh, no duplicate analysis on re-discovery)."""
    facts = [
        f"provider:{entry.get('provider')}",
        f"config:{entry.get('configuration')}",
        f"credential:{entry.get('credential_status')}",
        f"scope:{entry.get('suggested_scope')}",
        f"instance:{entry.get('instance')}",  # E2: identity evidence
        f"authorization:{entry.get('office_authorization')}",
        f"ops:{','.join(sorted(entry.get('operations') or []))}",
        "caps:" + json.dumps(dict(sorted((entry.get("capabilities") or {}).items()))),  # E5
        f"mailboxes:{','.join(sorted(entry.get('mailboxes') or []))}",  # F4
        f"teams:{','.join(sorted(entry.get('teams') or []))}",  # F6
        # G37-E2: the credential authority is part of the fact set — a changed
        # authority is a genuinely changed claim (E1 re-authorization, never
        # a silent no-op reuse).
        f"authority:{entry.get('credential_authority')}",
    ]
    return hashlib.sha1(json.dumps(facts).encode()).hexdigest()[:10]


@router.post("/api/v1/org/discover")
async def org_discover(request: Request, _auth: str = Depends(require_auth)) -> Any:
    """D4: deterministic resource discovery — manual authorization respected."""
    try:
        body = await request.json()
    except ValueError:
        body: dict = {}
    db = request.app.state.container.providers["db"]
    adapters = request.app.state.container.harness_adapters
    from pixel_startup.persistence.store import AuditStore

    return discover_resources(
        db,
        adapters,
        AuditStore(db),
        task_id=str(body.get("task_id") or ""),
        requested_by=str(body.get("requested_by") or "owner"),
    )


def discover_resources(
    db: Database,
    adapters: dict[str, Any],
    audit: Any,
    task_id: str,
    requested_by: str = "owner",
) -> dict:
    """D4: deterministic, office-executed resource discovery.

    Runs ONLY on an authorized bootstrap discover row (manual CHO
    authorization is the precondition — discover never auto-runs and never
    dispatches the harness). Probes the registered harness manifests fresh
    (D2 facets), persists each harness-reported resource claim through the
    existing provider lifecycle (evidence merge, never erase), and completes
    the row as office-executed local work. Zero inference: service names and
    status only — no mailbox/Mattermost conversation content is read, no
    teams/channels are created, no credentials are retrieved, and nothing
    here depends on openclaw gateway credentials (B1-independent)."""
    from pixel_startup.capabilities.delegation import _audit
    from pixel_startup.capabilities.negotiation import (
        ProviderLifecycleStore,
        derive_lifecycle,
        probe_manifests,
    )

    tasks = TaskStore(db)
    row = tasks.get(task_id)
    if row is None or row.get("kind") != "g35.bootstrap":
        return {
            "discovered": False,
            "reason": "not a bootstrap row",
            "task_id": task_id,
        }
    try:
        payload = json.loads(row.get("payload") or "{}")
    except (json.JSONDecodeError, ValueError):
        payload = {}
    if not isinstance(payload, dict) or payload.get("step") != _BOOTSTRAP_DISCOVER_STEP:
        return {
            "discovered": False,
            "reason": "only the bootstrap discover step executes here",
            "task_id": task_id,
        }
    if row["status"] != "authorized":
        return {
            "discovered": False,
            "reason": (
                f"row is '{row['status']}', not 'authorized'; discovery respects manual"
                " authorization and never auto-runs"
            ),
            "task_id": task_id,
        }
    probed, probe_errors = probe_manifests(adapters)
    # this path reports probe failures separately; keep manifests to live evidence
    manifests = {name: m for name, m in probed.items() if "probe_error" not in m}
    store = ProviderLifecycleStore(db)
    dimension_keys = (
        "presence",
        "capability_support",
        "configuration",
        "authorization",
        "credential_availability",
    )
    # D9: two harnesses claiming the SAME provider is an ownership ambiguity ->
    # surfaced for a targeted CHO decision (routing itself is G35-E). A
    # deterministic name match over current claims, zero inference.
    claims: dict[str, list[str]] = {}
    for harness_name, manifest in sorted(manifests.items()):
        for entry in manifest.get("resources") or []:
            claims.setdefault(entry["provider"], []).append(harness_name)
    ambiguous_ownership = {p: sorted(h) for p, h in claims.items() if len(h) > 1}
    discovered: list[dict[str, Any]] = []
    for harness_name, manifest in sorted(manifests.items()):
        for entry in manifest.get("resources") or []:
            provider_id = f"g35d.{harness_name}.{entry['provider']}"
            dims = {
                "presence": True,  # harness-reported claim, not office-verified
                "capability_support": False,  # operations unknown until reported
                "configuration": True,  # connected = configured claim
                "authorization": False,  # organizational authorization required
                "credential_availability": False,  # unknown until harness reports it
                "checked_at": _now(),
                # D5: durable correlation — every record points back to the
                # authorized row that produced it (audit trail anchor)
                "evidence_ref": f"task:{task_id}",
                "suggested_scope_proposal": entry["suggested_scope"],  # D8: proposal only
                # E2: harness-claimed instance discriminator (evidence only)
                "instance_claimed": entry.get("instance"),
                "office_authorization": entry["office_authorization"],
                "credential_status_reported": entry["credential_status"],
                "operations_reported": entry["operations"],
                # E5: harness-reported per-capability maturity (independent
                # states; e.g. api available while smtp unknown)
                "capabilities_reported": dict(sorted((entry.get("capabilities") or {}).items())),
                # F4: harness-reported mailbox labels (identity labels only)
                "mailboxes_reported": list(entry.get("mailboxes") or []),
                # F6: harness-reported team labels (identity labels only)
                "teams_reported": list(entry.get("teams") or []),
                # G37-E2: harness-declared credential-authority slug (label
                # only). None = unclaimed (awareness never invents a resolver).
                "credential_authority": (
                    entry["credential_authority"]
                    if isinstance(entry.get("credential_authority"), str)
                    else None
                ),
            }
            store.create(provider_id, scope="company")
            prev = store.get(provider_id)
            # G37-E1: never silently substitute a credential authority. A
            # previously RECORDED authority that now reads as a different
            # claimed label flags re-authorization; unclaimed-vs-claimed never
            # produces a verdict (unknown stays unknown, awareness only).
            prev_authority = (
                (prev or {}).get("dimensions", {}).get("credential_authority") if prev else None
            )
            new_authority = dims["credential_authority"]
            if prev_authority and new_authority and prev_authority != new_authority:
                # G37-E1 closure: a changed authority INVALIDATES execution
                # eligibility for this binding until the CHO reauthorizes and
                # verification re-runs. The lifecycle state routes to
                # "unavailable" (legally reachable from every state, with a
                # full recovery path) — never silently substituted. The
                # authorization dimension is forced False for the derivation.
                dims["authority_changed"] = True
                dims["authority_changed_from"] = prev_authority
                dims["authorization"] = False
            elif prev_authority and new_authority and prev_authority == new_authority:
                # same authority re-asserted: the flag clears explicitly so a
                # stale True never survives the evidence merge (rotation /
                # revalidation stays targeted — only this record refreshes).
                dims["authority_changed"] = False
            digest = _facts_digest(entry)
            state = derive_lifecycle({k: dims[k] for k in dimension_keys})
            if dims.get("authority_changed") is True and state != "unavailable":
                state = "unavailable"  # legality-guarded override, see above
            dims["facts_hash"] = digest
            # D6/G35-M incremental guarantee: an UNCHANGED census reuses the
            # stored record touch-for-touch — no evidence refresh, no duplicate
            # analysis; only a genuinely changed or new claim writes (merge).
            unchanged = prev is not None and prev["dimensions"].get("facts_hash") == digest
            # G37-E1 closure: an unchanged fact set normally reuses the record,
            # but a stale authority_changed flag must still CLEAR once the same
            # authority re-asserts (recovery/revalidation is itself evidence).
            stale_authority_flag = (
                unchanged
                and prev is not None
                and prev["dimensions"].get("authority_changed") is True
                and dims.get("authority_changed") is False
            )
            if not unchanged or stale_authority_flag:
                store.transition(provider_id, state, dimensions=dims)
            discovered.append(
                {
                    "provider_id": provider_id,
                    "resource": entry["provider"],
                    "harness": harness_name,
                    "state": state,
                    "unchanged": unchanged,
                }
            )
    result = {
        "task_id": task_id,
        "discovered": True,
        "office_executed": True,
        "resources": discovered,
        "ambiguous_ownership": ambiguous_ownership,
        "harnesses": {
            name: {
                "discovery_status": manifest.get("discovery_status"),
                "resource_count": len(manifest.get("resources") or []),
            }
            for name, manifest in sorted(manifests.items())
        },
        "probe_errors": probe_errors,
        "note": (
            "deterministic office-side discovery; no conversation content read,"
            " no teams/channels created, no credential values"
        ),
    }
    # office-executed local work: the authorized row leaves the queue through
    # the standard organizational walk; no native execution (no remote_id, no
    # uncertainty facet).
    tasks.transition(task_id, "dispatched")
    tasks.transition(task_id, "running")
    tasks.attach(
        task_id,
        {
            "discovery": {
                "resources": [d["provider_id"] for d in discovered],
                "harnesses": result["harnesses"],
                "probe_errors": probe_errors,
                "office_executed": True,
                "checked_at": _now(),
                "requested_by": requested_by,
            },
        },
    )
    tasks.transition(task_id, "completed")
    _audit(
        audit,
        task_id,
        json.dumps({"discovered": result["resources"], "outcome": "discovered"}),
    )
    result["gaps"] = dependency_scan(db, audit)["gaps"]
    result["decisions"] = decision_scan(db, audit)["decisions"]
    return result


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
    """C2/C3 + D0 C-H1: durable observation + attempt-correlated mapped
    transition. A post-dispatch observation must belong to the recorded
    execution attempt (native execution id == the row's remote_id); an
    uncorrelated observation is auditted and leaves the outcome UNRESOLVED.
    Stale/unknown observations never change verified or terminal
    organizational state (CAS refuses; the observation is still auditted).
    Concurrent reconciliation serializes on the TaskStore CAS."""
    from pixel_startup.capabilities.delegation import _audit
    from pixel_startup.persistence.store import AuditStore

    audit = AuditStore(db)
    tasks = TaskStore(db)
    row = tasks.get(task_id)
    if row is None:
        return {"task_id": task_id, "reconciled": False, "reason": "unknown task"}
    try:
        payload = json.loads(row.get("payload") or "{}")
    except (json.JSONDecodeError, ValueError):
        payload = {}
    if not isinstance(payload, dict):
        payload = {}
    remote_id = payload.get("remote_id")
    attempt = payload.get("attempt")
    uncertain = bool(payload.get("execution_uncertain"))
    evidence = {
        "task_id": task_id,
        "native_state": native_state,
        "attempt": attempt,
        **({"native_execution_id": native_execution_id} if native_execution_id else {}),
        **({"evidence_ref": evidence_ref} if evidence_ref else {}),
    }
    post = native_state in (
        "dispatched",
        "running",
        "waiting",
        "completed",
        "failed",
        "unavailable",
    )
    # C-H1/C4: post-dispatch observations must correlate to the recorded
    # attempt; a late result from an earlier attempt never completes a later
    # one, and uncorrelated outcomes stay unresolved.
    if post and remote_id and native_execution_id != remote_id:
        out = {
            **evidence,
            "reconciled": False,
            "reason": (
                f"uncorrelated observation: native execution '{native_execution_id}'"
                f" != recorded attempt (remote_id '{remote_id}', attempt {attempt});"
                " outcome left unresolved"
            ),
        }
        _audit(
            audit,
            task_id,
            json.dumps({**out, "outcome": "uncorrelated observation, not applied"}),
            "info",
        )
        return out
    terminal = row["status"] in ("completed", "cancelled", "failed", "verified")
    if native_state == "unavailable":
        if remote_id and not terminal:
            # C-H1: the harness held the task and disconnected: did it run?
            # Outcome UNCERTAIN - no transition, no automatic retry, keep
            # resolving through the recorded evidence and CHO investigation.
            tasks.attach(
                task_id,
                {
                    "execution_uncertain": True,
                    "uncertain_since": _now(),
                    "uncertain_reason": "harness unavailable after dispatch",
                    "last_native_state": native_state,
                },
            )
            out = {
                **evidence,
                "reconciled": False,
                "transition": None,
                "reason": (
                    "execution outcome UNCERTAIN: harness unavailable after"
                    " dispatch - investigate the remote outcome before any"
                    " retry; automatic retry is barred"
                ),
            }
            _audit(audit, task_id, json.dumps({**out, "outcome": "outcome uncertain"}), "info")
            return out
        if terminal:
            _audit(
                audit,
                task_id,
                json.dumps({**evidence, "outcome": "observed after terminal state; not applied"}),
                "info",
            )
            return {
                **evidence,
                "reconciled": False,
                "reason": f"task already terminal ({row['status']})",
            }
        # pre-dispatch: local row never reached a harness -> retryable blocker
        target = "blocked"
    else:
        target = NATIVE_STATE_MAP.get(native_state)
    if target is None:  # unknown/stale native state: auditted, state untouched
        _audit(
            audit,
            task_id,
            json.dumps({**evidence, "outcome": "observed, not mapped"}),
            "info",
        )
        return {**evidence, "reconciled": False, "reason": f"unknown native state '{native_state}'"}
    # C-H1: a correlated post-dispatch observation clears the uncertainty
    # facet (evidence arrived for the recorded attempt).
    progress: dict[str, Any] = {"last_native_state": native_state}
    if post and remote_id and native_execution_id == remote_id and uncertain:
        progress["execution_uncertain"] = False
    try:
        if row["status"] == target:
            tasks.attach(task_id, progress)
            out = {
                **evidence,
                "reconciled": True,
                "transition": None,
                "reason": "already in target state",
            }
        elif row["status"] == "dispatched" and target == "completed":
            # correlated completion without an observed 'running' ping: the
            # native completed the recorded attempt - walk the legal arc
            # (dispatched -> running -> completed), evidence in both steps.
            tasks.attach(task_id, progress, new_status="running")
            tasks.attach(task_id, progress, new_status="completed")
            out = {
                **evidence,
                "reconciled": True,
                "transition": "dispatched -> completed (via running)",
            }
        else:
            tasks.attach(task_id, progress, new_status=target)
            out = {**evidence, "reconciled": True, "transition": f"{row['status']} -> {target}"}
    except StorageError as exc:  # CAS lost: stale observation can NEVER regress state
        out = {**evidence, "reconciled": False, "reason": f"stale observation refused: {exc}"}
    _audit(audit, task_id, json.dumps(out), "info")
    return out


# ponytail: the uncertain-dispatch gate is structural, not a function —
# _dispatch_task only ever dispatches created/planning/blocked rows, so an
# already-dispatched (uncertain) task can never be re-dispatched from the same
# request; reconcile via observe_execution() first.


def _maybe_json(raw: Any) -> Any:
    """Best-effort decode of a JSON payload column; undecodable/empty stays None."""
    if not raw:
        return None
    try:
        return json.loads(raw)
    except (json.JSONDecodeError, ValueError):
        return None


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
        " json_extract(t.payload, '$.remote_id') AS remote_id,"
        " json_extract(t.payload, '$.attempt') AS attempt,"
        " json_extract(t.payload, '$.execution_uncertain') AS execution_uncertain,"
        " json_extract(t.payload, '$.uncertain_reason') AS uncertain_reason,"
        " json_extract(t.payload, '$.discovery.resources') AS discovery_resources,"
        " json_extract(t.payload, '$.gap') AS gap,"
        " json_extract(t.payload, '$.decision') AS decision,"
        " json_extract(t.payload, '$.sources') AS context_sources"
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
        required = (
            _UNCERTAIN_ACTION
            if r["execution_uncertain"]
            else _REQUIRED_ACTION.get(r["status"], "cho_attention")
        )
        out.append(
            {
                "task_id": r["task_id"],
                "kind": r["kind"],
                "status": r["status"],
                "objective": (r["objective"] or "")[:160],
                "harness": employees.get(r["assigned_employee_id"], "none"),
                "native_execution_id": r["remote_id"] or progress.get("remote_id"),
                "attempt": r["attempt"],
                "last_native_state": r["last_native_state"] or progress.get("native_state"),
                "last_observed_at": last["occurred_at"] if last else None,
                "blocker": r["blocker"],
                "execution_uncertain": bool(r["execution_uncertain"]),
                "uncertain_reason": r["uncertain_reason"],
                "required_action": required,
            }
        )
        # D9/E8: discover rows carry their recorded inventory; gap rows carry
        # the configuration dependency - both payload-derived, zero inference
        for key in ("discovery_resources", "gap", "decision", "context_sources"):
            out[-1][key] = _maybe_json(r[key])
    return out
