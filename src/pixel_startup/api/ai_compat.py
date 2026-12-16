"""AI Director chat + status — Python port of the last legacy /api/ai/* routes.

Parity contract with node server.js:323-392:
- POST /api/ai/chat {prompt} -> {response, model}; owner session (kiosk flag
  mirrors node's fail-open) because the call spends external inference budget.
- GET /api/ai/status -> {available, url, model, models}.

LLM use here is the SANCTIONED Director chat; rendering/health/scene paths
remain zero-LLM. Provider invocation always goes through the audited provider
registry — never a private fetch.
"""

from __future__ import annotations

from typing import Any

import anyio
from fastapi import APIRouter, Depends, Request
from fastapi.responses import JSONResponse
from pydantic import BaseModel

from pixel_startup.api.office_compat import office_from_app, office_write_auth
from pixel_startup.capabilities.catalog import comms_channels
from pixel_startup.capabilities.contacts import PLANNED_SOURCES, ContactStore
from pixel_startup.capabilities.delegation import HARNESS_PROVIDER
from pixel_startup.integrations.infra import InfraFailure, InfraUnavailable
from pixel_startup.persistence.store import EmployeeStore

router = APIRouter()


class ChatIn(BaseModel):
    prompt: str


def _nav_system_prompt(request: Request) -> str:
    """Server-owned contract the office chat form expects: the client builds the
    same prompt locally but only ever sends {prompt} — node's generic
    'keep responses brief' made every navigation command a JSON-parse failure."""
    db = request.app.state.container.providers["db"]
    try:
        chars = [e["display_name"] for e in EmployeeStore(db).all()]
    except Exception:  # noqa: BLE001 - fallback keeps the contract usable
        chars = []
    rooms: list[str] = []
    try:
        for room in office_from_app(request).rooms or []:
            name = room.get("name") if isinstance(room, dict) else None
            if name:
                rooms.append(name)
    except Exception:  # noqa: BLE001
        rooms = []
    return (
        "You are a navigation system for a virtual office.\n"
        "Available characters: [" + ", ".join(chars) + "].\n"
        "Available rooms: [" + ", ".join(rooms) + "].\n"
        "Return ONLY a valid JSON array with the actions for the user's instruction.\n"
        'Format: [{"character": "Name", "room": "Room", "wait": false, "sit": false}]\n'
        'If they say "everyone" or similar, include an individual item per character.\n'
        "If they name a room that is not in the list, pick the closest available room.\n"
        'If they say wait/stay, add "wait": true; if they say sit/chair, add "sit": true.\n'
        "Write NOTHING MORE than raw JSON, without code block markdown."
    )


def _blocking_chat(request: Request, messages: list[dict]) -> dict:
    """invoke_provider is a SYNC call (httpx client, up to CHAT_TIMEOUT_SECONDS)
    — it must ALWAYS run off the event loop: an `async def` route calling this
    directly froze the whole office for the LLM duration, and chief mode
    compounded it with two sync IMAP reads (v1.8.0 live feedback: "chief seems
    stuck" on every email question)."""
    return request.app.state.container.registry.invoke_provider(
        "litellm",
        "chat.completions",
        {"messages": messages, "max_tokens": 2048},
    )


def _llm_unavailable(exc: Exception) -> JSONResponse:
    detail = str(exc) if isinstance(exc, InfraUnavailable | InfraFailure) else type(exc).__name__
    return JSONResponse({"error": f"LiteLLM API error: {detail}"}, status_code=502)


def _probe_channels_note(platforms: Any) -> str:
    """Openclaw's /v1/models-based gateway.health genuinely has no platforms
    field (that is the Hermes gauge shape) — a missing field must not render as
    a definitive "none" (v1.8.0 deployment feedback: mattermost IS delivering
    while the office said "no listening channels attached")."""
    if platforms is None:
        return "not surfaced by the health probe"
    if isinstance(platforms, str):
        platforms = [platforms]
    return ", ".join(str(p) for p in platforms if p) or "none"


def _mailbox_note(configured: bool) -> str:
    if not configured:
        return (
            "not configured for the office process "
            "(mail credentials ride the work-harness side; the office read leg is separate)"
        )
    return "unreachable right now"


