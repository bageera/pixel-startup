"""G36-C5b: the deprecated node tier is retired — the gateway catch-all is gone.

What remains pinned: native routes own the office front door; unknown paths
answer the plain not-found envelope (no 501, no upstream, no proxy); the G2
hardened node paths stay 404; node-issued cookies are still verified by the
python auth seam (auth.py kept that compatibility on purpose).
"""

import sys
from pathlib import Path

import anyio
import httpx

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))


def _app(tmp_path):
    from pixel_startup.config import Settings
    from pixel_startup.main import create_app

    data = tmp_path / "data"
    data.mkdir(parents=True, exist_ok=True)
    (data / "agents.json").write_text(
        '[{"id":2,"name":"Charon","role":"C","room":"Reception","color":2,'
        '"x":320,"y":236,"state":"idle","active":true}]'
    )
    return create_app(Settings(pixel_data_dir=str(data), pixel_session_secret="sec"))


def test_unknown_paths_answer_the_plain_not_found_envelope(tmp_path):
    async def drive():
        app = _app(tmp_path)
        async with app.router.lifespan_context(app):
            async with httpx.AsyncClient(
                transport=httpx.ASGITransport(app=app), base_url="http://t"
            ) as c:
                r = await c.get("/api/briefing/legacy-shape")
                assert r.status_code == 404
                assert r.json()["error"]["code"] == 404  # the office error envelope
                assert "deprecated" not in r.json()  # there is no node to deprecate
                # hardened node file paths are just not found (G2 parity)
                for p in ("/server.js", "/.env", "/package.json", "/server.js/x"):
                    assert (await c.get(p)).status_code == 404, p

    anyio.run(drive)


def test_native_routes_win_and_undefined_surfaces_are_honest(tmp_path):
    async def drive():
        app = _app(tmp_path)
        async with app.router.lifespan_context(app):
            async with httpx.AsyncClient(
                transport=httpx.ASGITransport(app=app), base_url="http://t"
            ) as c:
                assert (await c.get("/healthz")).status_code == 200
                assert (await c.get("/api/presence")).status_code == 200
                assert (await c.get("/api/config")).status_code == 200
                # the C5b natives: briefing gated, CRM surfaces harness-deferred
                assert (await c.get("/api/briefing/ai")).status_code == 401
                contacts = await c.get("/api/contacts/7")
                assert contacts.status_code == 503
                assert "agent harness" in contacts.json()["error"]
                sync = await c.get("/api/sync/status")
                assert sync.status_code == 503
                assert (await c.get("/api/contacts/search")).status_code == 403  # S-04 stands
                # the G1-era version contract: {name, version} on the v1 surface
                version = await c.get("/api/v1/version")
                assert version.status_code == 200
                body = version.json()
                assert body["name"] == "pixel-startup" and isinstance(body["version"], str)

    anyio.run(drive)


def test_js_cookie_accepted_by_python_auth(tmp_path):
    """Node-issued cookie (ts.hmac over 'pixel-office-session:ts') authorizes python."""
    import hashlib
    import hmac as hmac_mod
    import time

    async def drive():
        ts = str(int(time.time() * 1000))  # a REAL fresh node-issued session
        mac = hmac_mod.new(
            b"sec", f"pixel-office-session:{ts}".encode(), hashlib.sha256
        ).hexdigest()
        app = _app(tmp_path)
        async with app.router.lifespan_context(app):
            async with httpx.AsyncClient(
                transport=httpx.ASGITransport(app=app), base_url="http://t"
            ) as c:
                r = await c.put(
                    "/api/environment",
                    json={"environment": "continental"},
                    cookies={"pixel_session": f"{ts}.{mac}"},
                )
                assert r.status_code == 200, r.status_code  # node cookie == python session

    anyio.run(drive)
