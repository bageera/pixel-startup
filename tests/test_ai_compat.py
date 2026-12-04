"""AI Director chat + status — the last legacy /api/ai/* routes migrated.

Node-parity contract, stubbed transport (no real LLM in tests):
missing prompt 400, unauthenticated 401, LiteLLM down 502, happy path returns
{response, model}, status mirrors /v1/models. Renders stay zero-LLM (that is
asserted by the G30/G32 suites; these tests count the ONLY sanctioned calls).
"""

from __future__ import annotations

import asyncio
import atexit
import contextlib

import anyio
import httpx

from pixel_startup.config import Settings
from pixel_startup.main import create_app

AUTH = {"Authorization": "Bearer ai-token"}


def _tmp_fresh(sub: str) -> str:
    import shutil
    import tempfile

    d = tempfile.mkdtemp(prefix="pixel-ai-test-")  # per-run fresh config state
    atexit.register(shutil.rmtree, d, ignore_errors=True)
    return d


@contextlib.asynccontextmanager
async def client(litellm_calls: list | None = None, get_calls: list | None = None):
    from pixel_startup.integrations import infra

    def fake_post(_url, _token, path, body):
        if litellm_calls is not None:
            litellm_calls.append({"path": path, **body})
        return 200, {"choices": [{"message": {"content": "chat ok"}}], "model": "stub-model"}

    def fake_get(_url, _token, path):
        if get_calls is not None:
            get_calls.append(path)
        return 200, {"data": [{"id": "stub-model"}]}

    real_post, real_get = infra._make_post_client, infra._make_get_client
    infra._make_post_client = lambda: fake_post
    infra._POST_CLIENT = fake_post
    infra._make_get_client = lambda: fake_get
    infra._GET_CLIENT = fake_get
    try:
        app = create_app(
            Settings(
                pixel_data_dir=_tmp_fresh("data"),
                dashboard_password="dash",
                pixel_api_token="ai-token",
                litellm_url="http://stub",
                litellm_token="stub-key",
                litellm_model="stub-model",
            )
        )
        async with app.router.lifespan_context(app):  # wires the provider registry
            async with httpx.AsyncClient(
                transport=httpx.ASGITransport(app=app), base_url="http://t"
            ) as c:
                yield c
    finally:
        infra._make_post_client = real_post
        infra._POST_CLIENT = real_post
        infra._make_get_client = real_get
        infra._GET_CLIENT = real_get


def test_g32_ai_chat_happy_path_goes_through_registry():
    async def drive():
        calls: list = []
        async with client(litellm_calls=calls) as c:
            r = await c.post("/api/ai/chat", headers=AUTH, json={"prompt": "Hi"})
            assert r.status_code == 200
            data = r.json()
            assert data["response"] == "chat ok" and data["model"] == "stub-model"
            # the ONE sanctioned LLM path: audited provider invocation, system+user
            assert len(calls) == 1 and calls[0]["path"] == "/v1/chat/completions"
            system = calls[0]["messages"][0]["content"]
            assert calls[0]["messages"][0]["role"] == "system"
            # server-owned nav contract: JSON-only actions so the office UI can parse
            assert "navigation system" in system and "Return ONLY a valid JSON" in system

    anyio.run(drive)


def test_g32_ai_chat_requires_owner_session():
    async def drive():
        async with client() as c:
            r = await c.post("/api/ai/chat", json={"prompt": "Hi"})
            assert r.status_code == 401  # no kiosk flag → node requireAuth parity
            missing = await c.post("/api/ai/chat", headers=AUTH, json={})
            assert missing.status_code in (400, 422)  # prompt is required

    anyio.run(drive)


def test_v18_chief_chat_never_blocks_the_event_loop(monkeypatch):
    """v1.8.1 feedback pin ("chief seems stuck" on email questions): the chief
    chat used to run the sync LLM call AND two sync IMAP checks directly on the
    event loop, freezing the whole office. With the LLM deliberately slowed via
    a monkeypatched invoke_provider, /healthz must still answer WHILE the chat
    is in flight, and the chat completes afterwards."""
    import asyncio
    import time

    from pixel_startup.providers.registry import ProviderRegistry

    def slow_invoke(self, provider_id, operation, payload):
        time.sleep(1.2)
        return {"content": "chief ok after slow llm", "model": "m"}

    monkeypatch.setattr(ProviderRegistry, "invoke_provider", slow_invoke)
    asyncio.run(_chief_loop_no_block())


