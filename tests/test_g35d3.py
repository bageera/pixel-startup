"""G35-D3: credential boundary pins on the manifest/negotiation surfaces.

§3 contract, the two hard rules: (1) the office can learn a credential is
configured without reading it — awareness never persists values; (2) a
credential's existence never auto-authorizes a purpose — technical capability
and organizational permission stay separate.
"""

import json

from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.main import create_app
from pixel_startup.persistence.db import Database

# value-shaped: far past the 24-char label cap a change indicator may have
_VALUE_SHAPED = "sk-ant-api03-SK7fQwX9k2j5m8Nq1P3r5T7v9xZb4Cd6Ef8Gh2Jk4Lm"


class HarnessStub:
    """openclaw stub: online, resource-flavored probes, configurable revision."""

    def __init__(self, probe_box: dict) -> None:
        self.box = probe_box

    def probe_models(self):
        out = {"state": "running"}
        if self.box.get("revision"):
            out["config_revision"] = self.box["revision"]
        return out


def _stack(tmp_path):
    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    return app, {"Authorization": "Bearer t"}


def _db(app):
    # fresh connection: once TestClient served requests the container db
    # belongs to the portal thread (WAL allows a second reader)
    return Database(str(app.state.container.providers["db"].path))


def test_value_shaped_reported_revision_never_reaches_evidence(tmp_path):
    """A naive/hostile harness pasting a credential VALUE as its change
    indicator must not see that value persisted office-side: the label cap
    refuses it, evidence keeps the KEY-PRESENCE-derived revision instead."""
    from pixel_startup.capabilities.negotiation import (
        ProviderLifecycleStore,
        legal_path,
    )

    app, auth = _stack(tmp_path)
    stub = HarnessStub({"revision": _VALUE_SHAPED})
    with TestClient(app) as client:
        app.state.container.harness_adapters["openclaw"] = stub
        db = _db(app)
        store = ProviderLifecycleStore(db)
        # previously verified under label gen-1, exactly the D0 C-H3 setup
        store.create("g34.task.execute", scope="company")
        for step in legal_path("owner_reported", "verified"):
            store.transition(
                "g34.task.execute",
                step,
                dimensions=(
                    {"verification_freshness": True, "checked_at": "2026-11-01T00:00:00Z"}
                    if step == "verified"
                    else None
                ),
                verification=(
                    {"config_revision": "gen-1", "verified_at": "2026-11-01T00:00:00Z"}
                    if step == "verified"
                    else None
                ),
            )
        r = client.post(
            "/api/v1/federation/negotiate",
            headers=auth,
            json={"required_capability": "task.execute", "scope": "company"},
        ).json()
        # the persistence path runs for ANY 9-state result (D0 semantics);
        # no grant is seeded here, so the result itself is authorization_required
        assert r["result"] == "authorization_required", r
        prov = store.get("g34.task.execute")
        assert prov is not None
        blob = json.dumps(prov)
        assert _VALUE_SHAPED not in blob
        ver = prov["verification"]
        rev = ver["config_revision"]
        assert len(rev) == 10 and all(c in "0123456789abcdef" for c in rev)
        assert [e["from"] for e in ver["stale_events"]] == ["gen-1"]


def test_short_labels_still_accepted_as_reported_revisions():
    """Regression pin: friendly labels (gen-2, hex digests) stay accepted so
    the D0 staleness flow keeps working; only value-shaped blobs are refused."""
    from pixel_startup.capabilities.negotiation import _nonsecret_revision

    assert _nonsecret_revision("gen-2") == "gen-2"
    assert _nonsecret_revision("a" * 10) == "a" * 10
    assert _nonsecret_revision(_VALUE_SHAPED) is None
    assert _nonsecret_revision("with spaces") is None
    assert _nonsecret_revision(17) is None  # non-strings never accepted


def test_resource_awareness_never_auto_authorizes(tmp_path):
    """Harness reports a configured resource claim; with no approved grant the
    result stays authorization_required, and the SAME capability flips to
    ready_for_verification through an explicit CHO grant - capability and
    authorization are independent facts."""
    from pixel_startup.capabilities.executor import grant_capability_approval

    app, auth = _stack(tmp_path)
    stub = HarnessStub({"revision": "gen-2"})
    with TestClient(app) as client:
        app.state.container.harness_adapters["openclaw"] = stub
        first = client.post(
            "/api/v1/federation/negotiate",
            headers=auth,
            json={"required_capability": "task.execute", "scope": "company"},
        ).json()
        assert first["result"] == "authorization_required", first
        grant_capability_approval(_db(app), "task.execute", "company", "owner")
        second = client.post(
            "/api/v1/federation/negotiate",
            headers=auth,
            json={"required_capability": "task.execute", "scope": "company"},
        ).json()
    assert second["result"] == "ready_for_verification", second
