"""G10 HTTP surface: POST /api/v1/capabilities/execute.

workload authentication reuses require_auth evidence: bearer = automation
workload (the executor re-verifies the token), session cookie = owner workload.
Identity proof comes from the verified runtime binding chain (G9), never from
the request body. Denials map to a generic 403 — nothing sensitive is echoed.
"""

import re
from typing import Any

from fastapi import APIRouter, Depends, HTTPException, Request

from pixel_startup.capabilities import federation, negotiation
from pixel_startup.capabilities.delegation import DelegationFailure
from pixel_startup.capabilities.executor import CapabilityExecutor
from pixel_startup.capabilities.registry import CapabilityDenied
from pixel_startup.providers.registry import ProviderError
from pixel_startup.security.auth import require_auth

router = APIRouter()


@router.get("/api/v1/delegate/{task_id}/plan")
async def delegation_plan(
    task_id: str,
    request: Request,
    auth_method: str = Depends(require_auth),
):
    """G23-3a: fetch-or-generate the execution plan; approval pends meanwhile."""
    _ = auth_method
    flow = request.app.state.container.providers.get("delegation_flow")
    if flow is None:
        raise HTTPException(status_code=503, detail="delegation service unavailable")
    try:
        info = flow["plan_for"](task_id)
    except DelegationFailure as exc:
        raise HTTPException(status_code=404, detail="task not found") from exc
    # Mattermost, when configured, is the NOTIFICATION surface; the approval
    # decision itself is the approvals-row record (never channel text).
    notified = {"notified": False, "reason": "mattermost not configured"}
    try:
        provider = request.app.state.container.registry.get("mattermost")
    except ProviderError:
        provider = None
    if provider is not None and provider.handler is not None and provider.handler.configured:
        try:
            provider.handler.invoke(
                "comm.post",
                {
                    "channel": (provider.handler.channels or [""])[0],
                    "text": f"Plan review requested: {info['task_id']} — approve in the office.",
                    "correlation_id": f"plan.{info['task_id']}",
                },
            )
            notified = {"notified": True}
        except Exception as exc:
            notified = {"notified": False, "reason": f"notify failed: {type(exc).__name__}"}
    return {**info, "mattermost": notified}


@router.post("/api/v1/delegate/{task_id}/review")
async def delegation_review(
    task_id: str,
    request: Request,
    auth_method: str = Depends(require_auth),
):
    """G23-3a: owner decides. The approvals-row record is the ONLY authorization."""
    _ = auth_method
    body = await request.json()
    decision = body.get("decision") if isinstance(body, dict) else None
    flow = request.app.state.container.providers.get("delegation_flow")
    if flow is None:
        raise HTTPException(status_code=503, detail="delegation service unavailable")
    decided_by = "owner.session"
    try:
        return flow["review"](task_id, decision, decided_by)
    except DelegationFailure as exc:
        detail = str(exc)
        raise HTTPException(
            status_code=404 if "unknown task" in detail else 409, detail=detail
        ) from exc


@router.get("/api/v1/delegate/{task_id}/result")
async def delegation_result(
    task_id: str,
    request: Request,
    auth_method: str = Depends(require_auth),
) -> dict:
    _ = auth_method  # session owner OR automation bearer; identity already proven
    retriever = request.app.state.container.providers.get("delegation_results")
    if retriever is None:
        raise HTTPException(status_code=503, detail="delegation service unavailable")
    try:
        return retriever(task_id)
    except DelegationFailure as exc:
        raise HTTPException(status_code=404, detail="task not found") from exc


@router.post("/api/v1/federation/events")
async def federation_events(request: Request, auth_method: str = Depends(require_auth)):
    """Harness → organization: sanitized event (id, capability, summary).

    Idempotent by event id — retries replay, never re-dispatch."""
    _ = auth_method
    body = await request.json()
    ingest = request.app.state.container.providers["federation_ingest"]
    try:
        return ingest(body if isinstance(body, dict) else {})
    except DelegationFailure as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from None


@router.get("/api/v1/federation/manifest")
async def federation_manifest(_auth_method: str = Depends(require_auth)) -> dict:
    """Published capability manifest: one capability, one execution authority."""
    return {"manifest": federation.MANIFEST}


