"""G35-D0: reconciliation hardening (C-H1 uncertain execution, C-H2
dispatched-vs-running, C-H3 credential-rotation verification staleness)."""

import json

import pytest
from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.main import create_app
from pixel_startup.persistence.db import Database
from pixel_startup.persistence.store import AuditStore, TaskStore
from pixel_startup.providers.registry import (
    ProviderCategory,
    ProviderRegistration,
    ProviderRegistry,
)

_INVESTIGATE = "investigate the remote outcome before any retry"


@pytest.fixture()
def d0_stack(tmp_path):
    """Synthetic openclaw: dispatch lands native-1; controlled probe box."""
    probe_box = {"revision": None}

    class OStub:
        def probe_models(self):
            out = {"state": "running"}
            if probe_box["revision"]:
                out["config_revision"] = probe_box["revision"]
            return out

        def invoke(self, operation, payload):
            if operation == "task.submit":
                return {"supported": True, "result": {"taskId": "native-1"}}
            return {"supported": False, "reason": "gateway offline"}

    stub = OStub()
    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    auth = {"Authorization": "Bearer t"}
    with TestClient(app) as client:
        container = app.state.container
        container.harness_adapters["openclaw"] = stub
        yield client, auth, container, stub, probe_box


def _db(client):
    return Database(str(client.app.state.container.providers["db"].path))


def _onboard(client, auth):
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


def _registry(stub):
    registry = ProviderRegistry()
    registry.register(
        ProviderRegistration(
            provider_id="openclaw_gateway",
            category=ProviderCategory.AGENT_HARNESS,
            implementation="external",
            handler=stub,
            capabilities=["gateway.health", "task.submit"],
            priority=10,
        )
    )
    return registry


def _payload(row: dict) -> dict:
    p = row.get("payload")
    if isinstance(p, str):
        p = json.loads(p)
    return p if isinstance(p, dict) else {}


def test_dispatch_lands_dispatched_running_needs_native_observation(d0_stack):
    """C-H2: handoff acknowledgment ('dispatched') is distinct from confirmed
    execution ('running'): no auto-jump at dispatch, separate observations."""
    client, auth, container, stub, _pb = d0_stack
    _onboard(client, auth)
    db = _db(client)
    tasks = TaskStore(db)
    tasks.create(
        {
            "task_id": "d0.dispatch",
            "kind": "delegation",
            "objective": "send confirmation email once",
            "operational_scope": "company",
            "requested_by": "owner",
            "assigned_employee_id": "charon",
            "status": "authorized",
            "correlation_id": "d0-1",
        }
    )
    from pixel_startup.capabilities.delegation import _dispatch_task

    dispatched_row = tasks.get("d0.dispatch")
    assert dispatched_row is not None
    result = _dispatch_task(db, _registry(stub), AuditStore(db), tasks, dispatched_row)
    assert result["dispatched"] is True
    row = tasks.get("d0.dispatch")
    assert row is not None
    assert row["status"] == "dispatched"  # was auto-jumped to 'running' pre-hardening
    p = _payload(row)
    assert p["remote_id"] == "native-1" and p["attempt"] == 1
    q = client.get("/api/v1/org/queue", headers=auth).json()["items"]
    qrow = next(r for r in q if r["task_id"] == "d0.dispatch")
    assert qrow["last_native_state"] == "dispatched"
    assert "execution unconfirmed" in qrow["required_action"]
    r = client.post(
        "/api/v1/tasks/d0.dispatch/reconcile",
        headers=auth,
        json={"native_state": "running", "native_execution_id": "native-1"},
    ).json()
    assert r["reconciled"] and r["transition"] == "dispatched -> running"
    # an out-of-order 'dispatched' ping after running is auditted, not applied
    late = client.post(
        "/api/v1/tasks/d0.dispatch/reconcile",
        headers=auth,
        json={"native_state": "dispatched", "native_execution_id": "native-1"},
    ).json()
    assert not late["reconciled"] and "refused" in late["reason"]
    running_row = tasks.get("d0.dispatch")
    assert running_row is not None and running_row["status"] == "running"