async def _chief_loop_no_block():
    async with client() as c:
        cfg = await c.post(
            "/api/v1/config",
            headers=AUTH,
            json={"agents": [], "rooms": [], "startup": {"chief_harness": "hermes"}},
        )
        assert cfg.status_code in (200, 201, 400, 422), cfg.status_code
        chat = asyncio.create_task(
            c.post("/api/ai/chat", headers=AUTH, json={"prompt": "email status", "mode": "chief"})
        )
        await asyncio.sleep(0.3)
        ping = await c.get("/api/v1/ping", headers=AUTH)
        assert ping.status_code == 200, "event loop frozen during chief chat"
        done = await chat
        assert done.status_code == 200
        assert "chief ok after slow llm" in done.json()["response"]


def test_v18_deployment_feedback_honest_probe_and_mailbox_notes():
    """v1.8.0 live feedback: openclaw health has NO platforms field (mattermost
    was delivering while the office said "no listening channels") and the
    office mailbox leg may be UNCONFIGURED (creds ride the harness) — neither
    may render as a definitive false negative from the chief context."""
    from pixel_startup.api.ai_compat import _mailbox_note, _probe_channels_note

    assert _probe_channels_note(None) == "not surfaced by the health probe"
    assert _probe_channels_note(["mattermost"]) == "mattermost"
    assert _probe_channels_note([]) == "none"
    # configured-but-failing stays "unreachable"; absent creds say WHY
    assert _mailbox_note(True) == "unreachable right now"
    assert _mailbox_note(False).startswith("not configured for the office process")


def test_g32_ai_chat_litellm_down_is_502():
    async def drive():
        from pixel_startup.integrations import infra

        async with client() as c:

            def down_post(_url, _token, _path, _body):
                raise ConnectionError("down")

            infra._make_post_client = lambda: down_post
            infra._POST_CLIENT = down_post
            r = await c.post("/api/ai/chat", headers=AUTH, json={"prompt": "Hi"})
            assert r.status_code == 502
            assert "error" in r.json()

    anyio.run(drive)


def test_g32_ai_status_lists_models():
    async def drive():
        gets: list = []
        async with client(get_calls=gets) as c:
            r = await c.get("/api/ai/status")
            assert r.status_code == 200
            body = r.json()
            assert body["available"] is True
            assert body["models"] == ["stub-model"] and body["model"] == "stub-model"
            assert "/v1/models" in gets  # boot probe may also hit the transport
            # the native route wins BEFORE the gateway catch-all: no 501 passthrough
            assert r.json().get("deprecated") is None

    anyio.run(drive)


def test_g32_chief_toggle_persists_and_rejects_unknown():
    async def drive():
        async with client() as c:
            # owner persists the chief harness via the same config channel
            save = await c.post(
                "/api/config",
                headers=AUTH,
                json={"agents": [], "rooms": [], "startup": {"chief_harness": "hermes"}},
            )
            assert save.status_code == 200
            startup = save.json()["config"]["startup"]
            assert startup["chief_harness"] == "hermes"
            # an unknown value must be ignored, not invented
            bad = await c.post(
                "/api/config",
                headers=AUTH,
                json={"agents": [], "rooms": [], "startup": {"chief_harness": "evil"}},
            )
            assert bad.json()["config"]["startup"]["chief_harness"] == "hermes"
            # default shape: an office with no choice gets ""
            wiped = await c.post(
                "/api/config",
                headers=AUTH,
                json={"agents": [], "rooms": [], "startup": {"chief_harness": ""}},
            )
            assert wiped.json()["config"]["startup"]["chief_harness"] == ""

    anyio.run(drive)


