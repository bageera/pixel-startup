"""G35-C: execution reconciliation, correlated queue, incremental bootstrap."""

import pytest
from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.main import create_app


@pytest.fixture()
def c_stack(tmp_path):
    class OStub:
        def invoke(self, operation, payload):
            if operation == "task.submit":
                return {"supported": True, "result": {"taskId": "native-1"}}
            return {"supported": False, "reason": "gateway offline"}

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    auth = {"Authorization": "Bearer t"}
    with TestClient(app) as client:
        c = app.state.container.providers
        if "harness_openclaw" in c:
            c["harness_openclaw"] = OStub()
        yield client, auth, app


def _make_running_task(client, auth):
    """Dispatch one synthetic execution (stub harness) -> row now running.
    Writes go through a fresh test-thread connection (the container db is
    owned by the portal thread)."""
    client.post(
        "/api/v1/office/onboard",
        headers=auth,
        json={
            "employee_id": "charon",
            "display_name": "Charon",
            "harness": "openclaw",
            "native_agent_id": "openclaw/charon",
            "harness_instance_id": "g",
        },
    )
    from pixel_startup.persistence.db import Database
    from pixel_startup.persistence.store import TaskStore

    tasks = TaskStore(Database(_db_path(client)))
    tasks.create(
        {
            "task_id": "task.c1-recon",
            "kind": "delegation",
            "objective": "verify operations inbox",
            "operational_scope": "company",
            "requested_by": "owner",
            "assigned_employee_id": "charon",
            "status": "authorized",
            "correlation_id": "c1",
        }
    )
    tasks.transition("task.c1-recon", "dispatched")
    tasks.transition("task.c1-recon", "running")
    return tasks


def _db_path(client):
    return str(client.app.state.container.providers["db"].path)


def test_native_state_mapping_walks_legal_transitions(c_stack):
    """C3: every mapped native state drives a legal TASK_TRANSITIONS move."""
    client, auth, _ = c_stack
    _make_running_task(client, auth)
    r1 = client.post(
        "/api/v1/tasks/task.c1-recon/reconcile",
        headers=auth,
        json={"native_state": "waiting", "native_execution_id": "native-1"},
    ).json()
    assert r1["reconciled"] and r1["transition"] == "running -> waiting"
    r2 = client.post(
        "/api/v1/tasks/task.c1-recon/reconcile",
        headers=auth,
        json={"native_state": "completed", "evidence_ref": "ev-9"},
    ).json()
    assert r2["reconciled"] and r2["transition"] == "waiting -> completed"
    r3 = client.post(
        "/api/v1/tasks/task.c1-recon/reconcile", headers=auth, json={"native_state": "running"}
    ).json()
    assert not r3["reconciled"] and "stale" in r3["reason"]  # completed is terminal


def test_unknown_state_and_duplicate_events_change_nothing(c_stack):
    """C4: unknown native states, duplicates and out-of-order updates are inert."""
    client, auth, _ = c_stack
    tasks = _make_running_task(client, auth)
    r1 = client.post(
        "/api/v1/tasks/task.c1-recon/reconcile", headers=auth, json={"native_state": "pending"}
    ).json()
    row1 = tasks.get("task.c1-recon")
    assert not r1["reconciled"] and row1 is not None and row1["status"] == "running"
    d1 = client.post(
        "/api/v1/tasks/task.c1-recon/reconcile",
        headers=auth,
        json={"native_state": "completed"},
    ).json()
    d2 = client.post(
        "/api/v1/tasks/task.c1-recon/reconcile",
        headers=auth,
        json={"native_state": "completed"},
    ).json()  # duplicate completion notification
    assert d1["reconciled"] and d2["reconciled"]
    assert d2["transition"] is None and "already" in d2["reason"]
    # out-of-order: a late 'dispatched' after completion changes nothing
    late = client.post(
        "/api/v1/tasks/task.c1-recon/reconcile", headers=auth, json={"native_state": "dispatched"}
    ).json()
    row2 = tasks.get("task.c1-recon")
    assert not late["reconciled"] and row2 is not None and row2["status"] == "completed"


def test_intentional_terminal_state_never_regresses(c_stack):
    """C4: cancellation followed by a late remote result stays cancelled."""
    client, auth, _ = c_stack
    tasks = _make_running_task(client, auth)
    client.post(
        "/api/v1/tasks/task.c1-recon/reconcile",
        headers=auth,
        json={"native_state": "intentionally_cancelled"},
    ).json()
    late = client.post(
        "/api/v1/tasks/task.c1-recon/reconcile", headers=auth, json={"native_state": "completed"}
    ).json()
    assert not late["reconciled"] and "stale" in late["reason"]
    row3 = tasks.get("task.c1-recon")
    assert row3 is not None and row3["status"] == "cancelled"


