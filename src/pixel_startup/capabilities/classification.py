"""G35-F5: mailbox/organization classification contract.

Deterministic, message-content-free (actual collection and semantic
interpretation stay G35-G/H): a classification decision is derived from
EXPLICIT evidence only, in fixed precedence:
  1. CHO-curated policy lists for the mailbox (restricted / irrelevant)
  2. the recorded mailbox ownership decision (company / household)
  3. otherwise 'ambiguous' (needs a CHO decision, creates none itself)
Results persist as idempotent TaskStore rows (kind g35.classification) keyed
by (resource, mailbox, message_id, policy_version): unchanged inputs reuse
the row (no repeated analysis); a policy revision re-derives ONLY the work
keyed under the new version (old rows stay history). Classification NEVER
creates authorization - no approvals are written here.
"""

import hashlib
import json
from functools import partial
from typing import Any

from pixel_startup.persistence.db import short_hash

CLASSIFICATIONS = ("company", "household", "ambiguous", "irrelevant", "restricted")


def policy_version(policy: dict[str, Any]) -> str:
    blob = json.dumps(policy or {}, sort_keys=True)
    return hashlib.sha256(blob.encode()).hexdigest()[:10]


_sha = partial(short_hash, prefix="cls.")


def _row_id(mailbox_resource: str, message_id: str, version: str) -> str:
    return _sha(f"{mailbox_resource}|{message_id}|{version}")


def classification_id(mailbox_resource: str, message_id: str, policy: dict[str, Any]) -> str:
    return _row_id(mailbox_resource, message_id, policy_version(policy))


def classify(
    db,
    mailbox_resource: str,
    message_id: str,
    policy: dict[str, Any] | None = None,
    audit: Any = None,
) -> dict[str, Any]:
    """Derive-or-reuse one classification row (idempotent). Zero inference:
    no LLM client, no message body, no semantic analysis - explicit rules and
    recorded ownership only. Never writes approvals."""
    from pixel_startup.capabilities.reconcile import ownership_current
    from pixel_startup.persistence.store import TaskStore

    policy = policy or {}
    version = policy_version(policy)
    cid = _row_id(mailbox_resource, message_id, version)
    tasks = TaskStore(db)
    existing = tasks.get(cid)
    if existing is not None:
        dims = json.loads(existing["payload"]).get("classification") if existing["payload"] else {}
        result = dict(dims or {})
        result.update({"reused": True, "classification_id": cid, "policy_version": version})
        return result
    forbidden = set(policy.get("restricted_mailboxes") or [])
    ignored = set(policy.get("irrelevant_mailboxes") or [])
    if mailbox_resource in forbidden:
        result = "restricted"
        basis = "curated policy: restricted list"
    elif mailbox_resource in ignored:
        result = "irrelevant"
        basis = "curated policy: irrelevant list"
    else:
        owner = ownership_current(db, mailbox_resource)
        if owner in ("company", "household"):
            result, basis = owner, "recorded mailbox ownership"
        else:
            result, basis = "ambiguous", "no ownership decision; CHO decision required"
    tasks.create(
        {
            "task_id": cid,
            "kind": "g35.classification",
            "objective": f"classify {message_id} for {mailbox_resource}",
            "operational_scope": "shared",
            "requested_by": "system.classification",
            "status": "created",
            "correlation_id": "classification",
            "payload": {
                "classification": {
                    "mailbox": mailbox_resource,
                    "message_id": message_id,
                    "result": result,
                    "basis": basis,
                    "policy_version": version,
                }
            },
        }
    )
    if audit is not None:
        from pixel_startup.capabilities.delegation import _audit

        _audit(
            audit,
            cid,
            json.dumps(
                {"mailbox": mailbox_resource, "message_id": message_id, "result": result},
                sort_keys=True,
            ),
        )
    return {
        "classification_id": cid,
        "result": result,
        "basis": basis,
        "policy_version": version,
        "reused": False,
    }


def correction(
    db,
    mailbox_resource: str,
    message_id: str,
    corrected_result: str,
    policy: dict[str, Any] | None = None,
    audit: Any = None,
) -> dict[str, Any]:
    """Durable CHO correction on an existing row: the proposed value stays in
    dims as evidence, the correction is recorded and audited. Unknown targets
    are refused (corrections are corrections, not new classifications)."""
    from pixel_startup.capabilities.delegation import _audit
    from pixel_startup.persistence.store import TaskStore

    if corrected_result not in CLASSIFICATIONS:
        return {"corrected": False, "reason": "unknown classification"}
    policy = policy or {}
    version = policy_version(policy)
    cid = _row_id(mailbox_resource, message_id, version)
    tasks = TaskStore(db)
    row = tasks.get(cid)
    if row is None:
        return {"corrected": False, "reason": "no classification row to correct"}
    payload = json.loads(row["payload"])
    cls = payload["classification"]
    cls["proposed_result"] = cls.get("result")
    cls["result"] = corrected_result
    cls["corrected_by"] = "owner"  # CHO
    tasks.attach(cid, payload)  # attach merges into dims
    if audit is not None:
        _audit(
            audit,
            f"{cid}.correction",
            json.dumps({"classification_id": cid, "result": corrected_result}, sort_keys=True),
        )
    return {"corrected": True, "classification_id": cid, "result": corrected_result}
