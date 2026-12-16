"""HUD legacy-shape email compat routes (/api/email/*) against the native provider.

The owner HUD (index.html) predates the native /api/v1 surface and polls the
node-store shapes. These tests pin the compat mapping (shapes, credentials
never leaking, honest empty unread map, MIME header decode) and that the
literal HUD paths are not shadowed by the /api/email/{message_id} catch-all.
"""

import sys
from pathlib import Path

import anyio
import httpx

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))

from pixel_startup.config import Settings  # noqa: E402
from pixel_startup.main import create_app  # noqa: E402

AGENTS = [
    {
        "id": 2,
        "name": "Charon",
        "role": "Concierge",
        "room": "Reception",
        "color": 2,
        "x": 320,
        "y": 236,
        "state": "idle",
        "active": True,
    },
]


class FakeInbox:
    def __init__(self):
        self.calls: list[tuple[str, dict]] = []

    def accounts(self):
        return [
            {"id": "owner", "address": "jon@example.com", "category": "owner", "configured": True},
            {
                "id": "filtering",
                "address": "filtering@example.com",
                "category": "filtering",
                "configured": False,
            },
        ]

    def invoke(self, operation, payload):
        self.calls.append((operation, payload))
        if operation == "email.check":
            if payload.get("account_id") == "ghost":
                return {"result": {"error": "account ghost not configured (missing password env)"}}
            return {
                "result": {
                    "emails": [
                        {
                            "id": "6092",
                            "from": "someone@example.com",
                            "subject": "Hi",
                            "seen": False,
                            "date": "Sat, 28 Nov 2026",
                        }
                    ],
                    "count": 1,
                }
            }
        if operation == "email.read" and payload.get("account_id") == "ghost":
            return {"result": {"error": "account ghost not configured (missing password env)"}}
        if operation == "email.read":
            return {
                "result": {
                    "id": payload["message_id"],
                    "subject": "=?UTF-8?q?Hello_=E2=9C=93?= and plain",
                    "from": "=?UTF-8?B?TMO8Y2FzIEJyZWpv?= <luke@example.com>",
                    "date": "Sat, 28 Nov 2026 18:32:00 +0000",
                    "body": "Body text",
                }
            }
        return {"result": {"error": "unknown operation"}}


def _app(tmp_path):
    data = tmp_path / "data"
    data.mkdir(parents=True, exist_ok=True)
    (data / "agents.json").write_text(__import__("json").dumps(AGENTS))
    return create_app(
        Settings(
            pixel_data_dir=str(data),
            pixel_session_secret="sec-secret",
            dashboard_password="pw123",
            pixel_api_token="tok",
        )
    )


async def _client(app, fake=None):
    async with app.router.lifespan_context(app):
        if fake is not None:
            app.state.container.providers["comms_email_read"] = fake
        async with httpx.AsyncClient(
            transport=httpx.ASGITransport(app=app), base_url="http://t"
        ) as c:
            login = await c.post("/api/auth/login", json={"password": "pw123"})
            assert login.status_code == 200
            cookie = login.headers.get("set-cookie", "").split("=", 1)[1].split(";")[0]
            yield c, cookie


def test_accounts_shape_without_credentials_leak(tmp_path):
    async def drive():
        app = _app(tmp_path)
        async for client, cookie in _client(app, FakeInbox()):
            async with httpx.AsyncClient(
                transport=httpx.ASGITransport(app=app), base_url="http://t"
            ) as anon_c:  # fresh client: no session jar
                anon = await anon_c.get("/api/email/accounts")
            assert anon.status_code == 401  # no session, no accounts
            r = await client.get("/api/email/accounts", cookies={"pixel_session": cookie})
            assert r.status_code == 200
            body = r.json()
            assert "filtering" in body["categories"]
            owner = next(a for a in body["accounts"] if a["id"] == "owner")
            assert owner == {
                "id": "owner",
                "email": "jon@example.com",
                "name": "Owner",
                "category": "owner",
                "icon": "👤",
                "color": "#dc2626",
                "configured": True,
            }
            assert "password" not in r.text.lower()

    anyio.run(drive)


def test_inbox_maps_adapter_and_reports_honest_errors(tmp_path):
    async def drive():
        app = _app(tmp_path)
        fake = FakeInbox()
        async for client, cookie in _client(app, fake):
            r = await client.get(
                "/api/email/inbox?account=owner&limit=3", cookies={"pixel_session": cookie}
            )
            assert r.status_code == 200
            assert r.json() == {
                "emails": [
                    {
                        "id": "6092",
                        "from": "someone@example.com",
                        "subject": "Hi",
                        "seen": False,
                        "date": "Sat, 28 Nov 2026",
                    }
                ]
            }
            assert fake.calls[-1] == ("email.check", {"account_id": "owner", "limit": 3})
            r = await client.get(
                "/api/email/unread/all", cookies={"pixel_session": cookie}
            )  # literal path must not fall into the {message_id} catch-all
            assert r.status_code == 200 and r.json() == {}
            r = await client.get(
                "/api/email/inbox?account=ghost", cookies={"pixel_session": cookie}
            )
            assert r.status_code == 200
            assert r.json() == {"error": "account ghost not configured (missing password env)"}

    anyio.run(drive)


def test_message_detail_decodes_mime_headers(tmp_path):
    async def drive():
        app = _app(tmp_path)
        async for client, cookie in _client(app, FakeInbox()):
            r = await client.get("/api/email/6092?account=owner", cookies={"pixel_session": cookie})
            assert r.status_code == 200
            body = r.json()
            assert body["subject"] == "Hello ✓ and plain"
            assert body["from"] == "Lücas Brejo <luke@example.com>"
            assert body["body"] == "Body text" and body["id"] == "6092" and "to" in body
            r = await client.get("/api/email/6092?account=ghost", cookies={"pixel_session": cookie})
            assert r.status_code == 200
            assert "error" in r.json()

    anyio.run(drive)
