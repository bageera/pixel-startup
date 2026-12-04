"""G35-D2: harness-reported resource facets on the existing manifests.

Each resource entry is the harness's own claim (owner's §4 contract): the
office learns a service is configured, never that a credential value exists.
OpenClaw's documented HTTP surface lists models only, so its facet honestly
reports nothing rather than inventing an inventory.
"""

import json
import os

from fastapi.testclient import TestClient

from pixel_startup.config import Settings
from pixel_startup.harnesses.hermes import HermesHomeAdapter
from pixel_startup.harnesses.openclaw import OpenClawGatewayAdapter
from pixel_startup.main import create_app

_ENTRY_KEYS = {
    "provider",
    "configuration",
    "credential_status",
    "verification",
    "operations",
    "suggested_scope",
    "instance",  # E2: harness-claimed identity discriminator (may be None)
    "capabilities",  # E5: per-capability maturity claims (may be empty)
    "mailboxes",  # F4: harness-reported mailbox labels (may be empty)
    "teams",  # F6: harness-reported team labels (may be empty)
    "credential_authority",  # G37-E2: authority label (may be None = unclaimed)
    "office_authorization",
}


def _home(tmp_path, gateway_state: str, platforms: dict) -> HermesHomeAdapter:
    home = tmp_path / "hermes-home"
    home.mkdir()
    (home / "gateway_state.json").write_text(
        json.dumps({"gateway_state": gateway_state, "pid": os.getpid(), "platforms": platforms})
    )
    return HermesHomeAdapter(hermes_home=str(home))


def _entry(name: str) -> dict:
    return {
        "provider": name,
        "configuration": "present",
        "credential_status": "unknown",
        "verification": "unverified",
        "operations": [],
        "suggested_scope": "unclassified",
        "instance": None,  # E2: no instance claimed by fixtures
        "capabilities": {},  # E5: no capability states claimed by fixtures
        "mailboxes": [],  # F4: no mailbox labels claimed by fixtures
        "teams": [],  # F6: no team labels claimed by fixtures
        "credential_authority": None,  # G37-E2: no authority claimed by fixtures
        "office_authorization": "required",
    }


def test_connected_platforms_surface_as_resource_claims(tmp_path):
    """Connected platforms are the harness's claim of configured services;
    disconnected ones and credential-key-shaped names are never surfaced."""
    adapter = _home(
        tmp_path,
        "running",
        {
            "mattermost": {"state": "connected"},
            "home_assistant": {"state": "connected"},
            "retired_service": {"state": "disconnected"},
            "DROPBOX_TOKEN": {"state": "connected"},  # not a service name
            "bad name!": {"state": "connected"},
        },
    )
    m = HermesHomeAdapter.probe(adapter)
    manifest_adapter = type("A", (), {"probe": staticmethod(lambda: m)})()
    from pixel_startup.capabilities.negotiation import hermes_manifest

    manifest = hermes_manifest(manifest_adapter)
    assert manifest["discovery_status"] == "complete"
    assert manifest["resources"] == [_entry("mattermost"), _entry("home_assistant")]
    assert all(set(e) == _ENTRY_KEYS for e in manifest["resources"])
    # boundary: a credential-key-shaped platform name cannot leak through
    assert "DROPBOX_TOKEN" not in json.dumps(manifest)


def test_offline_gateway_reports_unavailable_not_empty_census(tmp_path):
    """Unreadable gateway state = discovery unavailable; never a fabricated
    'complete with zero resources' inventory."""
    from pixel_startup.capabilities.negotiation import hermes_manifest

    adapter = _home(tmp_path, "stopped", {"mattermost": {"state": "connected"}})
    m = HermesHomeAdapter.probe(adapter)
    manifest_adapter = type("A", (), {"probe": staticmethod(lambda: m)})()
    manifest = hermes_manifest(manifest_adapter)
    assert manifest["discovery_status"] == "unavailable"
    assert manifest["resources"] == []


def test_openclaw_reports_no_resource_inventory():
    """The gateway's documented surface lists models only; integrations live
    on the WS/binary side the adapter does not claim - unknown stays unknown."""
    from pixel_startup.capabilities.negotiation import openclaw_manifest

    class OfflineStub:
        def probe_models(self):
            return {"online": True, "auth": "ok", "models": ["m"]}

    manifest = openclaw_manifest(OfflineStub())
    assert manifest["discovery_status"] == "not_reported"
    assert manifest["resources"] == []
    assert OpenClawGatewayAdapter.provider_id == "openclaw_gateway"  # imports stay honest


def test_harness_manifests_route_serves_resource_facets(tmp_path):
    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    auth = {"Authorization": "Bearer t"}
    with TestClient(app) as client:
        container = app.state.container
        container.harness_adapters["hermes"] = _home(
            tmp_path, "running", {"mattermost": {"state": "connected"}}
        )
        manifest = next(
            m
            for m in client.get("/api/v1/federation/harness-manifests", headers=auth).json()[
                "manifests"
            ]
            if m["harness"] == "hermes"
        )
    assert manifest["discovery_status"] == "complete"
    assert [e["provider"] for e in manifest["resources"]] == ["mattermost"]
    assert manifest["resources"][0]["office_authorization"] == "required"
