"""G35-I: harness-assisted configuration proposals.

Proposals are ATTACHMENTS to the existing g35.gap / g35.decision substrate —
no second proposal store. A proposal only exists for a DEMONSTRATED need
(the matching gap row or recorded evidence must exist) and never assumes that
possession of one service's credentials authorizes another service's relay.
"""

import json
from typing import Any

from pixel_startup.persistence.db import Database

# I2 acceptance fixture: partial maturity is normal and useful
DEMONSTRATED_NEEDS: dict[str, dict[str, Any]] = {
    "openproject_smtp": {
        "gap_capability": "smtp",
        "gap_claim": "openproject",  # claim digest key fragment
        "affected_service": "openproject",
        "need": "OpenProject outbound notifications require SMTP delivery",
        "alternative": "poll OpenProject API in-app (already working) until SMTP exists",
        "prerequisites": ["compatible SMTP service identity", "owner-approved credential ref"],
        "configuration": {
            "smtp_host_from": "existing office email infrastructure (candidate)",
            "identity": "application identity (NOT a personal mailbox)",
            "env_names": ["OPENPROJECT_SMTP_HOST", "OPENPROJECT_SMTP_PORT"],
        },
        "benefit": "timely outbound notifications from the already-working API",
        "owner": "CHO (administrative config) or Rundeck job if authorized",
        "approvals": ["configuration", "credential_reference"],
        "verification": "provider record claims smtp available after restart-inclusive discovery",
        "credential_boundary": (
            "personal mailbox credentials never authorize application relay;"
            " a dedicated application identity must be approved separately"
        ),
    },
    "mattermost_existing_teams": {
        "gap_capability": None,  # teams exist; need = scoped channels/identity
        "affected_service": "mattermost",
        "need": "operational channels + scoped bot identity on the EXISTING team",
        "alternative": "CHO reads Mattermost directly",
        "prerequisites": ["team ownership decision (F6)", "bot identity approval"],
        "configuration": {
            "create_channels": "cho-approved only",
            "bot": "existing harness identity",
        },
        "benefit": "task coordination without a parallel chat system",
        "owner": "CHO",
        "approvals": ["provisioning", "messaging.post"],
        "verification": "record dims teams_reported + ownership markers",
        "credential_boundary": "channel creation needs an explicit provisioning decision",
    },
    "email_financial_context": {
        "gap_capability": None,
        "affected_service": "email",
        "need": "financial signal extraction rides existing collection checkpoints",
        "alternative": "manual entry",
        "prerequisites": ["enabled collection policy", "email.read grant"],
        "configuration": {"use": "FinanceStore over collection records"},
        "benefit": "invoices/obligations identified without new providers",
        "owner": "office",
        "approvals": [],
        "verification": "financial signals recorded with source_refs",
        "credential_boundary": "no new credentials",
    },
    "document_extraction_reuse": {
        "gap_capability": None,
        "affected_service": "paperless",
        "need": "reuse existing document extraction before re-reading raw documents",
        "alternative": "re-extraction is wasteful and refused",
        "prerequisites": ["document store exists (honest missing today)"],
        "configuration": {"use": "existing extraction when the store exists"},
        "benefit": "no repeated interpretation of raw documents",
        "owner": "office",
        "approvals": [],
        "verification": "source revision aware (G35-H)",
        "credential_boundary": "none",
    },
    "historical_memory_retrieval": {
        "gap_capability": None,
        "affected_service": "chromadb",
        "need": "authorized historical findings inform new work",
        "alternative": "start analysis fresh (more expensive)",
        "prerequisites": ["knowledge.read approval", "permitted-operation declaration"],
        "configuration": {"use": "approval-gated retrieval; similarity is NOT correctness"},
        "benefit": "reuse prior verified work",
        "owner": "CHO",
        "approvals": ["knowledge.read"],
        "verification": "provenance + verification state carried with each item",
        "credential_boundary": "no credential indexing, ever",
    },
    "existing_recurring_automation": {
        "gap_capability": None,
        "affected_service": "rundeck",
        "need": "avoid duplicate schedulers for the same organizational work",
        "alternative": "duplicate office scheduler (refused)",
        "prerequisites": ["schedule discovery (G35-J/J6)", "standing authorization"],
        "configuration": {"use": "office schedules reference existing jobs where discovered"},
        "benefit": "one owner per organizational objective",
        "owner": "CHO",
        "approvals": ["schedule"],
        "verification": "occurrence rows correlate across systems",
        "credential_boundary": "none",
    },
}


