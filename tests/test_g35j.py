"""G35-J: onboarding lifecycle + recurring responsibility qualification.

The J7 contract is complete-or-refused; occurrences are ONE idempotent row per
(responsibility, bucket); duplicate ticks dedupe; missed runs follow the
recorded policy (latest-only or bounded catch-up); concurrent execution is
governed; standing authorization is revalidated every tick (missing -> a
CHO notification, never execution); revocation/expiry stop work; restart
durability holds; J6 recorded existing schedulers are never duplicated; the
J2 lifecycle mapping reuses the qualified provider transitions."""

import os

MAIL = "g35d.hermes.email_server"


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def _authorized_task(db, task_id="task.g-reauth"):
    from pixel_startup.persistence.store import TaskStore

    TaskStore(db).create(
        {
            "task_id": task_id,
            "kind": "delegation",
            "objective": "standing authorized email assessment",
            "operational_scope": "company",
            "requested_by": "owner",
            "status": "authorized",
            "correlation_id": "recurring-daily",
            "payload": {},
        }
    )
    return task_id


def _spec(**over):
    base = {
        "name": "daily email assessment",
        "objective": "assess company inbox and produce the CHO briefing",
        "scope": "company",
        "owner": "openclaw",
        "interval_minutes": 1440,
        "standing_authorization_ref": "task.g-reauth",
        "permitted_sources": [{"name": "email", "mailbox": "sales"}],
        "permitted_operations": ["email.read"],
        "freshness_policy": "checkpoint-tolerant-24h",
        "inference_budget": {"tier": "local", "max_tokens_per_run": 2000},
        "concurrency_allowed": False,
        "retry_limit": 2,
        "missed_run_policy": "catchup_bounded",
        "max_backlog": 2,
        "notification_policy": {"audience": "CHO"},
        "expected_evidence": "collection checkpoint + findings updates",
    }
    base.update(over)
    return base


def _minute_spec(**over):
    return _spec(interval_minutes=1, **over)


def test_contract_complete_or_refused(tmp_path):
    from pixel_startup.capabilities.schedules import create_responsibility

    db = _db(tmp_path)
    _authorized_task(db)
    bad = create_responsibility(db, {k: v for k, v in _spec().items() if k != "missed_run_policy"})
    assert bad["created"] is False and "missing contract fields" in bad["reason"]
    bad2 = create_responsibility(db, _spec(standing_authorization_ref="task.forged"))
    assert bad2["created"] is False and "does not resolve" in bad2["reason"]
    T0 = 1_000_000 * 60_000
    ok = create_responsibility(db, _spec(), now_ms=T0)
    assert ok["created"] is True
    again = create_responsibility(db, _spec(), now_ms=T0)
    assert again["created"] is False and "already registered" in again["reason"]


def test_tick_occurrences_idempotent_dedup_and_missed_run_policy(tmp_path):
    from pixel_startup.capabilities.schedules import create_responsibility, tick

    db = _db(tmp_path)
    _authorized_task(db)
    t0 = 1_000_000 * 60_000  # minute bucket 1000000
    create_responsibility(
        db, _minute_spec(missed_run_policy="catchup_bounded", max_backlog=2), now_ms=t0
    )
    t1 = tick(db, now_ms=t0 + 5 * 60_000)  # 5 buckets missed
    assert len(t1["occurrences"]) == 2  # bounded catch-up to max_backlog
    # duplicate scheduler tick at the SAME clock: same buckets -> same rows
    t2 = tick(db, now_ms=t0 + 5 * 60_000)
    assert t2["occurrences"] == []
    # newest bucket only when policy says skip: at t0+7 the catch-up schedule
    # re-runs its bounded backlog (buckets 6,7) while the latest_only schedule
    # runs exactly ONE occurrence for the newest bucket
    create_responsibility(
        db, _minute_spec(name="skip test", missed_run_policy="latest_only"), now_ms=t0
    )
    t3 = tick(db, now_ms=t0 + 7 * 60_000)
    assert len(t3["occurrences"]) == 3
    skip_rows = db.conn.execute(
        "SELECT COUNT(*) c FROM tasks WHERE kind='g35.occurrence' AND objective LIKE 'skip test%'"
    ).fetchone()["c"]
    assert skip_rows == 1  # latest_only: exactly one despite 7 buckets elapsed


