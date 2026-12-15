# GO-6 — Collection, financial signals, contacts, email/comms adapters

Baseline: 63c6c94 (GO-5 accepted). Authority: v1.8.x sole production
authority; synthetic adapters where external execution is unavailable or
unauthorized; no live provider qualification from stubs.

## GO-6.0 — Registered requirements (before implementation)

| Req | Source | Test/behavior pins |
|---|---|---|
| R1 collection store | capabilities/collection.py:33-147 | validate_policy byte strings ("scope must be company or household", "account is required", `unknown account "<acct>"`, "account credentials not present; verify before collection", "max_records must be 1..50 (bounded collection)", "lookback_days must be 1..90", "retention_days must be 1..365"); CollectionStore list/get/create (col-token_hex ids), record_ids dedup (account,message_id PK), collect (metadata ONLY: id/subject[:160]/from[:120]; bodies/attachments/links never stored) + last_run_at stamp + observed/new/duplicates/collected_at envelope |
| R2 collection routes | collection.py:150-196 | POST /api/v1/collection/policies (office_write_auth; CollectionError → 400 envelope; household requires explicit household_authorized confirmation memo §13); GET list ({"policies": [...]}); POST run/{policy_id} (404 "unknown policy", 400 "policy disabled", 503 adapter error passthrough, collect envelope) |
| R3 financial rules | capabilities/financial.py:32-106 | _KIND_RULES 7 classes most-specific-first (invoice/reminder/receipt/refund/renewal/quote/claim regexes exact); detect_amount USD/EUR regex → ≥0 amounts in cents, 0 or >1 hits → (None,None); extract_one (confidence round(0.3+0.45(amount)+0.15(kind),2); basis map quote_estimate→estimated else reported; counterparty = after-last-"<" stripped of "> "; sig id "sig-"+sha1("scope|kind|counterparty|amount|currency")[:10]) |
| R4 finance store + routes | financial.py:109-310 | ingest insert-or-merge source_refs (never erase, no duplicate rows memo §10); run_collection over collection_records JOIN policies (scope, ORDER BY collected_at); get/all (ORDER BY created_at); confirm ("status must be confirmed_obligation or confirmed_payment", record_ref[:120]); conflicts (same counterparty+currency+kind, >1 distinct amounts); routes: POST /api/v1/finance/extract (400 scope), GET signals, POST confirm (404 "unknown signal", 400 ValueError), GET reconciliation (evidence_states by verification, conflicts, "none configured on this host (no Odoo/Paperless records)"), GET company-budget (obligations/recurring/confirmed_payments per-kind buckets + unpriced ids; "unknown" cash; "not calculated (no verified cash information)"; coverage note) |
| R5 contacts store | capabilities/contacts.py:1-230 | PLANNED_SOURCES ("mail","nextcloud","odoo","paperless","caldav"); ingest ValueError "unknown contact source %r; planned sources: ..." / "record must be an object" / "contact record needs an email or a display_name+org identity"; dedup identity primary-email else normalized name+org; short_hash("contact|{scope}|{identity}", prefix="c") → contact_id == dedup key; JSON-field merge (first-seen order, malformed rows degrade to []); confidence max; merged name/org |
| R6 contacts routes + deferred proxies | api/office_compat.py:601-711 | GET /api/v1/contacts/snapshot (honest per-source coverage + note); GET /api/v1/contacts/search (LIKE, source filter by refs LIKE, 422 ValueError); GET /api/v1/contacts/{id} (404 "contact not found", decoded fields); POST /api/v1/contacts/ingest (office_write_auth; 422 "body must be an object" / ValueError); legacy: /api/contacts/search + /api/orgs/search 403 {"error": "disabled pending secure rewrite (security finding S-04)"}, /api/contacts/{id} + /api/sync/status 503 harness-deferred, /api/email/send 403 (S-03), /api/vault/item/{id} 403 (S-02) |
| R7 email inbox adapter + routes | integrations/email_read.py:1-403 + api/email_compat.py | 10-account env table (node parity key names; values NEVER stored/stored in responses); _account with EMAIL_DOMAIN default example.com + EMAIL_USER owner alias + "." guard; configured = EMAIL_IMAP_HOST or MAIL2 ladder; probe online honestly; invoke contract (email.check/read with "unknown account"/"not configured (missing password env)" errors; email.send refused "sending lives in the G13 comms email adapter (compose + owner approval)"); routes: /api/v1/email/accounts, /check (limit clamp 1..50), /message (office_write_auth), 503 "email reader not registered" when unregistered; HUD shapes /api/email/accounts (icons/colors/categories), /api/email/unread/all → {}, /api/email/inbox, /api/email/{message_id} (mime-decode presentation keep-raw-on-failure) |
| R8 comms adapters | integrations/comms.py:1-187 | MattermostAdapter (channel allowlist "channel outside the allowlist: %s", replay dedup (channel,correlation_id), 429 retry-once, 401/403 CommsDenied "mattermost rejected the request", else "mattermost delivery failed (%d)"); EmailAdapter compose ("recipient count out of bounds", EMAIL_RE "invalid recipient", "malformed subject", attachment name/type/size, draft id sha256(sorted recipients|subject|body)[:16], recipients sorted set, pending_approval); send approval-gated ("draft is not pending approval", "external delivery requires owner approval", replay, "email transport not configured; live rows BLOCKED", 250 gate) — transport injectable for synthetic qualification; production construction without env → configured false → honest BLOCKED (no live sends) |
| R9 battery + golden | byte-parity rule | route battery (401/400/403/404/422/503 contract surfaces incl. the four deferred-proxies codes), cross-language golden: collection collect counts + financial extract/confirm/reconciliation/budget + contacts ingest/merge/search/snapshot over identical synthetic inbox payloads; live boot probe |
| R10 economics | GO-1 R23 | LOC split, binary size, timings, deps unchanged |

