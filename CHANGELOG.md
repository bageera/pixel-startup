# Changelog

GO line ledger lives in `docs/` (one `GO-N.md` per mandate); this file tracks
user-visible changes only, [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) style.

## [Unreleased]

### Security hygiene (dependabot remediation)

- **Retired the v1 Python compat tree from `main`** — `src/pixel_startup/`
  (63 files), `pyproject.toml`, `uv.lock` and `Dockerfile.python` leave the
  default branch; the `v1.8.2` tag keeps the full tree and the
  `python-image` workflow keeps publishing v1 backend images from `v1.*`
  tags (trigger unchanged). Closes the pip alert class from Dependabot; the
  deployed Go v2 runtime is unaffected (single static binary + prebuilt
  assets — no Python or npm dependencies in the running image).
- **Added `.github/dependabot.yml`** — ecosystems: npm (root), npm
  (`frontend/`), gomod, github-actions; weekly schedule with grouped
  minor/patch PRs so future alerts arrive batched.
- **Refreshed npm lockfiles** (root and `frontend/package-lock.json`) via
  registry resolution only; leftover version-bound alerts will resolve as
  grouped Dependabot PRs on top of this.
- Exposure note: the open alert set (1 critical / 3 high / 6 moderate /
  25 low) maps to build- and dev-context manifests; CI trivy
  (fixable HIGH/CRITICAL + secrets) already blocks image pushes
  independent of Dependabot.

### OpenClaw gap table (docs/GO-8.md R7–R10) — v1-parity health registry + live mailbox

- **OpenClaw gateway rides the office health registry for real** (R7): the
  ported Go adapter serves the `openclaw_gateway` row when
  `OPENCLAW_GATEWAY_URL` is set (token optional), byte-stable refusal
  otherwise; `/api/v1/health/services` carries the v1-shape row
  (candidate/configured/observed-null), cross-language golden vs live v1.
- **Hermes filesystem probe qualifies the `hermes_home` row** (R8): the
  negotiation filesystem adapter (gateway_state.json + active_sessions.json
  facets) is the health probe, evidence-gated candidate→qualified, with
  `PIXEL_HERMES_LIVENESS=file` for Docker-VM pid noise.
- **Full v1 evidence-gated registry parity** (R9): the services body reaches
  the v1 17-row shape — a real Chroma `/api/v2/heartbeat` leg and a litellm
  `/health/liveliness` probe promote those rows only on live evidence, every
  other infra row stays honestly candidate (v1 has no probe method), the
  missing `email` comms row lands, mattermost carries both
  `comm.post`/`comm.notify`, the observed map follows v1's probe-existence
  rule, and the whole health/services body is DeepEqual to live v1.8.2 in a
  cross-language golden.
- **Email checks go live** (R10): `/api/v1/email/check` and the HUD inbox
  surfaces serve REAL IMAP when the email env is present — an in-process
  IMAP client (plain for TLS-off demo boxes, otherwise IMAP4_SSL) or the
  v1 mail-host SSH leg; the `comms_email_read` registry row carries real
  LOGIN probe evidence with v1's SSL-always probe quirk. Transport failures
  render the script-shaped error as an honest 503 (census §17).

### DEP-1 — packaging and controlled deployment to 2.0.0-rc.1 (docs/DEP-1.md)

- **Production image ships** (multi-stage Dockerfile, amd64, non-root 1001,
  ca-certs, vendored v1 office UI so `/`, both pages and `/assets/*` serve;
  org store self-migrates on first open; framework SIGTERM grace).
- **Published**: `ghcr.io/bageera/pixel-startup-go:2.0.0-rc.1 @
  sha256:bc7ea9f4b62dc38b5a0dae18233f390e43a770837d2f976b89e579013ef8aa23`
  (source ref `commit-279620a`); no latest tag, v1.8.2 images untouched, no
  GitHub release.
- **Qualified in isolation**: probes/auth/PORT override/persistence/SIGTERM
  all pass; zero inference consumed while idle; trivy clean at the binary
  level (3 HIGH base-package CVEs remain, unfixed upstream — refresh at rc.2).
- **CI** (`.github/workflows/go-image.yml`): gofmt/vet/tests gate, then trivy
  gate, then GHCR push — tests are still the push gate.
- Cluster-side cutover (DEP-1E–1H) blocked on kube-environment access;
  rollout/rollback runbook: `docs/rehearsal-go.md`.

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
