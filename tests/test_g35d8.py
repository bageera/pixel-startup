"""G35-D8: scope proposals — a harness may SUGGEST a scope; only the CHO
applies one. Suggestions ride the discovery channel as proposal fields, the
organizational scope of every discovered record stays company, and household
suggestions additionally require the carried household decision (G34-F).
Unclassified/unknown/junk never leaks anywhere."""

import json

from test_g35d4 import _db, _discover_row, _hermes_home, _stack, enter

_AUTH = {"Authorization": "Bearer t"}


def test_scope_suggestion_stays_a_proposal_never_applies(tmp_path):
    """A household suggestion from the harness lands as a proposal field for
    the CHO (visible on /api/v1/providers) while the record's organizational
    scope stays company - re-discovery cannot move it either."""
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    app, client, auth = _stack(tmp_path, None)
    hermes = _hermes_home(
        tmp_path,
        {"home_assistant": {"state": "connected", "suggested_scope": "household"}},
    )
    with client:
        enter(app, hermes)
        db = _db(client)
        from pixel_startup.capabilities.reconcile import discover_resources

        tasks = _discover_row(db)
        tasks.transition("bootstrap-02-discover-x", "authorized")
        from pixel_startup.persistence.store import AuditStore

        r = discover_resources(
            db, app.state.container.harness_adapters, AuditStore(db), "bootstrap-02-discover-x"
        )
        assert r["resources"][0]["state"] == "discovered"
        store = ProviderLifecycleStore(db)
        rec = store.get("g35d.hermes.home_assistant")
        assert rec is not None
        dims = rec["dimensions"]
        assert dims["suggested_scope_proposal"] == "household"  # visible for CHO
        assert rec["scope"] == "company"  # never self-applied
        # CHO-visible surface: the existing providers view shows the proposal
        view = client.get("/api/v1/providers", headers=_AUTH).json()["providers"]
        row = next(p for p in view if p["provider_id"] == "g35d.hermes.home_assistant")
        assert row["dimensions"]["suggested_scope_proposal"] == "household"
        assert row["scope"] == "company"
        # a re-discovery (changed fact set: proposal withdrawn) merges the new
        # proposal value but STILL never moves the organizational scope
        second = _hermes_home(tmp_path, {"home_assistant": {"state": "connected"}})
        app.state.container.harness_adapters["hermes"] = second
        tasks.create(
            {
                "task_id": "bootstrap-02x-discover-2",
                "kind": "g35.bootstrap",
                "objective": "discover",
                "operational_scope": "company",
                "requested_by": "owner",
                "status": "authorized",
                "correlation_id": "bootstrap",
                "payload": {"step": 2, "bootstrap_plan": "bootstrap"},
            }
        )
        discover_resources(
            db, app.state.container.harness_adapters, AuditStore(db), "bootstrap-02x-discover-2"
        )
        rec2 = store.get("g35d.hermes.home_assistant")
        assert rec2 is not None
        assert rec2["dimensions"]["suggested_scope_proposal"] == "unclassified"
        assert rec2["scope"] == "company"


def test_junk_scope_suggestions_never_surface(tmp_path):
    """The suggestions channel accepts exactly {company, household,
    unclassified}; anything else (junk, values, casing games) drops and the
    proposal defaults to unclassified - nothing leaks."""
    from pixel_startup.capabilities.negotiation import hermes_manifest, resources_facet

    hermes = _hermes_home(
        tmp_path,
        {
            "mattermost": {
                "state": "connected",
                "suggested_scope": "Household=TRUE",
            },
            "home_assistant": {"state": "connected", "suggested_scope": "household"},
            "paperless": {"state": "connected"},
        },
    )
    m = hermes.probe()
    adapter = type("A", (), {"probe": staticmethod(lambda: m)})()
    manifest_hm = hermes_manifest(adapter)
    scopes = {e["provider"]: e["suggested_scope"] for e in manifest_hm["resources"]}
    assert scopes == {
        "mattermost": "unclassified",  # junk dropped
        "home_assistant": "household",
        "paperless": "unclassified",  # absent -> default
    }
    assert "Household=TRUE" not in json.dumps(manifest_hm)
    # facet keeps its contract shape (unclassified fallback) without a probe
    facet = resources_facet(["x"], None, None)
    assert facet[0]["suggested_scope"] == "unclassified"
