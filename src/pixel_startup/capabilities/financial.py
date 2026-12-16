"""G34-H/I: deterministic financial signal extraction + reconciliation.

Extraction runs over COLLECTED message metadata only (no mailbox access, no
model inference — memo prefers deterministic parsing). Unknown stays unknown:
missing amounts/due dates/recurrence are NULL, never invented. The signal id
is a hash of the dedup key (kind+counterparty+amount+currency), so a repeated
invoice reminder merges into the same obligation instead of creating a
duplicate (memo §10).

ponytail ceiling: same-vendor/same-amount genuinely distinct invoices merge —
under-counting duplicates is the memo-mandated bias.

Reconciliation: authoritative accounting sources are NOT configured on this
host, so the only accepted confirmation path is the CHO's explicit confirm;
disagreements surface as `conflicting` and are never auto-resolved (§11).
"""

from __future__ import annotations

import hashlib
import json
import re
from typing import Any

from fastapi import APIRouter, Depends, HTTPException, Request

from pixel_startup.api.office_compat import office_write_auth, require_auth
from pixel_startup.persistence.db import _now

router = APIRouter()

# kind detection: deterministic subject-prefix keyword classes, most specific first
_KIND_RULES: tuple[tuple[str, str], ...] = (
    (r"\b(invoice|inv-\d+)\b", "invoice_received"),
    (r"\b(remind(er)?|overdue)\b", "payment_reminder"),
    (r"\b(receipt|paid)\b", "purchase_receipt"),
    (r"\b(refund)\b", "refund"),
    (r"\b(renew(al)?|contract renewal)\b", "renewal_notice"),
    (r"\b(quote|estimate)\b", "quote_estimate"),
    (r"\b(claim)\b", "insurance_claim"),
)
_AMOUNT_RE: dict[str, re.Pattern[str]] = {
    "USD": re.compile(r"\$\s?([0-9][\d,]*(?:\.[0-9]{2})?)"),
    "EUR": re.compile(r"€\s?([0-9][\d,]*(?:\.[0-9]{2})?)"),
}


def detect_amount(subject: str) -> tuple[int | None, str | None]:
    """Deterministic conservative: one currency+amount => value; 0 or >1 => unknown."""
    hits: list[tuple[str, int]] = []
    for cur, rx in _AMOUNT_RE.items():
        for m in rx.finditer(subject):
            raw = m.group(1).replace(",", "")
            try:
                hits.append((cur, int(round(float(raw) * 100))))
            except ValueError:
                continue
    if len(hits) == 1:
        cur, cents = hits[0]
        return cents, cur
    return None, None


def detect_kind(subject: str) -> str:
    low = subject.lower()
    for rx, kind in _KIND_RULES:
        if re.search(rx, low):
            return kind
    return "unclassified"


def extract_one(record: dict, scope: str = "company") -> dict | None:
    """One collected record -> signal shape (or None for no-financial content)."""
    subject = str(record.get("subject") or "")
    kind = detect_kind(subject)
    amount, currency = (None, None) if kind == "unclassified" else detect_amount(subject)
    if kind == "unclassified" and amount is None:
        return None  # no financial content at all
    from_addr = str(record.get("from_addr") or "")
    counterparty = from_addr.split("<")[-1].strip("> ") if from_addr else ""
    confidence = round(0.3 + 0.45 * (amount is not None) + 0.15 * (kind != "unclassified"), 2)
    basis = {"quote_estimate": "estimated"}.get(kind, "reported")
    dedup = f"{scope}|{kind}|{counterparty}|{amount}|{currency}"
    sig_id = "sig-" + hashlib.sha1(dedup.encode()).hexdigest()[:10]
    return {
        "signal_id": sig_id,
        "scope": scope,
        "kind": kind,
        "source_refs": [
            {
                "account": record.get("account"),
                "message_id": record.get("message_id"),
                "subject": subject[:120],
            }
        ],
        "counterparty": counterparty,
        "amount_cents": amount,
        "currency": currency,
        "relevant_date": None,
        "due_date": None,
        "recurrence": None,
        "category": None,
        "confidence": confidence,
        "amount_basis": basis,
        "dedup_key": dedup,
    }


