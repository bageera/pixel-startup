"""G35-E3/E4: deterministic capability routing.

E3 route contract: one accountable owner from the standing policy, fallback
candidates listed but never used without a separate owner decision, and all
routing basis fields (identity/operation/scope/support/authorization/
credential readiness/freshness/availability/budgets/evidence) derived from
durable facts. E4: no model inference (structural determinism is the proof),
offline/incompatible candidates excluded, recorded-and-valid CHO decisions
reused instead of re-requested.
"""

import json
import os

from test_g35d4 import Database, _hermes_home  # Database re-used for fresh connections

DATA = "pixel_startup.sqlite3"


class OpenClawOnline:
    def probe_models(self):
        return {"state": "running", "auth": "ok", "models": ["m"], "config_revision": None}


class OpenClawOffline:
    def probe_models(self):
        return {"online": False, "auth": "n/a", "models": []}


def _req(capability="messaging.post", provider="", scope="company", nid="negot.e-route"):
    return {
        "negotiation_id": nid,
        "required_capability": capability,
        "provider": provider,
        "scope": scope,
        "authorized_credential_refs": [],
    }


def _db(tmp_path):
    path = os.path.join(str(tmp_path / "data"), DATA)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    db = Database(path)
    db.migrate()
    return db


def _route(
    tmp_path, platforms=None, records=None, decision_ref=None, requirement=None, openclaw=None
):
    from pixel_startup.capabilities.negotiation import route_projection

    hermes = _hermes_home(tmp_path, platforms or {})
    return route_projection(
        requirement or _req(),
        harness_adapters={"openclaw": openclaw or OpenClawOffline(), "hermes": hermes},
        present_env=set(),
        decision_ref=decision_ref or (lambda c, s: None),
        resource_records=records or [],
    )


def test_owner_policy_wins_and_candidates_stay_candidates(tmp_path, monkeypatch):
    """openclaw is the policy owner for messaging.post; a second harness
    advertising the same op appears ONLY as a fallback candidate. One task,
    one accountable owner - even when the owner is offline (honest B1)."""
    monkeypatch.setattr(
        "pixel_startup.capabilities.negotiation.hermes_manifest",
        lambda adapter: {
            "harness": "hermes",
            "current_availability": True,
            "supported_capabilities": [
                {"operation": "gateway.health"},
                {"operation": "messaging.post"},
            ],
        },
    )
    r = _route(tmp_path)
    assert r["owner"] == "openclaw"
    assert r["candidates"] == ["hermes"]  # listed, not selected
    assert r["result"] == "connectivity_blocked"  # offline owner stays honest
    assert r["basis"]["availability"] is False


def test_route_basis_and_cho_decision_request_then_reuse(tmp_path):
    """Online owner (real manifest advertises task.execute), no grant ->
    authorization_required with an actionable CHO decision; the CHO grants
    once; the SAME projection reuses the decision (never re-asks while the
    decision remains valid)."""
    from pixel_startup.capabilities.executor import (
        capability_decision_ref,
        grant_capability_approval,
    )

    r = _route(tmp_path, openclaw=OpenClawOnline(), requirement=_req("task.execute", nid="negot.r"))
    assert r["result"] == "authorization_required", r
    assert r["cho_decision_required"] == {
        "reason": "no approved grant for this scope",
        "decision": "grant task.execute for company",
    }
    assert r["basis"]["authorization"]["authorized"] is False
    assert r["basis"]["resource_budgets"] is None  # no budget policy exists yet
    assert r["basis"]["capability_support"]["manifest"] is True

    grant_capability_approval(_db(tmp_path), "task.execute", "company", "owner")
    ref = capability_decision_ref(_db(tmp_path), "task.execute", "company")
    r2 = _route(
        tmp_path,
        openclaw=OpenClawOnline(),
        requirement=_req("task.execute", nid="negot.r"),
        decision_ref=lambda c, s: capability_decision_ref(_db(tmp_path), c, s),
    )
    assert r2["result"] == "ready_for_verification", r2
    assert r2["basis"]["authorization"] == {
        "authorized": True,
        "decision_ref": ref,
        "decision_reused": True,
    }
    assert r2["cho_decision_required"] is None  # recorded decision, not re-asked


def test_unauthorized_and_incompatible_candidates_excluded(tmp_path):
    """An offline harness never becomes a candidate; an operation nobody owns
    routes to no owner and exposes the decision gap instead of inventing one."""
    r = _route(tmp_path)
    assert r["candidates"] == []
    unknown = _route(tmp_path, requirement=_req("teleport.matter", nid="negot.n2"))
    assert unknown["owner"] is None
    assert unknown["result"] == "authorization_required"  # no owner policy exists yet
    assert unknown["cho_decision_required"]["decision"] == "grant teleport.matter for company"


def test_repeat_safe_and_zero_inference(tmp_path, monkeypatch):
    """Same facts -> byte-identical projection (determinism is the structural
    zero-inference proof; no model client exists on this path)."""
    monkeypatch.setattr(
        "pixel_startup.capabilities.negotiation.hermes_manifest",
        lambda adapter: {"harness": "hermes", "current_availability": True},
    )
    r1 = _route(tmp_path)
    r2 = _route(tmp_path)
    assert json.dumps(r1, sort_keys=True) == json.dumps(r2, sort_keys=True)
