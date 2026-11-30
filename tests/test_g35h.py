"""G35-H: previous-analysis reuse and incremental intelligence qualification.

Covers H0 (revision discrimination incl. content changes under an unchanged
facts_hash), H1 (stable analysis identity), H2 (reuse with authorization
revalidation), H3 (targeted invalidation only), H4 (reports from existing
findings, zero re-analysis, deterministic time urgency), H5 (bounded residual
packages, model_authorized False), and restart durability."""

import os

OPENPROJ = "g35d.hermes.openproject"
MAIL = "g35d.hermes.email_server"
MM = "g35d.hermes.mattermost"
POLICY = "budget.v0"


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _records(db, hashes=None):
    from pixel_startup.capabilities.negotiation import ProviderLifecycleStore

    store = ProviderLifecycleStore(db)
    for provider, version in (
        hashes
        or {
            OPENPROJ: "cfgAAA",
            MAIL: "cfgBBB",
            MM: "cfgCCC",
        }
    ).items():
        store.create(provider, dimensions={"facts_hash": version})


def test_identical_evidence_reused_zero_analysis_and_identity_is_stable(tmp_path):
    from pixel_startup.capabilities.analysis import analysis_id, record_finding

    db = _db(tmp_path)
    _records(db)
    sources = [OPENPROJ, "wp:123@rev7"]  # caller-declared CONTENT revisions
    a = record_finding(
        db, "project assessment", "company", sources, "assessment", {"verdict": "on-track"}, POLICY
    )
    b = record_finding(
        db, "project assessment", "company", sources, "assessment", {"verdict": "on-track"}, POLICY
    )
    assert b["reused"] is True and b["finding_id"] == a["finding_id"]  # zero new analysis
    # one content revision bump under an UNCHANGED provider config -> new identity
    bump = record_finding(
        db,
        "project assessment",
        "company",
        [OPENPROJ, "wp:123@rev8"],
        "assessment",
        {"verdict": "n/a"},
        POLICY,
    )
    assert bump["finding_id"] != a["finding_id"]
    # a provider CONFIGURATION change (facts_hash) also produces a new identity
    db.conn.execute(
        "UPDATE provider_records SET dimensions = json_set(dimensions, '$.facts_hash', ?)"
        " WHERE provider_id = ?",
        ("cfgAAB", OPENPROJ),
    )
    db.conn.commit()
    assert analysis_id(db, "project assessment", "company", sources, POLICY) != a["finding_id"]


def test_invalidation_is_targeted_only_affected_findings(tmp_path):
    from pixel_startup.capabilities.analysis import invalidate, record_finding, reuse_findings

    db = _db(tmp_path)
    _records(db)
    assert record_finding(
        db,
        "OpenProject commitment review",
        "company",
        [OPENPROJ, "wp:123@rev7"],
        "review",
        {"open_wps": 3},
        POLICY,
    )
    f_mail = record_finding(
        db, "inbox assessment", "company", [MAIL], "classification", {"count": 4}, POLICY
    )
    f_thread = record_finding(
        db,
        "mattermost decision review",
        "company",
        [MM, "thread:55@rev1"],
        "review",
        {"decision": "ship friday"},
        POLICY,
    )
    # a work-package content change (config unchanged) invalidates the project
    # finding only; mail and thread findings stand
    mark = invalidate(db, OPENPROJ)
    assert mark == 1
    reuse = {r["finding_id"]: r for r in reuse_findings(db, [MAIL])}
    assert reuse[f_mail["finding_id"]]["reusable"] is True
    # an EDITED Mattermost message (thread:55 rev1 -> rev2) moves ONLY the
    # thread-dependent analysis identity; the mail finding is untouched
    from pixel_startup.capabilities.analysis import analysis_id

    a1 = analysis_id(db, "mattermost decision review", "company", [MM, "thread:55@rev1"], POLICY)
    a2 = analysis_id(db, "mattermost decision review", "company", [MM, "thread:55@rev2"], POLICY)
    assert a1 != a2 and f_thread["finding_id"] == a1


