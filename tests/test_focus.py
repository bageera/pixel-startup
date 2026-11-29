"""G34-L/M: focus engine explainability + suggestion acceptance -> durable task."""

import pytest
from fastapi.testclient import TestClient

from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
from pixel_startup.config import Settings
from pixel_startup.main import create_app


@pytest.fixture()
def focus_stack(tmp_path):
    class InboxStub:
        configured = True

        def _account(self, account_id):
            return {"id": "operations", "password": "x"} if account_id == "operations" else None

        def accounts(self):
            return [{"id": "operations", "category": "operations", "configured": True}]

        def invoke(self, operation, payload):
            msgs = [
                {
                    "id": "1",
                    "from": "Vivian Ortiz <billing@brightlane-supplies.com>",
                    "subject": "Invoice #INV-20417 - October office supplies ($482.90)",
                },
                {
                    "id": "2",
                    "from": "Facilities <bookings@workspace-coop.net>",
                    "subject": "Conference room C booking confirmation - Thu 10:00-11:30",
                },
            ]
            return {
                "result": {"emails": msgs, "count": len(msgs), "account": payload.get("account_id")}
            }

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"),
            pixel_api_token="tok-test",
            pixel_session_secret="sectest",
        )
    )
    auth = {"Authorization": "Bearer tok-test"}
    with TestClient(app) as client:
        app.state.container.providers["comms_email_read"] = InboxStub()
        yield app, client, auth


def _prime(client, auth):
    client.post(
        "/api/v1/collection/policies",
        json={"account": "operations", "max_records": 10},
        headers=auth,
    )
    pid = client.get("/api/v1/collection/policies", headers=auth).json()["policies"][0]
    client.post(f"/api/v1/collection/run/{pid['policy_id']}", headers=auth)
    client.post("/api/v1/finance/extract", json={}, headers=auth)


def test_focus_ranks_decisions_before_dependencies_and_explains(focus_stack):
    app, client, auth = focus_stack
    _prime(client, auth)
    body = client.get("/api/v1/org/focus", headers=auth).json()
    assert body["items"], body
    rank = {"cho_decision": 0, "missing_prereq": 1, "vendor_dependency": 2}
    buckets = [i["bucket"] for i in body["items"]]
    assert buckets == sorted(buckets, key=lambda b: rank.get(b, 9))
    invoice_item = next(i for i in body["items"] if i["type"] == "financial_obligation")
    # explainable: every item carries reason + separate dimensions (memo §14)
    for key in (
        "reason",
        "urgency",
        "responsibility",
        "confidence",
        "actionable",
        "suggested_action",
    ):
        assert key in invoice_item, key
    assert "email" in invoice_item["reason"] and "evidence" in invoice_item["reason"]
    # a provider stuck missing prerequisites shows up as missing-prereq attention;
    # insert through its own connection (the portal thread owns the app's)
    from pixel_startup.persistence.db import Database

    own = Database(str(app.state.container.providers["db"].path))
    store = ProviderLifecycleStore(own)
    store.create("g34.demo-mail", dimensions={"configuration": False})
    store.transition("g34.demo-mail", "configuration_required", dimensions={"configuration": False})
    own.close()
    body = client.get("/api/v1/org/focus", headers=auth).json()
    assert any(i["type"] == "missing_prerequisite" for i in body["items"])


def test_accept_creates_durable_task_and_repeats_clean(focus_stack):
    app, client, auth = focus_stack
    _prime(client, auth)
    body = client.get("/api/v1/org/focus", headers=auth).json()
    item = next(i for i in body["items"] if i["actionable"])
    acc = client.post(f"/api/v1/org/focus/{item['id']}/accept", json={}, headers=auth)
    assert acc.status_code == 200, acc.text
    task_id = acc.json()["task"]["task_id"]
    # idempotent re-acceptance: same task row, no duplicate
    acc2 = client.post(f"/api/v1/org/focus/{item['id']}/accept", json={}, headers=auth)
    assert acc2.status_code == 200 and acc2.json()["task"]["task_id"] == task_id
    # verify through a separate connection (the portal thread owns the app's)
    from pixel_startup.persistence.db import Database

    check = Database(str(app.state.container.providers["db"].path))
    row = check.conn.execute("SELECT * FROM tasks WHERE task_id = ?", (task_id,)).fetchone()
    check.close()
    assert row is not None, "accepted focus task must be durable"
    assert row["status"] == "created"  # awaits dispatch via the chief RUN protocol
    # a stuck provider is non-actionable; acceptances refuse it (suggestions, not orders)

    own = ProviderLifecycleStore(Database(str(app.state.container.providers["db"].path)))
    own.create("g34.stuck", dimensions={"configuration": False})
    own.transition("g34.stuck", "configuration_required", dimensions={"configuration": False})
    own.db.close()
    stuck = next(
        i
        for i in client.get("/api/v1/org/focus", headers=auth).json()["items"]
        if not i["actionable"]
    )
    assert (
        client.post(f"/api/v1/org/focus/{stuck['id']}/accept", json={}, headers=auth).status_code
        == 400
    )


def test_external_counterparty_is_dependency_not_cho_failure(focus_stack):
    app, client, auth = focus_stack
    _prime(client, auth)
    body = client.get("/api/v1/org/focus", headers=auth).json()
    dep = next(i for i in body["items"] if i["type"] == "financial_obligation")
    assert dep["bucket"] == "vendor_dependency"
    assert dep["responsibility"] == "billing@brightlane-supplies.com"
    cho_items = [i for i in body["items"] if i["bucket"] == "cho_decision"]
    assert all("billing@brightlane-supplies.com" != i["responsibility"] for i in cho_items)
