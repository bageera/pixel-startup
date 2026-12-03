"""Contact/CRM substrate — the future-proofing layer for contact ingestion.

Today no contact source is CONNECTED (per owner directive, CRM/contacts ride
the harness connection and planned services); this module only exists so the
shape is final BEFORE connectors arrive: every planned source is a registered
kind with one ingest path, one dedupe/merge policy and one honest coverage
snapshot. Nothing reads external services — ingest happens when the harness
designates a source and wires its connector.

Planned sources and their stable source_uid identity:
- mail      — message_id of the email the contact was seen in (office IMAP leg)
- nextcloud — addressbook card uri / uid
- odoo      — res.partner id
- paperless — document id the contact was extracted from
- caldav    — VCard UID (calendar/addressbook object; "caldav from the email"
              ingests the same objects over the mail-linked calendar leg)

Dedup identity: within a scope, a contact row is keyed by primary email when
present, else normalized display_name + org. A later ingest from a DIFFERENT
source merging into the same identity extends source_refs (never erased) —
one person, many sources, exactly the CRM the connectors will need.
"""

import json
from datetime import datetime, timezone
from typing import Any

from pixel_startup.persistence.db import Database, short_hash

PLANNED_SOURCES: tuple[str, ...] = (
    "mail",
    "nextcloud",
    "odoo",
    "paperless",
    "caldav",
)


def _now() -> str:
    return datetime.now(timezone.utc).isoformat()


def _norm(value: Any) -> str:
    return str(value or "").strip().lower()


def _merge_json_field(current_json: str, additions: list[str]) -> str:
    """JSON-array merge: additions appended in order, dupes dropped, order
    stable (first-seen wins). A malformed stored value degrades to [] —
    a bad row never blocks an ingest."""
    try:
        current = [str(v) for v in json.loads(current_json or "[]")]
    except Exception:  # noqa: BLE001
        current = []
    merged: list[str] = list(current)
    for item in additions:
        item = str(item or "").strip()
        if item and item not in merged:
            merged.append(item)
    return json.dumps(merged)


