# Pixel Startup — Go

Go port of the Pixel Startup office (v2.0 line), built on
[Laravel for Go](https://laravel.com/go/docs) with an Inertia + React +
TypeScript frontend. Ports the v1.8.x Python office 1:1 — organizational
store, budgets, delegation, negotiation, schedules, classification, context,
analysis and route projection — with verified backwards-compatible SQLite.

## Status

- **Deployed:** `pixel-startup-go:2.2.9` on gamma k3s (pod `pixel-backend-go`,
  namespace `pixel-office`). Version endpoint truthful.
- GO-0…GO-9 closed; implementation baseline `d7bacd2`; packaging DEP-1
  → `ghcr.io/bageera/pixel-startup-go:2.0.0-rc.1`.
- **Execution loop proven end-to-end:** dispatch → execute → record →
  retrieve (E2E verified 2026-12-30). The office can run tasks, persist
  results, and report them back autonomously.
- Ledger: `docs/GO-*.md`; census + dispositions: `docs/census.md`;
  packaging/rollback: `docs/DEP-1.md`, `docs/rehearsal-go.md`.
- Rollback authority: the v1.8.2 Python deployment (`../pixel-startup`).

## Deployment

See `docs/DEPLOYMENT.md` — Helm chart (`deploy/pixel-office`), the local
build-import lane, CI/GHCR lane, secrets inventory, and post-deploy
verification (including the capability-grant + binding_id gotcha).

## Layout

- `main.go`, `bootstrap/` — app options, drivers, migrations registration.
- `routes/`, `handlers/`, `internal/pixel/` — API surface (`/api/v1/*`,
  `/healthz`, `/readyz`) and the office engine (orgstore, office economics,
  reconcile, negotiation, organalysis, orgcontext).
- `resources/`, `public/` — Inertia pages and built assets; `frontend/dist`
  + `assets/` carry the vendored v1 office UI.
- `tests/` — feature, parity, reservation and bidirectional-compat batteries.

## Commands

- Test: `env -u PYTHONPATH go test ./tests/ -count=1` (race: add `-race`).
- Vet / format: `go vet ./...`, `gofmt -w .`
- Frontend: `npm run ci` / `npm run build` / `npm run types:check`.
- Run: `go run .` — port 19000 (`PORT` / `SERVER_HOST` to override); data in
  `PIXEL_DATA_DIR` (default `./data/pixel_startup.sqlite3`, migrates on boot).
- Container: `docker build --platform linux/amd64 -t office .` (multi-stage
  `Dockerfile`, non-root, `/app/data`, `/healthz`, `/readyz`).
- CI: `.github/workflows/go-image.yml` — gofmt/vet/test gate → trivy gate →
  push to GHCR (tags `commit-<sha>` and semver for `v*`; never `latest`).

## Env

`APP_ENV`, `PORT`, `SERVER_HOST`, `SESSION_DRIVER=cookie`,
`PIXEL_API_TOKEN`, `DASHBOARD_PASSWORD`, `PIXEL_SESSION_SECRET`,
`PIXEL_DATA_DIR`, `HERMES_HOME`,
`OPENCLAW_GATEWAY_URL`, `OPENCLAW_GATEWAY_TOKEN`, `OPENCLAW_DEFAULT_MODEL`
— real values via secret / deployment env
(`deploy/pixel-stack-go.yaml`, secrets `pixel-office-secrets`,
`pixel-provider-keys`, `infra-creds`, `email-creds`).


## Two-Layer Operation (Default vs. Adapter-Equipped)

Pixel Startup runs in two layers. Layer 1 is the baseline; layer 2 activates
per company at deploy time — no company-specific values ever live in source
(URLs, tokens, names live only in env vars, k8s secrets, and pixel-config).

### Layer 1 — Default deploy-and-run (no adapters)

The office is fully functional as an organization with zero integration
env vars. `go run .` (or the container) boots with:

- Org store migrated, employees/tasks/capabilities/federation manifest live
- Full API surface: `/api/v1/*`, `/healthz`, `/readyz`, dashboard
- Every provider row present but `candidate` (registered, never verified)
- Capability execution returns honest 403s; email legs return 503
  "unconfigured"; comms/storage/automation adapters refuse — not silently,
  with named reasons (no live-qualification-from-stubs)

Use this layer for development, tests, and any company that only wants the
organizational engine before wiring its services.

### Layer 2 — Adapter-equipped deployment

Provision env vars through secrets (`pixel-provider-keys`, `infra-creds`,
`email-creds`, `litellm-key`) and restart the pod. Boot-time evidence probes
fire per provider and promote `candidate → qualified` on `{"online": true}`.
Once qualified, the office operates its integrations:

- **Email** — live IMAP collection across all configured accounts;
  composition wraps the letterhead template; CHO-gated send
- **Mattermost** — posts by channel ID against the channel allowlist
- **Object storage** — bucket round-trips (S3-style, SigV4)
- **Rundeck** — job discovery/status against the automation hub
- **LLM / analysis** — LiteLLM-backed AI routes (`/api/ai/*`)

## Workflow (tasks, delegation, approvals)

1. **Dispatch** — `POST /api/v1/capabilities/execute` with `capability`,
   `binding_id`, `employee_id`, `request_key` (idempotency; reuse replays
   the old task), `scope` (must be in the capability's allowed scopes),
   and a capability-specific `payload`.
2. **Delegation gate** — `delegate.openclaw.task` creates a plan; owner
   reviews via `/api/v1/delegate/{task_id}/plan|review|result`; plan-review
   notifications post to `MATTERMOST_NOTIFY_CHANNEL`. The OpenAI-compatible
   chat completions surface is **synchronous** — the terminal state and
   output arrive in the `task.submit` response and are persisted immediately
   (dispatched → running → completed/failed, result written to
   `task_results`). No background retrieval worker is needed for
   single-turn synchronous dispatches.
3. **Approvals** — CHO-gated capabilities (`email.send`,
   `synthetic.restricted.write`, `vault.credential.op`) require an approved
   row in `capability_approvals` (attribution via `CHO_IDENTITY`).
   Read-only capabilities execute without approval.
4. **Reconcile** — `/api/v1/tasks/{id}/reconcile` handles known native
   states; unknown states must be cleaned at the DB (the queue API is
   authoritative for fresh task state).

## Communication

- **Federation ownership** (federation manifest): `email.send` and
  `email.classify` are `openclaw`-owned (harness does retrieval/parse/draft/
  delivery; Pixel receives events + approvals). `messaging.post`
  (→ `comm.post`) and `memory.share` are `pixel`-owned — the office
  self-authorizes and routes outbound comms itself.
- **`messaging.post` payload** — `{channel, text, correlation_id}`; channel
  must be in `MATTERMOST_CHANNELS` (allowlist, posts by channel ID).
- **`email.compose` payload** — `recipients[]`, `subject`, `body`, plus
  `report_type` / `summary` / `cta_url` / `cta_label`, which feed the
  branded letterhead wrapper (`internal/pixel/comms/letterhead.go`) before
  draft creation; plain-text fallback travels alongside.
- Plan-review and completion signals target `MATTERMOST_NOTIFY_CHANNEL`.

## Onboarding

**Employees (binding verification)** — one call per agent:

```
POST /api/v1/office/onboard
{"employee_id": "employee.<name>", "display_name": "...", "harness": "openclaw",
 "native_agent_id": "openclaw/<agentId>", "harness_instance_id": "...",
 "sprite_id": "...", "grants": ["delegate.openclaw.task"]}
```

Upserts the employee, creates the binding, verifies it, and sets lifecycle
in one step. Harness prerequisites: gateway chatCompletions endpoint enabled
and `trustedProxies` narrowed to loopback (the adapter probes
`GET /v1/models`). `OPENCLAW_DEFAULT_MODEL` must be set to a valid
model id (e.g. `openclaw/charon`) — the first entry in `/v1/models`
(bare `openclaw`) returns 400 on chat completions. Capability
execution requires `binding_verified=true`.

**Providers (boot-time promotion only — no runtime promote API):**

1. `InfraProviders()` entry in `internal/pixel/office/adapters.go`
   (id, capabilities, URL env, token env)
2. Probe switch in the same file: `probePath` + auth headers
   (Bearer / Django Token / Rundeck header / public) + `probeAcceptAuthErrors`
3. Category mapping in `BootRegistry()` (`internal/pixel/office/registry.go`)
4. Probe wiring: all infra providers get `probe = p.Probe`
5. Env vars: patch k8s secret (base64 values) + wire deployment via
   `secretKeyRef`
6. Build + deploy: `docker build --platform linux/amd64` → save →
   `k3s ctr images import` → `kubectl set image` → `rollout status`
7. Verify promotion via `GET /api/v1/office/state`; if still candidate,
   check env presence in-pod, reachability from the pod, header scheme

Deploy hygiene: record image digests at deploy time, and treat a provider's
`qualified` row as registration — probe the lane (real round-trip) before
trusting it for capability execution. Use distinct image tags per build
(k3s + `IfNotPresent` + same-tag rebuild does not reliably flip the image).