def _chief_context(request: Request, harness: str) -> str:
    """Grounded context from ACTUAL state only: harness probe (the adapters'
    G7/G8 documented surfaces) + the office task table (real rows) + roster.
    Nothing invented; a missing table or probe failure reads as its honest state."""
    db = request.app.state.container.providers["db"]
    parts: list[str] = []
    registry = request.app.state.container.registry
    provider = HARNESS_PROVIDER.get(harness)
    reg = registry.get(provider) if provider else None
    probe: dict = {}
    try:
        resp = reg.handler.invoke("gateway.health") if reg and reg.handler else None
        if resp and resp.get("supported"):
            probe = resp.get("result") if isinstance(resp.get("result"), dict) else {}
    except Exception:  # noqa: BLE001 - probe failure is an honest offline fact
        probe = {}
    probe_summary: str
    if probe:
        gw = probe.get("gateway") or {}
        agents = gw.get("active_agents")
        agent_note = f"; {agents} agents signed in" if isinstance(agents, int) else ""
        plat = _probe_channels_note(probe.get("platforms"))
        # G37-E2: the credential-authority census rides as labels only — which
        # authority resolves each platform's credentials, never values.
        authorities = sorted(
            {
                label
                for label in (probe.get("platform_credential_authorities") or {}).values()
                if isinstance(label, str)
            }
        )
        authority_note = (
            f"; credential authorities: {', '.join(authorities)}" if authorities else ""
        )
        state = "online" if probe.get("online") else "offline"
        harness_note = f"the {harness} work harness is {state}{agent_note}"
        probe_summary = f"{harness_note}; listening channels: {plat}{authority_note}"
    else:
        probe_summary = f"the {harness} work harness is unreachable right now"
    parts.append(f"WORK harness ({harness}): {probe_summary}")
    task_rows: list[dict] = []
    names: dict[str, str] = {}
    try:
        names = {e["employee_id"]: e["display_name"] for e in EmployeeStore(db).all()}
    except Exception:  # noqa: BLE001 - roster unavailable stays honest, empty names
        names = {}
    try:
        cur = db.conn.execute(
            "SELECT task_id, objective, status, assigned_employee_id FROM tasks"
            " ORDER BY updated_at DESC LIMIT 12"
        )
        task_rows = [dict(r) for r in cur.fetchall()]
        counts = {
            s: c for (s, c) in db.conn.execute("SELECT status, COUNT(*) FROM tasks GROUP BY status")
        }
    except Exception:  # noqa: BLE001
        counts = {}
    if counts:
        ledger = ", ".join(f"{n} {s}" for s, n in sorted(counts.items()))
        in_flight = sum(
            n
            for s, n in counts.items()
            if s in ("created", "planning", "authorized", "dispatched", "running")
        )
        board = f"TASK BOARD: {ledger}"
        board += f"; {in_flight} in flight" if in_flight else "; nothing in flight"
        parts.append(board)
    else:
        parts.append("TASK BOARD: empty - nothing has been dispatched")
    if task_rows:

        def row_note(r: dict) -> str:
            owner = names.get(r["assigned_employee_id"], "someone")
            return f", assigned to {owner}" if r["assigned_employee_id"] else ""

        rows = "; ".join(f"'{r['objective'][:70]}' ({r['status']}{row_note(r)})" for r in task_rows)
        parts.append(f"RECENT TASKS (real rows, newest first): {rows}")
    try:
        cur = db.conn.execute(
            "SELECT tr.task_id, tr.status, tr.result, t.objective FROM task_results tr"
            " LEFT JOIN tasks t ON t.task_id = tr.task_id"
            " ORDER BY tr.updated_at DESC LIMIT 5"
        )
        outcomes = [dict(r) for r in cur.fetchall()]
        if outcomes:
            lines = "; ".join(
                f"'{(r['objective'] or '')[:60] or r['task_id']}' finished {r['status']} -"
                f" {str(r['result'])[:140]}"
                for r in outcomes
            )
            parts.append(f"EXECUTION OUTCOMES (newest first): {lines}")
    except Exception:  # noqa: BLE001 - no results table rows reads as none
        pass
    try:
        inbox = request.app.state.container.providers.get("comms_email_read")
        if inbox is None:
            parts.append("MAIL: reader unavailable")
        else:

            def who(e: dict) -> str:
                addr = str(e["from"]).split("<")[-1].rstrip("> ")
                return addr or "unknown"

            for acct in ("operations", "owner"):
                try:
                    res = inbox.check(acct, 6)
                    data = (res.get("result") or {}) if isinstance(res, dict) else {}
                    emails = data.get("emails") or []
                    summary = "; ".join(f"'{e['subject'][:60]}' from {who(e)}" for e in emails)
                    recent = data.get("count", 0)
                    note = f"{recent} recent; newest: {summary}" if summary else "box empty"
                    parts.append(f"MAILBOX {acct} (newest first): {note}")
                except Exception:  # noqa: BLE001 - honest state, not a fake outage
                    parts.append(
                        f"MAILBOX {acct}: {_mailbox_note(getattr(inbox, 'configured', True))}"
                    )
    except Exception:  # noqa: BLE001
        parts.append("MAIL: reader unavailable")
    try:
        roster = [
            f"{e['display_name']} ({e['lifecycle']}, harness {e['harness']})"
            for e in EmployeeStore(db).all()
        ]
        parts.append("ROSTER: " + "; ".join(roster))
    except Exception:  # noqa: BLE001
        parts.append("ROSTER: unavailable")
    parts.append(_crm_note(request))
    return "\n".join(parts)


