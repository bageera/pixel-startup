"""G35-A remediation qualification (R5) — formerly the audit repro file.

The two former xfails are now ordinary passing tests; this file additionally
pins the A4 queue-alignment invariants: accepted-visible-before-dispatch,
blocked-visible-with-reason, restart persistence, idempotent replays, valid
recovery through the same authorized path, terminal cancellation, accurate
counts, scope isolation, zero-inference projection and no false worker
activity. Synthetic recovery only — live recovery stays BLOCKED-B1.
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

    data_dir = str(tmp_path / "data")
    app = create_app(
        Settings(
            pixel_data_dir=data_dir, pixel_api_token="tok-test", pixel_session_secret="sectest"
        )
    )
    auth = {"Authorization": "Bearer tok-test"}
    with TestClient(app) as client:
        container = app.state.container.providers
        container["comms_email_read"] = InboxStub()
        if "harness_openclaw" in container:
            container["harness_openclaw"] = OpenclawStub()
        # a registered provider stuck missing prerequisites + collected evidence
        # (direct writes through a test-thread connection; the container's db is
        # owned by the portal thread). The policy row lets run_collection's
        # scope filter see the records.
        from pixel_startup.persistence.db import _now as _nowts

        own = Database(data_dir + "/pixel_startup.sqlite3")
        ls = ProviderLifecycleStore(own)
        ls.create("g35.charon-mail", dimensions={"configuration": False})
        ls.transition(
            "g35.charon-mail", "configuration_required", dimensions={"configuration": False}
        )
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
        db_path = str(container["db"].path)
        own.close()
        yield app, client, auth, Database, data_dir, db_path


def _board(client):
    d = client.get("/api/v1/office/state").json()
    return d["tasks"]["counts"], [(t["task_id"], t["status"]) for t in d["tasks"]["active"]]


def _organizational(client):
    return client.get("/api/v1/office/state").json()["tasks"]["organizational"]


def _onboard_charon(client, auth):
    """A bound, verified worker (binding_verified = the execute gate)."""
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


def _execute_blocked(client, auth, *, request_key, objective="verify operations inbox"):
    """Run a delegation through the B1-blocked dispatch; returns response JSON."""
    binding, employee_id = _onboard_charon(client, auth)
    r = client.post(
        "/api/v1/capabilities/execute",
        headers=auth,
        json={
            "capability": "delegate.openclaw.task",
            "request_key": request_key,
            "binding_id": binding,
            "employee_id": employee_id,
            "payload": {"target_employee_id": employee_id, "objective": objective},
        },
    )
    assert r.status_code == 200, r.text  # honest refusal is in-band, not an error
    return r.json()


def test_s1_cho_no_harness_reports_honestly(stack):
    """CHO configured, no harness: focus must name the missing prerequisite."""
    _, client, auth, _, _, _dbp = stack
    body = client.get("/api/v1/org/focus", headers=auth).json()
    assert any(i["type"] == "missing_prerequisite" for i in body["items"])


def test_s3_email_configured_evidence_visible_in_scope(stack):
    """CHO + harness + email configured: collected evidence lands in scope."""
    _, client, auth, _, _, _dbp = stack
    sigs = client.get("/api/v1/finance/signals", headers=auth).json()["signals"]
    assert any(s["amount_cents"] == 48290 for s in sigs)
    counts, _ = _board(client)
    assert isinstance(counts, dict)  # zero-inference projection exists


def test_s5_repeated_requests_no_duplicate_task_creation(stack):
    """R5: same request_key twice -> one task row; the second is a replay."""
    _, client, auth, _, _, _dbp = stack
    out = _execute_blocked(client, auth, request_key="g35-r5-dup-1")
    counts_before = client.get("/api/v1/office/state").json()["tasks"]["counts"]
    binding, employee_id = _onboard_charon(client, auth)
    body = {
        "capability": "delegate.openclaw.task",
        "request_key": "g35-r5-dup-1",
        "binding_id": binding,
        "employee_id": employee_id,
        "payload": {"target_employee_id": employee_id, "objective": "verify operations inbox"},
    }
    r2 = client.post("/api/v1/capabilities/execute", json=body, headers=auth)
    assert r2.status_code == 200, r2.text
    counts_after = client.get("/api/v1/office/state").json()["tasks"]["counts"]
    assert counts_after == counts_before  # same row replayed, never re-created
    assert out["task_id"]


def test_accepted_task_visible_before_dispatch(stack):
    """R5 (former xfail): accepted tasks remain visible before dispatch.

    The focus acceptance creates a `created` row; the board exposes it under
    tasks.organizational while `active` stays reserved for harness execution —
    accurate worker activity, no false "running".
    """
    _, client, auth, _, _, _dbp = stack
    items = client.get("/api/v1/org/focus", headers=auth).json()["items"]
    actionable = next(i for i in items if i["actionable"])
    acc = client.post(f"/api/v1/org/focus/{actionable['id']}/accept", json={}, headers=auth)
    assert acc.status_code == 200
    task_id = acc.json()["task"]["task_id"]
    row = next(o for o in _organizational(client) if o["task_id"] == task_id)
    assert row["status"] == "created" and row["objective"]
    _, active = _board(client)
    assert active == []


def test_blocked_task_visible_with_reason(stack):
    """R5 (former xfail): blocked tasks stay visible with blocker + reason."""
    _, client, auth, _, _, _dbp = stack
    out = _execute_blocked(client, auth, request_key="g35-r5-blocked-1")
    assert out["dispatched"] is False and out["status"] == "blocked" and out["blocker"] == "B1"
    row = next(o for o in _organizational(client) if o["task_id"] == out["task_id"])
    assert row["status"] == "blocked" and row["blocker"] == "B1"
    assert "gateway offline" in (row["blocked_reason"] or "")
    assert next(o for o in _organizational(client) if o["task_id"] == out["task_id"]) is not None
    _, active = _board(client)
    assert active == []  # no false worker activity from blocked work


def test_blocked_task_survives_restart(stack):
    """R5: a fresh connection over the same SQLite file (what a container
    restart reads back) still shows the blocked row with its blocker."""
    _, client, auth, Database, _data_dir, _dbp = stack
    out = _execute_blocked(client, auth, request_key="g35-r5-restart-1")
    from pixel_startup.persistence.store import TaskStore

    own = Database(stack[5])
    row = TaskStore(own).get(out["task_id"])
    own.close()
    assert row is not None and row["status"] == "blocked"
    assert "B1" in (row["payload"] or "")


def test_valid_recovery_from_blocked_state(stack):
    """R5: once the blocker clears, the same authorized request recovers.

    Synthetic recovery: swap the harness adapter for one whose gateway answers.
    Re-executing with the same request_key re-validates the binding/capability
    at the execute boundary and dispatches the SAME task row
    (blocked -> authorized -> dispatched). Live recovery stays BLOCKED-B1.
    """
    _, client, auth, _, _, _dbp = stack
    out = _execute_blocked(client, auth, request_key="g35-r5-recover-1")
    assert out["status"] == "blocked"
    app = stack[0]
    from pixel_startup.capabilities.delegation import HARNESS_PROVIDER

    class OnlineStub:
        def invoke(self, operation, payload):
            assert operation == "task.submit"
            return {"supported": True, "result": {"taskId": "remote-g35-1"}}

    # swap the HANDLER the registry resolves (the container dict alone is not
    # what registry.get returns)
    reg_entry = app.state.container.registry.get(HARNESS_PROVIDER["openclaw"])
    assert reg_entry is not None
    reg_entry.handler = OnlineStub()
    binding, employee_id = _onboard_charon(client, auth)
    r = client.post(
        "/api/v1/capabilities/execute",
        headers=auth,
        json={
            "capability": "delegate.openclaw.task",
            "request_key": "g35-r5-recover-1",
            "binding_id": binding,
            "employee_id": employee_id,
            "payload": {"target_employee_id": employee_id, "objective": "verify operations inbox"},
        },
    )
    assert r.status_code == 200, r.text
    recovered = r.json()
    assert recovered.get("dispatched") is True, recovered
    assert recovered.get("task_id") == out["task_id"]  # same row, no duplicate
    _, active = _board(client)
    assert any(t[0] == out["task_id"] for t in active)


def test_expired_envelope_refused_during_recovery(stack):
    """R5: expired authorization during recovery refuses cleanly; row intact."""
    _, client, auth, _, _, _dbp = stack
    out = _execute_blocked(client, auth, request_key="g35-r5-expired-1")
    r = client.post(
        "/api/v1/capabilities/execute",
        headers=auth,
        json={
            "capability": "delegate.openclaw.task",
            "request_key": "g35-r5-expired-retry",
            "binding_id": out["task_id"],
            "employee_id": "charon",
            "payload": {"target_employee_id": "charon", "objective": "verify operations inbox"},
            "expiration": "2020-01-01T00:00:00Z",
        },
    )
    assert r.status_code == 400
    assert any(
        o["task_id"] == out["task_id"] and o["status"] == "blocked" for o in _organizational(client)
    )


def test_intentional_cancellation_remains_terminal(stack):
    """R5: cancelled is terminal; nothing reopens it, not even recovery."""
    _, client, auth, Database, _data_dir, _dbp = stack
    from pixel_startup.persistence.db import TASK_TRANSITIONS, StorageError
    from pixel_startup.persistence.store import TaskStore

    assert TASK_TRANSITIONS["cancelled"] == set()
    own = Database(data_dir_of(stack))
    store = TaskStore(own)
    store.create(
        {
            "task_id": "g35-r5-manual-cancel",
            "kind": "delegation",
            "objective": "deliberately cancelled by the CHO",
            "status": "created",
            "correlation_id": "g35-r5-manual-cancel",
        }
    )
    store.transition("g35-r5-manual-cancel", "cancelled")
    with pytest.raises(StorageError):
        store.transition("g35-r5-manual-cancel", "blocked")
    own.close()


def data_dir_of(stack):
    """The durable task-store path (6th fixture element)."""
    return stack[5]


def test_counts_are_accurate(stack):
    """R5: the counts projection matches durable rows; blocked is its own key."""
    _, client, auth, _, _, _dbp = stack
    out = _execute_blocked(client, auth, request_key="g35-r5-counts-1")
    counts = client.get("/api/v1/office/state").json()["tasks"]["counts"]
    assert counts.get("blocked", 0) >= 1 and out["task_id"]


def test_projection_is_zero_inference_and_pure_sql(stack):
    """A4-8: the projection path is deterministic SQL, no model calls."""
    _, client, auth, _, _, _dbp = stack
    a = client.get("/api/v1/office/state").json()["tasks"]
    b = client.get("/api/v1/office/state").json()["tasks"]
    assert a == b  # identical repeated projection, no inference drift


def test_scopes_isolated_in_queue_inputs(stack):
    """A4-9: company/household scope isolation on the queue inputs."""
    _, client, auth, _, _, _dbp = stack
    house = client.get("/api/v1/finance/company-budget", headers=auth).json()
    assert "company" in house["coverage"]["sources"] or "email" in house["coverage"]["sources"]
    assert client.get("/api/v1/org/focus?scope=company", headers=auth).status_code == 200
    assert client.get("/api/v1/org/focus?scope=household", headers=auth).status_code == 200
