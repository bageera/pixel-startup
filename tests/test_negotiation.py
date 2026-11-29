"""G34-B/C/D: catalog, negotiation, lifecycle, execution envelope."""

import os
from datetime import datetime, timedelta, timezone

import pytest

from pixel_startup.capabilities import catalog, negotiation
from pixel_startup.persistence.db import Database


@pytest.fixture()
def db(tmp_path):
    store = Database(str(tmp_path / "g34.sqlite3"))
    store.migrate()
    return store


@pytest.fixture()
def negotiator(db, monkeypatch):
    """Container-shaped negotiator with stub harness adapters + env isolation."""
    monkeypatch.delenv("OPENCLAW_GATEWAY_URL", raising=False)
    monkeypatch.delenv("OPENCLAW_GATEWAY_TOKEN", raising=False)
    monkeypatch.delenv("EMAIL_IMAP_HOST", raising=False)

    class OpenClawStub:
        def probe_models(self):
            return {
                "state": "running" if os.environ.get("OPENCLAW_GATEWAY_URL") else "offline",
                "error": None if os.environ.get("OPENCLAW_GATEWAY_URL") else "gateway unreachable",
            }

    class HermesStub:
        def probe(self):
            return {"online": True, "checked_at": "2026-11-28T00:00:00Z"}

    from pixel_startup.capabilities.negotiation import make_negotiator

    return make_negotiator(
        db,
        _AuditStub(),
        {"openclaw": OpenClawStub(), "hermes": HermesStub()},
    )


class _AuditStub:
    def append(self, event: dict) -> None:
        LAST_AUDIT.append(event)


LAST_AUDIT: list[dict] = []


# ---------------- G34-B catalog ----------------


def test_catalog_version_and_required_families():
    entries = catalog.PROVIDER_CATALOG
    assert catalog.CATALOG_VERSION == "1"
    for family in (
        "email.imap",
        "email.m365",
        "email.gmail",
        "inference.litellm",
        "comms.mattermost",
    ):
        assert family in entries, family
    for provider_id, row in entries.items():
        for field in (
            "type",
            "operation_categories",
            "required_config",
            "auth_methods",
            "credential_refs",
            "verification",
            "known_limitations",
        ):
            assert field in row, (provider_id, field)


def test_catalog_entries_do_not_qualify_adapters():
    # A catalog entry never establishes operational support.
    m365 = catalog.entry("email.m365")
    imap = catalog.entry("email.imap")
    vw = catalog.entry("secrets.vaultwarden")
    assert m365 is not None and imap is not None and vw is not None
    assert m365["office_supported"] is False
    assert imap["office_supported"] is True
    assert vw["office_supported"] is False  # BLOCKED B2


def test_catalog_missing_config_names_only():
    assert catalog.missing_config("email.imap", set()) == ["EMAIL_IMAP_HOST", "EMAIL_DOMAIN"]
    assert catalog.missing_config("email.imap", {"EMAIL_IMAP_HOST"}) == ["EMAIL_DOMAIN"]


# ---------------- G34-C negotiation ----------------


def _req(**kw):
    base = {
        "negotiation_id": "n.test.1",
        "required_capability": "email.check",
        "provider": "email.imap",
        "authorized_credential_refs": ["EMAIL_PASS_JON"],
        "available_config_refs": ["EMAIL_IMAP_HOST"],
    }
    base.update(kw)
    return base


def test_negotiate_happy_path_ready_for_verification(negotiator, monkeypatch):
    monkeypatch.setenv("EMAIL_IMAP_HOST", "pixel-mail")
    monkeypatch.setenv("EMAIL_DOMAIN", "pixelstartup.local")
    monkeypatch.setenv("EMAIL_PASS_JON", "changeme2026")
    result = negotiator(_req(), "owner.session")
    assert result["result"] == "ready_for_verification"
    assert result["note"].startswith("repeat-safe")


