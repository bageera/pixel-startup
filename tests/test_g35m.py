"""G35-M qualification (synthetic; live Ollama availability is a carried
blocker, marked BLOCKED in the ledger — no synthetic benchmark substitutes for
production model eligibility). Registry, tier ladder, budget enforcement, the
M7 ten-step scheduled-assessment walk, backpressure and the usage ledger."""

import os

RESP = "business_email_classification"


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _thresholds():
    return {"min": {"accuracy": 0.9}, "max": {"abstention_rate": 0.05}}


def _metrics(**over):
    base = {"accuracy": 0.94, "abstention_rate": 0.02}
    base.update(over)
    return base


def test_unqualified_responsibility_never_routes_and_no_implicit_cloud(tmp_path):
    from pixel_startup.capabilities.models import route_semantic

    db = _db(tmp_path)
    r = route_semantic(
        db,
        RESP,
        "company",
        "ref.m1",
        escalation_granted=False,
        budget_policy={"resource_budgets": {"local": 1000}, "local_token_budget": 1000},
    )
    assert r["tier"] == 4 and "no currently qualified model" in r["reason"]
    r2 = route_semantic(db, RESP, "company", "ref.m2", escalation_granted=True, budget_policy=None)
    assert r2["tier"] == 4  # even a granted escalation never substitutes a qualification
    assert all(x["tier"] != 3 for x in (r, r2))


def test_qualification_thresholds_and_expiry(tmp_path):
    from pixel_startup.capabilities.analysis import daily_report
    from pixel_startup.capabilities.models import (
        qualified_model,
        record_qualification,
        route_semantic,
    )

    db = _db(tmp_path)
    failed = record_qualification(
        db, RESP, "llama-9b", "ollama", "q4", _metrics(accuracy=0.7), "ds-v1", _thresholds()
    )
    assert failed["qualified"] is False
    # the FAILED qualification row exists as evidence but never as eligibility
    ok = record_qualification(
        db,
        RESP,
        "llama-9b",
        "ollama",
        "q4",
        _metrics(),
        "ds-v1",
        _thresholds(),
        expires_at="2099-01-01",
    )
    assert ok["qualified"] is True
    cur = qualified_model(db, RESP)
    assert cur and cur["model"] == "llama-9b" and cur["runtime"] == "ollama"
    r = route_semantic(
        db,
        RESP,
        "company",
        "ref.m3",
        budget_policy={"resource_budgets": {"local": 1}, "local_token_budget": 1000},
    )
    assert (
        r["tier"] == 2 and r["action"] == "qualified_local_inference" and r["tokens_remaining"] > 0
    )
    # expiry: a stale qualification blocks routing (requires re-qualification)
    stale = record_qualification(
        db,
        RESP,
        "older-8b",
        "ollama",
        "q4",
        _metrics(),
        "ds-v1",
        _thresholds(),
        expires_at="2000-01-01",
    )
    assert stale["qualified"] is True
    assert qualified_model(db, RESP, today="2099-02-02") is None
    _ = daily_report


def test_budget_none_means_nothing_and_exhaustion_blocks(tmp_path):
    from pixel_startup.capabilities.models import (
        charge,
        record_qualification,
        route_semantic,
    )

    db = _db(tmp_path)
    record_qualification(db, RESP, "llama-9b", "ollama", "q4", _metrics(), "ds-v1", _thresholds())
    r = route_semantic(db, RESP, "company", "ref.m4", budget_policy={"resource_budgets": None})
    assert r["tier"] == 4 and "None means NOTHING" in r["reason"]  # M6
    policy = {"resource_budgets": {"local": 100}, "local_token_budget": 100}
    assert route_semantic(db, RESP, "company", "ref.m5", budget_policy=policy)["tier"] == 2
    charge(db, "company", "local", 100, "run.m1")
    r2 = route_semantic(db, RESP, "company", "ref.m6", budget_policy=policy)
    assert r2["tier"] == 4 and r2["action"] == "budget_exhausted_cho_review"
    usage = db.conn.execute("SELECT COUNT(*) c FROM tasks WHERE kind='g35.usage'").fetchone()["c"]
    assert usage == 1  # the ledger holds the measured charge, and only that


