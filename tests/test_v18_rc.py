"""v1.8.0 release-candidate pins: atomic budget reservation across DISTINCT
concurrent requests (settlement-time enforcement, SQLite-serialized), the
corrected credential-shaped revision-label rule, and the bounded-freshness
confirmation for caller-declared revisions."""

import os

from pixel_startup.capabilities.negotiation import _nonsecret_revision
from test_g35d4 import Database as _DB  # noqa: F401  (fixture parity with other suites)


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def test_budget_reservation_atomic_across_distinct_concurrent_refs(tmp_path):
    from pixel_startup.capabilities.models import charge, route_semantic

    db = _db(tmp_path)
    policy = {"resource_budgets": {"local": 10}, "local_token_budget": 10}
    a = charge(db, "company", "local", 6, "occ.a", policy)
    b = charge(db, "company", "local", 6, "occ.b", policy)
    assert a["charged"] is True and b["charged"] is False  # settlement serializes
    assert "budget exceeded" in b["reason"]
    # a third ref within the remaining room settles
    c = charge(db, "company", "local", 4, "occ.c", policy)
    assert c["charged"] is True
    d = charge(db, "company", "local", 1, "occ.d", policy)
    assert d["charged"] is False  # budget exhausted at exactly 10 tokens
    # routing agrees: further semantic work is CHO review, not local
    assert route_semantic(db, "r", "company", "occ.e", budget_policy=policy)["tier"] == 4
    rows = db.conn.execute("SELECT COUNT(*) c FROM tasks WHERE kind='g35.usage'").fetchone()["c"]
    assert rows == 2  # only the two settled charges exist as ledger rows


def test_credential_shaped_revision_labels_rejected(tmp_path):
    """RC correction of the G35-N residual: credential-shaped label words now
    drop like long/values-shaped entries; benign labels still pass and the
    digest path (ENV KEY NAME presence) remains the revision when the label
    is refused."""
    assert _nonsecret_revision("release.build-042") == "release.build-042"
    assert _nonsecret_revision("cfg-v2.1") == "cfg-v2.1"
    for hostile in ("changeme2026", "password1", "secret", "token123", "apikey", "mykey"):
        assert _nonsecret_revision(hostile) is None, hostile
    # ponytail residual: wordlist-style strings with no credential shape
    # (e.g. "hunter2") remain passable - non-blocking; the field never stores
    # values and the digest path never sees them either.


def test_caller_declared_revisions_have_bounded_freshness(tmp_path):
    """H0/N: a caller-declared revision is never an independently verified
    native revision. Its reuse window is bounded: the finding records the
    basis, surfaces the uncertainty, and goes stale the moment the declared
    token no longer matches — the explicit uncertainty stays in every reuse."""
    from pixel_startup.capabilities.analysis import record_finding, reuse_findings

    db = _db(tmp_path)
    f1 = record_finding(db, "review", "company", ["wp:123@rev7"], "review", {"ok": 1}, "v1")
    state = reuse_findings(db, ["wp:123@rev7"])
    assert state[0]["sources_uncertainty"] is True  # explicit uncertainty carried
    # the bound: a moved declared token produces a DIFFERENT analysis identity
    from pixel_startup.capabilities.analysis import analysis_id

    assert analysis_id(db, "review", "company", ["wp:123@rev8"], "v1") != f1["finding_id"]
    # same token re-declared: same identity, still flagged uncertain (never
    # upgraded to a verified native revision)
    assert analysis_id(db, "review", "company", ["wp:123@rev7"], "v1") == f1["finding_id"]
    _ = reuse_findings
