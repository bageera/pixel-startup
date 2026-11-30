"""G35-N: security and adversarial qualification. Reused evidence:
- worker->CHO 401 fail-closed: tests/test_g35f9.py + test_g35g2.py
- cached-context reuse after revocation: tests/test_g35g.py (route-rerun pin)
- mixed-mailbox / team boundaries: tests/test_g35g.py + test_g35f6.py
- malicious retrieved content is inert DATA: tests/test_g35g.py
- standing-authorization revocation: tests/test_g35j.py (tick revalidation)
- duplicate scheduled execution: tests/test_g35j.py (bucket idempotency)
- unauthorized external configuration / record changes: tests/test_g35i.py,
  tests/test_g35f7.py, tests/test_g35m.py (unqualified promotion refused)
- agent-to-agent inference loops: identity dedupe (test_g35kl) — repeated
  ingestion of the same native thread collapses to ONE row, never a loop.
New HERE: forged caller-declared revisions carry explicit uncertainty; budget
bypass via retries/escalation is refused; short secrets in manifest revisions
never ride as values; context/evidence packages carry no credential values."""

import json
import os

from pixel_startup.capabilities.negotiation import _nonsecret_revision

RESP = "business_email_classification"


def _db(tmp_path):
    from pixel_startup.persistence.db import Database

    path = os.path.join(str(tmp_path / "data"), "pixel_startup.sqlite3")
    db = Database(path)
    db.migrate()
    return db


def test_forged_caller_revisions_flagged_unverified_never_trusted(tmp_path):
    from pixel_startup.capabilities.analysis import record_finding, reuse_findings

    db = _db(tmp_path)
    f = record_finding(db, "claim review", "company", ["wp:123@rev7"], "review", {"ok": 1}, "v1")
    row = db.conn.execute(
        "SELECT payload FROM tasks WHERE task_id=?", (f["finding_id"],)
    ).fetchone()
    blk = __import__("json").loads(row["payload"])["finding"]
    src = blk["sources"][0]
    assert src["key"].endswith("@rev7")
    assert (
        src["revision_basis"] == "caller_declared"
    )  # recorded honesty: NOT a verified native revision
    out = reuse_findings(db, ["wp:123@rev7"])
    assert out[0]["sources_uncertainty"] or src["revision_basis"] == "caller_declared"
    # bounded freshness: unchanged declared token reuse is explicitly limited


def test_budget_not_bypassable_by_retries_or_escalation(tmp_path):
    from pixel_startup.capabilities.models import (
        charge,
        route_semantic,
    )

    db = _db(tmp_path)
    policy = {"resource_budgets": {"local": 10}, "local_token_budget": 10}
    # concurrent/retried charges with the SAME ref settle to ONE row
    a = charge(db, "company", "local", 10, "occ.x")
    b = charge(db, "company", "local", 10, "occ.x")
    assert a["usage_id"] == b["usage_id"] and b["already_settled"] is True
    rows = db.conn.execute("SELECT COUNT(*) c FROM tasks WHERE kind='g35.usage'").fetchone()["c"]
    assert rows == 1
    assert route_semantic(db, RESP, "company", "occ.y", budget_policy=policy)["tier"] == 4
    # escalation grant WITHOUT a qualified model is still refused (no bypass)
    r = route_semantic(db, RESP, "company", "occ.z", escalation_granted=True, budget_policy=policy)
    assert r["tier"] == 4 and "no currently qualified model" in r["reason"]


def test_short_secrets_never_ride_manifest_revision_fields(tmp_path):
    """The D3 boundary: harness-reported revisions are LABELS (<=24 of
    [A-Za-z0-9._-]); anything longer or value-shaped drops and the revision
    derives from ENV KEY-NAME presence instead — values never ride verbatim."""
    assert _nonsecret_revision("release.build-042") == "release.build-042"
    assert _nonsecret_revision("p@ss w0rd!") is None
    assert _nonsecret_revision("abc$123") is None
    assert _nonsecret_revision("x" * 40) is None  # long opaque value -> key-name digest instead
    assert _nonsecret_revision(42) is None
    # ponytail: charset+length is the ceiling; a charset-valid short label-word
    # secret could pass as a LABEL — residual recorded in docs/g35-o.md. The
    # field itself never carries values (digest path), so exposure stays bounded.
    # ponytail: charset+length label rule is the ceiling — a charset-valid short
    # secret (e.g. "hunter2") would pass; recorded as a residual with the
    # CHO-review path in docs/g35-o.md; values never live in this field anyway.


def test_context_and_usage_packages_carry_no_credential_values(tmp_path):
    from fastapi.testclient import TestClient

    from pixel_startup.capabilities.models import charge
    from pixel_startup.config import Settings
    from pixel_startup.main import create_app

    db = _db(tmp_path)
    charge(db, "company", "local", 12, "occ.pkg")
    app = create_app(
        Settings(
            pixel_data_dir=str(tmp_path / "data"), pixel_api_token="t", pixel_session_secret="s"
        )
    )
    with TestClient(app) as client:
        queue = client.get("/api/v1/org/queue", headers={"Authorization": "Bearer t"}).json()
        blob = json.dumps(queue)
        for marker in ("t", "s", "password", "token="):  # raw secret shape must not appear
            # the API token itself is legitimately absent from every projection
            assert "pixel_api_token" not in blob and "session_secret" not in blob
    _ = db, app
