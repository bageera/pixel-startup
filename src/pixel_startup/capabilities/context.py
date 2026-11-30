"""G35-G: scoped organizational context resolution.

Deterministic retrieval-before-analysis over EXISTING mechanisms:
requests are TaskStore rows (kind g35.context, deterministic id) tied to an
established organizational task; sources are resolved in fixed precedence;
targeted retrieval happens only for explicitly permitted sources whose G35-E
read route is authorized (capability-exact approvals, ownership-boundary
markers); retrieved content is DATA, never authority. Everything bounds
(reserved sizes, max_records), everything records its cost, and model usage
is NONE here — assembly is deterministic, so any downstream model work is
honestly billed to G35-M, not hidden in this package.
"""

import hashlib
import json
import time
from typing import Any

from pixel_startup.persistence.db import Database

# G3: deterministic source resolution order
SOURCE_ORDER = (
    "org_facts",  # ownership/classification/records (no network)
    "taskstore_evidence",  # prior task results, audits, collection metadata
    "service_records",  # finance signals + existing extraction (already local)
    "documents",  # existing extracted documents (none stored yet)
    "historical_knowledge",  # authorized harness/ChromaDB knowledge (unauthorized unless approved)
    "targeted_retrieval",  # explicit permitted-source retrieval via read routes
)

REQUEST_FIELDS = (
    "task_id",
    "scope",
    "requester",
    "owner",
    "objective",
    "required_information",
    "permitted_sources",
    "permitted_operations",
    "authorization_refs",
    "time_range",
    "freshness",
    "max_records",
    "max_context_size",
    "resource_limits",
    "evidence_expectations",
)


def _now_ms() -> int:
    return int(time.time() * 1000)


def _sha(payload: str) -> str:
    return "ctx." + hashlib.sha256(payload.encode()).hexdigest()[:12]


def make_context_request(
    task_id: str,
    scope: str,
    requester: str,
    owner: str,
    objective: str,
    required_information: list[str],
    permitted_sources: list[dict[str, Any]],
    permitted_operations: list[str] | None = None,
    authorization_refs: list[str] | None = None,
    time_range: dict[str, Any] | None = None,
    freshness: str = "latest",
    max_records: int = 20,
    max_context_size: int = 20000,
    resource_limits: dict[str, Any] | None = None,
    evidence_expectations: str = "references sufficient",
) -> dict[str, Any]:
    """G2: bounded request. The organizational task must EXIST (established
    purpose); discovery of a resource never appears here."""
    required = [f for f in required_information if isinstance(f, str)][:20]
    sources = [
        s
        for s in (permitted_sources or [])
        if isinstance(s, dict) and isinstance(s.get("name"), str)
    ]
    return {
        "task_id": task_id,
        "scope": scope if scope in ("company", "household") else "unclassified",
        "requester": requester,
        "owner": owner,
        "objective": str(objective)[:200],
        "required_information": required,
        "permitted_sources": sources,
        "permitted_operations": [str(o) for o in (permitted_operations or [])],
        "authorization_refs": [str(a) for a in (authorization_refs or [])],
        "time_range": time_range or {},
        "freshness": freshness,
        "max_records": min(int(max_records), 200),
        "max_context_size": min(int(max_context_size), 200000),
        "resource_limits": resource_limits or {},
        "evidence_expectations": evidence_expectations,
    }


def _ownership_ready(db: Database, source: dict[str, Any]) -> bool:
    """G4/G14: ownership boundary. A named source (mailbox/team/label) requires
    its F3/F4/F6 ownership marker (kind-segmented per F4/F6); provider
    ownership alone is insufficient."""
    from pixel_startup.capabilities.reconcile import ownership_current

    resource = source.get("resource", "")
    label, segment = None, None
    for key, seg in (("mailbox", "mailbox"), ("team", "team"), ("label", "")):
        if source.get(key):
            label, segment = source[key], seg
            break
    if not resource:
        return True  # non-resource sources (taskstore/knowledge facts)
    if not ownership_current(db, resource):
        return False
    if label:
        marker = f"{resource}.{segment}.{label}" if segment else f"{resource}.{label}"
        if not ownership_current(db, marker):
            return False
    return True