def test_negotiate_missing_credentials_state(negotiator, monkeypatch):
    monkeypatch.setenv("EMAIL_IMAP_HOST", "pixel-mail")
    monkeypatch.setenv("EMAIL_DOMAIN", "pixelstartup.local")
    result = negotiator(_req(available_config_refs=[]), "owner.session")
    assert result["result"] == "credential_reference_unavailable"


def test_negotiate_connectivity_blocked_when_gateway_absent(negotiator, monkeypatch):
    monkeypatch.setenv("EMAIL_IMAP_HOST", "h")
    monkeypatch.setenv("EMAIL_DOMAIN", "d")
    monkeypatch.setenv("EMAIL_PASS_JON", "p")
    # email.send routes to openclaw; gateway env absent -> probe offline.
    result = negotiator(_req(required_capability="email.send"), "owner.session")
    assert result["result"] == "connectivity_blocked"
    assert any("openclaw" in d for d in result["missing_requirements"])


def test_negotiate_unsupported_honest(negotiator, monkeypatch):
    monkeypatch.setenv("EMAIL_IMAP_HOST", "h")
    monkeypatch.setenv("EMAIL_DOMAIN", "d")
    monkeypatch.setenv("EMAIL_PASS_JON", "p")
    result = negotiator(
        _req(required_capability="email.send", provider="email.gmail"), "owner.session"
    )
    assert result["result"] == "connectivity_blocked"  # harness first: gateway off


def test_negotiate_unknown_provider_stays_unknown(negotiator):
    result = negotiator(_req(provider="email.protonmail"), "owner.session")
    assert result["result"] == "unknown"
    assert "unknown" in result["missing_requirements"][0]


def test_negotiate_repeat_safe_no_side_effects(negotiator, monkeypatch, db):
    monkeypatch.setenv("EMAIL_IMAP_HOST", "h")
    monkeypatch.setenv("EMAIL_DOMAIN", "d")
    monkeypatch.setenv("EMAIL_PASS_JON", "p")
    first = negotiator(_req(), "owner.session")
    second = negotiator(_req(), "owner.session")
    assert first["result"] == second["result"]
    rows = db.conn.execute(
        "SELECT COUNT(*) AS n FROM federation_negotiations WHERE negotiation_id='n.test.1'"
    ).fetchone()
    assert rows["n"] == 1  # upsert, not duplicate rows


def test_negotiate_persists_and_lifecycle_transitions(negotiator, db, monkeypatch):
    monkeypatch.setenv("EMAIL_IMAP_HOST", "h")
    monkeypatch.setenv("EMAIL_DOMAIN", "d")
    monkeypatch.setenv("EMAIL_PASS_JON", "p")
    result = negotiator(_req(), "owner.session")
    assert result["result"] == "ready_for_verification"
    store = negotiation.ProviderLifecycleStore(db)
    row = store.get("g34.email.imap")
    assert row is not None
    assert row["state"] == "configured_unverified"
    assert row["dimensions"]["configuration"] is True
    # 7 dimensions tracked independently (memo §6)
    assert set(row["dimensions"]) >= {
        "capability_support",
        "configuration",
        "credential_availability",
        "authorization",
        "presence",
        "checked_at",
    }


# ---------------- G34-D lifecycle ----------------


def test_lifecycle_transitions_legality_and_evidence_merge(db):
    store = negotiation.ProviderLifecycleStore(db)
    store.create("g34.demo", scope="company", dimensions={"configuration": False})
    assert store.transition("g34.demo", "configuration_required") == "configuration_required"
    store.transition(
        "g34.demo",
        "configured_unverified",
        dimensions={"configuration": True},
        verification={"method": "inbox-list", "at": "2026-11-28T00:00:00Z"},
    )
    assert store.transition("g34.demo", "verified") == "verified"
    row = store.get("g34.demo")
    assert row is not None
    assert row["verification"]["method"] == "inbox-list"  # evidence survives
    illegal = store.transition("g34.demo", "verified")  # same-state no-op is legal
    assert illegal == "verified"
    with pytest.raises(ValueError):
        store.transition("g34.demo", "owner_reported")  # verified -> owner is illegal


