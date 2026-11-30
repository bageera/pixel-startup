"""Email INBOX routes (python-native; the audited comms_email_read provider).

Owner-session read access. The capability path (`POST /api/v1/capabilities/
execute` with capability `email.check`) stays the agent-harness surface; these
routes are the human/UI surface. Zero LLM; no credentials ever in responses.
"""

from __future__ import annotations

from typing import Any

from fastapi import APIRouter, Depends, Request
from fastapi.responses import JSONResponse

from pixel_startup.api.office_compat import office_write_auth, require_auth

router = APIRouter()


def _inbox(request: Request):
    return request.app.state.container.providers.get("comms_email_read")


@router.get("/api/v1/email/accounts")
async def email_accounts(request: Request, _auth: str = Depends(require_auth)) -> Any:
    inbox = _inbox(request)
    if inbox is None:
        return JSONResponse({"error": "email reader not registered"}, status_code=503)
    return {"accounts": inbox.accounts()}


@router.get("/api/v1/email/check")
async def email_check(
    request: Request,
    account: str = "owner",
    limit: int = 10,
    _auth: str = Depends(require_auth),
) -> Any:
    inbox = _inbox(request)
    if inbox is None:
        return JSONResponse({"error": "email reader not registered"}, status_code=503)
    limit = max(1, min(int(limit), 50))
    payload = inbox.invoke("email.check", {"account_id": account, "limit": limit})
    if payload.get("result", {}).get("error"):
        return JSONResponse(payload, status_code=503)
    return payload


@router.get("/api/v1/email/message")
async def email_message(
    request: Request,
    account: str,
    message_id: str,
    _auth: str = Depends(office_write_auth),
) -> Any:
    inbox = _inbox(request)
    if inbox is None:
        return JSONResponse({"error": "email reader not registered"}, status_code=503)
    payload = inbox.invoke("email.read", {"account_id": account, "message_id": message_id})
    if payload.get("result", {}).get("error"):
        return JSONResponse(payload, status_code=503)
    return payload


# --- HUD (legacy-shape) compat surface --------------------------------------
# The owner HUD (index.html) predates the native API and polls the node-store
# shapes under /api/email/*. These routes serve the SAME shapes from the
# audited comms_email_read provider so the HUD email tab works without the
# deprecated node upstream (which 502s "unreachable" after its retirement).
# Presentation-only fields (name/icon/color) live here; never credentials:

_UI_ICONS = {
    "owner": "👤",
    "investments": "💼",
    "operations": "⚙️",
    "accounts": "🧾",
    "contact": "📮",
    "helpdesk": "🛠️",
    "notify": "🔔",
    "notification": "🔔",
    "openproject": "📋",
    "filtering": "🛡️",
}
_UI_COLORS = {
    "owner": "#dc2626",
    "operations": "#2563eb",
    "support": "#059669",
    "notifications": "#7c3aed",
    "services": "#b45309",
    "filtering": "#0891b2",
}
_UI_CATEGORIES = ["all", "owner", "operations", "support", "notifications", "services", "filtering"]


def _display_name(account_id: str) -> str:
    return account_id.replace("_", " ").capitalize()


def _mime_decode(value: str) -> str:
    from email.header import decode_header

    try:
        return "".join(
            part.decode(enc or "utf-8", errors="replace") if isinstance(part, bytes) else part
            for part, enc in decode_header(value or "")
        )
    except Exception:  # noqa: BLE001 - header decode is presentation-only, keep raw on failure
        return value or ""


@router.get("/api/email/accounts")
async def hud_email_accounts(request: Request, _auth: str = Depends(require_auth)) -> Any:
    inbox = _inbox(request)
    if inbox is None:
        return JSONResponse({"error": "email reader not registered"}, status_code=503)
    accounts = [
        {
            "id": a["id"],
            "email": a.get("address") or "",
            "name": _display_name(a["id"]),
            "category": a.get("category") or "other",
            "icon": _UI_ICONS.get(a["id"], "📧"),
            "color": _UI_COLORS.get(a.get("category") or "", "#2563eb"),
            "configured": bool(a.get("configured")),
        }
        for a in inbox.accounts()
    ]
    return {"accounts": accounts, "categories": _UI_CATEGORIES}


@router.get("/api/email/unread/all")
async def hud_email_unread_all(request: Request, _auth: str = Depends(require_auth)) -> Any:
    inbox = _inbox(request)
    if inbox is None:
        return JSONResponse({"error": "email reader not registered"}, status_code=503)
    # Per-account unread badges are not offered python-side yet: the audited
    # adapter checks headers, it does not do flag-only counts, and polling all
    # accounts every minute is not worth the mail-server traffic. The honest
    # empty map keeps the HUD poll green (chips render badge-less).
    return {}


@router.get("/api/email/inbox")
async def hud_email_inbox(
    request: Request,
    account: str = "owner",
    limit: int = 20,
    _auth: str = Depends(require_auth),
) -> Any:
    inbox = _inbox(request)
    if inbox is None:
        return JSONResponse({"error": "email reader not registered"}, status_code=503)
    limit = max(1, min(int(limit), 50))
    payload = inbox.invoke("email.check", {"account_id": account, "limit": limit})
    result = payload.get("result") or {}
    if result.get("error"):
        return {"error": result["error"]}
    return {"emails": result.get("emails") or []}


@router.get("/api/email/{message_id}")
async def hud_email_message(
    request: Request,
    message_id: str,
    account: str = "owner",
    _auth: str = Depends(office_write_auth),
) -> Any:
    inbox = _inbox(request)
    if inbox is None:
        return JSONResponse({"error": "email reader not registered"}, status_code=503)
    payload = inbox.invoke("email.read", {"account_id": account, "message_id": message_id})
    result = payload.get("result") or {}
    if result.get("error"):
        return {"error": result["error"]}
    return {
        "id": message_id,
        "subject": _mime_decode(result.get("subject") or ""),
        "from": _mime_decode(result.get("from") or ""),
        "to": "",
        "date": result.get("date") or "",
        "body": result.get("body") or "",
    }
