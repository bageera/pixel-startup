# Pixel Startup v1.8.0 — Release Evidence (RC)

**RC baseline:** f989115 (G35-O delivery 28d29fe + RC corrections).
**Disposition:** release candidate prepared; push/tag/publish NOT performed — release execution requires separate authorization (commit+push = execute).

## What v1.8.0 establishes (all synthetic-qualified; live legs blocked as recorded)

- Discovery-driven configuration: harness resource manifests, evidence-merged provider records with facts_hash reuse, durable `g35.gap`/`g35.decision` rows.
- Capability-specific routing: `route_projection` with one accountable policy owner, no silent failover, unknown-policy CHO surface.
- Durable organizational tasks: TaskStore as the only authoritative work queue (g35.* kinds + delegations), reconciliation over native task states.
- Business/household ownership: one owner per resource/mailbox/team (kind-segmented markers), conflicts refused, corrections fail closed, household activation is a standalone revocable CHO decision.
- Scoped context retrieval: bounded validated requests; precedence org facts → task evidence → finance+conflicts → documents → gated knowledge → permitted retrieval; email rides the office collection path; hostile content inert; forged refs flagged.
- Incremental analysis reuse: stable analysis identities over source revisions (`identity@rev` caller-declared tokens flagged uncertain and bounded — never verified native revisions), targeted invalidation, deterministic reports with zero re-analysis.
- Configuration-gap proposals: complete-or-refused, anchored on existing gaps, external resolution reconciled exactly once, personal-credentials-never-authorize-relay boundary.
- Recurring responsibilities: full J7 contract, bucket-idempotent occurrences, missed-run policies, concurrency gates, standing-authorization revalidation with durable CHO notifications, injectable clock.
- Work-life projections: CHO-only, scope-tagged, honest empty sections, same-due-date conflict detection, budgets with basis distinction (actuals vs commitments vs estimates vs forecasts; no invented balances).
- Qualified local-first model routing: responsibility-specific qualification registry with pre-declared thresholds; tier ladder reuse→deterministic→local→authorized-cloud→CHO review; `resource_budgets: None` means no inference; settlement-time atomic budget reservation (SQLite-serialized; concurrent distinct refs cannot overdraw); measured-only usage ledger; backpressure deferral; M7 ten-step walk.
- Security qualification (synthetic): worker→CHO 401 fail-closed, cached-reuse-after-revocation denial, credential-shaped revision labels rejected (v1.8.0 correction), no credential values in any projection, budget bypass refused, unqualified-model promotion refused.

## v1.8.0 corrections on top of 28d29fe

1. `models.charge()` is the atomic reservation/settlement point (test_v18_rc.py::test_budget_reservation_atomic_across_distinct_concurrent_refs).
2. `negotiation._nonsecret_revision()` additionally rejects credential-shaped label words — the G35-N short-secret residual is closed for known shapes (shapeless wordlist strings remain passable, recorded as residual; field never stores values).
3. Bounded caller-declared revision freshness confirmed (identity movement + persistent uncertainty flag).

## Gates at the RC commit (actual)

- pytest: 387 passed, 1 skipped (13 warnings), ruff/format clean, pyright clean, pip-audit "No known vulnerabilities found".
- npm test: 0 failed (frontend regression).
- Working tree: clean at f989115.

## NOT claimed by v1.8.0

- Live provider access (OpenClaw/Opengateway credentials B1), live mailbox/Mattermost content collection, live OpenProject API verification.
- Local model production qualification (no measured Ollama host/model evidence; nothing routes to local inference unqualified).
- Real elapsed-time recurring business operation (scheduler qualified with injected clock buckets only).
- Household activation remains a pending CHO decision (synthetic architecture only).

## Release mechanics (on authorization)

1. `git tag v1.8.0 f989115` (annotated).
2. CHANGELOG release header exists (`## [1.8.0]`); push `main` + tag together.
3. GitHub Release with notes = this file's "What v1.8.0 establishes" section.
4. Blockers B1–B7 ride unchanged in docs/g35-o.md; the g35-o ledger remains the operational disposition reference after release.