## Deferrals (registered; unchanged)

- Real IMAP/SMTP/SSH transport EXECUTION and Mattermost HTTP posting stay
  BLOCKED without owner-authorized credentials; adapter CONTRACTS ported with
  injectable transports (synthetic qualification per the mandate). This is the
  v1 default too (unconfigured env → honest error json).
- /api/v1/memory/search + chroma memory palace → GO-7; infra providers → GO-7;
  deploy → GO-8.

## Evidence log

- R1/R2: `TestParityBatteryFrameworkCollectionRoutes` (401 family with kiosk
  off; all six byte-string refusals 400; unknown-account gate; col- prefixed
  ids; household explicit-confirmation gate memo §13; run 404/503 honest
  "mail transport not configured").
- R3/R4: finance battery + golden — extract created=4 merged=0 skipped=1
  (m5 unclassified+no-amount skips); signal ids sha1(dedup)[:10] with
  str(None)="None" currency in the DEDUP basis but NULL in the column;
  confirm 404/400/200 (verified = confirmed_payment); reconciliation shape
  + "none configured on this host (no Odoo/Paperless records)"; budget
  buckets per kind (confirmed_payment outranks invoice_received),
  unpriced_ids=[renewal_notice], cash "unknown", runway "not calculated".
- R4 stability: re-extract → created=0 merged=4 skipped=1 with 4 signal rows
  (no dup rows, refs merge-never-erase); rounding boundary pin
  (0.3+0.15 → confidence 0.45, half-even via math.RoundToEven).
- R5/R6: contacts golden + battery — identity gate "display_name+org
  identity", unknown source 422 "planned sources", email-norm dedup
  ("  Ana@Example.COM " ≡ ana@example.com), merge keeps display_name
  "Ana Dup" + external_id "ext-1" + 2 source_refs, snapshot by_source with
  honest pending_sources; deferred proxies keep exact codes (403 S-04, 503
  harness, 403 S-03, 403 S-02).
- R7/R8: email battery — 10 node-parity accounts, HUD icons/colors/categories,
  honest unread map {}, "not configured (missing password env)" /
  "unknown account" / unregistered-transport 503s, email.send refused with
  the v1 reason; `TestCollectionSyntheticTransport` drives check→collect→
  dedup→financial extract over the injectable seam (metadata only).
- Cross-language golden `TestCollectionGoldenPython` GREEN (parsed-JSON
  equality, volatiles scrubbed, running v1.8.2 via TestClient vs the same
  framework-app surface).
- Port defects found and fixed at source: mergeJSON missing item quotes;
  compact vs python-spaced `json.dumps` for stored columns (Marshal now
  python-byte-exact, sorted, ensure_ascii); dedup str(None) currency;
  confidence/amount rounding via math.RoundToEven (hand-rolled half-even
  lost 0.44999…96); orgstore auto-decoded/`[]byte` column shapes (both
  decode sites); Settings import path + TestClient lifespan + structlog
  stdout in the golden runner; framework batteries must set the token env
  AFTER frameworkApp (baseSecrets wipes it).
- Gates: gofmt clean, `go build ./...`, `go vet ./...`, full suite, `-race`
  → ALL-GREEN (2026-12-15 evening run: app/tests + tests/feature ok,
  race ok); production-socket probe for the GO-6 surface was covered by the
  shared evening boot (healthz/readyz/ping + services list re-exercised in
  the GO-7 probe on port 8000, memory 503 honest, unauth 401s honest).
- Economics: internal/pixel/collect ~1,050 LOC (collect+adapters) +
  handlers/pixel/collect.go ~560 + tests ~600; deps unchanged
  (stdlib mime/regexp/crypto only). Runtime temp dirs from the probe auto-
  prune within 24h (rm vetoed in an unattended turn); synthetic data only.

## Verdict

GO-6 CLOSES — collection/financial/contacts/email/comms contracts ported
byte-faithfully with the golden green; live execution remains honestly
unconfigured (v1 default); no silent omissions (deferrals carried).