# catalog-derived single source: comms.* entries; the office keeps no hardwired set
_COMMS_CHANNELS: list[str] = comms_channels()


def _comms_observation(request: Request) -> dict:
    """Honest per-channel availability from the G13 adapters themselves."""
    providers = request.app.state.container.providers
    return {
        name: bool(
            (adapter := providers.get("comms_" + name)) is not None
            and getattr(adapter, "configured", False)
        )
        for name in _COMMS_CHANNELS
    }


def _patch_startup(request: Request, patch: dict) -> dict:
    """Owner mutation of startup keys via the full-payload save (wipe guards
    keep agents/rooms verbatim; never a partial body)."""
    office = office_from_app(request)
    payload = office.config_payload()
    payload["startup"] = {**office.startup, **patch}
    return office.save_config(payload)["startup"]


@router.get("/api/v1/chief/channels")
async def chief_channels_get(request: Request, _auth: str = Depends(office_write_auth)) -> Any:
    office = office_from_app(request)
    return {
        "chief_harness": str(office.startup.get("chief_harness", "") or ""),
        "office": True,  # the AI Director chat itself is always available
        "allowed": [
            c for c in (office.startup.get("chief_channels") or []) if c in _COMMS_CHANNELS
        ],
        "configured": _comms_observation(request),
    }


@router.post("/api/v1/chief/channels")
async def chief_channels_set(request: Request, _auth: str = Depends(office_write_auth)) -> Any:
    try:
        body = await request.json()
    except ValueError:
        body = None
    raw = (body.get("allowed") if isinstance(body, dict) else None) or []
    allowed = sorted({c for c in raw if c in _COMMS_CHANNELS})  # unknowns ignored
    startup = _patch_startup(request, {"chief_channels": allowed})
    return {"success": True, "allowed": startup.get("chief_channels", [])}


def _channels_note(request: Request) -> str:
    configured = _comms_observation(request)
    providers = request.app.state.container.providers
    office = office_from_app(request)
    allowed = [c for c in (office.startup.get("chief_channels") or []) if c in _COMMS_CHANNELS]
    lines = [
        "COMMUNICATION CHANNELS: the office chat (here) is always available.",
    ]
    name = {
        "mattermost": "mattermost (internal)",
        "email": "email (external, delivered only after owner approval)",
    }
    if allowed:
        for ch in allowed:
            state = (
                "configured/live"
                if configured.get(ch)
                else "selected by the owner but NOT configured (unavailable until live creds exist)"
            )
            if ch == "mattermost" and (adapter := providers.get("comms_mattermost")) is not None:
                team = getattr(adapter, "team", "") or ""
                chans = list(getattr(adapter, "_channels", ()) or ())
                detail = f" on team {team}" if team else (
                    "; team not designated yet (the harness sets up team and channels)"
                )
                if chans:
                    detail += f"; channels: {', '.join(chans)}"
                state += detail
            lines.append(f"- {name[ch]}: {state}")
    else:
        lines.append("- no extra channels enabled: deliver everything in the office chat.")
    lines.append(
        "If asked to communicate through a channel not listed above, or one"
        " that is unconfigured, say so honestly and keep it in the office chat."
    )
    return "\n".join(lines)