class ContactStore:
    """Insert-or-merge contact records keyed by scope + dedup identity."""

    def __init__(self, db: Database) -> None:
        self.conn = db.conn

    def ingest(self, source_kind: str, record: dict, scope: str = "company") -> dict:
        """Insert-or-merge one contact; returns {contact_id, merged: bool}.

        record: display_name, emails[], org, urls[], phones[], groups[], tags[],
        source_uid, external_id?, confidence?. An unknown source_kind is a
        programming/configuration error (422 at the API boundary) — this layer
        raises so a designated-but-unknown connector cannot silently create a
        second identity space.
        """
        if source_kind not in PLANNED_SOURCES:
            raise ValueError(
                f"unknown contact source {source_kind!r}; planned sources: "
                + ", ".join(PLANNED_SOURCES)
            )
        if not isinstance(record, dict):
            raise ValueError("record must be an object")

        def _json_list(key: str) -> list[str]:
            raw = record.get(key) or []
            if isinstance(raw, str):
                raw = [raw]
            return [str(v).strip() for v in (raw or []) if str(v).strip()]

        emails = sorted({_norm(e) for e in _json_list("emails") if "@" in _norm(e)})
        display_name = str(record.get("display_name") or "").strip()
        org = _norm(record.get("org"))
        primary = emails[0] if emails else ""
        if not primary and not (display_name and org):
            raise ValueError(
                "contact record needs an email or a display_name+org identity"
            )
        identity = primary or f"{_norm(display_name)}|{org}"
        dedup_key = short_hash(f"contact|{scope}|{identity}", prefix="c")
        uid = _norm(record.get("source_uid"))
        # colon always present: source filters LIKE '%kind:%'
        ref = f"{source_kind}:{uid}" if uid else f"{source_kind}:"
        now = _now()
        row = self.conn.execute(
            "SELECT contact_id, display_name, org, emails, urls, phones, groups,"
            " tags, source_refs, external_id, confidence FROM contacts WHERE dedup_key = ?",
            (dedup_key,),
        ).fetchone()
        if row is None:
            self.conn.execute(
                "INSERT INTO contacts (contact_id, scope, origin, emails, org,"
                " display_name, urls, phones, groups, tags, source_refs,"
                " external_id, confidence, dedup_key, created_at, updated_at)"
                " VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
                (
                    dedup_key,  # contact_id == dedup key: same identity, same row
                    scope,
                    source_kind,
                    _merge_json_field("[]", emails),
                    org,
                    display_name,
                    _merge_json_field("[]", _json_list("urls")),
                    _merge_json_field("[]", _json_list("phones")),
                    _merge_json_field("[]", _json_list("groups")),
                    _merge_json_field("[]", _json_list("tags")),
                    _merge_json_field("[]", [ref]),
                    str(record.get("external_id") or "") or None,
                    float(record.get("confidence") or 0.0),
                    dedup_key,
                    now,
                    now,
                ),
            )
            return {"contact_id": dedup_key, "merged": False}
        merged_emails = _merge_json_field(row["emails"], emails)
        merged_urls = _merge_json_field(row["urls"], _json_list("urls"))
        merged_phones = _merge_json_field(row["phones"], _json_list("phones"))
        merged_groups = _merge_json_field(row["groups"], _json_list("groups"))
        merged_tags = _merge_json_field(row["tags"], _json_list("tags"))
        merged_refs = _merge_json_field(row["source_refs"], [ref])
        new_external = str(record.get("external_id") or "")
        merged_external = new_external or (row["external_id"] or "")
        merged_confidence = max(
            float(row["confidence"] or 0.0), float(record.get("confidence") or 0.0)
        )
        merged_name = display_name or row["display_name"]
        merged_org = org or row["org"]
        self.conn.execute(
            "UPDATE contacts SET display_name = ?, org = ?, emails = ?, urls = ?,"
            " phones = ?, groups = ?, tags = ?, source_refs = ?, external_id = ?,"
            " confidence = ?, updated_at = ? WHERE contact_id = ?",
            (
                merged_name,
                merged_org,
                merged_emails,
                merged_urls,
                merged_phones,
                merged_groups,
                merged_tags,
                merged_refs,
                merged_external or None,
                merged_confidence,
                now,
                row["contact_id"],
            ),
        )
        return {"contact_id": row["contact_id"], "merged": True}

    def search(
        self, query: str = "", scope: str = "company", source: str | None = None
    ) -> list[dict]:
        """Identity search over name/org/emails — LIKE, deterministic, honest."""
        sql = "SELECT * FROM contacts WHERE scope = ?"
        args: list[Any] = [scope]
        if source:
            if source not in PLANNED_SOURCES:
                raise ValueError(
                    f"unknown contact source {source!r}; planned sources: "
                    + ", ".join(PLANNED_SOURCES)
                )
            sql += " AND source_refs LIKE ?"
            args.append(f"%{source}:%")
        q = _norm(query)
        if q:
            like = f"%{q}%"
            sql += " AND (LOWER(display_name) LIKE ? OR LOWER(org) LIKE ? OR LOWER(emails) LIKE ?)"
            args.extend([like, like, like])
        sql += " ORDER BY display_name COLLATE NOCASE, updated_at DESC LIMIT 100"

        def _decoded(row: Any) -> dict:
            out = dict(row)
            for field in ("emails", "urls", "phones", "groups", "tags", "source_refs"):
                try:
                    out[field] = json.loads(out.get(field) or "[]")
                except Exception:  # noqa: BLE001 - malformed row degrades to []
                    out[field] = []
            return out

        return [_decoded(row) for row in self.conn.execute(sql, args).fetchall()]

    def snapshot(self, scope: str | None = None) -> dict[str, Any]:
        """Per-source coverage, honest: a planned source with no rows reads as
        'pending designation' — never invented contacts, never a fake total."""
        sql = "SELECT origin, source_refs, COUNT(*) AS n FROM contacts"
        args: list[Any] = []
        if scope:
            sql += " WHERE scope = ?"
            args.append(scope)
        sql += " GROUP BY origin"
        rows = self.conn.execute(sql, args).fetchall()
        connected: dict[str, int] = {}
        for r in rows:
            for ref in json.loads(r["source_refs"] or "[]"):
                src = str(ref).split(":", 1)[0]
                connected[src] = connected.get(src, 0) + 1
        by_source = {src: connected.get(src, 0) for src in PLANNED_SOURCES}
        pending = [src for src, n in by_source.items() if n == 0]
        sql_total = "SELECT COUNT(*) AS n FROM contacts" + (" WHERE scope = ?" if scope else "")
        total = self.conn.execute(sql_total, args).fetchone()["n"]
        return {
            "total": total,
            "by_source": by_source,
            "pending_sources": pending,
            "note": (
                "no contact source is connected yet; planned sources wait for"
                " harness designation (mail/nextcloud/odoo/paperless/caldav)"
            ) if total == 0 else "covered sources listed per-kind; pending sources have zero rows",
        }