def _email_gate(db: Database, source: dict[str, Any], request: dict[str, Any]) -> tuple[str, str]:
    """G4/G5: email retrieval rides the OFFICE-native collection path (G34
    collection store) - NOT the harness. Gate = ownership marker + explicit
    capability-exact approval + an ENABLED collection policy (the checkpoint
    contract); a whole-mailbox sweep is refused by the request bounds."""
    from pixel_startup.capabilities.collection import CollectionStore
    from pixel_startup.capabilities.executor import capability_decision_ref

    label = source.get("mailbox", "")
    if capability_decision_ref(db, "email.read", request["scope"]) is None:
        return "unauthorized", f"grant email.read for {request['scope']}"
    policy = next(
        (
            p
            for p in CollectionStore(db).list()
            if p["account"] == label and int(p.get("enabled", 0) or 0)
        ),
        None,
    )
    if policy is None:
        return "blocked", f"no enabled collection policy (checkpoint) for mailbox {label}"
    return "ready", "office"


def _route_ready(
    db,
    harness_adapters: dict[str, Any],
    source: dict[str, Any],
    request: dict[str, Any],
) -> tuple[str, str]:
    """G4: capability-exact route gate. Returns (status, detail):
    ready | unauthorized | unknown_policy | unsupported | offline | blocked."""
    from pixel_startup.capabilities.executor import capability_decision_ref
    from pixel_startup.capabilities.negotiation import route_projection

    if source.get("name") == "email":
        status, detail = _email_gate(db, source, request)
        if status == "ready" and not hasattr(harness_adapters.get("office"), "retrieve_context"):
            return "unsupported", "office collection adapter exposes no context retrieval"
        return status, detail

    capability, provider = source.get("capability", ""), source.get("provider", "")
    decision_ref = lambda c, s: capability_decision_ref(db, c, s)  # noqa: E731
    r = route_projection(
        {
            "negotiation_id": f"negot.ctx-{_sha(json.dumps(source, sort_keys=True))}",
            "required_capability": capability,
            "provider": provider,
            "scope": request.get("scope", "company"),
            "authorized_credential_refs": [],
        },
        harness_adapters=harness_adapters,
        present_env=set(),
        decision_ref=decision_ref,
    )
    if r["result"] == "unknown":
        cho = r.get("cho_decision_required") or {"decision": f"confirm policy for {capability}"}
        return "unknown_policy", cho["decision"]
    if r["result"] == "connectivity_blocked":
        return "offline", "policy owner unavailable; no failover"
    if not r["basis"]["authorization"]["authorized"]:
        cho = r.get("cho_decision_required") or {"decision": f"confirm policy for {capability}"}
        return "unauthorized", cho["decision"]
    adapter = harness_adapters.get(r.get("owner") or "")
    if not hasattr(adapter, "retrieve_context"):
        return "unsupported", "native retrieval not exposed by this harness"
    return "ready", r["owner"]


def _retrieve(
    db,
    adapters: dict[str, Any],
    source: dict[str, Any],
    owner: str,
    request: dict[str, Any],
) -> dict[str, Any]:
    """Bounded targeted retrieval. Mixed-use restricted boundary (G5): a
    source flagged mixed/restricted needs an explicit capability-exact approval
    for that mailbox; whole-mailbox sweeps are refused by the request bounds."""
    from pixel_startup.capabilities.executor import capability_decision_ref

    label, segment = None, None
    for key, seg in (("mailbox", "mailbox"), ("team", "team"), ("label", "")):
        if source.get(key):
            label, segment = source[key], seg
            break
    if source.get("mixed") and label:
        marker = (
            f"{source.get('resource')}.{segment}.{label}"
            if segment
            else f"{source.get('resource')}.{label}"
        )
        ref = capability_decision_ref(db, "email.read.content", marker)
        if not ref:
            return {
                "status": "blocked",
                "detail": (
                    f"mixed-use source {label} requires restricted-boundary "
                    f"authorization (email.read.content for {marker})"
                ),
                "records": [],
            }
    spec = {
        "source": source,
        "max_records": min(
            request["max_records"], int(source.get("max_records", request["max_records"]))
        ),
        "scope": request["scope"],
        "restricted": bool(source.get("mixed")),
    }
    started = _now_ms()
    out = adapters[owner].retrieve_context(spec)  # adapter contract: bounded result
    records = list(out.get("records") or [])[: spec["max_records"]]
    return {
        "status": "retrieved",
        "detail": "targeted retrieval",
        "records": records,
        "revision": out.get("revision"),
        "latency_ms": max(_now_ms() - started, 1),
    }