def test_queue_view_correlation_and_required_action(c_stack):
    """C7: CHO queue inspection — harness, attempt correlation, blocker, action."""
    client, auth, _ = c_stack
    _make_running_task(client, auth)
    items = client.get("/api/v1/org/queue", headers=auth).json()["items"]
    row = next(i for i in items if i["task_id"] == "task.c1-recon")
    assert (
        row["harness"] == "openclaw"
        and row["required_action"] == "no action; awaiting harness completion"
    )
    # after a completion the required CHO action flips, deterministically
    client.post(
        "/api/v1/tasks/task.c1-recon/reconcile", headers=auth, json={"native_state": "completed"}
    )
    row2 = next(
        i
        for i in client.get("/api/v1/org/queue", headers=auth).json()["items"]
        if i["task_id"] == "task.c1-recon"
    )
    assert row2["required_action"] == "verify against organizational evidence (or reject)"
    assert row2["harness"] == "openclaw"


def test_readiness_distinguishes_structural_from_live(c_stack):
    """C5: bound+granted != live; the actual blocker is named."""
    client, auth, _ = c_stack
    client.post(
        "/api/v1/office/onboard",
        headers=auth,
        json={
            "employee_id": "charon",
            "display_name": "Charon",
            "harness": "openclaw",
            "native_agent_id": "openclaw/charon",
            "harness_instance_id": "g",
        },
    )
    ready = client.get("/api/v1/org/readiness", headers=auth).json()
    assert ready["ready_to_execute"] is True  # structural only
    assert ready["ready_to_execute_detail"]["live_blockers"]["openclaw"].startswith("B1:")


def test_incremental_bootstrap_scenarios(c_stack):
    """C6: env changes re-identify only affected steps; unchanged replays all.""" ""
    client, auth, _ = c_stack
    from pixel_startup.capabilities.bootstrap import build_bootstrap
    from pixel_startup.persistence.db import Database

    db_path = _db_path(client)
    client.post(
        "/api/v1/office/onboard",
        headers=auth,
        json={
            "employee_id": "charon",
            "display_name": "Charon",
            "harness": "openclaw",
            "native_agent_id": "openclaw/charon",
            "harness_instance_id": "g",
        },
    )
    b1 = build_bootstrap(Database(db_path))
    assert b1["reused"] == 0 and len(b1["created"]) == 9
    b2 = build_bootstrap(Database(db_path))  # unchanged environment
    assert b2["seeds"] == b1["seeds"] and b2["created"] == [] and b2["reused"] == 9
    client.post(
        "/api/v1/office/onboard",
        headers=auth,
        json={
            "employee_id": "tailor",
            "display_name": "Tailor",
            "harness": "hermes",
            "native_agent_id": "hermes/main",
            "harness_instance_id": "g",
        },
    )
    b3 = build_bootstrap(Database(db_path))  # additional harness: affected steps only
    affected = {c2["step"] for c2 in b3["created"]}
    assert affected == {"inventory", "discover", "propose", "permissions", "gaps"}
    assert b3["task_ids"]["reconcile"] == b1["task_ids"]["reconcile"]  # unaffected stays reusable
    own = Database(db_path)
    own.conn.execute(
        "INSERT OR REPLACE INTO collection_policies (policy_id, account, scope,"
        " lookback_days, max_records, retention_days, enabled, created_at)"
        " VALUES ('c6', 'operations', 'household', 30, 10, 180, 1, '2026-01-01')"
    )
    own.conn.commit()
    b4 = build_bootstrap(Database(db_path))  # household activation affects evidence steps
    affected4 = {c2["step"] for c2 in b4["created"]}
    assert "discover" in affected4 and "budgets" in affected4
    assert (
        "inventory" not in affected4 and b4["task_ids"]["inventory"] == b3["task_ids"]["inventory"]
    )
    # credential rotation: names only -> no identity change (rotation invisible)
    own2 = Database(db_path)
    own2.conn.execute(
        "INSERT OR REPLACE INTO collection_policies (policy_id, account, scope,"
        " lookback_days, max_records, retention_days, enabled, created_at)"
        " VALUES ('c6c', 'operations', 'household', 30, 10, 180, 1, '2026-01-01')"
    )
    own2.conn.commit()
    same_acct = build_bootstrap(Database(db_path))
    assert same_acct["seeds"]["budgets"] == b4["seeds"]["budgets"]
    own.close()
    own2.close()
