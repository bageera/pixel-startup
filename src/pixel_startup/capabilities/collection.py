"""G34-G: authorized evidence gathering.

A collection policy states what may be collected (account, scope, bounds);
a run collects AT MOST max_records newest INBOX messages and stores MESSAGE
METADATA ONLY (id/subject/from). Bodies, attachments and links are never
stored — external content is untrusted. Dedup is the (account, message_id)
primary key, so re-running a policy is a no-op (provenance preserved).
Zero model inference anywhere in this module.
"""

from __future__ import annotations

import secrets
from typing import Any

from fastapi import APIRouter, Depends, HTTPException, Request
from fastapi.responses import JSONResponse

from pixel_startup.api.office_compat import office_write_auth, require_auth
from pixel_startup.persistence.db import _now

router = APIRouter()


class CollectionError(ValueError):
    """Policy validation or collection failure (mapped to honest 400/503)."""


def inbox_adapter(request: Request):  # pragma: no cover - resolved via container
    return request.app.state.container.providers.get("comms_email_read")


def validate_policy(db, payload: dict[str, Any], inbox) -> dict:
    account = str(payload.get("account") or "").strip()
    scope = str(payload.get("scope") or "company").strip()
    if scope not in ("company", "household"):
        raise CollectionError("scope must be company or household")
    if not account:
        raise CollectionError("account is required")
    meta = inbox._account(account) if inbox else None
    if meta is None:
        raise CollectionError(f'unknown account "{account}"')
    # "configured" = the account has its credential available AND the adapter
    # has a transport (real adapter exposes .configured; _account() carries the
    # per-account password reference — presence only, never the value itself).
    if inbox is None or not inbox.configured or not meta.get("password"):
        raise CollectionError("account credentials not present; verify before collection")
    max_records = int(payload.get("max_records") or 25)
    if not 1 <= max_records <= 50:
        raise CollectionError("max_records must be 1..50 (bounded collection)")
    lookback = int(payload.get("lookback_days") or 30)
    if not 1 <= lookback <= 90:
        raise CollectionError("lookback_days must be 1..90")
    retention = int(payload.get("retention_days") or 180)
    if not 1 <= retention <= 365:
        raise CollectionError("retention_days must be 1..365")
    enabled = 0 if payload.get("enabled") is False else 1
    return {
        "account": account,
        "scope": scope,
        "max_records": max_records,
        "lookback_days": lookback,
        "retention_days": retention,
        "enabled": enabled,
    }


class CollectionStore:
    def __init__(self, db) -> None:
        self.conn = db.conn

    def list(self, scope: str | None = None) -> list[dict]:
        sql = "SELECT * FROM collection_policies"
        args: tuple = ()
        if scope:
            sql += " WHERE scope = ?"
            args = (scope,)
        return [dict(r) for r in self.conn.execute(sql + " ORDER BY created_at", args)]

    def get(self, policy_id: str) -> dict | None:
        row = self.conn.execute(
            "SELECT * FROM collection_policies WHERE policy_id = ?", (policy_id,)
        ).fetchone()
        return dict(row) if row else None

    def create(self, policy: dict) -> dict:
        pid = f"col-{secrets.token_hex(6)}"
        ts = _now()
        self.conn.execute(
            "INSERT INTO collection_policies (policy_id, account, scope, lookback_days,"
            " max_records, retention_days, enabled, created_at) VALUES (?,?,?,?,?,?,?,?)",
            (
                pid,
                policy["account"],
                policy["scope"],
                policy["lookback_days"],
                policy["max_records"],
                policy["retention_days"],
                int(policy.get("enabled", 1)),
                ts,
            ),
        )
        created = self.get(pid)
        assert created is not None
        return created

    def record_ids(self, account: str) -> set[str]:
        return {
            r["message_id"]
            for r in self.conn.execute(
                "SELECT message_id FROM collection_records WHERE account = ?", (account,)
            )
        }

    def collect(self, policy_id: str, account: str, messages: list[dict]) -> dict:
        """Persist metadata for the observed messages; dedup via PK. Returns counts."""
        known = self.record_ids(account)
        ts = _now()
        new = 0
        for msg in messages:
            mid = str(msg.get("id") or "")
            if not mid or mid in known:
                continue
            known.add(mid)
            self.conn.execute(
                "INSERT OR IGNORE INTO collection_records (policy_id, account, message_id,"
                " subject, from_addr, collected_at) VALUES (?,?,?,?,?,?)",
                (
                    policy_id,
                    account,
                    mid,
                    str(msg.get("subject") or "")[:160],
                    str(msg.get("from") or "")[:120],
                    ts,
                ),
            )
            new += 1
        self.conn.execute(
            "UPDATE collection_policies SET last_run_at = ? WHERE policy_id = ?",
            (ts, policy_id),
        )
        return {
            "observed": len(messages),
            "new": new,
            "duplicates": len(messages) - new,
            "collected_at": ts,
        }


@router.post("/api/v1/collection/policies")
async def create_policy(request: Request, _auth: str = Depends(office_write_auth)) -> Any:
    body = await request.json()
    if not isinstance(body, dict):
        body = {}
    db = request.app.state.container.providers["db"]
    try:
        policy = validate_policy(db, body, inbox_adapter(request))
    except CollectionError as e:
        raise HTTPException(status_code=400, detail=str(e)) from e
    if policy["scope"] == "household":
        # memo §13: household collection is its own decision, never a checkbox
        if not body.get("household_authorized"):
            raise HTTPException(
                status_code=400,
                detail="household collection requires explicit household_authorized "
                "confirmation from the owner",
            )
    store = CollectionStore(db)
    return store.create(policy)


@router.get("/api/v1/collection/policies")
async def list_policies(request: Request, _auth: str = Depends(require_auth)) -> Any:
    store = CollectionStore(request.app.state.container.providers["db"])
    return {"policies": store.list()}


@router.post("/api/v1/collection/run/{policy_id}")
async def run_collection(
    request: Request, policy_id: str, _auth: str = Depends(office_write_auth)
) -> Any:
    db = request.app.state.container.providers["db"]
    store = CollectionStore(db)
    policy = store.get(policy_id)
    if policy is None:
        return JSONResponse({"error": {"message": "unknown policy"}}, status_code=404)
    if not policy["enabled"]:
        return JSONResponse({"error": {"message": "policy disabled"}}, status_code=400)
    inbox = inbox_adapter(request)
    payload = inbox.invoke(
        "email.check", {"account_id": policy["account"], "limit": int(policy["max_records"])}
    )
    result = payload.get("result") or {}
    if result.get("error"):
        return JSONResponse({"error": {"message": result["error"]}}, status_code=503)
    return store.collect(policy_id, policy["account"], result.get("emails") or [])