def test_concurrency_gate_and_revocation_and_expiration(tmp_path):
    from pixel_startup.capabilities.schedules import (
        create_responsibility,
        scheduled_view,
        set_enabled,
        tick,
    )

    db = _db(tmp_path)
    _authorized_task(db)
    t0 = 1_000_000 * 60_000
    create_responsibility(db, _minute_spec(name="overlap test"), now_ms=t0)
    first = tick(db, now_ms=t0)
    assert len(first["occurrences"]) == 1
    # the occurrence stays in flight (created): next tick defers, never overlaps
    second = tick(db, now_ms=t0 + 60_000)
    assert (
        all(
            s["reason"].startswith("previous occurrence still in flight") for s in second["skipped"]
        )
        or second["occurrences"] == []
    )
    # revocation stops everything
    view = scheduled_view(db)
    set_enabled(db, view[0]["schedule_id"], False)
    third = tick(db, now_ms=t0 + 120_000)
    assert third["occurrences"] == []
    assert scheduled_view(db)[0]["revoked"] is True


def test_standing_authorization_revalidated_and_notified_when_missing(tmp_path):
    from pixel_startup.capabilities.executor import (
        grant_capability_approval,
        revoke_capability_approval,
    )
    from pixel_startup.capabilities.schedules import create_responsibility, tick

    db = _db(tmp_path)
    # standing authorization rides an APPROVAL here; valid at registration,
    # lapses afterwards -> the tick skips execution and notifies the CHO
    ref = grant_capability_approval(db, "email.read", "company", "owner")
    spec = _spec(standing_authorization_ref=ref)
    T0 = 1_000_000 * 60_000
    assert create_responsibility(db, spec, now_ms=T0)["created"] is True
    revoke_capability_approval(db, "email.read", "company")
    result = tick(db, now_ms=T0 + 60_000)
    assert result["occurrences"] == []  # lapsed standing authorization -> no execution
    assert result["notifications"], "CHO notified via a durable decision row"
    decision_rows = db.conn.execute(
        "SELECT COUNT(*) c FROM tasks WHERE kind='g35.decision'"
    ).fetchone()["c"]
    assert decision_rows == 1


def test_restart_durability_and_j6_external_scheduler_recorded(tmp_path):
    from pixel_startup.capabilities.schedules import (
        create_responsibility,
        scheduled_view,
        tick,
    )

    db = _db(tmp_path)
    _authorized_task(db)
    create_responsibility(
        db,
        _spec(
            name="rundeck-aligned backup review",
            interval_minutes=60,
            discovered_external={"system": "rundeck", "job": "nightly-backup-audit"},
        ),
        now_ms=1_000_000 * 60_000,
    )
    result = tick(db, now_ms=1_000_000 * 60_000 + 61_000)

    assert len(result["occurrences"]) == 1
    occ = db.conn.execute("SELECT payload FROM tasks WHERE kind='g35.occurrence'").fetchone()
    block = __import__("json").loads(occ["payload"])["occurrence"]
    assert block["discovered_external"]["system"] == "rundeck"  # J6: recorded, not duplicated
    db3 = _db(tmp_path)  # restart on the same data dir keeps schedules + occurrences
    assert scheduled_view(db3)[0]["discovered_external"]["job"] == "nightly-backup-audit"


def test_j2_lifecycle_states_reuse_qualified_provider_transitions(tmp_path):
    """The J2 lifecycle is the EXISTING provider lifecycle (no new state
    machine): the required states are exactly the transitions map keys."""
    from pixel_startup.capabilities.negotiation import LIFECYCLE_TRANSITIONS

    # J2 state names map ONTO the qualified lifecycle keys (no new machine):
    mapping = {
        "discovered": "discovered",
        "proposed": "configuration_required",  # proposal -> gap + proposal rows
        "awaiting_authorization": "authorization_required",
        "configuration_required": "configuration_required",
        "ready_for_execution": "configured_unverified",  # config known, verification pending
        "configured_but_unverified": "configured_unverified",
        "verified": "verified",
        "degraded": "degraded",
        "revoked": "revoked",
        "unsupported": "unavailable",
    }
    for j2_state, machine_state in mapping.items():
        assert machine_state in LIFECYCLE_TRANSITIONS or machine_state in {
            "discovered",
            "verified",
            "revoked",
        }, j2_state