def test_g32_chief_mode_requires_harness_and_uses_real_context():
    async def drive():
        calls: list = []
        async with client(litellm_calls=calls) as c:
            no_choice = await c.post(
                "/api/ai/chat", headers=AUTH, json={"prompt": "status report", "mode": "chief"}
            )
            assert no_choice.status_code == 400  # nothing selected yet — honest ask to set it

            await c.post(
                "/api/config",
                headers=AUTH,
                json={"agents": [], "rooms": [], "startup": {"chief_harness": "hermes"}},
            )
            chief = await c.post(
                "/api/ai/chat",
                headers=AUTH,
                json={"prompt": "report on our tasks", "mode": "chief"},
            )
            assert chief.status_code == 200
            body = chief.json()
            assert body["response"] == "chat ok" and body["mode"] == "chief"
            assert body["harness"] == "hermes"
            system = calls[0]["messages"][0]["content"]
            assert "Chief of Staff" in system  # chief system prompt, not the nav contract
            # grounded ONLY in observed state: the G8 probe result + real task rows
            owner = calls[0]["messages"][1]["content"]
            assert "WORK harness (hermes)" in owner
            assert "COMMUNICATION CHANNELS: the office chat" in owner
            assert "no extra channels enabled" in owner
            assert "TASK BOARD" in owner and "ROSTER:" in owner

    anyio.run(drive)


def test_g32_chief_channels_observed_and_validated():
    async def drive():
        calls: list = []
        async with client(litellm_calls=calls) as c:
            first = await c.get("/api/v1/chief/channels", headers=AUTH)
            assert first.status_code == 200
            data = first.json()
            assert data["office"] is True
            assert data["configured"] == {
                "mattermost": False,
                "email": False,
            }  # honest: no live creds
            assert data["allowed"] == []

            save = await c.post(
                "/api/v1/chief/channels",
                headers=AUTH,
                json={"allowed": ["mattermost", "bogus-svc", "email"]},
            )
            assert save.status_code == 200
            assert save.json()["allowed"] == ["email", "mattermost"]  # sorted, unknowns dropped

            again = await c.get("/api/v1/chief/channels", headers=AUTH)
            assert again.json()["allowed"] == ["email", "mattermost"]
            # survived a full office config save (shape guard, no erasure)
            cfg = await c.get("/api/config")
            assert cfg.json()["startup"]["chief_channels"] == ["email", "mattermost"]

            # the enabled channels reach the chief prompt with their HONEST state
            await c.post(
                "/api/config",
                headers=AUTH,
                json={"agents": [], "rooms": [], "startup": {"chief_harness": "hermes"}},
            )
            await c.post(
                "/api/ai/chat",
                headers=AUTH,
                json={"prompt": "tell customers we shipped", "mode": "chief"},
            )
            owner = calls[0]["messages"][1]["content"]
            assert "mattermost (internal)" in owner and "NOT configured" in owner

    anyio.run(drive)


def test_c5b_briefing_ai_composes_real_state_and_rides_the_registry():
    """The HUD briefing button's python twin: one sanctioned litellm call, honest
    contact deferral in the prompt, owner-session gated."""
    async def drive():
        calls: list = []
        async with client(litellm_calls=calls) as c:
            r = await c.get("/api/briefing/ai", headers=AUTH)
            assert r.status_code == 200
            data = r.json()
            assert data["briefing"] == "chat ok" and data["model"] == "stub-model"
            assert len(calls) == 1 and calls[0]["path"] == "/v1/chat/completions"
            system = calls[0]["messages"][0]["content"]
            user = calls[0]["messages"][1]["content"]
            assert "Charon" in system and "never invent" in system
            assert "CRM/CONTACTS" in user and "harness designation" in user  # deferral is honest
            assert "AI INFERENCE" in user and "VAULT" in user  # composed from real settings state
            # owner session required: node required auth on this route too
            unauth = await c.get("/api/briefing/ai")
            assert unauth.status_code == 401

    anyio.run(drive)


def test_c5b_briefing_ai_with_no_llm_configured_is_502():
    async def drive():
        import shutil
        import tempfile

        from pixel_startup.config import Settings as _S
        d = tempfile.mkdtemp(prefix="pixel-ai-brief-")
        atexit.register(shutil.rmtree, d, ignore_errors=True)
        async with client():
            pass  # the fixture client has litellm configured; build a bare app manually
        settings = _S(pixel_data_dir=d, dashboard_password="x", pixel_api_token="t")
        app = create_app(settings)
        async with app.router.lifespan_context(app):
            async with httpx.AsyncClient(
                transport=httpx.ASGITransport(app=app), base_url="http://t"
            ) as c:
                r = await c.get("/api/briefing/ai", headers={"Authorization": "Bearer t"})
                assert r.status_code == 502  # honest: cannot deliver a briefing without LiteLLM
    anyio.run(drive)
