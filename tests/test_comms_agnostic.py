"""v1.8.2 provider-agnostic comms: the selectable channel set derives from the
comms.* catalog entries (no hardwired tuple anywhere), and the mattermost
adapter carries the team reference the harness-built workflows live in."""

from typing import Any

from fastapi.testclient import TestClient

from pixel_startup.api.ai_compat import _COMMS_CHANNELS, _channels_note
from pixel_startup.capabilities.catalog import comms_channels
from pixel_startup.config import Settings
from pixel_startup.main import create_app


class ReqStub:
    def __init__(self, app):
        self.app = app


def _app(**kw):
    params: dict[str, Any] = dict(
        pixel_data_dir="tests/_tmp_agnostic",
        pixel_api_token="tok-test",
        pixel_session_secret="sectest",
        dashboard_password="x",
    )
    params.update(kw)
    return create_app(Settings(**params))


def test_channels_derive_from_catalog():
    # catalog today: comms.mattermost + comms.email — no hardwired tuple needed
    assert sorted(comms_channels()) == ["email", "mattermost"]
    assert sorted(_COMMS_CHANNELS) == ["email", "mattermost"]


def test_channels_set_persists_and_note_reports_team(tmp_path):
    app = _app(
        pixel_data_dir=str(tmp_path / "data"),
        mattermost_url="http://mm.example",
        mattermost_token="tok-mm",
        mattermost_team="pixel",
        mattermost_channels="town-ops,mail-runner",
    )
    with TestClient(app) as client:
        auth = {"Authorization": "Bearer tok-test"}
        r = client.post(
            "/api/v1/chief/channels",
            json={"allowed": ["mattermost", "email", "bogus"]},
            headers=auth,
        )
        assert r.status_code == 200
        assert r.json()["allowed"] == ["email", "mattermost"]  # unknowns ignored

        note = _channels_note(ReqStub(app))
        assert "on team pixel" in note
        assert "town-ops, mail-runner" in note

        # unconfigured deployment: honest team-not-designated line, no crash
        app2 = _app(pixel_data_dir=str(tmp_path / "data2"))
        req2: Any = ReqStub(app2)
        with TestClient(app2) as client2:
            r2 = client2.post(
                "/api/v1/chief/channels",
                json={"allowed": ["mattermost"]},
                headers=auth,
            )
            assert r2.status_code == 200
        note2 = _channels_note(req2)
        assert "team not designated" in note2