def test_unavailable_after_dispatch_is_uncertain_never_retryable_blocked(d0_stack):
    """C-H1: harness disconnects after taking the dispatch -> the email may
    already have been sent. NOT a retryable blocker: outcome UNCERTAIN (facet),
    status unchanged, investigation named in the queue; a correlated
    completion later resolves it through evidence."""
    client, auth, container, stub, _pb = d0_stack
    _onboard(client, auth)
    db = _db(client)
    tasks = TaskStore(db)
    tasks.create(
        {
            "task_id": "d0.email",
            "kind": "delegation",
            "objective": "send the quote",
            "operational_scope": "company",
            "requested_by": "owner",
            "assigned_employee_id": "charon",
            "status": "authorized",
            "correlation_id": "d0-2",
        }
    )
    from pixel_startup.capabilities.delegation import _dispatch_task

    dispatched_row = tasks.get("d0.email")
    assert dispatched_row is not None
    _dispatch_task(db, _registry(stub), AuditStore(db), tasks, dispatched_row)
    r = client.post(
        "/api/v1/tasks/d0.email/reconcile",
        headers=auth,
        json={"native_state": "unavailable", "native_execution_id": "native-1"},
    ).json()
    row = tasks.get("d0.email")
    assert row is not None
    p = _payload(row)
    assert row["status"] == "dispatched"  # not blocked, not failed, not cancelled
    assert p.get("execution_uncertain") is True
    assert r["reason"].startswith("execution outcome UNCERTAIN")
    q = client.get("/api/v1/org/queue", headers=auth).json()["items"]
    qrow = next(x for x in q if x["task_id"] == "d0.email")
    assert qrow["execution_uncertain"] is True
    assert qrow["required_action"].startswith(_INVESTIGATE)
    # a correlated completion resolves the uncertainty through evidence
    done = client.post(
        "/api/v1/tasks/d0.email/reconcile",
        headers=auth,
        json={"native_state": "completed", "native_execution_id": "native-1"},
    ).json()
    row3 = tasks.get("d0.email")
    assert row3 is not None
    assert done["reconciled"] and row3["status"] == "completed"
    assert _payload(row3).get("execution_uncertain") is False


def test_uncorrelated_observation_leaves_outcome_unresolved(d0_stack):
    """C-H1/C4: a late completion from attempt 1 must not complete attempt 2;
    observations without a native execution id cannot be correlated at all."""
    client, auth, container, stub, _pb = d0_stack
    _onboard(client, auth)
    db = _db(client)
    tasks = TaskStore(db)
    tasks.create(
        {
            "task_id": "d0.attempt",
            "kind": "delegation",
            "objective": "dispatch payroll reminder",
            "operational_scope": "company",
            "requested_by": "owner",
            "assigned_employee_id": "charon",
            "status": "authorized",
            "correlation_id": "d0-3",
        }
    )
    # attempt 2 is the recorded one (a fresh authorized re-dispatch happened
    # after CHO investigation: new native execution id replaces the old one)
    tasks.attach("d0.attempt", {"remote_id": "native-2", "attempt": 2})
    tasks.transition("d0.attempt", "dispatched")
    late = client.post(
        "/api/v1/tasks/d0.attempt/reconcile",
        headers=auth,
        json={"native_state": "completed", "native_execution_id": "native-1"},
    ).json()
    row = tasks.get("d0.attempt")
    assert row is not None and row["status"] == "dispatched"
    assert not late["reconciled"] and "outcome left unresolved" in late["reason"]
    good = client.post(
        "/api/v1/tasks/d0.attempt/reconcile",
        headers=auth,
        json={"native_state": "completed", "native_execution_id": "native-2"},
    ).json()
    done_row = tasks.get("d0.attempt")
    assert done_row is not None and good["reconciled"] and done_row["status"] == "completed"
    # and with no native execution id at all, nothing can be correlated
    tasks.create(
        {
            "task_id": "d0.attempt2",
            "kind": "delegation",
            "objective": "second",
            "operational_scope": "company",
            "requested_by": "owner",
            "assigned_employee_id": "charon",
            "status": "authorized",
            "correlation_id": "d0-3b",
        }
    )
    tasks.attach("d0.attempt2", {"remote_id": "native-9", "attempt": 1})
    tasks.transition("d0.attempt2", "dispatched")
    blank = client.post(
        "/api/v1/tasks/d0.attempt2/reconcile",
        headers=auth,
        json={"native_state": "completed"},
    ).json()
    row2 = tasks.get("d0.attempt2")
    assert row2 is not None and row2["status"] == "dispatched"
    assert not blank["reconciled"] and "uncorrelated" in blank["reason"]


