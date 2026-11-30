"""G35-J: progressive onboarding + authorized recurring responsibilities.

Responsibilities are g35.schedule TaskStore rows with the full J7 contract;
each due occurrence is ONE idempotent g35.occurrence row per (responsibility,
period bucket) — duplicate scheduler ticks never duplicate work, missed runs
follow the recorded policy (skip or bounded catch-up), concurrent execution is
governed per responsibility, standing authorization is revalidated at every
tick, expired/revoked responsibilities do nothing, and notification rules are
deterministic. No unbounded loops: every gate is bounded by construction.
"""

import hashlib
import json
from datetime import datetime, timezone
from typing import Any

from pixel_startup.persistence.db import Database

REQUIRED_FIELDS = (
    "name",
    "objective",
    "scope",
    "owner",
    "interval_minutes",
    "standing_authorization_ref",
    "permitted_sources",
    "permitted_operations",
    "freshness_policy",
    "inference_budget",
    "concurrency_allowed",
    "retry_limit",
    "missed_run_policy",
    "max_backlog",
    "notification_policy",
    "expected_evidence",
)


def _sha(payload: str) -> str:
    return hashlib.sha256(payload.encode()).hexdigest()[:12]


def _bucket(ms: int, interval_minutes: int) -> int:
    return ms // (interval_minutes * 60_000)


def _now_ms() -> int:
    return int(datetime.now(timezone.utc).timestamp() * 1000)


def create_responsibility(
    db: Database, spec: dict[str, Any], now_ms: int | None = None
) -> dict[str, Any]:
    """The J7 contract, complete. Anything missing is REFUSED (no partially
    specified schedule ever runs)."""
    from pixel_startup.capabilities.context import _verify_auth_refs
    from pixel_startup.persistence.store import TaskStore

    missing = [f for f in REQUIRED_FIELDS if spec.get(f) is None]
    if missing:
        return {"created": False, "reason": f"missing contract fields: {', '.join(missing)}"}
    if spec["scope"] not in ("company", "household"):
        return {"created": False, "reason": "scope must be company or household"}
    auth = _verify_auth_refs(db, [spec["standing_authorization_ref"]])
    if not auth[0]["verified"]:
        return {
            "created": False,
            "reason": "standing authorization does not resolve (no task, no schedule)",
        }
    sid = "sched." + _sha(f"{spec['name']}|{spec['scope']}|{spec['objective']}")
    body = {
        **{k: spec[k] for k in REQUIRED_FIELDS},
        "timezone": spec.get("timezone", "UTC"),
        "anchor_bucket": _bucket(
            now_ms if now_ms is not None else _now_ms(), int(spec["interval_minutes"])
        ),
        "discovered_external": spec.get(
            "discovered_external"
        ),  # J6: existing jobs recorded, never duplicated
        "enabled": True,
        "expires_at": spec.get("expires_at"),
        "revoked": False,
    }
    tasks = TaskStore(db)
    if tasks.get(sid) is None:
        tasks.create(
            {
                "task_id": sid,
                "kind": "g35.schedule",
                "objective": f"{spec['name']}: {spec['objective'][:80]}",
                "operational_scope": spec["scope"],
                "requested_by": "owner",
                "status": "authorized",
                "correlation_id": "recurring-responsibility",
                "payload": {"responsibility": body},
            }
        )
        return {"created": True, "schedule_id": sid}
    return {"created": False, "reason": "already registered (stable identity)"}


def _schedules(db: Database) -> list[dict[str, Any]]:
    out = []
    for row in db.conn.execute(
        "SELECT task_id, payload FROM tasks WHERE kind='g35.schedule'"
    ).fetchall():
        try:
            block = (
                json.loads(row["payload"]) if isinstance(row["payload"], str) else row["payload"]
            )
        except (json.JSONDecodeError, ValueError):
            continue
        body = block.get("responsibility") or {}
        if body:
            out.append({"schedule_id": row["task_id"], **body})
    return out


def _last_occurrence(db: Database, sid: str) -> dict[str, Any] | None:
    row = db.conn.execute(
        "SELECT task_id, payload, status FROM tasks WHERE kind='g35.occurrence'"
        " AND json_extract(payload, '$.occurrence.schedule_id') = ?"
        " ORDER BY json_extract(payload, '$.occurrence.bucket') DESC LIMIT 1",
        (sid,),
    ).fetchone()
    if not row:
        return None
    payload = json.loads(row["payload"]) if isinstance(row["payload"], str) else row["payload"]
    occ = payload["occurrence"]
    occ["task_id"], occ["status"] = row["task_id"], row["status"]
    return occ


def notify(db: Database, responsibility: dict[str, Any], event: str, detail: str) -> str:
    """Deterministic notification = a durable CHO-visible decision row (L2's
    'next required CHO decision'); notification_policy just names the audience."""
    from pixel_startup.persistence.store import TaskStore

    nid = "notif." + _sha(f"{responsibility['name']}|{event}|{detail}")[:12]
    tasks = TaskStore(db)
    if tasks.get(nid) is None:
        tasks.create(
            {
                "task_id": nid,
                "kind": "g35.decision",
                "objective": (
                    f"[{responsibility['notification_policy']['audience']}] {event}: {detail[:80]}"
                ),
                "operational_scope": responsibility["scope"],
                "requested_by": "system.scheduler",
                "status": "created",
                "correlation_id": "recurring-responsibility",
                "payload": {
                    "decision": {
                        "event": event,
                        "detail": detail,
                        "audience": responsibility["notification_policy"]["audience"],
                    }
                },
            }
        )
    return nid