class FinanceStore:
    def __init__(self, db) -> None:
        self.conn = db.conn

    def ingest(self, record: dict, scope: str = "company") -> str:
        """Insert-or-merge one signal; evidence source_refs merge, never erase."""
        sig = extract_one(record, scope)
        if sig is None:
            return "skipped"
        row = self.conn.execute(
            "SELECT source_refs FROM financial_signals WHERE signal_id = ?",
            (sig["signal_id"],),
        ).fetchone()
        ts = _now()
        if row is None:  # new signal
            self.conn.execute(
                "INSERT INTO financial_signals (signal_id, scope, kind, source_refs,"
                " counterparty, amount_cents, currency, confidence, amount_basis,"
                " dedup_key, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)",
                (
                    sig["signal_id"],
                    scope,
                    sig["kind"],
                    json.dumps(sig["source_refs"]),
                    sig["counterparty"],
                    sig["amount_cents"],
                    sig["currency"],
                    sig["confidence"],
                    sig["amount_basis"],
                    sig["dedup_key"],
                    ts,
                    ts,
                ),
            )
            return "created"
        refs = json.loads(row["source_refs"])
        if sig["source_refs"][0] not in refs:  # duplicate reminder merges
            refs.append(sig["source_refs"][0])
            self.conn.execute(
                "UPDATE financial_signals SET source_refs = ?, updated_at = ? WHERE signal_id = ?",
                (json.dumps(refs), ts, sig["signal_id"]),
            )
        return "merged"

    def run_collection(self, scope: str = "company") -> dict:
        rows = self.conn.execute(
            "SELECT * FROM collection_records WHERE account IN"
            " (SELECT account FROM collection_policies WHERE scope = ?)"
            " ORDER BY collected_at",
            (scope,),
        ).fetchall()
        made = {"created": 0, "merged": 0, "skipped": 0}
        for r in rows:
            made[self.ingest(dict(r), scope)] += 1
        return made

    def get(self, signal_id: str) -> dict | None:
        row = self.conn.execute(
            "SELECT * FROM financial_signals WHERE signal_id = ?", (signal_id,)
        ).fetchone()
        return dict(row) if row else None

    def all(self, scope: str = "company") -> list[dict]:
        return [
            dict(r)
            for r in self.conn.execute(
                "SELECT * FROM financial_signals WHERE scope = ? ORDER BY created_at",
                (scope,),
            )
        ]

    def confirm(self, signal_id: str, status: str, record_ref: str) -> dict:
        if status not in ("confirmed_obligation", "confirmed_payment"):
            raise ValueError("status must be confirmed_obligation or confirmed_payment")
        self.conn.execute(
            "UPDATE financial_signals SET verification = ?, record_ref = ?, updated_at = ?"
            " WHERE signal_id = ?",
            (status, record_ref[:120], _now(), signal_id),
        )
        row = self.get(signal_id)
        assert row is not None
        return row

    def conflicts(self, scope: str = "company") -> list[dict]:
        """Same counterparty+currency, different amounts => discrepancy, visible."""
        groups: dict[tuple, list[dict]] = {}
        for sig in self.all(scope):
            if sig["amount_cents"] is None:
                continue
            key = (sig["counterparty"], sig["currency"], sig["kind"])
            groups.setdefault(key, []).append(sig)
        out = []
        for (cp, cur, _kind), sigs in groups.items():
            amounts = {s["amount_cents"] for s in sigs}
            if len(amounts) > 1:
                out.append(
                    {
                        "counterparty": cp,
                        "currency": cur,
                        "amounts": sorted(amounts),
                        "signal_ids": [s["signal_id"] for s in sigs],
                    }
                )
        return out


