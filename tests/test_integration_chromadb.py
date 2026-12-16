"""G11 ChromaDB adapter: synthetic integration tests via httpx.MockTransport."""

import json

import httpx
import pytest

from pixel_startup.integrations.chromadb import (
    ChromaMemoryProvider,
    IntegrationDenied,
    ProviderUnavailable,
)

_TENANT = "/api/v2/tenants/default_tenant/databases/default_database"


def _provider(
    handler,
    token="synthetic-token",
    embed_handler=None,
    embed_url: str | None = "http://ollama.test:11434",
):
    transport = httpx.MockTransport(handler)
    provider = ChromaMemoryProvider(
        "http://chroma.test:8000", token, timeout=2.0, embed_url=embed_url
    )
    provider._client = lambda: httpx.Client(  # type: ignore[method-assign]
        base_url="http://chroma.test:8000",
        auth=None,
        headers={"Authorization": f"Bearer {token}"},
        timeout=2.0,
        transport=transport,
    )
    if embed_handler is not None:
        embed_transport = httpx.MockTransport(embed_handler)
        provider._embed_client = lambda: httpx.Client(  # type: ignore[method-assign]
            base_url=(embed_url or "").rstrip("/"),
            timeout=2.0,
            transport=embed_transport,
        )
    return provider


def _default_embed_handler():
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json={"embeddings": [[1.0, 2.0]]})

    return handler


def _stub_handler(captured: list[httpx.Request]):
    def handler(request: httpx.Request) -> httpx.Response:
        captured.append(request)
        if request.url.path == "/api/v2/heartbeat":
            return httpx.Response(200, json={"nanosecond heartbeat": 1})
        if request.url.path == f"{_TENANT}/collections":
            return httpx.Response(200, json=[{"id": "c1", "name": "institutional"}])
        if request.url.path == f"{_TENANT}/collections/c1/query":
            return httpx.Response(
                200,
                json={
                    "ids": [["d1", "d2"]],
                    "documents": [["company playbook", "household secret"]],
                    "metadatas": [[{"scope": "company"}, {"scope": "household"}]],
                },
            )
        return httpx.Response(404, json={"detail": "not found"})

    return handler


def test_authorized_search_with_provenance_and_scope_filter() -> None:
    captured: list[httpx.Request] = []
    provider = _provider(_stub_handler(captured), embed_handler=_default_embed_handler())
    hits = provider.search("institutional", ["playbook"], "company")
    # client-side embeddings ride the query; no text round-trip to chroma
    body = json.loads(captured[-1].content)
    assert body["query_embeddings"] == [[1.0, 2.0]]
    assert "query_texts" not in body
    # server-side scope filter present in the request body
    assert body["where"] == {"scope": "company"}
    # Chroma v2 rejects "ids" inside include
    assert "ids" not in body["include"]
    assert captured[-1].url.path == f"{_TENANT}/collections/c1/query"
    # provenance metadata returned on each hit
    assert hits[0]["provenance"] == {
        "provider": "chromadb",
        "collection": "institutional",
        "document_id": "d1",
    }
    assert hits[0]["metadata"]["scope"] == "company"


def test_scope_isolation_drops_cross_scope_hits() -> None:
    provider = _provider(_stub_handler([]), embed_handler=_default_embed_handler())
    hits = provider.search("institutional", ["playbook"], "company")
    names = [h["document"] for h in hits]
    assert "company playbook" in names
    assert "household secret" not in names  # metadata disagrees with requested scope


def test_household_scope_sends_separate_filter() -> None:
    captured: list[httpx.Request] = []
    provider = _provider(_stub_handler(captured), embed_handler=_default_embed_handler())
    provider.search("institutional", ["medical"], "household")
    assert json.loads(captured[-1].content)["where"] == {"scope": "household"}
    assert captured[0].url.path == f"{_TENANT}/collections"


def test_search_requires_embedding_endpoint() -> None:
    provider = _provider(_stub_handler([]), embed_url=None)
    with pytest.raises(ProviderUnavailable, match="embedding endpoint not configured"):
        provider.search("institutional", ["playbook"], "company")


def test_embed_falls_back_to_openai_shape_on_404() -> None:
    def compat_only(request: httpx.Request) -> httpx.Response:
        if request.url.path == "/api/embed":
            return httpx.Response(404)
        return httpx.Response(200, json={"data": [{"embedding": [3.0]}]})

    captured: list[httpx.Request] = []
    provider = _provider(_stub_handler(captured), embed_handler=compat_only)
    hits = provider.search("institutional", ["playbook"], "company")
    assert json.loads(captured[-1].content)["query_embeddings"] == [[3.0]]
    assert hits  # chroma query went out with the compat-shape embedding


def test_auth_failure_fail_closed() -> None:
    def deny(request: httpx.Request) -> httpx.Response:
        return httpx.Response(403, json={"detail": "forbidden"})

    with pytest.raises(IntegrationDenied):
        _provider(deny).health()


def test_service_unavailable_timeout_and_malformed() -> None:
    def boom_503(request: httpx.Request) -> httpx.Response:
        return httpx.Response(503)

    def malformed(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, content=b"not-json{")

    with pytest.raises(ProviderUnavailable):
        _provider(boom_503).health()
    with pytest.raises(ProviderUnavailable, match="malformed"):
        _provider(malformed).health()
    with pytest.raises(ProviderUnavailable, match="not configured"):
        ChromaMemoryProvider(None, None).health()


def test_secrets_never_in_errors_or_provider_repr() -> None:
    def deny(request: httpx.Request) -> httpx.Response:
        return httpx.Response(401)

    secret_token = "synthetic-token"
    provider = _provider(deny, token=secret_token)
    with pytest.raises(IntegrationDenied) as exc:
        provider.health()
    assert secret_token not in repr(exc.value)
    assert secret_token not in repr(provider)
    assert secret_token not in str(type(provider).__module__)


def test_invoke_contract_and_unsupported_operations() -> None:
    provider = _provider(_stub_handler([]), embed_handler=_default_embed_handler())
    health = provider.invoke("health", {})
    assert health["online"] is True
    with pytest.raises(IntegrationDenied):  # arbitrary lookup surface denied
        provider.invoke("raw.collection.dump", {})
