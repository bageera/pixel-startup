"""G35-B: readiness matrix + deterministic idempotent bootstrap plan."""

import pytest
from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.main import create_app


@pytest.fixture()
def g35b_stack(tmp_path):
    class InboxStub:
        configured = True

        def _account(self, account_id):
            return {"id": "operations", "password": "x"} if account_id == "operations" else None

        def accounts(self):
            return [{"id": "operations", "category": "operations", "configured": True}]

        def invoke(self, operation, payload):
            return {"result": {"emails": [], "count": 0, "account": payload.get("account_id")}}

    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    auth = {"Authorization": "Bearer t"}
    with TestClient(app) as client:
        app.state.container.providers["comms_email_read"] = InboxStub()
        yield client, auth


def test_readiness_matrix_independent_dimensions(g35b_stack):
    """R6: four independent dimensions; CHO+email+harness without gateway creds
    still reports structurally ready to plan."""
    client, auth = g35b_stack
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
    body = client.get("/api/v1/org/readiness", headers=auth).json()
    for key in ("ready_to_plan", "ready_to_discover", "ready_to_execute", "ready_to_reconcile"):
        assert key in body
    assert body["ready_to_plan"] is True and body["ready_to_discover"] is True
    assert body["ready_to_execute"] is True  # bound + granted, gateway creds NOT required
    assert "BLOCKED-B1" in body["ready_to_execute_detail"]["note"]
    assert not body["ready_to_reconcile"]  # no evidence gathered yet
    assert client.get("/api/v1/org/readiness").status_code == 401


def test_bootstrap_plan_idempotent_durable_dependency_aware(g35b_stack):
    """R6: repeated startup never duplicates the plan; rows are durable with
    dependencies; nothing is dispatched or inferred."""
    client, auth = g35b_stack
    r1 = client.post("/api/v1/org/bootstrap", headers=auth).json()
    assert len(r1["created"]) == 9 and r1["reused"] == 0
    r2 = client.post("/api/v1/org/bootstrap", headers=auth).json()
    assert r2["plan_id"] == r1["plan_id"] and r2["created"] == [] and r2["reused"] == 9
    org = client.get("/api/v1/office/state").json()["tasks"]["organizational"]
    plan_rows = [o for o in org if o["kind"] == "g35.bootstrap"]
    assert len(plan_rows) >= 1 and all(o["status"] == "created" for o in plan_rows)
    assert any("02-discover" in v for v in r1["task_ids"].values())
    assert any(t.get("step") == 7 or "07-baseline" in v for t in org for v in [t["task_id"]])
    counts = client.get("/api/v1/office/state").json()["tasks"]["counts"]
    assert counts.get("dispatched", 0) == 0  # plan built, nothing dispatched
