"""G11 consumer: scoped semantic search over the memory palace (owner-authed).

The office's memory retrieval contract rides the ChromaMemoryProvider, so
scope isolation (company|household) and provenance are enforced inside the
adapter — this surface only maps configuration to a default collection and
normalizes provider errors to HTTP.
"""

from fastapi import APIRouter, Depends, HTTPException, Query, Request

from pixel_startup.integrations.chromadb import IntegrationDenied, ProviderUnavailable
from pixel_startup.security.auth import require_auth

router = APIRouter()


@router.get("/api/v1/memory/search")
async def memory_search(
    request: Request,
    q: str = Query(..., description="comma-separated query texts"),
    scope: str = Query(..., description="company|household"),
    collection: str | None = Query(None, description="default: CHROMA_MEMORY_COLLECTION"),
    k: int = Query(5, ge=1, le=25),
    auth_method: str = Depends(require_auth),
) -> dict:
    settings = request.app.state.settings
    target = collection or settings.chroma_memory_collection
    reg = next(
        (r for r in request.app.state.container.registry.all() if r.provider_id == "chromadb"),
        None,
    )
    if reg is None or reg.handler is None:
        raise HTTPException(status_code=503, detail="chromadb provider not registered")
    try:
        hits = reg.handler.search(
            target,
            [part.strip() for part in q.split(",") if part.strip()],
            scope,
            k,
        )
    except IntegrationDenied as exc:
        raise HTTPException(status_code=403, detail=str(exc))
    except ProviderUnavailable as exc:
        raise HTTPException(status_code=503, detail=str(exc))
    return {"collection": target, "scope": scope, "hits": hits}