def _gap_row(db: Database, claim_fragment: str, capability_fragment: str) -> dict[str, Any] | None:
    rows = db.conn.execute(
        "SELECT task_id, payload FROM tasks WHERE kind='g35.gap' ORDER BY task_id"
    ).fetchall()
    for row in rows:
        try:
            payload = (
                json.loads(row["payload"]) if isinstance(row["payload"], str) else row["payload"]
            )
        except (json.JSONDecodeError, ValueError):
            continue
        gap = payload.get("gap") or {}
        blob = json.dumps(gap)
        if claim_fragment in blob and (not capability_fragment or capability_fragment in blob):
            return {"task_id": row["task_id"], "gap": gap}
    return None


def propose_configuration(db: Database, need_id: str) -> dict[str, Any]:
    """Attach ONE deterministic proposal to the existing gap/decision row for a
    demonstrated need; refuse when there is no such need (no evidence, no
    proposal, no invented infrastructure)."""
    from pixel_startup.capabilities.context import _verify_auth_refs
    from pixel_startup.persistence.store import TaskStore

    spec = DEMONSTRATED_NEEDS.get(need_id)
    if spec is None:
        return {"proposed": False, "reason": "unknown need"}
    if spec["gap_capability"]:
        gap = _gap_row(db, spec["gap_claim"], spec["gap_capability"])
        if gap is None:
            return {
                "proposed": False,
                "reason": "no demonstrated gap: nothing to configure (no evidence, no proposal)",
            }
        anchor = gap["task_id"]
    else:
        anchor = "decision." + need_id  # approval-type needs anchor on a decision question
    proposal = {
        "need_id": need_id,
        "affected_service": spec["affected_service"],
        "need": spec["need"],
        "evidence": _verify_auth_refs(db, [anchor]),
        "alternatives": spec["alternative"],
        "missing_prerequisites": spec["prerequisites"],
        "proposed_configuration": spec["configuration"],
        "expected_benefit": spec["benefit"],
        "execution_owner": spec["owner"],
        "approval_requirements": spec["approvals"],
        "verification_plan": spec["verification"],
        "credential_boundary": spec["credential_boundary"],
        "status": "awaiting_authorization",
    }
    block = {"proposal": proposal}
    tasks = TaskStore(db)
    pid = "proposal." + need_id
    if tasks.get(pid) is None:
        tasks.create(
            {
                "task_id": pid,
                "kind": "g35.proposal",
                "objective": f"configure {spec['affected_service']}: {spec['need'][:60]}",
                "operational_scope": "company",
                "requested_by": "office",
                "status": "created",
                "correlation_id": "configuration-proposal",
                "payload": block,
            }
        )
    else:
        tasks.attach(pid, block)
    return {"proposed": True, "proposal_id": pid}


def reconcile_external(db: Database, provider_id: str, capability: str) -> dict[str, Any]:
    """I5: a provider configured OUTSIDE Pixel Startup — its record now claims
    the capability, so the matching gap proposal is marked resolved_external
    with evidence and is NEVER re-proposed."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
    from pixel_startup.persistence.store import TaskStore

    rec = ProviderLifecycleStore(db).get(provider_id)
    if rec is None:
        return {"resolved": False, "reason": "unknown provider record"}
    claimed = (rec["dimensions"].get("capabilities_reported") or {}).get(capability)
    if claimed != "available":
        return {"resolved": False, "reason": "capability not claimed available"}
    row = db.conn.execute(
        "SELECT task_id, payload FROM tasks WHERE kind='g35.proposal'"
        " AND json_extract(payload, '$.proposal.affected_service') = ?",
        (provider_id.split(".")[-1],),
    ).fetchone()
    if row is None:
        return {"resolved": False, "reason": "no proposal for this service"}
    pid = row["task_id"]
    payload = json.loads(row["payload"]) if isinstance(row["payload"], str) else row["payload"]
    proposal = payload["proposal"]
    if proposal["status"] == "resolved_external":
        return {
            "resolved": False,
            "reason": "already reconciled; never repeat completed configuration",
        }
    proposal["status"] = "resolved_external"
    proposal["resolution_evidence"] = {
        "provider": provider_id,
        "capability": capability,
        "facts_hash": rec["dimensions"].get("facts_hash"),
    }
    TaskStore(db).attach(pid, {"proposal": proposal})
    return {"resolved": True, "proposal_id": pid}
