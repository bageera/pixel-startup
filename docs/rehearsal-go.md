# Deployment rehearsal — pixel-startup-go (v2.0), GO-9 R10

Scope of this document: the CHO rehearsal procedure for promoting the Go
implementation NEXT TO the running v1.8.x stack. Nothing here is authorized
during GO-9 (external operations, cluster writes, cutover). Promotion remains
HOLD; v1.8.x is the sole operational authority until the rehearsal evidence is
reviewed.

## 1. Database backup and verification

1. Stop nothing: sqlite WAL allows a consistent online snapshot.
2. `sqlite3 data/pixel_startup.sqlite3 ".backup backup-$(date +%Y%m%d-%H%M).sqlite3"`
3. Verify: `PRAGMA integrity_check;` on the backup; row counts of audit_events,
   tasks, provider_records, graph_nodes, contacts, financial_signals match the
   live pre-state (recorded in the rehearsal log).
4. Record the sha256 of the backup and of `/tmp/g8-mirror.sqlite3`
   (`f3d0dc8c81cd237f8e78b6d007047dfe8423f2a0fe4437ed7350a05dc190cdb3`, the
   migration evidence copy — see docs/GO-8.md R11 before deletion).

## 2. Isolated candidate startup

- Build locally: `go build -o psg-rehearsal .` (static binary ~49 MB).
- Boot on an isolated port with a COPY of the production database:
  `PORT=19890 PIXEL_DATA_DIR=<candidate-dir> APP_ENV=production
  PIXEL_API_TOKEN=<rotated-value> PIXEL_SESSION_SECRET=<rotated-value>
  DASHBOARD_PASSWORD=<rotated-value> ./psg-rehearsal`
- Readiness: `GET /healthz` then `GET /readyz` must return 200 within 2 s.
- Default port remains 19000 (v1 parity); PORT/SERVER_PORT override verified.

## 3. Harness connectivity

- The candidate PROBES harnesses (openclaw/hermes) but must be given
  synthetic/disabled harness adapters during rehearsal: probes are reads.
- If live harnesses are reachable, verify only: manifest probe records
  lifecycle observations (provider_records) — no model invocation, no posting.

## 4. Existing CHO configuration

- The candidate boots from the copied database: proposals, decisions,
  ownership approvals and capability approvals carry over unchanged (R8).
- CHO decisions are never re-requested by the candidate; a recorded approval
  is reused until revoked.

## 5. Queue visibility and reconciliation

- Organizational work is durable in the copied taskstore (g35.* rows), visible
  without any worker: check `SELECT kind, COUNT(*) FROM tasks GROUP BY kind`.
- Reconcile outstanding RESERVATIONS before cutover:
  `SELECT task_id FROM tasks WHERE kind='g35.reservation'` — anything pending/
  active whose operator did not settle it is unresolved liability. Run the
  candidate's `ReconcileUncertain` AFTER the retention window, then resolve or
  explicitly retire each row with a documented CHO decision.

## 6. Scheduled email assessment

- Recurring responsibilities live in g35.schedule rows. During rehearsal run
  the candidate's Tick against the COPY (never the live store) and verify:
  due-only execution, standing-authorization checks, no overlap unless the
  row allows it, occurrences only recorded with evidence.

## 7. Mattermost communication

- v1.8.x remains the owner of communication during the rehearsal window. The
  candidate only records observations; `messaging.post`/`messaging.history`
  have policy owner `openclaw` and no granted approvals carry over execution
  rights without a CHO decision in the CANDIDATE's copy.

## 8. Credential-authority discovery

- Credential KEY NAMES only (g35 credential refs); values stay in the
  process env of the harnesses. The candidate records which KEY NAMES are
  present; it must never log values. Verify with the sanitized-telemetry
  battery (R6 evidence, docs/GO-9.md).

## 9. Optional storage and memory services

- Optional providers (chromadb, minio) stay DOWN during rehearsal unless the
  copy's recorded state says available; the route projection reports
  connectivity_blocked and does not fail over (no unauthorized fallback).

## 10. Local model qualification

- Qualification rows carry pre-declared thresholds + resource measurements.
  During rehearsal, record a fresh qualification for the candidate's dataset
  reference ONLY with synthetic/recorded metrics; no live model expenditure.
  Budget: local_token_budget enforced atomically (R1 evidence); expired
  qualifications require re-qualification before semantic routing unlocks.

## 11. Budget enforcement

- Every semantic execution requires: current qualification + authorization +
  an atomic reservation, dispatched no more than once, settled idempotently
  into a measured usage row. Reservations that expired pending release room
  automatically; expired actives stay uncertain until ReconcileUncertain.
- Measured usage is the ONLY number ever rendered as consumption.

## 12. Rollback and uncertain-execution reconciliation

Rollback preconditions (data compatibility is NOT enough):
1. The candidate is stopped; no scheduler/executor runs against the store
   while v1 resumes (single-writer discipline).
2. `SELECT state, COUNT(*) FROM tasks WHERE kind='g35.reservation'` GROUP BY:
   outstanding pending/active rows MUST be settled (measured usage written) or
   explicitly cancelled BY THE OPERATOR before v1 resumes inference — v1 has
   NO reservation enforcement and cannot honor them.
3. Uncertain (dispatched, unsettled) rows: the honest record is that
   consumption MIGHT have happened; keep the rows, resolve by v1 budget review
   (charge the scope conservatively) or document the retire decision.
4. Then, and only then, restart v1.8.x against the same store and verify
   audit/provider continuity (R8 evidence).
5. Rollback of the copy NEVER touches the live database; the live v1 store was
   only read (copied), never written by the candidate.

## 13. What is NOT authorized during GO-9

Push, tag, release, deployment, production database modification, live
harness/cluster operations, and any new GO-10 work. The candidate never
replaces v1.8.x in this mandate.
