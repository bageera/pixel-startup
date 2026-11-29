"""G34-H/I: financial signal extraction, confirmation, reconciliation, budget."""

import json

import pytest
from fastapi.testclient import TestClient

from pixel_startup.capabilities.collection import CollectionStore
from pixel_startup.capabilities.financial import (
    FinanceStore,
    detect_amount,
    detect_kind,
    extract_one,
)


@pytest.fixture()
def finance_stack(tmp_path):
    class InboxStub:
        configured = True

        def _account(self, account_id):
            return {"id": "operations", "password": "x"} if account_id == "operations" else None

        def accounts(self):
            return [{"id": "operations", "category": "operations", "configured": True}]

        def invoke(self, operation, payload):
            msgs = [
                {
                    "id": "1",
                    "from": "Vivian Ortiz <billing@brightlane-supplies.com>",
                    "subject": "Invoice #INV-20417 - October office supplies ($482.90)",
                },
                {
                    "id": "2",
                    "from": "AP Portal <noreply@supplierpay-net.com>",
                    "subject": "New invoice awaiting approval: $1,204.00",
                },
            ]
            return {
                "result": {"emails": msgs, "count": len(msgs), "account": payload.get("account_id")}
            }

    from pixel_startup.config import Settings as _S
    from pixel_startup.main import create_app as _app

    app = _app(
        _S(
            pixel_data_dir=str(tmp_path / "data"),
            pixel_api_token="tok-test",
            pixel_session_secret="sectest",
        )
    )
    auth = {"Authorization": "Bearer tok-test"}
    with TestClient(app) as client:
        app.state.container.providers["comms_email_read"] = InboxStub()
        yield app, client, auth


def _collected(db, rows):
    store = CollectionStore(db)
    for r in rows:
        store.collect("col-test", r["account"], [r])


def test_extraction_deterministic_and_unknowns_stay_unknown():
    sig = extract_one(
        {
            "account": "operations",
            "message_id": "1",
            "subject": "Invoice #INV-20417 - October supplies ($482.90)",
            "from_addr": "V <billing@brightlane-supplies.com>",
        }
    )
    assert sig is not None
    assert sig["kind"] == "invoice_received"
    assert sig["amount_cents"] == 48290 and sig["currency"] == "USD"
    assert sig["counterparty"] == "billing@brightlane-supplies.com"
    assert sig["due_date"] is None and sig["recurrence"] is None  # not evidenced
    # quote with two amounts: ambiguous, amount stays unknown
    sig2 = extract_one(
        {
            "account": "operations",
            "message_id": "2",
            "subject": "Print quote: letterheads $118, folders $164",
            "from_addr": "Q <print@quickink.example>",
        }
    )
    assert sig2 is not None and sig2["amount_cents"] is None
    assert sig2["amount_basis"] == "estimated"
    assert detect_amount("no numbers here") == (None, None)
    assert detect_kind("Backup completed: ops.sqlite3 (2.1 MB)") == "unclassified"


def test_duplicate_reminder_does_not_create_second_obligation(tmp_path):
    from pixel_startup.persistence.db import Database

    db = Database(str(tmp_path / "sig.sqlite3"))
    db.migrate()
    store = FinanceStore(db)
    msg = {
        "account": "operations",
        "message_id": "1",
        "subject": "Reminder: invoice ($482.90)",
        "from_addr": "billing@brightlane-supplies.com",
    }
    assert store.ingest(msg) == "created"
    # duplicate reminder, different message id, same obligation -> merged, one row
    dup = dict(msg, message_id="2", subject="Payment reminder: invoice ($482.90)")
    status = store.ingest(dup)
    assert status == "merged"
    rows = db.conn.execute("SELECT * FROM financial_signals").fetchall()
    assert len(rows) == 1
    assert len(json.loads(rows[0]["source_refs"])) == 2


def test_live_routes_collection_to_signals_to_confirmation(finance_stack):
    app, client, auth = finance_stack
    # authorize collection and pull real stub messages into collection_records
    pid = client.post(
        "/api/v1/collection/policies",
        json={"account": "operations", "max_records": 10},
        headers=auth,
    ).json()
    r1 = client.post(f"/api/v1/collection/run/{pid['policy_id']}", headers=auth).json()
    assert r1["new"] == 2
    # deterministic extraction over collected metadata (zero inference)
    made = client.post("/api/v1/finance/extract", json={"scope": "company"}, headers=auth).json()
    assert made["created"] == 2, made
    # re-extract: idempotent (merged, never duplicated — E10 analog)
    made2 = client.post("/api/v1/finance/extract", json={}, headers=auth).json()
    assert made2["created"] == 0 and made2["merged"] == 2
    sigs = client.get("/api/v1/finance/signals", headers=auth).json()["signals"]
    invoice = next(s for s in sigs if s["amount_cents"] == 48290)
    assert invoice["verification"] == "unverified"
    # CHO confirmation is the only authoritative source on this host
    conf = client.post(
        f"/api/v1/finance/signals/{invoice['signal_id']}/confirm",
        json={"status": "confirmed_obligation", "record_ref": "cho-approved via chat"},
        headers=auth,
    )
    assert conf.status_code == 200 and conf.json()["verification"] == "confirmed_obligation"
    bad = client.post(
        f"/api/v1/finance/signals/{invoice['signal_id']}/confirm",
        json={"status": "auto_settled"},
        headers=auth,
    )
    assert bad.status_code == 400


def test_reconciliation_and_budget_shape(finance_stack):
    app, client, auth = finance_stack
    client.post(
        "/api/v1/collection/policies",
        json={"account": "operations", "max_records": 10},
        headers=auth,
    )
    client.post("/api/v1/collection/run/col-missing", headers=auth)  # wrong id: 404 path
    # get the real policy id and run before extracting
    pid = client.get("/api/v1/collection/policies", headers=auth).json()["policies"][0]
    client.post(f"/api/v1/collection/run/{pid['policy_id']}", headers=auth)
    client.post("/api/v1/finance/extract", json={}, headers=auth)
    recon = client.get("/api/v1/finance/reconciliation", headers=auth).json()
    assert "evidence_states" in recon and "conflicts" in recon
    assert "never posted accounting transactions" in recon["notes"]
    budget = client.get("/api/v1/finance/company-budget", headers=auth).json()
    assert budget["cash"] == "unknown"
    assert "not calculated" in budget["runway"]
    assert "NOT a complete company budget" in budget["coverage"]["completeness"]
    assert budget["obligations"]["count"] == 2
    assert budget["obligations"]["currency_totals_cents"] == {"USD": 48290 + 120400}
    # unauthorized access denied
    assert client.get("/api/v1/finance/company-budget").status_code == 401
