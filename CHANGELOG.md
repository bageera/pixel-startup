# Changelog

GO line ledger lives in `docs/` (one `GO-N.md` per mandate); this file tracks
user-visible changes only, [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) style.

## [Unreleased]

## [2.2.x] — 2026-12-27 through 2026-12-31

### 2.2.10 — email.send: approval-gated external email (2026-12-31)

- **`email.send` (G13 comms, executor registry):** `RequiresApproval: true`,
  adapter `email_compose`, scopes `mail.send` + `company`. Compose returns
  `pending_approval` drafts (Nocturnal letterhead applied); send requires an
  owner-approved draft (`status: approved`, `by:` set) plus the
  capability-level approval row; replay dedup per `draft_id`.
- **Transport:** `net/smtp` STARTTLS submission built from the pod's
  `EMAIL_USER`/`EMAIL_PASSWORD` env (`SMTP_HOST` override; default
  `mail2.nocturnalinc.com:587`). A server that does not offer STARTTLS is
  refused (no plaintext auth path). Absent env = nil transport = honest
  BLOCKED sends; compose still returns drafts.
- **Statics 404 fix:** repo umask (640) rode 'COPY . .' into the image as root:root - the pixel runtime user could not read /app/index.html, frontend/dist/*, or assets (visual office 404 under the Go backend since cutover). All runtime static COPY lines now use --chown=pixel:pixel.

### 2.2.9 — office-native email archive & sort (2026-12-31)

- **`email.archive`** — first write surface: mark-read/mark-unread/move/copy
  explicit message ids on one office account (id-scoped writes only).
- **`email.classify`** — read-only census + rule-scored buckets per account.

### 2.2.8 — synchronous result persistence + model selection fix

- **Result writeback (the final mile):** `dispatchTask` in `delegation.go`
  previously discarded the terminal state and output from the synchronous
  chat completions response — only `taskId` was extracted, leaving tasks
  stuck in `dispatched` forever. On pod restart the in-memory results cache
  was wiped, making `task.result` return "no recorded execution". Now: after
  dispatch acknowledgment, if the submit response carries a terminal state
  (completed/failed), the legal arc (dispatched → running → completed/failed)
  is walked, the result is persisted to `task_results`, and the completion
  is audited. `last_native_state` reflects the actual native state instead
  of a hardcoded `dispatched`.
- **Model selection in `task.submit`:** the OpenClaw execution handler
  picked the first model from `/v1/models` (bare `openclaw`, which returns
  400 Bad Request) instead of honoring `OPENCLAW_DEFAULT_MODEL`. Fixed to
  prefer `o.DefaultModel` before falling back to the probe list.
- **E2E verified:** dispatch → completed → result persisted → retrievable
  via `GET /api/v1/delegate/{task_id}/result`. Full execution loop proven
  end-to-end.
- **Env:** `OPENCLAW_DEFAULT_MODEL` deployment env var added (default:
  `openclaw/charon`).

### 2.2.7 — messaging.post native execution + subject panic fix

- **`messaging.post` added to executor registry:** the federation manifest
  declared `messaging.post` but the executor's fail-closed registry had no
  entry — every attempt returned 403. Added registry entry + `comm_post`
  adapter wired in `DefaultRuntime` from `MATTERMOST_*` env. The office can
  now self-authorize outbound Mattermost posts end-to-end.
- **Three-gate authorization ladder fixed:** (1) grants in
  `authorization_context` expanded to include `messaging.post`; (2)
  capability `Scopes` extended with `company` operational lane; (3)
  employee `operational_scope` must match — all three gates now pass.
- **Subject slice panic fix:** `MattermostAdapter.Post` clipped subject to
  ≤40 chars then unconditionally sliced `subject[:120]` — panicked on short
  subjects after delivery (message went out, but executor returned 500).
  Removed the second slice.
- **Same-tag rebuild trap documented:** k3s + `IfNotPresent` + rollout
  restart does not reliably flip to a rebuilt same-tag image. Use distinct
  tags (e.g. `2.2.7b`) and `kubectl set image` to force the swap. Verify
  via imageID compare (deployment vs `ctr images ls` vs pod imageID).
- **MinIO probe false-positive guard:** `MinioStorage.Probe()` treated
  connection failure (status 0) as `online:true` — the slot could show
  "qualified" without any real connection. Guard added for 2.2.8 tree.
- **Version endpoint truthful:** Dockerfile ldflags bumped from hardcoded
  `2.2.0` to the real build version.

### 2.2.6 — GitLab slot mapping + Rundeck token rotation

- **GitLab API wired via `github` provider slot:** `GITHUB_URL` pointed at
  `gl.theblacktech.com/api/v4`; stock `/user` probe hits GitLab API v4.
  Config-only, no rebuild. `github` provider: candidate → qualified.
- **Rundeck token rotated:** office + gateway both on owner-provided token;
  old shared gateway token revoked. Office can list jobs across all 3
  Rundeck projects (HomeLab 24, Blacktech 52, Nocturnal 21).
- **MINIO endpoint repointed** to wakanda:9000 (was dead gamma NodePort
  30900). Round-trip put/get/delete verified on `pixel-artifacts` bucket.

### 2.2.5 — provider probe ladder + email accounts

- **Paperless/Nextcloud provider probes** added to the boot registry with
  evidence-gated promotion.
- **`jb` email account** added to the accounts slice in `adapters.go`
  (was missing from the `v221-build` branch; `feat/email-jb-account` had it
  but was never merged). Cross-domain address resolution via
  `EMAIL_JB_ADDRESS` env var.
- **Stale task cleanup:** 6 ghost rows from offline-gateway dispatches
  deleted via scale-0/DB/scale-1 procedure.

### 2.2.0–2.2.4 — AI routes, single backend, letterhead

- **AI routes live:** `/api/ai/status` returns `{available: true, model}`;
  previously 404 on 2.1.x.
- **Pixel legacy Node husk removed:** single Go backend deploy.
- **Email letterhead:** branded HTML + plain-text template
  (`internal/pixel/comms/letterhead.go`) with `ComposeWithLetterhead()`;
  `email.compose` adapter wired in `EmailAdapter.Invoke`.
- **Security fixes (PR #5):** otel 1.47→1.48, vgpu 0.6→0.7.1, @modelcontextprotocol/server
  override 2.0.0→2.6.0. npm audit 2 high→0.
- **README two-layer docs + onboarding runbook** shipped (commit `4c51565`).


### Security hygiene (dependabot remediation)

- **Retired the v1 Python compat tree from ** — 
  (63 files), ,  and  leave the
  default branch; the  tag keeps the full tree and the
   workflow keeps publishing v1 backend images from 
  tags (trigger unchanged). Closes the pip alert class from Dependabot; the
  deployed Go v2 runtime is unaffected (single static binary + prebuilt
  assets — no Python or npm dependencies in the running image).
- **Added ** — ecosystems: npm (root), npm
  (), gomod, github-actions; weekly schedule with grouped
  minor/patch PRs so future alerts arrive batched.
- **Refreshed npm lockfiles** (root and ) via
  registry resolution only; leftover version-bound alerts will resolve as
  grouped Dependabot PRs on top of this.
- Exposure note: the open alert set (1 critical / 3 high / 6 moderate /
  25 low) maps to build- and dev-context manifests; CI
   trivy gate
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
