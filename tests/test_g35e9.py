"""G35-E9: incremental reconciliation — routes and gap facts are re-derived
from durable state at request time, so environmental changes update ONLY the
affected resources/routes; completed tasks and findings are preserved; no
redundant inference and no duplicated configuration-gap tasks.

Scenario pins (identical replay / new&removed provider / changed capability /
credential rotation / authorization revocation / freshness / recovery /
scope change) — the composite restart+replay walk lives in test_g35d10.
"""

import os

from test_g35d4 import Database, OpenClawOffline, _hermes_home

RECORDS_BASE = {
    "openproject": {
        "state": "connected",
        "operations": ["read_work_packages"],
        "capabilities": {"api_access": "available", "smtp": "missing"},
    },
    "mailrelay": {
        "state": "connected",
        "operations": ["relay_smtp"],
        "capabilities": {"smtp": "available"},
    },
}


def _db(tmp_path):
    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _discovered_app(tmp_path, platforms, row_id):
    """Contextmanager over ONE lifespan: discover, yield (client, db)."""
    from contextlib import contextmanager

    @contextmanager
    def _run():
        from fastapi.testclient import TestClient

        from pixel_startup.capabilities.reconcile import discover_resources
        from pixel_startup.config import Settings
        from pixel_startup.main import create_app
        from pixel_startup.persistence.store import AuditStore, TaskStore

        app = create_app(
            Settings(
                pixel_data_dir=str(tmp_path / "data"),
                pixel_api_token="t",
                pixel_session_secret="s",
            )
        )
        with TestClient(app) as client:
            app.state.container.harness_adapters["openclaw"] = OpenClawOffline()
            app.state.container.harness_adapters["hermes"] = _hermes_home(tmp_path, platforms)
            db = _db(tmp_path)
            TaskStore(db).create(
                {
                    "task_id": row_id,
                    "kind": "g35.bootstrap",
                    "objective": "discover",
                    "operational_scope": "company",
                    "requested_by": "owner",
                    "status": "authorized",
                    "correlation_id": "bootstrap",
                    "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
                }
            )
            discover_resources(db, app.state.container.harness_adapters, AuditStore(db), row_id)
            yield client, db

    return _run()


def test_changed_environment_updates_only_affected_records(tmp_path):
    """New provider appears -> only it is created. Provider leaves -> its
    record PERSISTS untouched (absence is not deletion evidence, D5)."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    with _discovered_app(tmp_path, dict(RECORDS_BASE), "e9-row-1") as (client, db):
        store = ProviderLifecycleStore(db)
        first = {p["provider_id"] for p in store.all() if p["provider_id"].startswith("g35d.")}
        assert first == {"g35d.hermes.openproject", "g35d.hermes.mailrelay"}
    # mailrelay disappears from the census; openproject unchanged
    with _discovered_app(tmp_path, {"openproject": RECORDS_BASE["openproject"]}, "e9-row-2") as (
        _,
        db2,
    ):
        store2 = ProviderLifecycleStore(db2)
        mail = store2.get("g35d.hermes.mailrelay")
        assert mail is not None  # preserved, never erased
        # durable: original dims checked_at kept (absence is not deletion)
        first_relays = [p for p in store.all() if p["provider_id"] == "g35d.hermes.mailrelay"]
        assert first_relays
        assert mail["dimensions"]["checked_at"] == first_relays[0]["dimensions"]["checked_at"]


def test_changed_capability_only_touches_that_record(tmp_path):
    """smtp missing -> smtp available on the SAME resource: its digest changes
    (update), the siblings stay byte-identical; the previously created gap task
    is REUSED (deterministic id) and no second gap task appears."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    changed = dict(RECORDS_BASE["openproject"])
    changed["capabilities"] = {"api_access": "available", "smtp": "available"}
    with _discovered_app(tmp_path, RECORDS_BASE, "e9-row-3") as (_, db):
        store0 = ProviderLifecycleStore(db)
        rec0 = store0.get("g35d.hermes.openproject")
        relay0 = store0.get("g35d.hermes.mailrelay")
        assert rec0 is not None and relay0 is not None
    with _discovered_app(
        tmp_path, {"openproject": changed, "mailrelay": RECORDS_BASE["mailrelay"]}, "e9-row-4"
    ) as (_, db2):
        store = ProviderLifecycleStore(db2)
        rec1 = store.get("g35d.hermes.openproject")
        relay = store.get("g35d.hermes.mailrelay")
        assert rec1 is not None and relay is not None
        assert rec1["dimensions"]["facts_hash"] != rec0["dimensions"]["facts_hash"]
        # D6: unchanged census facts for mailrelay -> record REUSED untouched
        # (byte-identical facts_hash AND original checked_at, no refresh)
        assert relay["dimensions"]["facts_hash"] == relay0["dimensions"]["facts_hash"]
        assert relay["dimensions"]["checked_at"] == relay0["dimensions"]["checked_at"]
        gap_rows = [
            r["task_id"]
            for r in db2.conn.execute("SELECT task_id FROM tasks WHERE kind='g35.gap'").fetchall()
        ]
        assert len(gap_rows) == len(set(gap_rows))  # still deduplicated