def test_lifecycle_survives_restart(db):
    store = negotiation.ProviderLifecycleStore(db)
    store.create("g34.restart", dimensions={"presence": True})
    store.transition("g34.restart", "configuration_required", verification={"method": "none"})
    # A fresh store instance over the SAME db = restart simulation.
    reborn = negotiation.ProviderLifecycleStore(db)
    row = reborn.get("g34.restart")
    assert row is not None
    assert row["state"] == "configuration_required"
    assert row["verification"] == {"method": "none"}


def test_lifecycle_derivation_seven_dimensions():
    d = lambda **kw: negotiation.derive_lifecycle({**kw})  # noqa: E731
    assert d() == "owner_reported"
    assert d(presence=True) == "owner_reported"
    assert d(presence=True, capability_support=True) == "configuration_required"
    assert d(presence=True, capability_support=True, configuration=True) == "configuration_required"
    assert (
        d(
            presence=True,
            capability_support=True,
            configuration=True,
            credential_availability=True,
        )
        == "authorization_required"
    )
    assert (
        d(
            presence=True,
            capability_support=True,
            configuration=True,
            credential_availability=True,
            authorization=True,
        )
        == "configured_unverified"
    )
    assert (
        d(
            presence=True,
            capability_support=True,
            configuration=True,
            credential_availability=True,
            authorization=True,
            verification_dispatched=True,
        )
        == "verification_pending"
    )
    assert (
        d(
            presence=True,
            capability_support=True,
            configuration=True,
            credential_availability=True,
            authorization=True,
            verification_freshness=True,
            health=True,
        )
        == "verified"
    )
    assert (
        d(presence=False, verification_freshness=True, health=True) == "unavailable"
    )  # presence dominates
    assert (
        d(presence=True, capability_support=True, health=False) == "configuration_required"
    )  # support precedes health


def test_negotiate_revocation_blocks():
    req = negotiation.requirement_manifest(_req())
    result = negotiation.negotiate(
        req,
        harnesses={
            "openclaw": {
                "current_availability": True,
                "supported_capabilities": [{"operation": "email.check"}],
            }
        },
        present_env={"EMAIL_IMAP_HOST", "EMAIL_DOMAIN", "EMAIL_PASS_JON"},
        approvals=lambda cap, scope: False,
    )
    assert result["result"] == "authorization_required"


# ---------------- G34-C contract 4: execution envelope ----------------


def test_requirement_manifest_rejects_value_like_refs():
    with pytest.raises(ValueError, match="ENV KEY NAMES"):
        negotiation.requirement_manifest({**_req(), "authorized_credential_refs": ["hunter2"]})


def test_envelope_validated_at_route(tmp_path):
    from fastapi.testclient import TestClient

    from pixel_startup import main as app_main
    from pixel_startup.config import Settings

    app = app_main.create_app(
        Settings(
            pixel_data_dir=str(tmp_path),
            dashboard_password="dash",
            pixel_api_token="tok",
        )
    )
    client = TestClient(app)
    past = (datetime.now(timezone.utc) - timedelta(days=1)).isoformat()
    r = client.post(
        "/api/v1/capabilities/execute",
        headers={"Authorization": "Bearer tok"},
        json={
            "capability": "synthetic.report",
            "request_key": "envk.1",
            "payload": {},
            "expiration": past,
        },
    )
    assert r.status_code == 400
    assert "expired" in r.json()["error"]["message"]


def test_envelope_bad_credential_ref_rejected(tmp_path):
    from fastapi.testclient import TestClient

    from pixel_startup import main as app_main
    from pixel_startup.config import Settings

    app = app_main.create_app(
        Settings(
            pixel_data_dir=str(tmp_path),
            dashboard_password="dash",
            pixel_api_token="tok",
        )
    )
    client = TestClient(app)
    r = client.post(
        "/api/v1/capabilities/execute",
        headers={"Authorization": "Bearer tok"},
        json={
            "capability": "synthetic.report",
            "request_key": "envk.2",
            "payload": {},
            "credential_refs": ["hunter2"],
        },
    )
    assert r.status_code == 400
    assert "ENV KEY NAMES" in r.json()["error"]["message"]