_CHIEF_SYSTEM = (
    "You are the Chief of Staff of this virtual office, answering the owner."
    " Work from ONLY the provided data - never invent capabilities, tasks or"
    " results. If the owner speaks of a task that is not on the board, say"
    " plainly that no task row exists yet. Never claim a request was approved,"
    " dispatched or routed unless the board or outcomes show it."
    " Status wordings must mirror the context exactly: 'unreachable right now'"
    " stays unavailable, never 'empty'; quote counts as given (1 agents signed"
    " in is not zero)."
    " Speak in plain human words: employees by name, tasks by intent, counts"
    " as numbers. No task ids, pids, gateway or table jargon unless asked."
    " When asked to EVALUATE: assess feasibility given the roster and harness."
    " When asked to REPORT: summarize the real task rows in short sentences."
    " When the owner asks for a READ-ONLY task - a report, a summary, a mailbox"
    " check, generating or preparing anything: the request itself is the owner's"
    " approval. End with exactly one line RUN: <employee name> | <objective> and"
    " let the office dispatch it immediately, then report outcomes honestly."
    " For anything that SENDS, POSTS, SPENDS or changes anything external:"
    " describe the effect first, then end with exactly one line"
    " OFFER: dispatch <employee name> | <objective> - the owner's button press"
    " is the required approval for side effects."
)


@router.post("/api/ai/chat")
async def ai_chat(request: Request, _auth: str = Depends(office_write_auth)) -> Any:
    try:
        body = await request.json()
    except ValueError:
        body = None
    prompt = (body.get("prompt") if isinstance(body, dict) else None) or ""
    prompt = prompt.strip()
    if not prompt:
        return JSONResponse({"error": "Missing prompt"}, status_code=400)
    if (body.get("mode") if isinstance(body, dict) else None) == "chief":
        return await _chief_chat(request, prompt)
    messages = [
        {"role": "system", "content": _nav_system_prompt(request)},
        {"role": "user", "content": prompt},
    ]
    try:
        result = await anyio.to_thread.run_sync(_blocking_chat, request, messages)
    except (InfraFailure, InfraUnavailable) as exc:
        return _llm_unavailable(exc)
    except Exception as exc:  # noqa: BLE001 - audited by the registry, re-raised here
        return _llm_unavailable(exc)
    return {"response": result.get("content", ""), "model": result.get("model")}


async def _chief_chat(request: Request, prompt: str) -> JSONResponse:
    office = office_from_app(request)
    harness = str(getattr(office, "startup", {}).get("chief_harness", "") or "").lower()
    if harness not in HARNESS_PROVIDER:
        return JSONResponse(
            {
                "error": "no Chief of Staff harness selected (owner sets it in the chat panel)",
            },
            status_code=400,
        )

    def build_user_content() -> str:
        # _chief_context performs two sync IMAP checks; never on the event loop
        return f"{_chief_context(request, harness)}\n{_channels_note(request)}\n\nOWNER: {prompt}"

    user_content = await anyio.to_thread.run_sync(build_user_content)
    messages = [
        {"role": "system", "content": _CHIEF_SYSTEM},
        {"role": "user", "content": user_content},
    ]
    try:
        result = await anyio.to_thread.run_sync(_blocking_chat, request, messages)
    except (InfraFailure, InfraUnavailable) as exc:
        return _llm_unavailable(exc)
    except Exception as exc:  # noqa: BLE001 - audited by the registry, re-raised here
        return _llm_unavailable(exc)
    return JSONResponse(
        {
            "response": result.get("content", ""),
            "model": result.get("model"),
            "mode": "chief",
            "harness": harness,
        }
    )


_BRIEFING_SYSTEM = (
    "You are Charon, the control-plane concierge of this virtual office,"
    " delivering the Nocturnal Briefing to the owner (who runs a night-shift"
    " operation). Work ONLY from the provided data - never invent tasks,"
    " emails, contacts or counts; a section that reads unavailable or empty"
    " stays plainly unavailable, no speculation. Cover in order: work harness"
    " state, task board and recent outcomes (names, intents, counts), mailbox"
    " state (accounts, configured vs not, newest subjects), roster, comms"
    " channels, AI inference, Vaultwarden, CRM. Keep it a tight operational"
    " report in plain human words. If a CRM or sync surface is missing, say it"
    " rides the work harness and is available only through the harness"
    " connection once the owner wires it - never promise numbers you lack."
)


