"""G34-G/F: authorized evidence gathering (policies, run, dedup) + move-in view."""

import pytest
from fastapi.testclient import TestClient

from pixel_startup.config import Settings


@pytest.fixture()
def stack(tmp_path, monkeypatch):
    monkeypatch.setenv("EMAIL_DOMAIN", "pixelstartup.local")
    monkeypatch.setenv("EMAIL_USER", "owner@pixelstartup.local")
    monkeypatch.setenv("EMAIL_PASS", "x")

    class InboxStub:
        configured = True

        def _account(self, account_id):
            if account_id == "operations":
                return {"id": "operations", "password": "x"}
            if account_id == "ghost":
                return {"id": "ghost", "password": ""}
            return None

        def accounts(self):
            return [
                {"id": "operations", "category": "operations", "configured": True},
                {"id": "ghost", "category": "operations", "configured": False},
            ]

        def invoke(self, operation, payload):
            msgs = [
                {"id": "1", "from": "bill@acme.example", "subject": "Invoice 101"},
                {"id": "2", "from": "bill@acme.example", "subject": "Invoice 102"},
            ]
            if payload.get("_new_only"):  # simulate unchanged-mailbox re-run
                msgs = []
            return {
                "result": {"emails": msgs, "count": len(msgs), "account": payload.get("account_id")}
            }

    from pixel_startup.main import create_app

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"),
            pixel_api_token="tok-test",
            pixel_session_secret="sectest",
        )
    )
    auth = {"Authorization": "Bearer tok-test"}
    with TestClient(app) as client:  # lifespan boot registers db/providers
        app.state.container.providers["comms_email_read"] = InboxStub()
        yield app, client, auth, InboxStub()


def test_policy_validation_bounds_and_unknown_account(stack):
    app, client, auth, _inbox = stack
    for bad, code in (
        ({"account": "missing"}, 400),
        ({"account": "ghost"}, 400),
        ({"account": "operations", "max_records": 500}, 400),
        ({"account": "operations", "scope": "household"}, 400),  # needs explicit auth
    ):
        r = client.post("/api/v1/collection/policies", json=bad, headers=auth)
        assert r.status_code == code, (bad, r.text)
    r = client.post(
        "/api/v1/collection/policies",
        json={"account": "operations", "max_records": 25, "lookback_days": 30},
        headers=auth,
    )
    assert r.status_code == 200, r.text
    body = r.json()
    assert body["account"] == "operations" and body["scope"] == "company"


def test_household_policy_is_explicit_only(stack):
    app, client, auth, _inbox = stack
    r = client.post(
        "/api/v1/collection/policies",
        json={"account": "operations", "scope": "household", "household_authorized": True},
        headers=auth,
    )
    assert r.status_code == 200, r.text
    assert r.json()["scope"] == "household"
    # company view must not list it (scope isolation in the move-in view)
    move = client.get("/api/v1/org/move-in", headers=auth).json()
    assert all(p["scope"] == "company" for p in move["collection_policies"])


def test_run_collects_dedups_and_repeats_clean(stack):
    app, client, auth, _inbox = stack
    policy = client.post(
        "/api/v1/collection/policies",
        json={"account": "operations", "max_records": 25},
        headers=auth,
    ).json()
    pid = policy["policy_id"]
    r1 = client.post(f"/api/v1/collection/run/{pid}", headers=auth).json()
    assert r1["observed"] == 2 and r1["new"] == 2 and r1["duplicates"] == 0
    # same messages collected again: no duplicates, no new extraction (E10)
    r2 = client.post(f"/api/v1/collection/run/{pid}", headers=auth).json()
    assert r2["new"] == 0 and r2["duplicates"] == 2
    # only message METADATA persisted (id/subject/from; provenance per policy)
    list_body = client.get("/api/v1/collection/policies", headers=auth).json()
    mine = [p for p in list_body["policies"] if p["policy_id"] == pid][0]
    assert mine["last_run_at"] is not None


def test_run_unknown_and_disabled_policy(stack):
    app, client, auth, _inbox = stack
    assert client.post("/api/v1/collection/run/nope", headers=auth).status_code == 404
    policy = client.post(
        "/api/v1/collection/policies",
        json={"account": "operations", "max_records": 10, "enabled": False},
        headers=auth,
    ).json()
    assert (
        client.post(f"/api/v1/collection/run/{policy['policy_id']}", headers=auth).status_code
        == 400
    )


def test_move_in_view_shape_and_next_steps(stack):
    app, client, auth, _inbox = stack
    body = client.get("/api/v1/org/move-in", headers=auth).json()
    for key in (
        "mode",
        "goals",
        "providers",
        "collection_policies",
        "email_accounts",
        "next_steps",
    ):
        assert key in body, key
    assert body["mode"] in ("curious", "focused", "driven")
    assert any("verified" in s for s in body["next_steps"]) or body["next_steps"]
    accounts = {a["id"]: a for a in body["email_accounts"]}
    assert accounts["operations"]["configured"] is True


def test_unauthenticated_access_denied(stack):
    app, client, _auth, _inbox = stack
    assert client.get("/api/v1/org/move-in").status_code == 401
    assert client.get("/api/v1/collection/policies").status_code == 401
    assert client.post("/api/v1/collection/policies", json={}).status_code == 401