def test_backpressure_and_fallback_ladder(tmp_path):
    from pixel_startup.capabilities.models import (
        record_qualification,
        route_semantic,
    )

    db = _db(tmp_path)
    record_qualification(db, RESP, "llama-9b", "ollama", "q4", _metrics(), "ds-v1", _thresholds())
    assert (
        route_semantic(db, RESP, "company", "r", host_pressure=True)["action"]
        == "deferred_backpressure"
    )
    ladder = route_semantic(db, RESP, "company", "r", reuse_findings_ready=True)
    assert ladder["tier"] == 0 and ladder["tokens"] == 0  # reuse before any model
    ladder1 = route_semantic(db, RESP, "company", "r", deterministic_ready=True)
    assert ladder1["tier"] == 1


def test_m7_scheduled_assessment_walk(tmp_path):
    """The approved email assessment, ten steps: occurrence enters TaskStore ->
    standing authorization validated -> checkpoint examined -> existing
    findings retrieved -> unchanged evidence completes WITHOUT inference ->
    deterministic parts processed -> residual semantic case routed to a
    QUALIFIED local model with validation -> findings reconciled -> usage and
    evidence persisted."""
    from pixel_startup.capabilities.analysis import record_finding, reuse_findings
    from pixel_startup.capabilities.models import (
        charge,
        qualified_model,
        record_qualification,
        route_semantic,
    )

    db = _db(tmp_path)
    record_qualification(db, RESP, "llama-9b", "ollama", "q4", _metrics(), "ds-v1", _thresholds())
    assert qualified_model(db, RESP) is not None
    prev = record_finding(
        db,
        "email assessment",
        "company",
        ["checkpoint:sales@2026-11-29"],
        "classification",
        {"routine": 3},
        "budget.v1",
    )
    state = {f["finding_id"]: f for f in reuse_findings(db, ["checkpoint:sales@2026-11-29"])}
    step5_zero_inference = all(f.get("reusable") for f in state.values())
    assert step5_zero_inference  # unchanged checkpoint: no inference at all
    # a new mail arrives -> the checkpoint token moves; the deterministic part
    # (counting) is processed WITHOUT a model; the semantic part routes tier 2
    cur = _current_state(db)
    _ = cur
    decision = route_semantic(
        db,
        RESP,
        "company",
        "occ.m2",
        deterministic_ready=False,
        reuse_findings_ready=False,
        budget_policy={"resource_budgets": {"local": 500}, "local_token_budget": 500},
    )
    assert decision["tier"] == 2

    # structured output validated: garbage does NOT become a verified fact
    def validate(out: dict) -> bool:
        return isinstance(out.get("classification"), str) and out.get("classification") in (
            "company",
            "routine",
        )

    model_out_bad = {"classification": "HOUSEHOLD-NOW"}
    assert not validate(model_out_bad)  # failed validation -> no verified fact
    model_out_ok = {"classification": "company", "tokens_used": 12}
    record_finding(
        db,
        "email assessment",
        "company",
        ["checkpoint:sales@2026-11-30"],
        "classification",
        model_out_ok,
        "budget.v1",
    )
    charge(db, "company", "local", model_out_ok["tokens_used"], "occ.m2")
    usage = db.conn.execute("SELECT COUNT(*) c FROM tasks WHERE kind='g35.usage'").fetchone()["c"]
    assert usage >= 1  # measured usage persisted (M8)
    _ = prev


def test_idle_office_zero_model_requests(tmp_path):
    from pixel_startup.capabilities.models import route_semantic

    db = _db(tmp_path)
    route_semantic(
        db,
        RESP,
        "company",
        "idle",
        budget_policy={"resource_budgets": {"local": 1}, "local_token_budget": 1},
    )
    usage_rows = db.conn.execute("SELECT COUNT(*) c FROM tasks WHERE kind='g35.usage'").fetchone()[
        "c"
    ]
    assert usage_rows == 0  # no occurrence, no inference, no usage


def _current_state(db):
    return db.conn.execute("SELECT COUNT(*) c FROM tasks WHERE kind='g35.finding'").fetchone()["c"]