@router.post("/api/v1/finance/extract")
async def extract_signals(request: Request, _auth: str = Depends(office_write_auth)) -> Any:
    body = await request.json()
    scope = str(body.get("scope") or "company") if isinstance(body, dict) else "company"
    if scope not in ("company", "household"):
        raise HTTPException(status_code=400, detail="scope must be company or household")
    return FinanceStore(request.app.state.container.providers["db"]).run_collection(scope)


@router.get("/api/v1/finance/signals")
async def list_signals(request: Request, _auth: str = Depends(require_auth)) -> Any:
    return {"signals": FinanceStore(request.app.state.container.providers["db"]).all()}


@router.post("/api/v1/finance/signals/{signal_id}/confirm")
async def confirm_signal(
    request: Request, signal_id: str, _auth: str = Depends(office_write_auth)
) -> Any:
    body = await request.json()
    if not isinstance(body, dict):
        body = {}
    store = FinanceStore(request.app.state.container.providers["db"])
    if store.get(signal_id) is None:
        raise HTTPException(status_code=404, detail="unknown signal")
    try:
        row = store.confirm(
            signal_id, str(body.get("status") or ""), str(body.get("record_ref") or "")
        )
    except ValueError as e:
        raise HTTPException(status_code=400, detail=str(e)) from e
    return row


@router.get("/api/v1/finance/reconciliation")
async def reconciliation(request: Request, _auth: str = Depends(require_auth)) -> Any:
    store = FinanceStore(request.app.state.container.providers["db"])
    sigs = store.all()
    by_state: dict[str, list[str]] = {}
    for s in sigs:
        by_state.setdefault(s["verification"], []).append(s["signal_id"])
    return {
        "evidence_states": by_state,
        "conflicts": store.conflicts(),
        "authoritative_sources": "none configured on this host (no Odoo/Paperless records)",
        "notes": "email-derived signals are never posted accounting transactions; "
        "confirmations require the CHO's explicit confirm",
    }


@router.get("/api/v1/finance/company-budget")
async def company_budget(request: Request, _auth: str = Depends(require_auth)) -> Any:
    store = FinanceStore(request.app.state.container.providers["db"])
    sigs = [s for s in store.all() if s["amount_cents"] is not None]
    obligations: list[str] = []
    recurring: list[str] = []
    paid: list[str] = []
    for s in sigs:
        if s["kind"] in ("renewal_notice", "insurance_claim", "utility_bill"):
            recurring.append(s["signal_id"])
        elif s["verification"] == "confirmed_payment":
            paid.append(s["signal_id"])
        elif s["kind"] == "invoice_received":
            obligations.append(s["signal_id"])

    def _sum(ids: list[str]) -> tuple[int, dict[str, int]]:
        out: dict[str, int] = {}
        for i in ids:
            row = store.get(i)
            if row is None or row["currency"] is None:
                continue
            out[row["currency"]] = out.get(row["currency"], 0) + int(row["amount_cents"])
        return len(ids), out

    ob_n, ob_cur = _sum(obligations)
    rc_n, rc_cur = _sum(recurring)
    pd_n, pd_cur = _sum(paid)
    unpriced = [s["signal_id"] for s in store.all() if s["amount_cents"] is None]
    return {
        "obligations": {
            "count": ob_n,
            "currency_totals_cents": ob_cur,
            "verification": "mostly unverified email-reported amounts",
        },
        "recurring": {"count": rc_n, "currency_totals_cents": rc_cur},
        "confirmed_payments": {"count": pd_n, "currency_totals_cents": pd_cur},
        "receivables": {"count": 0, "note": "no expected-revenue signals collected"},
        "cash": "unknown",
        "runway": "not calculated (no verified cash information)",
        "coverage": {
            "sources": "email collection (demo provider) only",
            "missing_authoritative_sources": ["Odoo accounting", "Paperless documents"],
            "unpriced_signals": len(unpriced),
            "unpriced_ids": unpriced,
            "completeness": "mailbox-derived expenses are NOT a complete company budget",
        },
    }
