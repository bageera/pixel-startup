# Pixel Startup v2.0 — Final Delivery and Disposition (2026-12-15)

Mandate: GO-8 final qualification + migration evidence package. v1.8.x
remains the sole operational authority. No push, release, deployment or
production cutover was performed (nor is authorized). STOP after delivery.

## 1. Registered GO-0–GO-8 implementation completion — PASS

All nine gates registered (requirements BEFORE implementation), executed,
gated, and closed with execution + ledger-pin commit pairs:

| Gate | Execution | Ledger | Scope closed |
|---|---|---|---|
| GO-0 | 076d23e | 076d23e | vertical slice (parity battery, prod boot) |
| GO-1 | 83d84b2 (in GO-1 series) | — | organizational persistence + TaskStore parity |
| GO-2 | 83d84b2 (in GO-2 series) | — | delegation + execution chain (foundation) |
| GO-3 | df86669 series | — | reconcile/proposal/discovery + schedules |
| GO-4 | 1f4f73d | 19a0b01 | graph/scene + statics |
| GO-5 | ce440ed | 63c6c94 | negotiation, provider lifecycle, harness probes |
| GO-6 | 2af2d2b | 2f94242 | collection/financial/contacts/email/comms |
| GO-7 | f74eac6 | 5c3e680 | memory palace, health/services, storage, infra |
| GO-8 | 20ab405 + 1f166cd | f22fbad | economics, execution, deployment, migration |

Gates at close: gofmt clean, `go build ./...`, `go vet ./...`, full suite
(`app/tests` 22.9s + `tests/feature` 0.3s), `-race` full — ALL-GREEN, run
twice (pre- and post- root-cause fix). Cross-language goldens green vs
running v1.8.2: collection/contacts/finance, negotiation, memory palace,
focus (byte-pinned, volatiles scrubbed).

## 2. Full v1.8.2 behavioral parity

Independent verdict (census §14): PASS 27 capability rows (8 of them
contract-port live-BLOCKED), UNPORTED 7, Approved SKIP 1. All known
deviations are registered in census §14/§15 (dims key-order byte shape;
`verified:false` upstream quirk; TOCTOU window inherited from v1). Route
envelope/auth matrix parity is test-pinned across every battery, including
fail-closed 401s and deliberate publics.

UNPORTED rows (impact + smallest correction per census §15):
route_projection, context resolution, analysis reuse (+K4 focus),
delegation planning layer, non-financial classification kinds,
G35-B bootstrap API family, (plus the F2-adjacent queue is ported — no
row hidden behind route tests; each UNPORTED names its consumer condition).

## 3. Database migration and rollback qualification — PASS

- Real-copy evidence: a copy of the production v1.8.2 sqlite (schema v11;
  6 tasks, 158 audit events, 17 provider rows) opens in the Go stack,
  forward-migrates no-op (forward-only, version stamping preserved), keeps
  row counts, the first task identifier, provider identities, and payload
  JSON semantics (parsed) intact.
- Rollback = re-point the binary; the schema is additive-only, so the older
  stack reopens the same file (verified: schema_migrations readable, every
  org table present, migrate idempotent).
- Concurrent-write qualification: 4 writers × 10 inserts + WAL readers on
  separate connections with zero locked errors (busy timeout now ACTUALLY
  applied — see §6).
- No competing schedulers or execution engines ever touched the live
  organizational database (synthetic copies only).

## 4. Security qualification — PASS (with one inherited TOCTOU)

- Reservations never presented as measured consumption (usage rows are the
  only measured settlements; failures leave no usage rows).
- No unauthorized cloud fallback: budget-exhausted routing goes to CHO
  review even WHEN an escalation grant exists; tier 3 requires grant + room.
- Credential isolation: env-key references, never values, across every
  adapter and the services route (checked in-battery); probe creds
  synthetic and killed-scope only.
- Trusted-host/reverse-proxy: app layer trusts the edge (v1 parity);
  forwarded-header spoofing changes nothing; the allowlist lives in the
  NetworkPolicy of deploy/pixel-stack-go.yaml (validated offline — NOT
  applied to any cluster).
- Registered inherited finding (documented, not introduced): two
  simultaneous in-flight budget checks share a TOCTOU window in BOTH
  stacks (v1 reads spend outside a write transaction).

## 5. Comparative performance and resource economics — measured, honestly bounded

Same host, synthetic equal envs, CLI-curl probing (process-spawn overhead
bounds the throughput numbers; neither stack was saturated):

| Metric | v1.8.2 (uvicorn) | Go binary |
|---|---|---|
| Startup to first 200 | ≈ 10.0 s | ≤ 2.1 s |
| Idle RSS | 70,560 KB | 27,536 KB |
| /healthz p50 / p95 | 9.0 / 10.1 ms | 8.2 / 9.6 ms |
| /api/presence p50 | 12.6 ms | 8.4 ms |
| /api/config p50 | 8.2 ms | 8.1 ms |
| Sweep rate (8×10, spawn-capped) | 504/s | 399/s |
| Static binary size | (python runtime) | 51,618,018 B |
| Deps | 5 pyproject pkgs + venv | 40 go.mod lines, stdlib-heavy |

No inference executed (model invocation observations: healthy probes only).
Language choice alone is NOT claimed as the result; these are live
workload measurements. The sweep-rate inversion (lower in Go) is the CLI
spawn ceiling, not server capacity — recorded, not argued away.

## 6. Live integration qualification — BLOCKED by mandate (as designed)

All external live legs (IMAP/SMTP, Mattermost HTTP, Chroma, MinIO, infra
providers, OpenClaw gateway execution, local model inference, k8s apply,
image build/push) remain owner-authorization-gated: contracts ported with
injectable transports, synthetic qualification complete, production
construction without env stays honest (503/BLOCKED envelopes — the v1
default). The one root-cause defect closed by this gate: modernc DSN
pragmas need `_pragma=` — WAL + 5-second busy_timeout were silently absent
since GO-0 until now (fixed once in orgstore buildDSN; contention battery
green after).

## 7. Production promotion readiness

NOT READY by mandate design, and honestly so: cutover requires (a) owner
authorization for a rehearsal cutover (the migration corpus
tools/cutover_rehearsal.sh precedent), (b) the §15 parity corrections the
CHO UI will exercise, (c) image build/push. Everything required for the
application swap itself (routes, auth, data continuity, rollback,
deployment manifest, PORT/bind parity) is built and gated. No push,
release, deployment, or cutover occurred. Ledger: commit chain 076d23e →
83d84b2 → df86669 → 19a0b01 → ce440ed → 63c6c94 → 2f94242 → 5c3e680 →
f22fbad → 1f166cd on this branch; v1.8.x untouched and sole authority.
