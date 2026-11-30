"""G35-H: previous-analysis reuse and incremental intelligence.

Findings are TaskStore rows (kind g35.finding) keyed by a STABLE analysis
identity: purpose + scope + the involved source identities + THEIR REVISIONS +
a policy version + the analysis contract version — never the environment
fingerprint. Identical evidence is reused WITHOUT new analysis; a changed
source revision invalidates ONLY findings that recorded that source; reports
are assembled from existing findings deterministically (no re-analysis), with
time-based urgency computed at render time. Semantic residuals that cannot be
resolved deterministically become bounded, authorized work packages — never
automatic model calls.
"""

import hashlib
import json
from typing import Any, Callable

from pixel_startup.persistence.db import Database

CONTRACT_VERSION = "h1"


def _sha(payload: str) -> str:
    return "find." + hashlib.sha256(payload.encode()).hexdigest()[:12]


def _source_revision(db: Database, key: str) -> str:
    """Current revision of one involved source, PRE-CALL queryable (reuse the
    G-track basis: provider facts_hash, collection checkpoint, or an explicit
    content revision carried by the caller — providers' CONTENT revisions are
    reported by their retrieval adapters, NOT implied by facts_hash)."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    if "|" in key:  # "<provider|label>" label-suffixed identity
        provider, label = key.split("|", 1)
        rec = ProviderLifecycleStore(db).get(provider)
        return f"{rec['dimensions']['facts_hash']}:{label}" if rec else "missing"

    if "@" in key:  # "identity@rev" — caller-declared CONTENT revision (H0):
        # provider config (facts_hash) may be unchanged while content changed
        return key.split("@", 1)[1]

    rec = ProviderLifecycleStore(db).get(key)
    if rec is not None:
        return rec["dimensions"]["facts_hash"]
    # task/knowledge sources carry their own revision in the request
    return "external"


def analysis_id(
    db: Database,
    purpose: str,
    scope: str,
    sources: list[str],
    policy_version: str = "v0",
) -> str:
    revs = {key: _source_revision(db, key) for key in sorted(sources)}
    blob = json.dumps(
        {
            "purpose": purpose,
            "scope": scope,
            "sources": revs,
            "policy": policy_version,
            "contract": CONTRACT_VERSION,
        },
        sort_keys=True,
    )
    return _sha(blob)


def record_finding(
    db: Database,
    purpose: str,
    scope: str,
    sources: list[str],
    kind: str,
    payload: dict[str, Any],
    policy_version: str = "v0",
) -> dict[str, Any]:
    """One finding under one analysis identity (idempotent: unchanged evidence
    reuses the row and never re-analyzes). Authorization is the CALLER's gate —
    a finding stores provenance, it grants nothing."""
    from pixel_startup.persistence.store import TaskStore

    fid = analysis_id(db, purpose, scope, sources, policy_version)
    tasks = TaskStore(db)
    revs = {key: _source_revision(db, key) for key in sorted(sources)}
    # N-pin: a caller-declared "@" revision is NOT a verified native revision
    basis = "caller_declared" if any("@" in k for k in sources) else "provider_record"
    block = {
        "analysis_id": fid,
        "purpose": purpose,
        "kind": kind,
        "payload": payload,
        "sources": [{"key": k, "revision": v, "revision_basis": basis} for k, v in revs.items()],
        "policy_version": policy_version,
        "contract": CONTRACT_VERSION,
        "stale": False,
    }
    existing = tasks.get(fid)
    if existing is None:
        tasks.create(
            {
                "task_id": fid,
                "kind": "g35.finding",
                "objective": f"{kind} for {purpose}",
                "operational_scope": scope,
                "requested_by": "system.analysis",
                "status": "created",
                "correlation_id": "analysis",
                "payload": {"finding": block},
            }
        )
        return {"finding_id": fid, "reused": False}
    return {"finding_id": fid, "reused": True}


def reuse_findings(
    db: Database,
    sources: list[str],
    authorization_ref: Callable[[str], bool] | None = None,
) -> list[dict[str, Any]]:
    """H2: locate valid findings for the involved source set. Each finding's
    recorded revisions are compared to the CURRENT source revisions (H0: that
    is the only freshness contract); a finding whose source changed becomes
    stale, NOT reused. Authorization revalidation: when a checker is supplied,
    a finding is reused only if it still passes (revocation stops reuse)."""
    keys = set(sources)
    out = []
    for row in db.conn.execute(
        "SELECT task_id, payload FROM tasks WHERE kind='g35.finding'"
    ).fetchall():
        payload = row["payload"]
        if not payload:
            continue
        try:
            block = json.loads(payload) if isinstance(payload, str) else payload
        except (json.JSONDecodeError, ValueError):
            continue
        finding = block.get("finding") or {}
        involved = [s["key"] for s in finding.get("sources", [])]
        if not keys & set(involved):
            continue
        current = {s["key"]: _source_revision(db, s["key"]) for s in finding.get("sources", [])}
        changed = any(s["revision"] != current.get(s["key"]) for s in finding.get("sources", []))
        auth_ok = True if authorization_ref is None else authorization_ref(row["task_id"])
        stale = bool(finding.get("stale")) or changed or not auth_ok
        finding["stale"] = stale
        finding["reusable"] = not stale
        out.append(
            {
                "finding_id": row["task_id"],
                "sources_uncertainty": any(
                    s.get("revision_basis") == "caller_declared" for s in finding.get("sources", [])
                ),
                **finding,
            }
        )
    return out


def invalidate(db: Database, source_key: str) -> int:
    """H3: mark findings that recorded source_key as obsolete (their evidence
    changed); unaffected findings and historical evidence are untouched."""
    from pixel_startup.persistence.store import TaskStore

    tasks = TaskStore(db)
    count = 0
    for row in db.conn.execute(
        "SELECT task_id, payload FROM tasks WHERE kind='g35.finding'"
    ).fetchall():
        payload = row["payload"]
        if not payload:
            continue
        block = json.loads(payload) if isinstance(payload, str) else payload
        finding = block.get("finding") or {}
        if any(s["key"] == source_key for s in finding.get("sources", [])):
            finding["stale"] = True
            finding["reusable"] = False
            tasks.attach(row["task_id"], {"finding": finding})
            count += 1
    return count


def daily_report(db: Database, scope: str = "company", today: str | None = None) -> dict[str, Any]:
    """H4: a report generated FROM existing findings with ZERO analysis: it
    reads g35.finding rows, marks stale ones honestly, and computes
    deterministically time-urgent items from recorded due dates. No model, no
    re-extraction, no provider calls."""
    from pixel_startup.capabilities.financial import FinanceStore
    from pixel_startup.capabilities.reconcile import _now

    rows = db.conn.execute("SELECT task_id, payload FROM tasks WHERE kind='g35.finding'").fetchall()
    items, stale, urgent = [], [], []
    for row in rows:
        payload = row["payload"]
        if not payload:
            continue
        block = json.loads(payload) if isinstance(payload, str) else payload
        finding = block.get("finding") or {}
        entry = {
            "finding_id": row["task_id"],
            "kind": finding.get("kind"),
            "purpose": finding.get("purpose"),
            "stale": finding.get("stale", False),
        }
        if entry["stale"]:
            stale.append(entry)
        else:
            items.append(entry)
        due = (finding.get("payload") or {}).get("due_date")
        if due and today and not entry["stale"] and due <= today:
            urgent.append(
                {
                    "finding_id": row["task_id"],
                    "due": due,
                    "reason": "due at or before today (deterministic time projection)",
                }
            )
    finance = FinanceStore(db)
    conflicts = finance.conflicts(scope)
    return {
        "report_version": "h1",
        "scope": scope,
        "generated_at": _now(),
        "findings": items,
        "stale_findings": stale,
        "urgent": urgent,
        "conflicts": len(conflicts),
        "analysis_repeated": False,  # by construction: reads existing rows only
        "model_usage": [],
    }


def residual_work(
    db: Database,
    purpose: str,
    scope: str,
    evidence_refs: list[str],
    expected_output: str,
    validation: str,
) -> dict[str, Any]:
    """H5: a bounded package for semantic work that cannot be resolved
    deterministically — it NEITHER runs a model NOR creates verified facts; it
    records what evidence is available, what output is expected and how it
    must be validated (routing to a QUALIFIED model is G35-M's decision)."""
    from pixel_startup.capabilities.context import _verify_auth_refs
    from pixel_startup.persistence.store import TaskStore

    rid = (
        "resid."
        + hashlib.sha256(
            f"{purpose}|{scope}|{json.dumps(sorted(evidence_refs))}".encode()
        ).hexdigest()[:12]
    )
    body = {
        "purpose": purpose,
        "scope": scope,
        "evidence": _verify_auth_refs(db, evidence_refs),
        "expected_output": expected_output,
        "validation": validation,
        "model_authorized": False,  # never implicit; G35-M budget policy needed
    }
    tasks = TaskStore(db)
    if tasks.get(rid) is None:
        tasks.create(
            {
                "task_id": rid,
                "kind": "g35.residual",
                "objective": f"semantic residual: {purpose}",
                "operational_scope": scope,
                "requested_by": "system.analysis",
                "status": "created",
                "correlation_id": "residual-work",
                "payload": {"residual": body},
            }
        )
        return {"residual_id": rid, "created": True}
    return {"residual_id": rid, "created": False}
