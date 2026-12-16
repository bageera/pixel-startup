# Changelog

GO line ledger lives in `docs/` (one `GO-N.md` per mandate); this file tracks
user-visible changes only, [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) style.

## [Unreleased]

### GO-9 — continuation and closure (docs/GO-9.md)

- **Four missing capability ports land:** `classification` (policy-curated
  restricted/irrelevant → recorded ownership → ambiguous; idempotent
  `g35.classification` rows; corrections keep proposal evidence),
  `context resolution` (bounded requests, auth-ref verification, office/
  openclaw route gates, G10 cache with revocation-before-reuse), `analysis
  reuse + invalidation` (stable identities over source revisions, scoped
  invalidation, bounded residual work), and `route_projection` (deterministic
  E3 projection; results equal to `negotiate`).
- **Schedule interval hardening (root cause fixed):** the divide-by-zero came
  from the shared numeric decoder dropping go-native `int`; intervals are now
  validated explicitly (missing/zero/negative/fractional/invalid are refused,
  never defaulted, never panicked), and a corrupt persisted schedule is
  skipped with a reason instead of taking the scheduler down.
- **Atomic budget reservations:** every semantic execution now holds a
  reservation before dispatch; one dispatch per reservation, measured-only
  settlement, cancel-of-dispatched refused (uncertain liability), expiry
  reconciled conservatively and surfaced.
- **Integrated acceptance + invariants:** 14-step end-to-end battery and the
  governing operational invariants (idle office zero tokens, due+authorized
  only execution, dispatch ≠ execution, revocation blocks retrieval and
  cached reuse, company/household isolation, work visible without workers).
- **Bidirectional database compatibility:** python-created records read by Go
  and Go-written records (reservations included) read by v1 python; v1 has
  no reservation enforcement, so rollback preconditions are documented
  (`docs/rehearsal-go.md` §12).
- **Comparative economics (persistent load generator):** same-host matched
  mixes — sustained c=10 1,152/s p95 15.4ms (v1) vs 48,896/s p95 0.40ms (Go);
  full table in `docs/GO-9.md`.
- **Rehearsal pack:** `docs/rehearsal-go.md` (backup/verify, isolated
  candidate, harness probes, queue/reservation reconciliation, rollback).
- **Census §16:** UNPORTED dispositions corrected — delegation was already
  ported (now evidenced); the four ports above are closed.
- Promotion remains HOLD; v1.8.x is the sole operational authority until
  rehearsal authorization.

### GO-8 (docs/GO-8.md) — migration qualification

- Production trusted-host/reverse-proxy qualification, PORT override,
  offline-validated k8s manifests, cross-process SQLite contention battery,
  v1 database migration evidence (stable ids, audit/authorization
  preservation, registered dims key-order byte deviation).

### GO-0…GO-7 (docs/) — port chain

- App boot and route parity, models, schema v11, budgets/economics,
  delegation foundation, collections, negotiation tier contract, schedules,
  reconcile/proposal chains.