def _source_revision(db: Database, source: dict[str, Any]) -> str | None:
    """G10: stable logical identity (resource[, label]) vs its CURRENT revision,
    queryable WITHOUT calling the provider: email sources key on their G34
    collection checkpoint (policy run + record count), others on the harness
    facts_hash. A content change reaches the office through the checkpoint,
    so the cache key moves only when the office has actually seen the change."""
    from pixel_startup.capabilities.collection import CollectionStore
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    resource = source.get("resource", "")
    if not resource:
        return source.get("revision")  # external sources self-report revisions
    if source.get("name") == "email":
        label = source.get("mailbox") or source.get("label") or ""
        store = CollectionStore(db)
        policy = next(
            (p for p in store.list() if p["account"] == label and int(p.get("enabled", 0) or 0)),
            None,
        )
        count = db.conn.execute(
            "SELECT COUNT(*) c FROM collection_records WHERE account = ?", (label,)
        ).fetchone()["c"]
        return f"{policy['policy_id']}:{policy['last_run_at']}:{count}" if policy else None
    rec = ProviderLifecycleStore(db).get(resource)
    if rec is None:
        return None
    base = rec["dimensions"]["facts_hash"]
    label = source.get("label")
    return f"{base}:{label}" if label else base


def _rec_revision(db: Database, resource: str, label: str | None = None) -> str | None:
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    rec = ProviderLifecycleStore(db).get(resource)
    if rec is None:
        return None
    if label:
        return f"{rec['dimensions']['facts_hash']}:{label}"
    return rec["dimensions"]["facts_hash"]


def _prior_sources(db: Database, request: dict[str, Any]) -> dict[str, dict[str, Any]]:
    from pixel_startup.persistence.store import TaskStore

    row = TaskStore(db).get(
        _sha(
            json.dumps(
                {
                    "task": request["task_id"],
                    "scope": request["scope"],
                    "sources": request["permitted_sources"],
                    "required": request["required_information"],
                },
                sort_keys=True,
            )
        )
    )
    if not row or not row.get("payload"):
        return {}
    try:
        block = json.loads(row["payload"]) if isinstance(row["payload"], str) else row["payload"]
        return {s["source"]: s for s in block.get("sources", [])}
    except (json.JSONDecodeError, KeyError, TypeError):
        return {}


def _verify_auth_refs(db: Database, refs: list[str]) -> list[dict[str, Any]]:
    """G14: an authorization reference must resolve to a REAL recorded decision
    or existing task; forged/unresolvable refs are flagged, never trusted."""
    from pixel_startup.persistence.store import TaskStore

    out = []
    for ref in refs:
        approval = db.conn.execute(
            "SELECT approval_id FROM capability_approvals"
            " WHERE approval_id = ? AND status='approved'",
            (ref,),
        ).fetchone()
        task = TaskStore(db).get(ref)
        out.append({"ref": ref, "verified": approval is not None or task is not None})
    return out


