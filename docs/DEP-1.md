# DEP-1 — v2.0.0-rc.1 packaging and controlled deployment record

Baseline: source `279620a` (GO-9 close `d7bacd2` + packaging). Local commits
only; nothing promoted to 2.0.0.

## DEP-1A — Production package — PASS

- `Dockerfile` (multi-stage): static CGO-off Go build (`TARGETARCH`), alpine
  3.21 runtime, ca-certificates + tzdata, non-root `pixel` (1001),
  `ENV APP_ENV=production SERVER_HOST=0.0.0.0`, `/app/data` volume, `CMD
  ["office"]`. Frontend: vendored v1 built UI (`frontend/dist`, `assets/` art,
  root html) — node build stage dropped (dist committed; source-of-truth still
  the v1 checkout, re-vendor on UI change).
- Excluded via `.dockerignore`: node_modules, .git, data/, *.sqlite3*, tests,
  docs, .env*.
- Target architecture: **linux/amd64** (v1.8.2 backend image is amd64; k8s
  nodes therefore amd64 — local arm64 builds used for qualification only).
- Migrations: org store applies forward-only migrations on first open
  (`orgstore.Default` → `DB.Migrate`, idempotent; 11 versions on fresh volume).
- Graceful termination: framework SIGTERM handler (`serve.go` — shutdown
  timeout 20s; verified exit 0 + "Stopping. Waiting up to 20s…").
- Measurements: image **18,570,388 B** (amd64), binary 37,134,496 B
  (`-s -w`, trimpath), /app on image ≈ 45 MB incl. vendored UI.
- Dependency inventory: 40 direct go modules (`go.mod`), alpine 3.21
  (busybox/ca-certificates/tzdata), vendored v1 UI assets; go.sum pinned.
- Source commit: `279620a`. Image digest: `sha256:bc7ea9f4b62dc38b5a0dae18233f390e43a770837d2f976b89e579013ef8aa23`.

## DEP-1B — Container qualification — PASS (with notes)

Native-arch (arm64 local) isolated runs against a fresh `/app/data` volume:

- Default port 19000 and `PORT=19033` override: 200/200.
- Probes `/healthz`, `/readyz`: 200 (bound `::` dual via SERVER_HOST).
- Frontend delivery: `/`, `/index.html`, `/dashboard.html`,
  `/assets/office-loop.js` → 200.
- Auth: Bearer token gate (bad token 401); dashboard login `{success:true}`
  issues session; `/api/v1/auth/check` with cookie 200.
- Persistence + migration idempotence: restart keeps `schema_migrations` = 11
  and written provider row; no re-apply.
- Idle inference consumption: g35.usage rows = 0 after idle traffic.
- Graceful shutdown: SIGTERM → exit code 0.
- Scan (trivy, vuln+secret): gobinary 0 HIGH/CRITICAL after `x/net@v0.64.0`
  bump (CVE-2026-97044/97047); alpine base 3 HIGH (busybox
  CVE-2026-140044 + 2 pkg CVEs), 0 CRITICAL, secrets none. Base fixes not yet
  released in alpine 3.21 — refresh at rc.2.
- Notes: amd64 emulation under colima segfaults (modernc/sqlite rosetta issue,
  cznic/sqlite#263) — qualification ran native; the amd64 image is verified by
  pull-manifest + scan (real amd64 runtime exercised in DEP-1E onward).

## DEP-1C — Registry publication — DONE

- `ghcr.io/bageera/pixel-startup-go:2.0.0-rc.1` → `sha256:bc7ea9f4…`
- `ghcr.io/bageera/pixel-startup-go:commit-279620a` (immutable source ref) → same digest.
- (A `commit-d7bacd2` tag with the same digest was pushed during iteration;
  treat `commit-279620a` as canonical — the image includes the packaging commit.)
- No `latest` published; no v1.8.2 image touched; no GitHub release.
- Verified via registry manifest inspect + digest readback.

## DEP-1D — Kubernetes preflight — PARTIAL / BLOCKED on cluster access

Recorded from `deploy/pixel-stack-go.yaml` (target state):
- Deployment `pixel-backend-go` (uid 1001, RuntimeDefault seccomp), Service
  `pixel-office` (80→19000, selects the Go backend), NetworkPolicy
  `pixel-default-deny` (ingress from controller/namespace only), PVC
  `pixel-data` 5Gi mounted `/app/data`, rollback deployment `pixel-office-js`
  stays declared (Service no longer selects it).
- Secrets: `pixel-secrets` (DASHBOARD_PASSWORD, PIXEL_SESSION_SECRET,
  PIXEL_API_TOKEN). Read-only hermes-home hostPath for discovery data.
- BLOCKED (needs live cluster access): current live image/digest readback,
  ingress/controller config, existing harness connectivity, and the
  consistent production SQLite backup + restore verification (rehearsal doc
  §1 procedure; volume is remote).

## DEP-1E/1F/1G — BLOCKED on cluster access

The kube environment is not reachable from this host (kubectl → 127.0.0.1:6443
connection refused; no other context). Required next: apply `deploy/
pixel-stack-go.yaml` in the target environment per docs/rehearsal-go.md §2–§12
(isolated copy first, CHO config carryover, outstanding-reservation
reconciliation, then cutover steps 1–8 with single-writer discipline).
Local isolated qualification (DEP-1B) is the qualification gate already passed;
cluster-side dispositions (CHO auth carryover, graph restore, discovery,
email/mattermost, K4 status) remain honestly BLOCKED until run in place.

## DEP-1H/1I — pending

24h observation and final release disposition start only after DEP-1F cutover.
Rollback: docs/rehearsal-go.md §12 — never restart Python inference while
unresolved Go reservations/uncertain liabilities remain outstanding.
