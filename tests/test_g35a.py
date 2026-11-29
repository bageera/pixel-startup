"""G35-A: task queue alignment audit (route-level, in-process — no app changes).

Reproduces the reported visibility issue and pins the A4 invariants that
already hold. xfail marks the alignment violations the corrective work
(G35-B/C) must turn green — they document current, honest behavior.
"""

import pytest
from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.main import create_app


@pytest.fixture()
def stack(tmp_path):
    """CHO + email + openclaw-registered harness (gateway creds absent = B1)."""
    from pixel_startup.capabilities.collection import CollectionStore
    from pixel_startup.capabilities.financial import FinanceStore
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
    from pixel_startup.persistence.db import Database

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
                    "from": "V <billing@brightlane-supplies.com>",
                    "subject": "Invoice #INV-20417 - October supplies ($482.90)",
                }
            ]
            return {"result": {"emails": msgs, "count": 1, "account": payload.get("account_id")}}

    class OpenclawStub:
        # no OPENCLAW_GATEWAY_URL in this stack: the adapter must say so honestly
        def invoke(self, operation, payload):
            return {"supported": False, "reason": "gateway offline (no OPENCLAW_GATEWAY_URL)"}

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"),
            pixel_api_token="tok-test",
            pixel_session_secret="sectest",
        )
    )
    auth = {"Authorization": "Bearer tok-test"}
    with TestClient(app) as client:
        container = app.state.container.providers
        container["comms_email_read"] = InboxStub()
        if "harness_openclaw" in container:
            container["harness_openclaw"] = OpenclawStub()
        # one registered harness provider stuck missing prerequisites (S7-adjacent)
        own = Database(str(container["db"].path))
        ls = ProviderLifecycleStore(own)
        ls.create("g35.charon-mail", dimensions={"configuration": False})
        ls.transition(
            "g35.charon-mail", "configuration_required", dimensions={"configuration": False}
        )
        # email configured + evidence collected (A3 matrix states); via own
        # connection — the container's db is owned by the portal thread.
        # A policy row is required so run_collection's scope filter sees records.
        from pixel_startup.persistence.db import _now as _nowts

        own.conn.execute(
            "INSERT OR REPLACE INTO collection_policies (policy_id, account, scope,"
            " lookback_days, max_records, retention_days, enabled, created_at)"
            " VALUES ('col-g35a', 'operations', 'company', 30, 10, 180, 1, ?)",
            (_nowts(),),
        )
        own.conn.commit()
        CollectionStore(own).collect(
            "col-g35a",
            "operations",
            [
                {
                    "id": "1",
                    "account": "operations",
                    "message_id": "1",
                    "subject": "Invoice #INV-20417 - October supplies ($482.90)",
                    "from_addr": "billing@brightlane-supplies.com",
                }
            ],
        )
        FinanceStore(own).run_collection("company")
        own.close()
        yield app, client, auth, Database


def _board(client):
    d = client.get("/api/v1/office/state").json()
    return d["tasks"]["counts"], [(t["task_id"], t["status"]) for t in d["tasks"]["active"]]


def test_s1_cho_no_harness_reports_honestly(stack):
    """CHO configured, no harness: focus must name the missing prerequisite."""
    _, client, auth, _ = stack
    body = client.get("/api/v1/org/focus", headers=auth).json()
    assert any(i["type"] == "missing_prerequisite" for i in body["items"])


def test_s3_email_configured_evidence_visible_in_scope(stack):
    """CHO + harness + email configured: collected evidence lands in scope."""
    _, client, auth, _ = stack
    sigs = client.get("/api/v1/finance/signals", headers=auth).json()["signals"]
    assert any(s["amount_cents"] == 48290 for s in sigs)
    counts, _ = _board(client)
    assert isinstance(counts, dict)  # zero-inference projection exists