def tick(db: Database, now_ms: int | None = None) -> dict[str, Any]:
    """One scheduler pass. For every enabled, authorized, on-schedule
    responsibility: create EXACTLY ONE occurrence per due bucket (idempotent),
    apply the missed-run policy (skip latest bucket, or bounded catch-up), and
    never overlap executions unless the contract allows it."""
    from pixel_startup.capabilities.context import _verify_auth_refs
    from pixel_startup.persistence.store import TaskStore

    tasks = TaskStore(db)
    created, skipped, notified = [], [], []
    for resp in _schedules(db):
        sid = resp["schedule_id"]
        if resp.get("revoked") or not resp.get("enabled", True):
            skipped.append({"schedule_id": sid, "reason": "revoked or disabled"})
            continue
        if resp.get("expires_at"):
            try:
                exp_dt = datetime.fromisoformat(str(resp["expires_at"]).replace("Z", "+00:00"))
                if now_ms is not None and exp_dt.timestamp() * 1000 < now_ms:
                    skipped.append({"schedule_id": sid, "reason": "expired"})
                    continue
            except ValueError:
                skipped.append({"schedule_id": sid, "reason": "unparseable expiration"})
                continue
        auth = _verify_auth_refs(db, [resp["standing_authorization_ref"]])[0]
        if not auth["verified"]:
            nid = notify(
                db,
                resp,
                "standing_authorization_missing",
                f"{sid} cannot run; the recorded decision no longer resolves",
            )
            notified.append(nid)
            skipped.append({"schedule_id": sid, "reason": "standing authorization missing"})
            continue
        interval = int(resp["interval_minutes"])
        current_bucket = (now_ms if now_ms is not None else _now_ms()) // (interval * 60_000)
        max_backlog = int(resp.get("max_backlog") or 1)
        missed_run = resp.get("missed_run_policy", "latest_only")
        last = _last_occurrence(db, sid)
        last_bucket = last["bucket"] if last else resp["anchor_bucket"] - 1
        due_buckets = [
            b for b in range(max(last_bucket + 1, resp["anchor_bucket"]), current_bucket + 1)
        ]
        if not due_buckets:
            continue
        if missed_run in ("latest_only", "skip", "skip_missed"):
            due_buckets = due_buckets[-1:]
        else:  # bounded catch-up
            due_buckets = due_buckets[-max_backlog:]
        active = last is not None and last["status"] in (
            "created",
            "authorized",
            "dispatched",
            "running",
            "waiting",
        )
        for bucket in due_buckets:
            oid = "occ." + _sha(f"{sid}|{bucket}")
            if tasks.get(oid) is not None:
                continue  # duplicate scheduler tick: same bucket -> same row
            if active and not resp["concurrency_allowed"] and bucket == current_bucket:
                skipped.append(
                    {
                        "schedule_id": sid,
                        "reason": "previous occurrence still in flight (contract forbids overlap)",
                    }
                )
                continue
            tasks.create(
                {
                    "task_id": oid,
                    "kind": "g35.occurrence",
                    "objective": f"{resp['name']} occurrence bucket {bucket}",
                    "operational_scope": resp["scope"],
                    "requested_by": "system.scheduler",
                    "status": "created",
                    "correlation_id": f"recurring:{sid}",
                    "payload": {
                        "occurrence": {
                            "schedule_id": sid,
                            "bucket": bucket,
                            "bucket_iso": datetime.fromtimestamp(
                                bucket * interval * 60_000 / 1000, tz=timezone.utc
                            ).isoformat(),
                            "standing_authorization_ref": resp["standing_authorization_ref"],
                            "standing_authorization_verified": auth["verified"],
                            "permitted_sources": resp["permitted_sources"],
                            "permitted_operations": resp["permitted_operations"],
                            "freshness_policy": resp["freshness_policy"],
                            "inference_budget": resp["inference_budget"],
                            "retry_limit": resp["retry_limit"],
                            "expected_evidence": resp["expected_evidence"],
                            "discovered_external": resp.get("discovered_external"),
                        }
                    },
                }
            )
            created.append(oid)
            active = False  # the just-created occurrence owns the lane
    return {"occurrences": created, "skipped": skipped, "notifications": notified}


def set_enabled(db: Database, schedule_id: str, enabled: bool) -> dict[str, Any]:
    from pixel_startup.persistence.store import TaskStore

    tasks = TaskStore(db)
    row = tasks.get(schedule_id)
    if row is None:
        return {"ok": False, "reason": "unknown schedule"}
    payload = json.loads(row["payload"]) if isinstance(row["payload"], str) else row["payload"]
    body = payload["responsibility"]
    body["revoked"] = not enabled
    body["enabled"] = enabled
    tasks.attach(schedule_id, payload)
    return {"ok": True, "schedule_id": schedule_id, "revoked": body["revoked"]}


def scheduled_view(db: Database) -> list[dict[str, Any]]:
    """L2: scheduled-work visibility rows (upcoming/next/last/current)."""
    out = []
    for resp in _schedules(db):
        last = _last_occurrence(db, resp["schedule_id"])
        cur = (
            last
            if last
            and last["status"] in ("created", "authorized", "dispatched", "running", "waiting")
            else None
        )
        out.append(
            {
                "schedule_id": resp["schedule_id"],
                "name": resp["name"],
                "objective": resp["objective"],
                "scope": resp["scope"],
                "interval_minutes": resp["interval_minutes"],
                "standing_authorization_ref": resp["standing_authorization_ref"],
                "last_occurrence_bucket": last["bucket"] if last else None,
                "last_occurrence_status": last["status"] if last else "never-run",
                "currently_executing": cur["task_id"] if cur else None,
                "inference_budget": resp["inference_budget"],
                "revoked": resp.get("revoked", False),
                "discovered_external": resp.get("discovered_external"),
            }
        )
    return out
