"""G35-D4: deterministic office-executed discovery over the bootstrap queue.

Discovery respects manual authorization (it runs only on an AUTHORIZED
bootstrap discover row), is deterministic and idempotent (same manifests ->
same provider rows, evidence merge, never duplicate), and touches nothing it
must not: no harness dispatch, no conversation content, no credential values,
no Mattermost team/channel changes. Office-side — B1 gateway credentials are
not a precondition for the legs the office can execute itself.
"""

import json
import os

from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.harnesses.hermes import HermesHomeAdapter
from pixel_startup.main import create_app
from pixel_startup.persistence.db import Database
from pixel_startup.persistence.store import AuditStore, TaskStore


class OpenClawOffline:
    def probe_models(self):
        return {"online": False, "auth": "n/a", "models": []}


class HermesExploding:
    def probe(self):
        raise RuntimeError("gateway home unreadable")


def _hermes_home(tmp_path, platforms: dict) -> HermesHomeAdapter:
    home = tmp_path / "hermes-home"
    home.mkdir(exist_ok=True)
    (home / "gateway_state.json").write_text(
        json.dumps({"gateway_state": "running", "pid": os.getpid(), "platforms": platforms})
    )
    return HermesHomeAdapter(hermes_home=str(home))


def _stack(tmp_path, hermes_adapter):
    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    return app, TestClient(app), {"Authorization": "Bearer t"}


def enter(app, hermes_adapter):
    """Apply adapter stubs AFTER lifespan startup: create_app replaces the
    default harness adapters during qualification, so pre-startup wiring is
    silently lost (and a real ~/.hermes would leak the real platform census)."""
    app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
    if hermes_adapter is not None:
        app.state.container.harness_adapters["hermes"] = hermes_adapter


def _discover_row(db, task_id="bootstrap-02-discover-x"):
    tasks = TaskStore(db)
    tasks.create(
        {
            "task_id": task_id,
            "kind": "g35.bootstrap",
            "objective": "Discover existing provider resources and credential availability",
            "operational_scope": "company",
            "requested_by": "owner",
            "assigned_employee_id": None,
            "status": "created",
            "correlation_id": "bootstrap",
            "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
        }
    )
    return tasks


def _db(client):
    return Database(str(client.app.state.container.providers["db"].path))


def _payload(row: dict) -> dict:
    p = row.get("payload")
    if isinstance(p, str):
        p = json.loads(p)
    return p if isinstance(p, dict) else {}


def test_discovery_never_auto_runs_without_authorization(tmp_path):
    """The discover step refuses on created/terminal rows, wrong steps, and
    non-bootstrap rows: manual CHO authorization is the precondition."""
    from pixel_startup.capabilities.reconcile import discover_resources

    app, client, auth = _stack(tmp_path, None)
    with client:
        enter(app, None)
        db = _db(client)
        audit = AuditStore(db)
        tasks = _discover_row(db)  # fresh row stays 'created'
        row = tasks.get("bootstrap-02-discover-x")
        assert row is not None
        auth_refusal = discover_resources(db, {}, audit, row["task_id"])
        assert not auth_refusal["discovered"] and "never auto-runs" in auth_refusal["reason"]
        # a terminal row cannot be re-discovered (evidence would be stale)
        t = TaskStore(db)
        t.transition("bootstrap-02-discover-x", "authorized")
        t.transition("bootstrap-02-discover-x", "dispatched")
        t.transition("bootstrap-02-discover-x", "running")
        t.transition("bootstrap-02-discover-x", "completed")
        again = discover_resources(db, {}, audit, "bootstrap-02-discover-x")
        assert not again["discovered"]
        # non-bootstrap rows are out of scope entirely
        t.create(
            {
                "task_id": "plain.task",
                "kind": "delegation",
                "objective": "unrelated",
                "operational_scope": "company",
                "requested_by": "owner",
                "status": "authorized",
                "correlation_id": "c",
            }
        )
        wrong_kind = discover_resources(db, {}, audit, "plain.task")
        assert not wrong_kind["discovered"] and "not a bootstrap row" in wrong_kind["reason"]