def _crm_note(request: Request) -> str:
    """The CRM section, store-backed and honest: per-source coverage from OUR
    contact substrate; planned-but-ungoverned sources read as pending harness
    designation. No external reads — the office process stays out of the
    openclaw workspace (owner directive)."""
    try:
        snap = ContactStore(request.app.state.container.providers["db"]).snapshot()
    except Exception:  # noqa: BLE001 - a cold/unmigrated db reads as pending too
        snap = None
    if not snap or not snap.get("total"):
        return (
            "CRM/CONTACTS: no contact rows yet - planned sources ("
            + ", ".join(PLANNED_SOURCES)
            + ") wait for harness designation; ingestion is wired, coverage honest"
        )
    covered = ", ".join(f"{src}={n}" for src, n in snap["by_source"].items() if n)
    pending = ", ".join(snap["pending_sources"]) or "none"
    note = f"CRM/CONTACTS: {snap['total']} contact(s) - {covered};"
    return f"{note} pending harness designation: {pending}"


@router.get("/api/briefing/ai")
async def briefing_ai(request: Request, _auth: str = Depends(office_write_auth)) -> Any:
    """The HUD's Nocturnal Briefing button — python twin of node server.js:611.

    Same compose-then-LLM flow as the chief chat: real office state into the
    prompt, LiteLLM renders it, sync IMAP reads stay off the event loop.
    CRM/contacts stay harness-deferred by owner decision (the office process
    never reads the openclaw workspace directly)."""
    office = office_from_app(request)
    harness = str(getattr(office, "startup", {}).get("chief_harness", "") or "").lower()
    litellm_adapter = request.app.state.container.providers.get("infra", {}).get("litellm")
    litellm_model = getattr(request.app.state.settings, "litellm_model", None)

    def compose() -> str:
        if harness in HARNESS_PROVIDER:
            parts = ["DATA (real state only):", _chief_context(request, harness)]
        else:
            parts = [
                "DATA (real state only):",
                "WORK HARNESS: none selected yet (the owner sets it in the chat panel);",
                "CRM and cross-platform sync therefore report nothing yet.",
            ]
        inference_configured = (
            litellm_adapter is not None and getattr(litellm_adapter, "configured", False)
        )
        parts.append(
            "AI INFERENCE: "
            + (
                f"configured (model: {litellm_model})" if inference_configured
                else "not configured"
            )
        )
        parts.append(
            "VAULT (Vaultwarden): secrets live with the work harness; the office"
            " process has no direct Vaultwarden leg (by design)."
        )
        parts.append(
            _crm_note(request)
        )
        parts.append(_channels_note(request))
        return "\n".join(parts)

    user_content = await anyio.to_thread.run_sync(compose)
    messages = [
        {"role": "system", "content": _BRIEFING_SYSTEM},
        {"role": "user", "content": user_content},
    ]
    try:
        result = await anyio.to_thread.run_sync(_blocking_chat, request, messages)
    except (InfraFailure, InfraUnavailable) as exc:
        return _llm_unavailable(exc)
    except Exception as exc:  # noqa: BLE001 - audited by the registry, re-raised here
        return _llm_unavailable(exc)
    from datetime import datetime, timezone

    return {
        "briefing": result.get("content", ""),
        "model": result.get("model"),
        "timestamp": datetime.now(timezone.utc).isoformat(),
        "organization": "Nocturnal Inc",
    }


@router.get("/api/ai/status")
async def ai_status(request: Request) -> Any:
    adapter = request.app.state.container.providers.get("infra", {}).get("litellm")
    if adapter is None or not getattr(adapter, "configured", False):
        return JSONResponse({"available": False, "error": "LiteLLM not configured"})
    try:
        from pixel_startup.integrations import infra as infra_mod

        get = infra_mod._GET_CLIENT or infra_mod._make_get_client()  # probe transport
        status_code, data = get(adapter._url, adapter._token, "/v1/models")
    except Exception:  # noqa: BLE001 - status endpoint reports honestly
        return JSONResponse({"available": False, "error": "LiteLLM unreachable"})
    if status_code >= 400:
        return JSONResponse({"available": False, "error": f"LiteLLM API returned {status_code}"})
    models = (data.get("data") if isinstance(data, dict) else []) or []
    settings = request.app.state.settings
    return {
        "available": True,
        "url": getattr(settings, "litellm_url", None),
        "model": getattr(settings, "litellm_model", None),
        "models": [m.get("id") for m in models if isinstance(m, dict)],
    }