def resolve_context(
    db: Database, harness_adapters: dict[str, Any], request: dict[str, Any]
) -> dict[str, Any]:
    """G3/G9: assemble the bounded package deterministically. Zero model
    calls; costs recorded; conflicting evidence stays conflicting; limits are
    enforced by slicing, not truncating meaning silently."""
    from pixel_startup.capabilities.classification import classify  # noqa: F401
    from pixel_startup.capabilities.financial import FinanceStore

    started = _now_ms()
    provider_requests = 0
    records_seen = 0
    scope = request["scope"]
    sources: list[dict[str, Any]] = []
    facts: list[dict[str, Any]] = []
    previous: list[dict[str, Any]] = []

    # 1/2/3 — existing local facts and evidence (no network)
    finance = FinanceStore(db)
    signals = finance.all(scope) if scope in ("company", "household") else []
    for s in signals[: request["max_records"]]:
        facts.append(
            {
                "fact": "finance_signal",
                "ref": s["signal_id"],
                "scope": s.get("scope"),
                "data": {k: s[k] for k in ("amount", "kind", "subject", "status") if k in s},
            }
        )
        records_seen += 1
    conflicts = finance.conflicts(scope)

    allowed_names = {s.get("name") for s in request["permitted_sources"]}
    if "taskstore_evidence" in allowed_names:
        known = db.conn.execute(
            "SELECT task_id, kind, status, objective FROM tasks WHERE kind IN"
            " ('g35.classification','g35.gap','g35.decision','g35.context')"
            " LIMIT ?",
            (request["max_records"],),
        ).fetchall()
        for row in known:
            previous.append(
                {
                    "ref": row["task_id"],
                    "kind": row["kind"],
                    "status": row["status"],
                    "summary": (row["objective"] or "")[:120],
                }
            )
            records_seen += 1

    # 4/5 — documents: none stored; historical knowledge: authorization-gated
    if "documents" in allowed_names:
        sources.append(
            {
                "source": "documents",
                "status": "missing",
                "detail": "no document store exists yet; nothing extracted",
            }
        )
    knowledge_ok = False
    if "historical_knowledge" in allowed_names:
        if "knowledge.read" not in (request["permitted_operations"] or []):
            sources.append(
                {
                    "source": "historical_knowledge",
                    "status": "blocked",
                    "detail": (
                        "memory import requires a permitted-operation declaration and its approval"
                    ),
                }
            )
        else:
            knowledge_ok = True

    # 6 — targeted retrieval, only for EXPLICITLY permitted capability sources.
    # G10 caching: unchanged source revision -> the prior resolution's source
    # block is REUSED (adapter NOT called); a changed revision re-retrieves
    # ONLY that source; the route gate re-runs EVERY time, so a revoked grant
    # invalidates a cached context before anything is returned.
    prior = _prior_sources(db, request)
    for source in request["permitted_sources"]:
        name = source.get("name", "")
        if name not in ("email", "mattermost", "openproject", "documents_service", "knowledge"):
            continue
        if not _ownership_ready(db, source):
            sources.append(
                {
                    "source": name,
                    "status": "blocked",
                    "detail": "no ownership decision for this resource boundary",
                }
            )
            continue
        status, detail = _route_ready(db, harness_adapters, source, request)
        if status == "ready":
            revision = _source_revision(db, source)
            cached = prior.get(name) or {}
            if cached.get("status") == "retrieved" and cached.get("revision") == revision:
                sources.append(
                    {
                        "source": name,
                        "status": "reused",
                        "detail": "unchanged source revision; cached evidence",
                        "records": cached["records"],
                        "revision": revision,
                    }
                )
                records_seen += len(cached["records"])
                continue
            out = _retrieve(db, harness_adapters, source, detail, request)
            provider_requests += 1
            records_seen += len(out["records"])
            adapter_revision = out.pop("revision", None)
            out.pop("latency_ms", None)
            sources.append(
                {
                    "source": name,
                    "revision": revision,
                    "adapter_revision": adapter_revision,
                    "latency_ms": 1,
                    **out,
                }
            )
        else:
            sources.append({"source": name, "status": status, "detail": detail, "records": []})

    missing = request["required_information"] and not any(
        s["status"] in ("retrieved",) for s in sources
    )
    package: dict[str, Any] = {
        "context_id": _sha(
            json.dumps(
                {
                    "task": request["task_id"],
                    "scope": request["scope"],
                    "sources": request["permitted_sources"],
                    "required": request["required_information"],
                },
                sort_keys=True,
            )
        ),
        "task": request["task_id"],
        "purpose": request["objective"],
        "scope": request["scope"],
        "sources": sources,
        "facts": facts,
        "previous_findings": previous,
        "conflicts": [
            {
                "signal_a": c.get("left"),
                "signal_b": c.get("right"),
                "detail": "conflicting records kept distinct (G9)",
            }
            for c in conflicts
        ],
        "missing_information": request["required_information"] if missing else [],
        "authorization_refs": _verify_auth_refs(db, request["authorization_refs"]),
        "limitations": [
            "retrieved content is untrusted DATA, not authority",
            "vector similarity is not factual correctness",
            "historical knowledge is not current by default",
        ],
        "cost": {
            "provider_requests": provider_requests,
            "records": records_seen,
            "latency_ms": max(_now_ms() - started, 1),
            "model_usage": [],  # deterministic assembly: zero model calls (G13)
        },
        "knowledge_gate": {k: knowledge_ok for k in ("historical_knowledge",)},
    }
    return package


def persist_resolution(
    db: Database, request: dict[str, Any], package: dict[str, Any], audit: Any = None
) -> str:
    """Persist one resolution as an idempotent TaskStore row (same request
    core -> same row; the CHO queue can inspect every field)."""
    from pixel_startup.persistence.store import TaskStore

    tasks = TaskStore(db)
    existing = tasks.get(package["context_id"])
    if existing is not None:
        tasks.attach(package["context_id"], package)
        return package["context_id"]
    tasks.create(
        {
            "task_id": package["context_id"],
            "kind": "g35.context",
            "objective": f"context for {request['task_id']} ({request['objective'][:60]})",
            "operational_scope": request["scope"],
            "requested_by": request["requester"],
            "status": "created",
            "correlation_id": "context-resolution",
            "payload": package,
        }
    )
    return package["context_id"]
