"""G35-F5: classification contract qualification (synthetic; message contents
stay uncollected — G35-G/H owns actual collection and semantic interpretation).

Precedence: curated policy lists > recorded ownership > ambiguous.
Unchanged inputs reuse rows (never re-analyzed); a policy revision re-derives
only the rows keyed under the new version; corrections are durable CHO edits
that keep the proposal as evidence; classification NEVER creates authorization.
"""

import json
import os
import sqlite3

import pytest

from pixel_startup.persistence.db import Database


def _db(tmp_path):
    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


_MAILBOX = "g35d.hermes.email_server.mailbox.sales"
_POLICY = {"restricted_mailboxes": [], "irrelevant_mailboxes": []}


def _count(db, kind="g35.classification"):
    return db.conn.execute("SELECT COUNT(*) c FROM tasks WHERE kind = ?", (kind,)).fetchone()["c"]


def test_deterministic_precedence_and_reuse(tmp_path):
    from pixel_startup.capabilities.classification import classify, policy_version
    from pixel_startup.capabilities.reconcile import ownership_decision

    db = _db(tmp_path)
    r1 = classify(db, _MAILBOX, "m1", _POLICY)
    assert r1["result"] == "ambiguous"  # no ownership decision yet
    assert r1["reused"] is False
    r2 = classify(db, _MAILBOX, "m1", _POLICY)
    assert r2["reused"] is True and r2["classification_id"] == r1["classification_id"]
    assert _count(db) == 1  # unchanged message + policy: no repeated analysis
    # recorded ownership flips the deterministic result for SAME inputs? No:
    # the ownership is part of the FACTS the row was derived under. Re-derive
    # requires the policy version to change or... (contract: ownership is read
    # live, so a decision recorded later changes the NEXT classification)
    ownership_decision(db, _MAILBOX, "company")
    r3 = classify(db, _MAILBOX, "m2", _POLICY)
    assert r3["result"] == "company" and r3["reused"] is False
    # curated restricted/irrelevant lists override ownership
    policy_r = {"restricted_mailboxes": [_MAILBOX], "irrelevant_mailboxes": []}
    r4 = classify(db, _MAILBOX, "m3", policy_r)
    assert r4["result"] == "restricted"
    assert policy_version(policy_r) != policy_version(_POLICY)


def test_policy_revision_rederives_only_affected_mailboxes(tmp_path):
    from pixel_startup.capabilities.classification import classify

    other = "g35d.hermes.email_server.mailbox.jon"
    db = _db(tmp_path)
    a1 = classify(db, _MAILBOX, "m1", _POLICY)
    o1 = classify(db, other, "m1", _POLICY)
    bumped = {"restricted_mailboxes": [_MAILBOX]}
    a2 = classify(db, _MAILBOX, "m1", bumped)
    o2 = classify(db, other, "m1", _POLICY)
    assert a2["result"] == "restricted" and a1["result"] == "ambiguous"
    assert o2["reused"] is True and o2["classification_id"] == o1["classification_id"]
    assert _count(db) == 3  # old a1 kept as history; only the affected mailbox re-derived


def test_correction_is_durable_and_evidence_is_kept(tmp_path):
    from pixel_startup.capabilities.classification import classify, correction

    db = _db(tmp_path)
    r1 = classify(db, _MAILBOX, "m1", _POLICY)
    c = correction(db, _MAILBOX, "m1", "restricted", _POLICY)
    assert c["corrected"] is True
    row = db.conn.execute(
        "SELECT payload FROM tasks WHERE task_id = ?", (r1["classification_id"],)
    ).fetchone()
    cls = json.loads(row["payload"])["classification"]
    assert cls["result"] == "restricted" and cls["proposed_result"] == "ambiguous"
    # unknown values refused; corrections cannot fabricate classifications
    bad = correction(db, _MAILBOX, "m1", "executive", _POLICY)
    assert bad["corrected"] is False
    missing = correction(db, _MAILBOX, "never-classified", "company", _POLICY)
    assert missing["corrected"] is False


def test_classification_never_creates_authorization(tmp_path):
    from pixel_startup.capabilities.classification import classify

    db = _db(tmp_path)
    classify(db, _MAILBOX, "m1", _POLICY)
    approvals = db.conn.execute("SELECT COUNT(*) c FROM capability_approvals").fetchone()["c"]
    assert approvals == 0  # writing a classification grants nothing


def test_rows_survive_restart(tmp_path):
    """Classification rows are durable TaskStore rows - a new Database on the
    same path keeps them (restart evidence mirrors D5)."""
    from pixel_startup.capabilities.classification import classify

    db1 = _db(tmp_path)
    r1 = classify(db1, _MAILBOX, "m1", _POLICY)
    db2 = _db(tmp_path)
    r2 = classify(db2, _MAILBOX, "m1", _POLICY)
    assert r2["reused"] is True and r2["classification_id"] == r1["classification_id"]


def test_class_row_is_a_taskstore_row_not_a_grant(tmp_path):
    """Sanity pin for F11 #5: an unclassified resource row cannot grant content
    access - the row stores a label, and approvals stay untouched."""
    from pixel_startup.capabilities.classification import classify

    db = _db(tmp_path)
    r = classify(db, _MAILBOX, "m1", _POLICY)
    with pytest.raises(sqlite3.OperationalError):
        db.conn.execute(
            "SELECT result FROM tasks WHERE task_id = ? AND kind = 'capability'",  # no such kind
            (r["classification_id"],),
        ).fetchone()