@router.get("/api/v1/federation/harness-manifests")
async def federation_harness_manifests(
    request: Request, _auth: str = Depends(require_auth)
) -> dict:
    """G34-C contract 1: harness-reported capability manifests, probed live."""
    adapters = request.app.state.container.harness_adapters
    manifests = []
    for name, adapter in adapters.items():
        try:
            if name == "openclaw":
                manifests.append(negotiation.openclaw_manifest(adapter))
            elif name == "hermes":
                manifests.append(negotiation.hermes_manifest(adapter))
        except Exception as exc:  # noqa: BLE001 - probe failure is an honest fact
            manifests.append(
                {"harness": name, "current_availability": False, "probe_error": type(exc).__name__}
            )
    return {"manifests": manifests}


@router.post("/api/v1/federation/negotiate")
async def federation_negotiate(request: Request, auth_method: str = Depends(require_auth)):
    """G34-C contracts 2+3: requirement manifest in, negotiation result out (persisted)."""
    body = await request.json()
    negotiate = request.app.state.container.providers.get("negotiate")
    if negotiate is None:
        raise HTTPException(status_code=503, detail="negotiation service unavailable")
    try:
        return negotiate(
            body if isinstance(body, dict) else {},
            "owner.session" if auth_method == "session" else "workload.bearer",
        )
    except ValueError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from None


@router.get("/api/v1/providers")
async def provider_lifecycle(request: Request, _auth: str = Depends(require_auth)) -> dict:
    """G34-D: lifecycle view (10 states, 7 dimensions, evidence) for the office."""
    store = negotiation.ProviderLifecycleStore(request.app.state.container.providers["db"])
    return {"providers": store.all()}


@router.post("/api/v1/capabilities/execute")
async def execute_capability(request: Request, auth_method: str = Depends(require_auth)):
    body = await request.json()
    if not isinstance(body, dict):
        body = {}
    payload: dict[str, Any]
    raw_payload = body.get("payload")
    payload = raw_payload if isinstance(raw_payload, dict) else {}
    # G34-C contract 4: the authorized execution envelope. Values are never
    # accepted through this boundary — credential refs are ENV KEY NAMES only.
    envelope: dict[str, Any] = {}
    if body.get("provider_ref") or body.get("expected_evidence"):
        envelope["provider_ref"] = str(body.get("provider_ref") or "")[:120]
        envelope["expected_evidence"] = str(body.get("expected_evidence") or "")[:200]
    refs = body.get("credential_refs")
    if refs is not None:
        if (
            not isinstance(refs, list)
            or not all(isinstance(r, str) and re.match(r"^[A-Z][A-Z0-9_]{0,63}$", r) for r in refs)
            or len(refs) > 8
        ):
            raise HTTPException(status_code=400, detail="credential_refs must be <=8 ENV KEY NAMES")
        envelope["credential_refs"] = refs
    if body.get("expiration"):
        from datetime import datetime, timezone

        try:
            expiry = datetime.fromisoformat(str(body["expiration"]).replace("Z", "+00:00"))
        except ValueError as exc:
            raise HTTPException(status_code=400, detail="expiration must be ISO-8601") from exc
        if expiry.tzinfo is None:
            expiry = expiry.replace(tzinfo=timezone.utc)
        if expiry < datetime.now(timezone.utc):
            raise HTTPException(status_code=400, detail="execution envelope already expired")
        envelope["expiration"] = str(body["expiration"])
    if envelope:
        payload = dict(payload)
        payload["envelope"] = envelope
    request_body = {
        "binding_id": body.get("binding_id"),
        "capability": body.get("capability"),
        "request_key": body.get("request_key"),
        "payload": payload,
        "scope": body.get("scope"),
        "employee_id": body.get("employee_id"),
    }
    executor: CapabilityExecutor = request.app.state.container.providers["executor"]
    request_body["pre_authenticated_workload"] = (
        "workload.owner" if auth_method == "session" else None
    )
    if auth_method != "session":
        header = request.headers.get("authorization", "")
        request_body["workload_token"] = header[len("Bearer ") :]
    try:
        return executor.execute(request_body)
    except CapabilityDenied:
        raise HTTPException(status_code=403, detail="capability execution denied") from None
    except DelegationFailure as exc:
        # refusal at the delegation boundary is client-side (missing target/
        # objective, unknown worker), not a server fault — 400, honest detail.
        raise HTTPException(status_code=400, detail=str(exc)) from None