def test_discovery_executes_office_side_with_zero_inference(tmp_path):
    """Authorized row + connected platforms -> per-resource lifecycle records,
    row completed office-side; openclaw (offline, B1) contributes no inventory
    and nothing is dispatched to any harness."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    hermes = _hermes_home(tmp_path, {"mattermost": {"state": "connected"}})
    app, client, auth = _stack(tmp_path, hermes)
    with client:
        enter(app, hermes)
        db = _db(client)
        tasks = _discover_row(db)
        tasks.transition("bootstrap-02-discover-x", "authorized")
        r = client.post(
            "/api/v1/org/discover",
            headers=auth,
            json={"task_id": "bootstrap-02-discover-x"},
        ).json()
        assert r["discovered"] is True and r["office_executed"] is True
        assert [x["provider_id"] for x in r["resources"]] == ["g35d.hermes.mattermost"]
        assert r["harnesses"]["hermes"] == {"discovery_status": "complete", "resource_count": 1}
        assert r["harnesses"]["openclaw"] == {
            "discovery_status": "not_reported",
            "resource_count": 0,
        }
        row = TaskStore(db).get("bootstrap-02-discover-x")
        assert row is not None and row["status"] == "completed"
        assert _payload(row)["discovery"]["office_executed"] is True
        store = ProviderLifecycleStore(db)
        rec = store.get("g35d.hermes.mattermost")
        assert rec is not None
        assert rec["state"] == "discovered" and rec["scope"] == "company"
        dims = rec["dimensions"]
        # the harness's own scope suggestion is stored AS A PROPOSAL only
        assert dims["suggested_scope_proposal"] == "unclassified" and rec["scope"] == "company"
        assert dims["office_authorization"] == "required"
        assert dims["credential_status_reported"] == "unknown"  # never a value
        # the queue view carries the completed office-executed step
        qrow = next(
            x
            for x in client.get("/api/v1/org/queue", headers=auth).json()["items"]
            if x["task_id"] == "bootstrap-02-discover-x"
        )
        assert qrow["status"] == "completed"


def test_discovery_is_idempotent_and_merges_evidence(tmp_path):
    """Same manifests through a second authorized discover row -> the SAME
    lifecycle records (no duplicates), evidence merged with fresh checked_at."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    hermes = _hermes_home(tmp_path, {"mattermost": {"state": "connected"}})
    app, client, auth = _stack(tmp_path, hermes)
    with client:
        enter(app, hermes)
        db = _db(client)
        tasks = _discover_row(db)
        tasks.transition("bootstrap-02-discover-x", "authorized")
        client.post(
            "/api/v1/org/discover", headers=auth, json={"task_id": "bootstrap-02-discover-x"}
        )
        # a re-identified discover row (bootstrap identity change) runs again
        t = TaskStore(db)
        t.create(
            {
                "task_id": "bootstrap-02b-discover-y",
                "kind": "g35.bootstrap",
                "objective": "re-identified discover step",
                "operational_scope": "company",
                "requested_by": "owner",
                "status": "authorized",
                "correlation_id": "bootstrap",
                "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
            }
        )
        r2 = client.post(
            "/api/v1/org/discover", headers=auth, json={"task_id": "bootstrap-02b-discover-y"}
        ).json()
        assert r2["discovered"] is True
        # D6/G35-M: the unchanged census is REUSED, not re-analyzed
        assert [x["unchanged"] for x in r2["resources"]] == [True]
        store = ProviderLifecycleStore(db)
        assert [p["provider_id"] for p in store.all() if p["provider_id"].startswith("g35d.")] == [
            "g35d.hermes.mattermost"
        ]
        rec = store.get("g35d.hermes.mattermost")
        assert rec is not None and rec["state"] == "discovered"
        assert rec["dimensions"]["checked_at"]  # original evidence retained (D6 reuse)


def test_probe_failures_stay_honest_never_fabricated(tmp_path):
    """A broken harness adapter records the probe error per harness and
    discovers nothing from it — no invented inventory, row still completes."""
    app, client, auth = _stack(tmp_path, HermesExploding())
    with client:
        enter(app, HermesExploding())
        db = _db(client)
        tasks = _discover_row(db)
        tasks.transition("bootstrap-02-discover-x", "authorized")
        r = client.post(
            "/api/v1/org/discover",
            headers=auth,
            json={"task_id": "bootstrap-02-discover-x"},
        ).json()
        assert r["discovered"] is True and r["resources"] == []
        assert r["probe_errors"] == {"hermes": "RuntimeError"}
        assert r["harnesses"]["openclaw"]["resource_count"] == 0
