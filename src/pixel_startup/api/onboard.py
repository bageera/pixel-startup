"""G34-F: CHO move-in view.

One read-only route that assembles the CHO's operational starting point in
human terms — operating mode, company goals, provider states, collection
policies, what is missing and what to do next. No federation internals;
every fact cites the route that owns it. Zero inference.
"""

from __future__ import annotations

from typing import Any

from fastapi import APIRouter, Depends, Request

from pixel_startup.api.graph import _graph, _mood
from pixel_startup.api.office_compat import require_auth
from pixel_startup.capabilities import negotiation
from pixel_startup.capabilities.collection import CollectionStore, inbox_adapter

router = APIRouter()

_NEXT_STEPS = {
    "no_verified_provider": (
        "No provider is verified yet. Ask the chief to verify one, e.g. "
        '"have mail runner verify the operations inbox" — or press RUN when offered.'
    ),
    "no_collection_policy": (
        "Nothing is collected yet. Pick one verified inbox and authorize a "
        "bounded collection policy (folder, lookback, record limit)."
    ),
    "no_goals": (
        "No company objectives on record. Tell the chief what the company "
        "should achieve first, or add goals directly."
    ),
}


@router.get("/api/v1/org/move-in")
async def move_in(request: Request, _auth: str = Depends(require_auth)) -> Any:
    db = request.app.state.container.providers["db"]
    mood = _mood(request)
    graph = _graph(request)
    rows = graph.db.conn.execute(
        "SELECT id, title, status, priority, due_at FROM graph_nodes"
        " WHERE kind = 'goal' AND scope = 'company' AND status = 'active'"
        " ORDER BY priority, created_at"
    ).fetchall()
    goals = [dict(r) for r in rows]
    providers = negotiation.ProviderLifecycleStore(db).all()
    policies = CollectionStore(db).list("company")
    inbox = inbox_adapter(request)
    accounts = inbox.accounts() if inbox else []
    next_steps = []
    if not any(p["state"] == "verified" for p in providers):
        next_steps.append(_NEXT_STEPS["no_verified_provider"])
    if not policies:
        next_steps.append(_NEXT_STEPS["no_collection_policy"])
    if not goals:
        next_steps.append(_NEXT_STEPS["no_goals"])
    return {
        "mode": mood,
        "goals": goals,
        "providers": providers,
        "collection_policies": policies,
        "email_accounts": [
            {"id": a.get("id"), "category": a.get("category"), "configured": a.get("configured")}
            for a in accounts
        ],
        "next_steps": next_steps,
    }