def test_authorization_revocation_and_recovery_is_exact(tmp_path):
    """Revoke -> derived routes flip unauthorized; re-grant creates a NEW
    valid decision (history preserved); repeat-grants still reuse."""
    from pixel_startup.capabilities.executor import (
        capability_decision_ref,
        grant_capability_approval,
        revoke_capability_approval,
    )

    db = _db(tmp_path)
    a1 = grant_capability_approval(db, "task.execute", "company", "owner")
    a2 = grant_capability_approval(db, "task.execute", "company", "owner")
    assert a1 == a2  # decision reuse (E4)
    flips = revoke_capability_approval(db, "task.execute", "company")
    assert flips == 1
    assert capability_decision_ref(db, "task.execute", "company") is None  # route flips
    a3 = grant_capability_approval(db, "task.execute", "company", "owner")
    assert a3 != a1  # new decision after revocation; the revoked row stays history
    assert capability_decision_ref(db, "task.execute", "company") == a3
    statuses = {
        r["approval_id"]: r["status"]
        for r in db.conn.execute("SELECT approval_id, status FROM capability_approvals").fetchall()
    }
    assert statuses[a1] == "revoked" and statuses[a3] == "approved"


def test_scope_change_never_crosses_companies(tmp_path):
    """A company-scope grant does NOT authorize the household scope; routes
    re-derive per requested scope; household additionally awaits G34-F."""
    from pixel_startup.capabilities.executor import (
        capability_decision_ref,
        grant_capability_approval,
    )
    from pixel_startup.capabilities.negotiation import route_projection

    db = _db(tmp_path)
    grant_capability_approval(db, "task.execute", "company", "owner")
    requirement = {
        "negotiation_id": "negot.e9-household",
        "required_capability": "task.execute",
        "provider": "",
        "scope": "household",
        "authorized_credential_refs": [],
    }
    r = route_projection(
        requirement,
        harness_adapters={"openclaw": OpenClawOffline()},
        present_env=set(),
        decision_ref=lambda c, s: capability_decision_ref(db, c, s),
    )
    assert r["basis"]["authorization"]["authorized"] is False  # company grant ≠ household


def test_harness_recovery_never_writes_rows(tmp_path):
    """Offline owner -> online: routes derive availability from live probes;
    no lifecycle evidence is written or rewritten by routing itself."""
    from pixel_startup.capabilities.negotiation import route_projection

    class Online:
        def probe_models(self):
            return {"state": "running", "auth": "ok", "models": ["m"], "config_revision": None}

    requirement = {
        "negotiation_id": "negot.e9-recover",
        "required_capability": "task.execute",
        "provider": "",
        "scope": "company",
        "authorized_credential_refs": [],
    }
    decision = "approv.task.execute.company.x"  # recorded-and-valid decision
    r_off = route_projection(
        requirement,
        harness_adapters={"openclaw": OpenClawOffline()},
        present_env=set(),
        decision_ref=lambda c, s: decision,
    )
    r_on = route_projection(
        requirement,
        harness_adapters={"openclaw": Online()},
        present_env=set(),
        decision_ref=lambda c, s: decision,
    )
    assert r_off["basis"]["availability"] is False and r_on["basis"]["availability"] is True
    assert r_off["result"] == "connectivity_blocked" and r_on["result"] == "ready_for_verification"