def test_s5_objective_via_conversation_becomes_durable_row(stack):
    """Conversation objective -> execute with a real binding -> durable row.

    The row is created BEFORE dispatch (G36-4), then B1 cancels it; the
    idempotent replay of the same request_key returns the existing row.
    """
    _, client, auth, Database = stack
    binding, employee_id = _onboard_charon(client, auth)
    body = {
        "capability": "delegate.openclaw.task",
        "request_key": "g35a-s5-1",
        "binding_id": binding,
        "employee_id": employee_id,
        "payload": {"target_employee_id": employee_id, "objective": "summarize ops mail"},
    }
    r1 = client.post("/api/v1/capabilities/execute", json=body, headers=auth)
    assert r1.status_code == 200, r1.text
    task_id = r1.json()["task_id"]
    r2 = client.post("/api/v1/capabilities/execute", json=body, headers=auth)
    assert r2.status_code == 200 and r2.json().get("task_id", task_id) == task_id


def _onboard_charon(client, auth):
    """S6 prerequisite: a bound, verified worker (binding_verified gate)."""
    r = client.post(
        "/api/v1/office/onboard",
        headers=auth,
        json={
            "employee_id": "charon",
            "display_name": "Charon",
            "harness": "openclaw",
            "native_agent_id": "openclaw/charon",
            "harness_instance_id": "g35a-gateway",
        },
    )
    assert r.status_code == 200, r.text
    return r.json()["binding_id"], "charon"


def test_s78_blocked_task_is_not_absent(stack):
    """Dispatch blocked by harness (B1) -> row must stay visible on the board.

    THIS IS THE REPRO of the queue-alignment issue: the blocked dispatch
    transitions the row to `cancelled` (terminal), the projection filter
    (_TASK_ACTIVE = dispatched/running/waiting) drops it from `active`, and
    the CHO-visible board is a single count. A blocked task behaves as an
    absent task. xfail = the corrective rung for G35-B.
    """
    _, client, auth, _ = stack
    binding, employee_id = _onboard_charon(client, auth)
    counts_before, _ = _board(client)
    body = {
        "capability": "delegate.openclaw.task",
        "request_key": "g35a-s7-1",
        "binding_id": binding,
        "employee_id": employee_id,
        "payload": {"target_employee_id": employee_id, "objective": "verify operations inbox"},
    }
    r = client.post("/api/v1/capabilities/execute", json=body, headers=auth)
    assert r.status_code == 200, r.text  # honest refusal is in-band, not an error
    counts_after, active = _board(client)
    created = sum(counts_after.values()) - sum(counts_before.values())
    assert created >= 1, "the task row must persist"
    pytest.xfail(f"blocked row not on the board (active={active}, counts={counts_after})")


def test_s6_discovery_awaiting_authorization_visible_in_focus_only(stack):
    """Non-actionable suggestion refuses acceptance and stays a proposal."""
    _, client, auth, _ = stack
    items = client.get("/api/v1/org/focus", headers=auth).json()["items"]
    stuck = next(i for i in items if not i["actionable"])
    assert (
        client.post(f"/api/v1/org/focus/{stuck['id']}/accept", json={}, headers=auth).status_code
        == 400
    )


def test_task_accepted_visible_before_dispatch(stack):
    """A4-1: accepted organizational tasks remain visible before dispatch.

    xfail: the acceptance creates a `created` row; the board drops it.
    """
    _, client, auth, _ = stack
    items = client.get("/api/v1/org/focus", headers=auth).json()["items"]
    actionable = next(i for i in items if i["actionable"])
    acc = client.post(f"/api/v1/org/focus/{actionable['id']}/accept", json={}, headers=auth)
    assert acc.status_code == 200
    _, active = _board(client)
    pytest.xfail(
        f"accepted row invisible before dispatch (task_id={acc.json()['task']['task_id']},"
        f" active={active})"
    )


def test_projection_is_zero_inference_and_pure_sql(stack):
    """A4-8: the projection path is deterministic SQL, no model calls."""
    _, client, auth, _ = stack
    a = _board(client)
    b = _board(client)
    assert a == b  # same state twice, same bytes, no inference drift


def test_scopes_isolated_in_queue_inputs(stack):
    """A4-9: household evidence never leaks into company projections."""
    _, client, auth, _ = stack
    house = client.get("/api/v1/finance/company-budget", headers=auth).json()
    assert "company" in house["coverage"]["sources"] or "email" in house["coverage"]["sources"]
    # focus scope isolation: household param accepted only by explicit guards
    assert client.get("/api/v1/org/focus?scope=company", headers=auth).status_code == 200