def test_reconcile_stale_marks_uncertain_and_never_cancels(d0_stack):
    """C-H1 audit: local cancellation does not establish remote cancellation.
    A dispatch unacknowledged locally becomes outcome-uncertain, never
    'cancelled' (that remains an intentional CHO action)."""
    client, auth, container, stub, _pb = d0_stack
    _onboard(client, auth)
    db = _db(client)
    tasks = TaskStore(db)
    tasks.create(
        {
            "task_id": "d0.stale",
            "kind": "delegation",
            "objective": "print the label",
            "operational_scope": "company",
            "requested_by": "owner",
            "assigned_employee_id": "charon",
            "status": "authorized",
            "correlation_id": "d0-4",
        }
    )
    from pixel_startup.capabilities.delegation import _dispatch_task, reconcile_stale

    dispatched_row = tasks.get("d0.stale")
    assert dispatched_row is not None
    _dispatch_task(db, _registry(stub), AuditStore(db), tasks, dispatched_row)
    report = reconcile_stale(db)
    entry = next(x for x in report["reconciled"] if x["task_id"] == "d0.stale")
    assert entry["action"] == "marked-outcome-uncertain"
    row = tasks.get("d0.stale")
    assert row is not None and row["status"] == "dispatched"  # was 'cancelled' pre-hardening
    assert _payload(row)["execution_uncertain"] is True
    q = client.get("/api/v1/org/queue", headers=auth).json()["items"]
    qrow = next(x for x in q if x["task_id"] == "d0.stale")
    assert qrow["required_action"].startswith(_INVESTIGATE)


def test_provider_verification_stales_on_config_revision_not_tasks(d0_stack, tmp_path, monkeypatch):
    """C-H3: a nonsecret harness-revorted change indicator invalidates the
    provider's verification WITHOUT regenerating bootstrap tasks; no
    credential value ever enters the revision, and evidence history merges."""
    client, auth, container, stub, probe_box = d0_stack
    monkeypatch.setenv("EMAIL_IMAP_HOST", "imap.example")
    monkeypatch.setenv("EMAIL_DOMAIN", "example.com")

    class StubInbox:
        configured = True

        def _account(self, account_id):
            return {"id": "operations", "password": "x"} if account_id == "operations" else None

        def accounts(self):
            return [{"id": "operations", "category": "operations", "configured": True}]

        def invoke(self, operation, payload):
            return {"result": {"emails": [], "count": 0, "account": payload.get("account_id")}}

    container.providers["comms_email_read"] = StubInbox()
    _onboard(client, auth)
    db = _db(client)
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    store = ProviderLifecycleStore(db)
    # previously verified under configuration revision gen-1 (walk the legal
    # lifecycle path; verified itself is the final step)
    from pixel_startup.capabilities.negotiation import legal_path

    store.create("g34.email.imap", scope="company")
    for step in legal_path("owner_reported", "verified"):
        store.transition(
            "g34.email.imap",
            step,
            dimensions=(
                {"verification_freshness": True, "checked_at": "2026-11-01T00:00:00.000Z"}
                if step == "verified"
                else None
            ),
            verification=(
                {"config_revision": "gen-1", "verified_at": "2026-11-01T00:00:00.000Z"}
                if step == "verified"
                else None
            ),
        )
    # bootstrap seeded BEFORE the rotation event
    b1 = client.post("/api/v1/org/bootstrap", headers=auth).json()
    created = b1["created"]
    # rotation: the harness now reports a changed, nonsecret revision
    probe_box["revision"] = "gen-2"
    resp = client.post(
        "/api/v1/federation/negotiate",
        headers=auth,
        json={
            "required_capability": "email.send",
            "provider": "email.imap",
            "scope": "company",
            "business_objective": "confirm provider identity",
            "policy": "read-only by default",
            "expected_evidence": "negotiation result",
        },
    )
    assert resp.status_code == 200, resp.text
    r = resp.json()
    # the negotiation runs through the persistence/lifecycle path regardless of
    # which 9-state result it reaches (unsupported = manifest lacks the op, B1);
    # the revision staleness logic does not depend on the result
    assert r["result"] in ("ready_for_verification", "unsupported")
    prov = store.get("g34.email.imap")
    assert prov is not None
    ver = prov["verification"]
    # the stored revision is the combined nonsecret digest; it moved off gen-1
    assert ver["config_revision"] == ver["stale_events"][-1]["to"]
    assert [e["from"] for e in ver["stale_events"]] == ["gen-1"]
    assert "nonsecret configuration revision changed" in ver["stale_reason"]
    assert prov["dimensions"].get("verification_freshness") is False
    assert prov["state"] == "configured_unverified"  # staled, history kept
    assert ver.get("verified_at")  # prior evidence preserved (merge, never erase)
    # and the bootstrap queue was NOT regenerated around the rotation
    b2 = client.post("/api/v1/org/bootstrap", headers=auth).json()
    assert len(b2["created"]) == 0 and b2["reused"] == len(created)
    assert b2["plan_id"] == b1["plan_id"]  # stable identity, changing evidence freshness
