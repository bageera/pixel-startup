# GO-8 — Deployment + operational qualification and final census dispositions

Baseline: 5c3e680 (GO-7 accepted). Authority: v1.8.x sole production
authority; no push/release/deploy/cutover; no live-qualification claims from
stub adapters or socket probes.

## GO-8.0 — Registered requirements (before implementation)

| Req | Source | Pins |
|---|---|---|
| R1 PORT configuration | config.py:59 (`port: int = 19000`), main.py uvicorn bind | PORT env honored: bootstrap maps PORT→SERVER_PORT for the framework binder only when PORT is set or default parity required (SERVER_PORT unset → 19000, v1 default); verified by live boot on a non-default port + recorded default |
| R2 trusted-host allowlist | bootstrap/app.go:41-49; deploy/pixel-stack.yaml NetworkPolicy | v1 never validated Host (edge owns routing): TrustHosts stays `*` at the app layer; the edge allowlist lives in the deployment manifests (`deploy/pixel-stack-go.yaml` NetworkPolicy + Service mirroring v1's) — registered DEVIATION-BY-WIRING not code |
| R3 reverse-proxy trust | v1: none (uvicorn --proxy-headers default off; FastAPI no X-Forwarded handling) | Go: no added proxy middleware beyond TrustHosts `*`; evidence: header pass-through behavior pinned by the 401/200 envelope battery (no behavioral delta) |
| R4 native OpenClaw execution adapter | harnesses/openclaw.py:1-196 (full) | OpenClawExecution port: probe_models (/{id} in /v1/models; ["state" quirk preserved in the negotiation adapter — NOT here]), _execute single-turn chat (state machine failed/completed + exact error strings "gateway unreachable: %s"...), invoke (gateway.health/agent.discovery/task.submit/task.result envelopes, results cache, WS_ONLY_OPERATIONS (session.status, task.cancel, activity.observe, native_agent.discover) → supported:false with the documented refusal reason, "unknown operation"); live leg injectable; production-without-env honest |
| R5 pre-inference budget + model qualification | capabilities/models.py:1-239 + reconcile.py WS deferral | record_qualification (held-out metrics vs PRE-DECLARED thresholds; failed quals are evidence never eligibility), qualified_model (responsibility-specific, expiry honored), charge (usage ledger uid `usage.`+sha(ref|tier|tokens|scope), idempotent already_settled, policy gate `budget exceeded: needs N, room R` — the charge IS the reservation), route_semantic M5 ladder (reuse/tier-1/deterministic/host-pressure deferral/no-qual CHO review/"resource_budgets is None: None means NOTHING, not unlimited (M6)"/budget-exhausted/escalation-authorized-3/qualified-local) |
| R6 office decision views | capabilities/budgets.py:1-128 + focus.py:1-225 | budget_view (sectioned ledger, basis never merged, invoice_received→invoices, missing_information honest rows, coverage basis_counts), organizational_focus/build_focus + accept_focus routes (cho-pending, due dates, evidence refs) + work_life_balance projection (CHO-only) |
| R7 k8s deployment compatibility | deploy/pixel-stack.yaml:1-125 | deploy/pixel-stack-go.yaml mirroring: same PVC/Service/NetworkPolicy shape, containerPort 19000, /healthz probes, runAsNonRoot + seccomp, one read-write PVC mount, hermes-home read-only hostPath, preStop drain; NO cluster apply (no deployment) |
| R8 cross-process SQLite contention | GO-0 driver (WAL+FK+5s busy) | test: two processes/connections issuing BEGIN IMMEDIATE writes concurrently → both commit, no `database is locked` (busy timeout), WAL readers don't block the writer |
| R9 credential isolation + sanitized telemetry | GO-1..GO-7 adapter contracts | grep-audit: no env VALUES in logs/responses/records (keys only); the redaction convention pinned by the adapter battery; sanitized telemetry = provider_records rows carry states, no secrets in payload |
| R10 database compatibility + registered byte deviation | GO-6 Marshal parity + GO-5 dims | stored-byte compare: GO-6/GO-7 python-spaced columns byte-match; the REGISTERED deviation = GO-5 negotiation `dimensions`/`verification` column key order (Go sorted vs python dict construction order — semantic values byte-equal via parsed compare; listed in the census with a store-side note); migration version + `git switch` rollback procedure documented |
| R11 migration + rollback integrity | GO-0 forward-only migrations | `laravel migrate` + version stamp evidence; rollback = re-point binary at the previous execution commit (git rollback), migrations forward-only (v1 parity) |
| R12 static asset + frontend parity | GO-5 statics + dist | index/dashboard/assets serve parity (already pinned); no new frontend |
| R13 comparative measurements | both stacks live | startup wall-clock, idle RSS, /healthz latency, scene GET + graph GET + negotiate POST latency p50/p95 over equal synthetic DBs; python (uv run uvicorn) vs Go binary; recorded in the ledger |
| R14 container image + dependency comparison | Dockerfile.python vs go.mod/pyproject | image build NOT performed (no deploy); evidence = dependency manifest comparison + static binary size; registered |

## Census dispositions (master matrix, finalized at GO-8 close)

- route_projection, context resolution (context.py), analysis reuse
  (analysis.py), recurring responsibilities, configuration proposals
  (proposals.py), delegation (delegation.py), classification models:
  UNPORTED-by-register (no route consumer in the frozen v1 census; each
  listed with its v1 source + consumer analysis in census.md v2 rows).
- budget/focus/work-life + model qualification + economic routing: PORTED
  this gate (R5/R6).

## Deferrals carried

- Live OpenClaw gateway execution, k8s apply, image build/push: BLOCKED
  (no deploy authorization). WS-RPC refusal semantics PORTED (R4) — the
  GO-5 name-carrying deferral closes here.
- No new features beyond R1–R8 code; R9–R14 are evidence tasks.

## Evidence log

- R1 PORT: main.go aliases PORT→SERVER_PORT (framework binder reads SERVER_PORT;
  bare `PORT` had been silently ignored since GO-4 — the boot probe caught it).
  Live boot (APP_ENV=production, synthetic creds, temp data dir, killed after):
  PORT=8123 → `http://127.0.0.1:8123` healthz/readyz 200; no PORT →
  `http://127.0.0.1:19000` healthz 200 (v1 default parity, config.py:59).
  Forwarded-header spoofing (`X-Forwarded-For/Host`) flips nothing — identity
  stays the bearer/session cookie.
- R2/R3 trusted-host: app-layer TrustHosts stays `*` (v1 never validated the
  Host header; the edge owns it) — the allowlist lives in the k8s NetworkPolicy
  of deploy/pixel-stack-go.yaml (ingress `from: []` = edge/same-namespace only).
- R4 OpenClaw (`TestOfficeOpenClawContract`): gateway.health/agent.discovery
  envelopes, task.submit→_execute single-turn (model resolution: explicit →
  default → first listed), task.result single-shot sync, WS-ONLY refusals
  exact strings, "unknown operation", failed-HTTP state machine ("gateway
  HTTP 500"/auth rejected), non-JSON-body failures. Results cache is
  in-process: a fresh adapter instance must NOT see prior executions
  (restart limitation pinned; the cache is correlation aid, never
  authoritative execution evidence).
- R5 economic layer (`TestParityBatteryFrameworkEconBudgets`): budget
  authorization precedes any usage row (THE RESERVATION IS THE CHECK);
  the usage row IS the measured settlement (tokens/tier/scope, measured);
  uncertainty preserved on failures (no usage row, no invented consumption).
  Duplicate ref fits room → `already_settled`; overdraw →
  `budget exceeded: needs 80, room 70`; boundary (room == need) settles a NEW
  ref (uids are per-ref|tokens in v1 — reproduced); sequential
  distinct-ref serialization verified; TOCTOU window for simultaneous
  in-flight calls exists in BOTH stacks (v1 reads spent outside a write
  transaction) — registered as inherited, not introduced.
  Route ladder: reuse(0)/deterministic(1)/backpressure(2, host pressure)/
  no-qual CHO review/`None means NOTHING` CHO review/budget-exhausted CHO
  review (even WITH an escalation grant — no unauthorized cloud fallback)/
  escalation tier 3 only with grant + room/tier 2 local without.
  Qualification: pass/fail_thresholds (missing metric fails, name reported),
  failed quals are durable evidence (status failed + qualification failed_
  thresholds) but never eligible; expiry removes eligibility (today="" keeps
  expiry honored — v1 semantics); charge idempotency by usage id.
- R6 focus surface: cross-language golden GREEN vs running v1.8.2
  (overdue G31 commitment fixture, byte-pinned items/policy);
  /api/v1/org/focus 422 scope; accept refusals (`acceptance changes
  nothing` for non-actionable + unknown; overdue CHO commitments are
  non-actionable by v1 design). Budget view: `verified` is ALWAYS false in
  v1 (budget_view reads `status`, a column financial_signals never carries)
  — reproduced verbatim, documented as a registered upstream quirk.
- R7 deployment: deploy/pixel-stack-go.yaml (5 docs, YAML-parsed + structure
  checks: containerPort 19000, /healthz+/readyz probes on the go deployment,
  runAsNonRoot 1001, seccomp RuntimeDefault, one RW PVC mount, readonly
  hermes home, preStop drain; node image retained as rollback label the
  Service does not select) — NOT applied to any cluster.
- R8 contention (`TestSQLiteContention`): 4 goroutine-writers × 10 inserts +
  WAL readers on separate connections — zero locked errors after the DSN
  fix. ROOT-CAUSE DEFECT FOUND: orgstore's `busy_timeout(5000)` and
  `journal_mode(wal)` were never applied (modernc requires the `_pragma=`
  DSN form) — every connection silently ran WITHOUT WAL and WITHOUT a busy
  timeout since GO-0. Fixed once in buildDSN; all batteries re-run green.
  (This is the single schema/driver correction of the gate; no behavior
  pins change elsewhere.)
- R9 credential isolation: services route body checked for absent secrets;
  probe env values never logged; synthetic creds only in command lines of
  killed processes.
- R10/R11 migration + rollback (`TestMigrationV1Continuity`,
  `TestRollbackProcedure`): a COPY of the production v1.8.2 sqlite (schema
  v11, 6 tasks, 158 audit events, 17 provider rows) opens, forward-migrates
  no-op, keeps row counts + first task identifier + provider identities +
  payload JSON semantics intact; rollback = re-point the binary (read +
  re-migrate the SAME file is a no-op — additive-only schema). Recorded
  deviation (census §5): GO-5 negotiation `dimensions`/`verification`
  columns store json.Marshal (sorted, stable) vs python dict-construction
  order — parsed-equal, hashes that depend on those COLUMNS' byte shape
  recompute identically in the Go stack (hashes are always computed from
  Go's marshaller on the Go side; v1 never re-hashes stored bytes).
- R13 comparative measurements (equal synthetic envs, CLI-curl probe;
  concurrency capped by process spawn overhead — both stacks are I/O idle):
  startup: v1 ≈ 10.0 s (uvicorn + lifespan provider probes) vs Go ≤ 2.1 s
  to first 200 on /healthz. /healthz p50 9.0 vs 8.2 ms, p95 10.1 vs 9.6.
  /api/presence p50 12.6 vs 8.4. /api/config p50 8.2 vs 8.1. Idle RSS
  70,560 KB (python) vs 27,536 KB (Go). Healthy-request sweep: v1 504/s,
  Go 399/s with per-request CLI spawning (upper-bounded by curl startup;
  both stacks far from saturation). Model invocation observations: none —
  no inference executed (no local model host qualified; gateway health only,
  honest probe shapes). Telemetry: Go emits the same structlog-shaped
  provider transitions; v1 identical shape during its boot (verified in the
  v1 boot log vs the Go boot log side by side).
  R14 image/dependency comparison (no builds/pushes): Go static binary
  51,618,018 B self-contained; the v1 python runtime = pyproject deps
  (fastapi, uvicorn[standard], pydantic, pydantic-settings, httpx) + uv venv
  footprint; base images untouched (no rebuild authorized). Go mod direct
  lines: 40 (framework + modernc driver; stdlib-heavy surface). Language
  choice alone is NOT the measured claim: the deltas above are live
  workload measurements on the same host.

## Verdict

GO-8 CLOSES — deployment, migration, rollback, security and economics
qualified; the one root-cause correction (DSN pragmas) fixed and re-gated;
PORT parity restored; no features added; registered deviations carried to
census §14/§15. Execution commit + gates: gofmt clean, build, vet, full
suite + race ALL-GREEN after the fix (2026-12-15 run); goldens: focus
(+ collection/contacts/negotiation/memory from prior gates) all green vs
running v1.8.2.

## R7 — openclaw_gateway boot wiring + health registry row (registered 2026-12-21, before implementation — owner directive: "OpenClaw adapter added in go")

The GO-8 R4 execution adapter (office/openclaw.go, openclaw.py:1-196 byte
contract) was built and battery-pinned but NEVER wired at boot: the health
services surface carries no `openclaw_gateway` row (live v1 emits one —
candidate/configured-true/connected-false/observed-null) and the capexec boot
registry serves only the refusal stub, so a fully provisioned gateway still
refuses real execution. R7 wires what exists; no adapter behavior changes.

- **R7-c1** office BootRegistry gains the openclaw_gateway row: category
  `agent_harness`, implementation `python` (the v1 row's byte DATA —
  comms_email_read precedent; the state() "go"→active rule must NOT fire),
  endpoint `OPENCLAW_GATEWAY_URL` else default `http://127.0.0.1:18789`
  (openclaw.py:51 — endpoint non-nil ⇒ the health row's configured:true,
  always, like v1), capabilities `[gateway.health, agent.discovery,
  task.submit, task.result]`, priority 10, Configured true, Probe nil ⇒
  state stays `candidate`, observed null. Sorted row set grows by one.
  — TestOfficeOpenClawGatewayRow (office_test row battery updated 14 rows).
- **R7-c2** provider_records sync carries the row (category/implementation/
  endpoint/capabilities/priority, stored state candidate). No count pins
  break (migration_test uses before/after invariants). — TestOfficeOpenClawGatewayRow.
- **R7-c3** capexec HonestBootRegistry: `OPENCLAW_GATEWAY_URL` set ⇒
  InvokeProvider("openclaw_gateway", op) flows through the REAL R4 adapter
  (openclaw.py:121-196Invoke contract; token optional per openclaw.py:53);
  unset ⇒ byte-stable refusal {"supported": false, "reason": "gateway
  offline (OPENCLAW_GATEWAY_URL unset)"}. B1 stays where it lives: the
  bootstrap/delegation blockers (URL+TOKEN both provisioned) gate the
  dispatch leg and are UNTOUCHED — handler-level config mirrors the ADAPTER
  contract (URL only, token optional), not the live-leg authorization.
  — TestOpenClawBootWiring (unset refusal; injectable transport through
  a second HonestBootRegistry ctor arg).
- **R7-c4** Live-socket probe of the production-env binary: /healthz +
  /api/v1/health/services (APP_ENV=production boot; TrustHosts caveat) show
  the row; with no gateway env the row is candidate and InvokeProvider
  refuses honestly. — TestTestmainProductionProbe recorded in evidence.
- **R7-c5** Cross-language golden: the health row for openclaw_gateway is
  compared field-by-field against the LIVE v1 row (uv run, health.py:30-46
  shape) — same six keys, same values modulo live endpoint default.

## R7 evidence log — commit (this commit)

- Files: internal/pixel/office/openclaw.go (OpenClawLiveTransport — production
  InfraTransport, Bearer-when-token, 60s window), internal/pixel/office/registry.go
  (CatAgentHarness + openclaw_gateway row: implementation "python" = v1 row
  byte data, endpoint env-or-default per openclaw.py:51, no boot probe),
  internal/pixel/capexec/executor.go (HonestBootRegistry: env-configured
  OPENCLAW_GATEWAY_URL = real GO-8 R4 adapter as the registry handler; absent
  URL = byte-stable refusal — B1 untouched at bootstrap/delegation),
  handlers/pixel/cap.go unchanged in behavior (same call, now env-aware).
- Batteries: tests/office_test.go health row battery (14-row floor + openclaw
  row shape: candidate/configured-true/connected-false/observed-null/category
  agent_harness); tests/openclaw_boot_test.go NEW — TestOpenClawBootRefusal
  (byte refusal), TestOpenClawBootLiveLeg (httptest gateway: probe 2 models,
  single-turn chat submit → completed/cached, task.result, WS-only + unknown
  refusals byte-equal), TestOpenClawBootOfflineConfigured (configured URL,
  dead listener: honest "gateway offline", never the stub reason),
  TestOpenClawGoldenPython (cross-language: the health row field-by-field vs
  live v1 _register_openclaw + health.py:30-46 projection via uv run).
- Command evidence: gofmt clean; `go build ./...` PASS; `go vet ./...` PASS;
  full `go test ./...` ok 23.2s; solo battery run 0.46s PASS ×4.
- R7-c4 live-socket probe (production env): APP_ENV=production boot on
  :19099, PIXEL_DATA_DIR=tmpdir, token env; /healthz 200 ok;
  /api/v1/health/services lists openclaw_gateway {state candidate,
  configured true, connected false, observed null, category agent_harness}
  in the sorted 15-row set (server killed after probe).
- Census/env effect: openclaw_gateway row now appears in health/services +
  provider_records sync (v1 parity restored; previously MISSING rows — the
  GO-7-era battery floor was 13 and did not catch the gap; recorded as the
  census §14 correction: the row set is pinned ≥15 + by-ID assertions).

R7 CLOSES — P0 row 1 of the owner's OpenClaw gap table done; the adapter is
wireable live (OPENCLAW_GATEWAY_URL(+TOKEN) envs), the health row is
v1-parity, and the honest refusal stays for unconfigured boots.

## R8 — hermes_home boot row (registered 2026-12-21, before implementation; owner gap-table P0 row 2)

The negotiation-side hermes filesystem probe (gateway_state.json +
runtime/active_sessions.json, ALL additive facets D7/E2/E5/F4/F6/G37-E2 +
EOL-1A identities) already exists — ported and battery-pinned at G35/EOL-1A.
The boot REGISTRY row was missing: health/services carried no hermes_home
row (live v1 emits one) and the harness stayed invisible to the health
surface. R8 wires the existing probe; no new probe code.

- **R8-c1** office BootRegistry gains the hermes_home row reusing
  negotiation.NewHermesFromEnv (shared seam, no duplicate implementation):
  category agent_harness, implementation "python" (v1 row byte data),
  endpoint str(home) ALWAYS set (v1 main.py:493; ~default .hermes parity),
  capabilities [gateway.health, session.status, profile.discovery], priority
  10, Configured true, Probe = the shared adapter's Probe. State promotion
  is EVIDENCE-GATED by the existing state() rule: qualified only on probe
  online (gateway running or live session), else candidate.
- **R8-c2** health/services observed rides the same probe per call
  (v1 health.py:48 pattern), as the row's probes-map entry.
- **R8-c3** V1 liveness knob: PIXEL_HERMES_LIVENESS=file trusts the lease/
  gateway files as evidence (hermes.py:41-52 — Docker-VM pid noise); the
  knob is read at the SHARED adapter, so negotiation/collect/health all
  inherit it in one place.
- **R8-c4** Batteries: row offline (empty home: candidate/configured/
  observed.online false), row qualified (fixture gateway+live pid test-pid:
  qualified/connected, facet keys present), file-liveness (dead pid counts
  under file mode), cross-language probe-dict golden vs live v1
  HermesHomeAdapter (13 keys DeepEqual). TestHermesBootRow* +
  TestHermesGoldenPython (tests/hermes_boot_test.go NEW).
- **R8-c5** Live-socket production-env probe: :19099, APP_ENV=production,
  HERMES_HOME=real home → hermes_home QUALIFIED/connected with the
  14-key observed dict (gateway running, live session); openclaw_gateway
  row parity held (candidate/observed null).

R8 CLOSES — owner gap-table P0 row 2; both P0 rows now live.

## R9 — provider boot probes (registered 2026-12-21, before implementation; owner gap-table P1 row 3)

The registry rows carry probes but the LIVE transports are missing: litellm and
chromadb cannot promote even when their envs are configured (no production
HTTP leg — the injectable transports are synthetic-only), the 8 infra rows all
fire a dead /health probe the way v1 does NOT (v1: only LiteLLMProvider has a
probe method — infra.py:190 — every other infra row is an honest candidate
FOREVER), the v1 `email` comms_external row is missing from BootRegistry, the
mattermost row carries only half of v1's capabilities, and the health/services
observed-map deviates from v1's probe-existence rule (health.py:45-50: observed
rides rows whose handler HAS .probe — never health()).

- **R9-c1** ChromaMemory production leg: with CHROMA_URL configured and no
  injected transport, Health() performs the real request (GET /api/v2/heartbeat,
  Bearer-when-token, Content-Type json, 5s timeout per CHROMA_TIMEOUT_SECONDS
  default), v1 status normalization unchanged. Boot registry row state flips
  qualified on {"online": true}. — TestChromaProbeLeg (httptest heartbeat).
- **R9-c2** InfraProvider production legs: GET transport (4s, Bearer-when-token)
  for health/invoke; POST transport (30s, CHAT_TIMEOUT_SECONDS) for chat.
  litellm probe = GET /health/liveliness, 200 ⇒ online, body never parsed —
  the other 7 infra providers lose their Probe (v1: no probe method). Alias
  ladders LITELLM_URL|LITELLM_API_URL, LITELLM_TOKEN|LITELLM_API_KEY; model
  ladder payload.model→LITELLM_MODEL→glm-5.3-flash (infra.py:229). —
  TestLitellmProbeLeg, TestInfraCandidateParity (odoo with a live /health stays
  candidate: no probe = no promotion).
- **R9-c3** row-set parity: BootRegistry reaches the v1 17-row shape — ADD the
  missing `email` row (comms_external, implementation external, endpoint nil ⇒
  configured false, capabilities [email.compose, email.send], priority 10, no
  probe — candidate forever per comms.py:118-128) and FIX mattermost
  capabilities to [comm.post, comm.notify] (comms.py:32). — services battery
  row-count + by-ID rows.
- **R9-c4** observed parity vs health.py:45-50 (probe EXISTENCE, not health()):
  mattermost joins the per-call probes map when configured (real urllib parity);
  chromadb and litellm emit observed NULL (no .probe on the handler). — services
  battery assertions.
- **R9-c5** Cross-language golden: the full /api/v1/health/services body for
  the same synthetic env (no external endpoints, no DASHBOARD_PASSWORD,
  PIXEL_API_TOKEN shared) compared row-by-row against live v1.8.2 via uv run
  (create_app → TestClient health/services) — sorted 17-row DeepEqual by id.
  — TestServicesGoldenPython.
- **R9-c6** Live-socket production-env probe: APP_ENV=production boot, no
  external envs — every external row candidate with v1 configured flags;
  recorded in the evidence log (server killed after).

## R9 evidence log — commit follows in the implementation atom

- Files: internal/pixel/office/adapters.go (ChromaMemory liveTransport —
  Bearer-when-Chroma-token only, json content-type, shared 5s timeout; the
  embed leg gets NO token — chromadb.py:56-59; InfraProvider gains
  infraHTTP + LivelinessProbe and a production chat POST at
  CHAT_TIMEOUT_SECONDS=30; the generic dead /health Probe method is DELETED;
  Invoke reorders the capability check ahead of the chat special-case —
  _Base.invoke parity, infra.py:68-74; github gains the v1 default URL
  config.py:40; LITELLM_URL|LITELLM_API_URL / LITELLM_TOKEN|LITELLM_API_KEY
  alias ladders + LITELLM_MODEL field), internal/pixel/office/registry.go
  (email row + mattermost caps [comm.post, comm.notify] + litellm-only probe
  wire), handlers/pixel/office.go (observed map = probe-existence rule:
  mattermost/ hermes/inbox per call; chromadb/litellm-in-registry never;
  litellm observed only when the probe answers online).
- REGISTER CORRECTIONS (honest drift, caught by the goldens pre-commit):
  R9-c4 as written said litellm emits observed NULL — WRONG: v1
  LiteLLMProvider HAS .probe (infra.py:190) and health.py:45-50 emits
  handler.probe() per call; corrected in this atom (observed litellm rides
  per call, null only when the probe raises). R9-c5 additionally caught a
  REAL v1-configured-truth the Go tree lacked: github_url defaults to
  https://api.github.com (config.py:40) → the row was configured TRUE in v1
  with env unset — fixed (httpsDefault).
- Batteries (tests/gap_probes_test.go): TestChromaProbeLeg (live heartbeat
  200 → row qualified, keys sorted, Bearer rides only with a token, observed
  null), TestLitellmProbeLeg (liveliness 200 plain-text → qualified; alias
  ladder; non-200 → candidate + observed null), TestInfraCandidateParity
  (odoo with a LIVE /health stays candidate — no probe method), 
  TestEmailRowParity (17-row shape incl. the email row candidate/cfg-false/
  obs-null + provider_records mattermost caps DeepEqual),  TestServicesGoldenPython (full /api/v1/health/services body vs live v1.8.2 15-row DeepEqual;
  boot from a .env-free cwd with scrub keys REMOVED — the freshrss row
  caught empty-string envs reading configured in v1; the two store rows are
  excluded as the registered swap deviation; the additive
  platform_mailbox_labels facet is stripped both sides per the EOL-1A
  sibling-key rule). Solo runs PASS ×5 (0.4-1.2s each).
- Gate commands: gofmt clean; `go build ./...` PASS; `go vet ./...` PASS;
  full `go test ./...` ok 23.6s (all packages).
- R9-c6 live-socket probe (production env): build of the execution commit
  booted at :19099 (APP_ENV=production, no external envs, temp
  PIXEL_DATA_DIR/HERMES_HOME, killed after): /healthz 200 {"status":"ok"};
  /api/v1/health/services sorted 17 rows — every external row candidate,
  github cfg=true (v1 default URL), hermes_home cfg=true with the honest
  offline probe dict, openclaw_gateway cfg=true (default endpoint), email
  row cfg=false, the two store rows active — the v1-shaped production body.

R9 CLOSES — owner gap-table P1 row 3; every registry row now rides the same
evidence-gated probe semantics as v1 (litellm/chromadb promote with env+live
leg; the other infra rows stay honestly candidate; observed = probe
existence, byte-equal to live v1.8.2).

## R10 — email check IMAP leg (registered 2026-12-21, before implementation;
owner gap-table P1 row 4)

The office email routes exist and wrap the audited comms_email_read adapter,
but the adapter's Transport seam is synthetic-only: nil in production, so
every check/read honestly 503s even with EMAIL_IMAP_* env present. v1's
_direct leg is in-process imaplib (email_read.py:154-241) and the SSH leg
shells a python imaplib script over ssh (128-151) — port the transport
ladder into the SAME seam; no route-layer changes (collect.go:387-412 stay
byte-faithful). The EOL-1C snapshot leg and the injected synthetic Transport
keep precedence (fixtures/harness qualification unchanged).

- **R10-c1** Production ladder, self-configuring when the injected Transport
  is nil: (a) direct IMAP when EMAIL_IMAP_HOST set — port/port env, TLS per
  email_read.py:165-169 (EMAIL_IMAP_TLS falsy ⇒ plain IMAP4, else IMAP4_SSL);
  (b) SSH exec otherwise (MAIL2_HOST/MAIL2_USER/SSH_KEY_PATH): ssh -i
  BatchMode=yes StrictHostKeyChecking=accept-new, 30s cap, env prefix
  json-quoted per var with empty values dropped (email_read.py:128-151) —
  the v1 _LIST_SCRIPT/_READ_SCRIPT texts ported VERBATIM (the mail host runs
  the identical python); (c) partial ssh env ⇒ {"error": "mail transport
  not configured"}.
- **R10-c2** check/read contract: SEARCH ALL → reversed slice → limit;
  headers-only fetch (BODY.PEEK[HEADER.FIELDS (FROM SUBJECT DATE)] FLAGS);
  seen iff FLAGS carries \\Seen (bool only — flags text never leaves the
  adapter, as in v1); read = BODY.PEEK[] full body, text/plain first part
  with CTE decode (base64/quoted-printable/8bit); unknown account and
  missing-password refusals already pinned; transport label imap|ssh; the
  checked_at/ supported/ kind/ result envelope unchanged.
- **R10-c3** probe() parity (email_read.py:264-281): direct host+user+pwd
  LOGIN/LOGOUT evidence only; probe uses IMAP4_SSL ALWAYS (the v1 quirk —
  even when EMAIL_IMAP_TLS=0 disables it for the read legs; source-citing
  comment, reproduced verbatim); ssh-only or partial-creds ⇒ {"online":
  false}; unconfigured ⇒ refuses (services observed stays null). The
  office registry comms_email_read row and the health services observed map
  ride the real probe.
- **R10-c4** REGISTERED DEVIATION (v1 asymmetry, fail-honest): the v1 direct
  leg propagates transport failures to a 500 while the SSH leg's script
  prints {"error": …} → 503; this stack renders the script-shaped error json
  on BOTH legs ⇒ route 503 (strictly more honest, no auth-scope change);
  recorded in the census deviation notes.
- **R10-c5** Batteries (tests/email_imap_test.go): a fake IMAP server
  (plain + the TLS-off knob) drives check/read end-to-end (login/examine/
  search/fetch shapes, reverse+limit, seen flag, CTE-decoded body); the SSH
  leg with a stub ssh on PATH pins the command shape + env-prefix quoting +
  script stdin; probe battery (configured-direct online, ssl-always quirk,
  ssh-only honest false). Cross-language golden: uv-run v1 _imap_runner AND
  the v1 probe against the SAME fake server → DeepEqual on the result dicts
  and the probe shape.
- **R10-c6** No live production mailbox is exercised from a gate (real
  creds + real mail host stay owner-gated, EOL live qualification
  precondition); the offline production boot probe stays the live evidence.

## R10 evidence log — implementation commit

- Files: internal/pixel/collect/imap.go (the whole ladder: the in-process
  IMAP wire client — LOGIN/EXAMINE "INBOX"/SEARCH ALL/reversed-limit fetch
  BODY.PEEK[HEADER.FIELDS (FROM SUBJECT DATE)] FLAGS with the seen flag
  derived prefix-only like imaplib's entry[0], BODY.PEEK[] full-message with
  the v1 text/plain-first walker and CTE decode, RFC2047 via mime.WordDecoder
  + latin-1 reader, raw-date passthrough; the SSH leg pipes the VERBATIM
  v1 _LIST_SCRIPT/_READ_SCRIPT — scripts.go generated from the running v1
  module — with json-quoted sorted env assignments, BatchMode/accept-new,
  30s cap; ImapProbe with the SSL-ALWAYS quirk cited), collect/adapters.go
  (self-configuring seam: Transport nil + env present ⇒ ProductionTransport,
  the synthetic seam keeps precedence; Probe() = real LOGIN evidence, nil
  ⇒ observed null when unconfigured), office/registry.go
  (comms_email_read row probe = the real adapter probe) +
  handlers/pixel/office.go (services observed rides the real probe).
- Batteries (tests/email_imap_test.go, 7 green): fake IMAP server (greeting
  carries [CAPABILITY] — imaplib 3.12 aborts without it; the close paren
  rides directly after the literal — an extra blank line aborts it,
  "unexpected response: b')'") drives the check leg end-to-end (reversed
  ids newest-first, seen flag per FLAGS in the response prefix, RFC2047
  subject/from, raw date), the read leg (multipart walker takes the FIRST
  text/plain part, base64 CTE decode, non-text/plain single part yields
  body "", raw headers), the SSH leg through a stub ssh on PATH (argv exact
  incl. the json-quoted env prefix line and the piped script stdin),
  probe parity (unconfigured nil ⇔ observed-null raise parity, ssh-config
  honest {"online": false}, the SSL-always quirk: a TLS=0-respecting probe
  would SUCCEED — the failure pin is the quirk proof), the route 503 on
  unconfigured transport, and
  **TestEmailGoldenPython** — v1's _imap_runner LIST leg + READ leg AND the
  v1 probe() against the SAME fake mail server; all three result dicts
  DeepEqual to this stack's outputs (run: 0.37s, uv python 3.12.13).
- Stale pin flipped (tests/collect_test.go): the EOL collection battery
  expected the old nil-transport "mail transport not configured" text with
  EMAIL_IMAP_HOST set — now the configured ladder ATTEMPTS the dial
  (v1 behavior) and renders the honest 503 with the transport error
  (census §17 R10-c4).
- Gate commands: gofmt clean; `go build ./...` PASS; `go vet ./...` PASS;
  full `go test ./...` ok 23.8s (all packages).
- R10-c6: no live mailbox was exercised; the EOL live-qualification
  precondition stays owner-gated.

R10 CLOSES — owner gap-table P1 row 4; /api/v1/email/check and its
HUD-family surfaces now serve REAL IMAP checks when email env is present
(imap/ssh legs), and the comms_email_read registry row carries real LOGIN
probe evidence.

## R11 — office compat routes (registered 2026-12-21, before implementation;
owner gap-table P2 row 5)

The interactive-office surface (node-parity file layer) is absent from the Go
tree: only the disabled/deferred 403/503 family + /api/auth/login + the HUD
email routes exist (routes/bare.go). Port the LIVE office routes and their
OfficeState file backend from office_compat.py — the shared PIXEL_DATA_DIR
files mean zero data migration (node-parity byte shapes: json indent 2).

- **R11-c1** OfficeState boot (office_compat.py:148-187): agents.json-first
  branch with the node migration rules (drop "Off Duty", ensure Ghostface),
  legacy pixel-config.json agents/rooms/environment/startup branch, the
  server.js DEFAULT_AGENTS/DEFAULT_ROOMS tables, map.json room override,
  persist_map merging with updatedAt, map seeded when absent.
- **R11-c2** GET/POST /api/config (office_compat.py:200-300, 428-441): the
  post-G24 wipe guards (empty array = not provided, never fires the owner;
  Ghostface survives any partial save; invalid array ⇒ built-in defaults),
  the startup merge (direction/goals/mood curous|focused|driven/
  scene_components/chief_harness hermes|openclaw ladder/chief_channels via
  comms_channels()/office_theme garage|subbasement|firehouse/auto_office
  with every G24 default), config+agents writes + map rooms sync.
- **R11-c3** GET/POST /api/collision and GET/POST /api/rooms
  (office_compat.py:444-475): map.json collision missing ⇒ 500
  {"error":"Map not available"}; rooms fall back to the [{name,x,y,tiles:[]}]
  shape when map.json rooms are absent.
- **R11-c4** GET /api/messages (agent_{0..5}_message.txt, missing ⇒ ""),
  GET /api/log + POST /api/log/clear (pixel_actions.jsonl last-50, ANY bad
  line ⇒ []).
- **R11-c5** GET /api/environments (office_compat.py:501-526): manifests from
  assets/environments/*.manifest.json filtered by catalog_ids(), shape
  {id,name,art_style,default==continental}.
- **R11-c6** agent-command loop (office_compat.py:529-593): in-memory queue
  with 30s TTL consume-on-read (GET /api/agent/{id}/command returns the
  command OR an empty body, never an error envelope), POST command / ack
  (idempotent) / arrived (pep_arrived_office|concierge markers) / move
  (x/y/state patch with the v1 {"error":"Agent not found"} 404; agent ids
  must be integers ⇒ 400). POSTs ride office_write_auth (kiosk parity via
  pixel_allow_no_password — pixelauth.OfficeWriteAuth); GETs stay unauthed
  (node-parity viewer surface).
- **R11-c7** GET /api/presence (office_compat.py:704-801): hermes probe
  (home key stripped, offline fallback dict) + openclaw probe_models shape
  {runtime/online/auth/models} + the _roster() entries
  (hermes:gateway/hermes:{surface}:{session_id}/openclaw:gateway with the
  SECURITY no-URL rule) + checkedAt now-ISO. Both probes already exist in
  Go (negotiation + openclaw adapters) — wire, don't re-implement.
- **R11-c8** Cross-language golden /api/config + /api/presence + /api/rooms
  bodies (shared data dir shape) AND the office-write POST battery (config
  guards, collision/rooms persist, command consume-on-read within TTL, ack,
  arrived marker files) against the same PIXEL_DATA_DIR. Route registration
  in routes/ with the framework app; disabled/deferred family untouched.