def test_revocation_blocks_reuse_and_restart_preserves_findings(tmp_path):
    from pixel_startup.capabilities.analysis import record_finding, reuse_findings

    db = _db(tmp_path)
    _records(db)
    f = record_finding(
        db, "finance scan", "company", [MAIL], "summary", {"total_cents": 420000}, POLICY
    )
    granted = {"ok": True}
    state = reuse_findings(db, [MAIL], authorization_ref=lambda fid: granted["ok"])
    assert state[0]["reusable"] is True
    granted["ok"] = False  # the CHO revoked the standing grant
    state = reuse_findings(db, [MAIL], authorization_ref=lambda fid: granted["ok"])
    assert state[0]["reusable"] is False and state[0]["stale"] is True
    # restart: findings persist and stay reusable on the same data dir
    db2 = _db(tmp_path)
    granted["ok"] = True
    state = reuse_findings(db2, [MAIL], authorization_ref=lambda fid: granted["ok"])
    assert any(x["finding_id"] == f["finding_id"] and x["reusable"] for x in state)


def test_report_generated_from_findings_without_repeating_analysis(tmp_path):
    from pixel_startup.capabilities.analysis import daily_report, record_finding

    db = _db(tmp_path)
    _records(db)
    record_finding(
        db,
        "finance obligations",
        "company",
        [MAIL],
        "obligation",
        {"amount_cents": 5000, "due_date": "2026-11-30", "counterparty": "acme"},
        POLICY,
    )
    record_finding(
        db, "inbox assessment", "company", [MAIL], "classification", {"routine": 3}, POLICY
    )
    report = daily_report(db, scope="company", today="2026-11-30")
    assert report["analysis_repeated"] is False and report["model_usage"] == []
    assert len(report["findings"]) == 2 and report["urgent"][0]["finding_id"]
    assert report["urgent"][0]["due"] <= "2026-11-30"
    # a FUTURE due date does not create urgency (deterministic time projection)
    record_finding(
        db, "renewal watch", "company", [MAIL], "renewal", {"due_date": "2027-01-15"}, POLICY
    )
    report2 = daily_report(db, scope="company", today="2026-11-30")
    urgent_ids = {u["finding_id"] for u in report2["urgent"]}
    renewal = next(x for x in report2["findings"] if x["purpose"] == "renewal watch")
    assert renewal["finding_id"] not in urgent_ids  # future: not urgent
    # the due one stays urgent while unchanged
    due = next(x for x in report2["findings"] if x["purpose"] == "finance obligations")
    assert due["finding_id"] in urgent_ids


def test_residual_work_is_bounded_and_never_authorized_by_default(tmp_path):
    from pixel_startup.capabilities.analysis import residual_work
    from pixel_startup.persistence.store import TaskStore

    db = _db(tmp_path)
    _records(db)
    r1 = residual_work(
        db,
        "summarize vendored contract",
        "company",
        ["ref-fake", "ctx.abc"],
        "JSON risk summary",
        "schema-validated by contract check",
    )
    r2 = residual_work(
        db,
        "summarize vendored contract",
        "company",
        ["ref-fake", "ctx.abc"],
        "JSON risk summary",
        "schema-validated by contract check",
    )
    assert r1["created"] is True and r2["created"] is False  # idempotent, never duplicated
    row = TaskStore(db).get(r1["residual_id"])
    assert row is not None
    blk = (
        row["payload"]["residual"]
        if not isinstance(row["payload"], str)
        else __import__("json").loads(row["payload"])["residual"]
    )
    assert blk["model_authorized"] is False  # no implicit model invocation
    refs = {e["ref"]: e["verified"] for e in blk["evidence"]}
    assert refs["ref-fake"] is False  # forged evidence flagged, never trusted
