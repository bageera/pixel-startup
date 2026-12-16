"""v1.8.2 feedback pin: the chief compose ran in a worker thread (anyio
to_thread, v1.8.1 freeze fix) while the SQLite connection stayed bound to the
event-loop thread — every compose-time db read raised ProgrammingError and the
honest excepts reported an EMPTY task board and an UNAVAILABLE roster even
though employees/tasks exist. The chief then told the owner there was no staff
and no task history. This file pins the thread-affinity fix."""

import threading

from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.main import create_app
from pixel_startup.persistence.store import EmployeeStore


def test_offloop_thread_reads_office_truth(tmp_path):
    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"),
            pixel_api_token="tok-test",
            pixel_session_secret="sectest",
        )
    )
    with TestClient(app) as client:
        # owner-side setup writes land through the normal auth surface: onboard
        # one employee (mirrors POST /api/v1/office/onboard use), then confirm
        # a plain worker thread (like the chief compose) sees it.
        r = client.post(
            "/api/v1/office/onboard",
            headers={"Authorization": "Bearer tok-test"},
            json={
                "employee_id": "emp-pin",
                "display_name": "Pin Runner",
                "harness": "hermes",
                "native_agent_id": "pin-agent-1",
                "harness_instance_id": "gammaclaw-gateway",
            },
        )
        assert r.status_code in (200, 201), r.text

        result: dict = {}

        def read_roster():
            db = app.state.container.providers["db"]
            try:
                result["roster"] = [e["display_name"] for e in EmployeeStore(db).all()]
            except Exception as exc:  # surfaced in the assert below
                result["error"] = f"{type(exc).__name__}: {exc}"

        t = threading.Thread(target=read_roster)
        t.start()
        t.join()
        assert "error" not in result, f"worker-thread db read failed: {result.get('error')}"
        assert "Pin Runner" in result["roster"]
