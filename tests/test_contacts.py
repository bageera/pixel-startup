"""G36 CRM future-proofing: contact substrate (planned sources, dedupe/merge,
native routes, chief-context CRM note). No connectors ship — ingest runs only
against OUR database; external reads stay harness-deferred."""

from contextlib import contextmanager
from typing import Any

import pytest
from fastapi.testclient import TestClient

from pixel_startup.capabilities.contacts import PLANNED_SOURCES, ContactStore
from pixel_startup.config import Settings
from pixel_startup.main import create_app
from pixel_startup.persistence.db import Database


@pytest.fixture()
def db(tmp_path):
    d = Database(tmp_path / "pix.db")
    d.migrate()
    return d


@contextmanager
def _client(tmp_path):
    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"),
            pixel_api_token="tok-test",
            pixel_session_secret="sectest",
        )
    )
    with TestClient(app) as client:
        yield client, {"Authorization": "Bearer tok-test"}


def test_ingest_dedupes_by_primary_email_across_sources(db):
    store = ContactStore(db)
    first = store.ingest(
        "mail",
        {
            "display_name": "Vivian Ortiz",
            "emails": ["billing@brightlane-supplies.com"],
            "org": "Brightlane Supplies",
            "source_uid": "msg-1",
        },
    )
    assert first["merged"] is False
    second = store.ingest(
        "nextcloud",
        {
            "display_name": "Vivian Ortiz",
            "emails": ["Billing@Brightlane-Supplies.com"],  # case-folded identity
            "org": "Brightlane Supplies",
            "source_uid": "card-7",
        },
    )
    assert second["merged"] is True
    assert second["contact_id"] == first["contact_id"]
    rows = store.search("vivian")
    assert len(rows) == 1
    assert sorted(rows[0]["source_refs"]) == ["mail:msg-1", "nextcloud:card-7"]


def test_ingest_rejects_unregistered_source(db):
    with pytest.raises(ValueError, match="unknown contact source"):
        ContactStore(db).ingest("gmail", {"emails": ["x@y.z"]})


def test_snapshot_honest_pending_sources(db):
    snap = ContactStore(db).snapshot()
    assert snap["total"] == 0
    assert snap["pending_sources"] == list(PLANNED_SOURCES)
    assert "no contact source is connected yet" in snap["note"]


def test_search_scope_and_source_filters(db):
    store = ContactStore(db)
    store.ingest(
        "caldav",
        {"display_name": "Family Dentist", "emails": ["front@dentist.example"]},
    )
    # household scope is a separate identity space
    store.ingest(
        "mail",
        {"display_name": "House Neighbor", "emails": ["n@home.example"]},
        scope="household",
    )
    assert store.search("house neighbor", scope="household")
    assert not store.search("house neighbor", scope="company")
    assert store.search("dentist", source="caldav", scope="company")


def test_native_routes_search_ingest_snapshot(tmp_path):
    with _client(tmp_path) as (client, auth):
        snap = client.get("/api/v1/contacts/snapshot").json()
        assert snap["total"] == 0
        assert sorted(snap["pending_sources"]) == sorted(PLANNED_SOURCES)

        r = client.post(
            "/api/v1/contacts/ingest",
            json={
                "source": "odoo",
                "record": {
                    "display_name": "Brightlane",
                    "emails": ["ops@brightlane.com"],
                    "source_uid": "42",
                    "external_id": "res.partner/42",
                },
            },
            headers=auth,
        )
        assert r.status_code == 200
        assert r.json()["merged"] is False

        unauth = client.post(
            "/api/v1/contacts/ingest",
            json={"source": "odoo", "record": {"display_name": "X", "emails": ["x@x.z"]}},
        )
        assert unauth.status_code == 401

        bad = client.post(
            "/api/v1/contacts/ingest",
            json={"source": "gmail", "record": {"display_name": "X", "emails": ["x@x.z"]}},
            headers=auth,
        )
        assert bad.status_code == 422
        assert "unknown contact source" in bad.json()["error"]

        search = client.get("/api/v1/contacts/search", params={"q": "brightlane"}).json()
        assert len(search["results"]) == 1
        cid = search["results"][0]["contact_id"]
        detail = client.get(f"/api/v1/contacts/{cid}").json()
        assert detail["external_id"] == "res.partner/42"
        assert detail["emails"] == ["ops@brightlane.com"]

        snap2 = client.get("/api/v1/contacts/snapshot").json()
        assert snap2["by_source"]["odoo"] == 1
        assert "caldav" in snap2["pending_sources"]


def test_legacy_contact_proxies_stay_deferred(tmp_path):
    """The owner directive stays in force: the node-era surfaces never wake up."""
    with _client(tmp_path) as (client, _):
        assert client.get("/api/contacts/search", params={"q": "x"}).status_code == 403
        assert client.get("/api/contacts/whatever").status_code == 503


def test_chief_context_carries_crm_note(tmp_path):
    """The advisory loop reads the coverage note, never the external services."""
    import pixel_startup.api.ai_compat as compat
    from pixel_startup.persistence.db import Database as _DB

    class Container:
        providers: dict[str, Any] = {"db": _DB(tmp_path / "ctx.db")}

    class State:
        container = Container()

    class App:
        state = State()

    request: Any = type("R", (), {"app": App()})()
    note = compat._crm_note(request)
    assert "CRM/CONTACTS" in note
    for source in ("mail", "nextcloud", "odoo", "paperless", "caldav"):
        assert source in note
    assert "harness designation" in note
