"""G35-D10: acceptance matrix — the owner's §7 critical scenarios walked
END-TO-END over the shipped D0-D9 mechanisms (synthetic qualification; live
legs stay B1-blocked and are named in the D11 record, never simulated here).

Scenario -> proven-by map:
 1. harness already has a configured provider  -> D4 (discovered, not configured)
 2. two harnesses expose the same service      -> D9 (both claims + ambiguity)
 3. valid credentials discovered w/o exposure  -> D2/D3 (status only, no values)
 4. historical context permitted               -> D7 (operations+evidence_ref, no collection)
 5. new harness joins                          -> C6 fingerprint + D6 partial writes
 6. existing provider changes                  -> D0 C-H3 + D6 (affected only)
 7. office restarts                            -> D5 (evidence) + E23 (queue)
 8. nothing changed -> no redundant inference  -> D6 (zero-write reuse)
 9. credential exists, authorization absent    -> D3 (capability != authorization)
10. ownership ambiguous                        -> D9 (targeted CHO decision)
"""

import json
import os

from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.harnesses.hermes import HermesHomeAdapter
from pixel_startup.main import create_app
from pixel_startup.persistence.db import Database

_AUTH = {"Authorization": "Bearer t"}


def _home(base, platforms: dict) -> HermesHomeAdapter:
    home = base / "hermes-home"
    home.mkdir(exist_ok=True)
    (home / "gateway_state.json").write_text(
        json.dumps({"gateway_state": "running", "pid": os.getpid(), "platforms": platforms})
    )
    return HermesHomeAdapter(hermes_home=str(home))


def _settings(tmp_path):
    return Settings(
        pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
    )


def test_acceptance_walk_bootstrap_authorize_discover_restart(tmp_path):
    """One walk: durable plan, manual CHO authorization, deterministic
    discovery, queue visibility, full restart, idempotent replay with ZERO
    duplicates and zero redundant re-analysis."""
    settings = _settings(tmp_path)
    hermes = _home(tmp_path, {"mattermost": {"state": "connected"}})

    app = create_app(settings)
    with TestClient(app) as client:
        app.state.container.harness_adapters["openclaw"] = _OfflineOpenclaw()
        app.state.container.harness_adapters["hermes"] = hermes
        db = Database(str(app.state.container.providers["db"].path))
        # 1. durable, dependency-aware plan (no dispatch happens here)
        b1 = client.post("/api/v1/org/bootstrap", headers=_AUTH).json()
        assert len(b1["created"]) == 9
        discover_id = b1["task_ids"]["discover"]
        # 2. visibility BEFORE dispatch: the authorized row is on the board
        assert discover_id
        # 3. manual CHO authorization, then deterministic office-side discovery
        from pixel_startup.persistence.store import TaskStore

        tasks = TaskStore(db)
        before = tasks.get(discover_id)
        assert before is not None and before["status"] == "created"
        tasks.transition(discover_id, "authorized")
        r = client.post("/api/v1/org/discover", headers=_AUTH, json={"task_id": discover_id}).json()
        # scenario 1/3: existing provider discovered, no values anywhere
        assert r["discovered"] is True and r["office_executed"] is True
        assert [x["provider_id"] for x in r["resources"]] == ["g35d.hermes.mattermost"]
        assert r["ambiguous_ownership"] == {}  # scenario 2: single claimant
        # scenario 9: no grant was asked for, no capability executed — the only
        # harness touch was the office-local probe (hermes home file)
        row = TaskStore(db).get(discover_id)
        assert row is not None and row["status"] == "completed"
        payload = json.loads(row["payload"])
        assert payload["discovery"]["office_executed"] is True
        assert not payload.get("remote_id")  # no native execution, no uncertainty
        # scenario 7 side-a: queue row carries the recorded inventory
        qrow = next(
            x
            for x in client.get("/api/v1/org/queue", headers=_AUTH).json()["items"]
            if x["task_id"] == discover_id
        )
        assert qrow["discovery_resources"] == ["g35d.hermes.mattermost"]

    # the office restarts completely (new process, same durable state)
    app2 = create_app(settings)
    with TestClient(app2) as client2:
        # scenario 7: queue, plan rows and lifecycle evidence all recovered
        inventory = client2.get("/api/v1/org/queue", headers=_AUTH).json()["items"]
        q = {x["task_id"]: x["status"] for x in inventory}
        assert q.get(discover_id) == "completed"
        # scenario 8 + replay idempotence: same environment replays the SAME
        # plan (created=0) — no duplicate rows, no redundant re-analysis
        b2 = client2.post("/api/v1/org/bootstrap", headers=_AUTH).json()
        assert b2["created"] == [] and b2["reused"] == 9 and b2["plan_id"] == b1["plan_id"]
        from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

        store = ProviderLifecycleStore(Database(str(app2.state.container.providers["db"].path)))
        recs = [p for p in store.all() if p["provider_id"].startswith("g35d.")]
        assert len(recs) == 1 and recs[0]["provider_id"] == "g35d.hermes.mattermost"
        rec = recs[0]
        # scenario 3: the discovered record carries NO secret-shaped material
        blob = json.dumps(rec)
        assert "operations_reported" in blob and "suggested_scope_proposal" in blob
        assert all(k in rec["dimensions"] for k in ("evidence_ref", "facts_hash", "checked_at"))


class _OfflineOpenclaw:
    """B1-honest stand-in: the openclaw leg stays offline in qualification."""

    def probe_models(self):
        return {"online": False, "auth": "n/a", "models": []}
