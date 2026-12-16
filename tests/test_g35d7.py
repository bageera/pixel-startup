"""G35-D7: operations/context awareness — the office learns WHAT a resource
can do (harness-reported operation claims) and WHERE its context lives
(evidence_ref), without executing anything: listing an operation never
authorizes it, and discovery reads the gateway state file only — it never
calls the harness to collect content."""

import json

from test_g35d4 import _db, _discover_row, _hermes_home, _stack, enter


class CountingHermes:
    """probe() serves the census; any harness EXECUTION attempt fails loudly."""

    def __init__(self, platforms: dict) -> None:
        self.platforms = platforms
        self.invocations: list[str] = []

    def probe(self):
        return {
            "online": True,
            "gateway": {"state": "running", "pid": None, "active_agents": 0},
            "platforms": [n for n, v in self.platforms.items() if v.get("state") == "connected"],
            "platform_operations": {
                n: (v.get("operations") or [])
                for n, v in self.platforms.items()
                if v.get("state") == "connected"
            },
            "sessions": [],
            "profiles": ["default"],
        }

    def invoke(self, operation, payload=None):
        self.invocations.append(operation)
        raise AssertionError(f"discovery must not execute harness operation '{operation}'")


_AUTH = {"Authorization": "Bearer t"}


def test_reported_operations_surface_as_awareness(tmp_path):
    """The harness's per-resource operation claims ride the manifest and land
    in the discovered record — awareness only, nothing executed."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore
    from pixel_startup.persistence.store import AuditStore

    app, client, auth = _stack(tmp_path, None)
    hermes = CountingHermes(
        {
            "mattermost": {
                "state": "connected",
                "operations": ["send_message", "read_channels", "read_history"],
            }
        }
    )
    with client:
        enter(app, hermes)
        db = _db(client)
        audit = AuditStore(db)
        from pixel_startup.capabilities.reconcile import discover_resources

        tasks = _discover_row(db)
        row = tasks.get("bootstrap-02-discover-x")
        assert row is not None and row["status"] == "created"
        # manual CHO authorization precedes any execution
        tasks.transition("bootstrap-02-discover-x", "authorized")
        r = discover_resources(db, app.state.container.harness_adapters, audit, row["task_id"])
        entry = r["resources"][0]
        assert entry["provider_id"] == "g35d.hermes.mattermost"
        rec = ProviderLifecycleStore(db).get("g35d.hermes.mattermost")
        assert rec is not None
        assert rec["dimensions"]["operations_reported"] == [
            "read_channels",
            "read_history",
            "send_message",
        ]
        assert rec["dimensions"]["evidence_ref"].startswith("task:")
        assert hermes.invocations == []  # awareness, not execution


def test_discovery_never_executes_reported_operations(tmp_path):
    """Structural boundary: discovery touches ONLY the probe — invoke() is
    unreachable through the discover flow even when operations are claimed."""
    from pixel_startup.persistence.store import AuditStore

    app, client, auth = _stack(tmp_path, None)
    hermes = CountingHermes(
        {"mattermost": {"state": "connected", "operations": ["read_history", "send_message"]}}
    )
    with client:
        enter(app, hermes)
        db = _db(client)
        from pixel_startup.capabilities.reconcile import discover_resources

        _discover_row(db).transition("bootstrap-02-discover-x", "authorized")
        r = discover_resources(db, {"hermes": hermes}, AuditStore(db), "bootstrap-02-discover-x")
        assert [x["resource"] for x in r["resources"]] == ["mattermost"]
        assert hermes.invocations == []


def test_invalid_operation_claims_are_dropped(tmp_path):
    """Only lowercase dotted operation names are claims; anything else (keys,
    'op=value' strings, junk, unknown types) contributes nothing — values
    values cannot smuggle through the operations channel either."""
    from pixel_startup.capabilities.negotiation import hermes_manifest as hm

    hermes = _hermes_home(
        tmp_path,
        {
            "mattermost": {
                "state": "connected",
                "operations": ["read_channels", "DROPBOX_TOKEN", "SEND=ALL", 42, "read history"],
            }
        },
    )
    m = hermes.probe()
    adapter = type("A", (), {"probe": staticmethod(lambda: m)})()

    manifest = hm(adapter)
    entry = manifest["resources"][0]
    assert entry["operations"] == ["read_channels"]
    blob = json.dumps(manifest)
    for junk in ("DROPBOX_TOKEN", "SEND=ALL", "read history"):
        assert junk not in blob
