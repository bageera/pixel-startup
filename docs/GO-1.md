# GO-1 — Organizational persistence and TaskStore parity

Baseline: 076d23e (GO-0 accepted). Mandate: v2.0 proposal §GO-1 (archived
docs/v2-architecture-proposal.md). Authority: v1.8.x stays sole production
authority; copied/synthetic databases only.

## GO-1.0 — Registered requirements (each cites file+census+tests; nothing from memory)

### Persistence families (schema verbatim, all 11 migrations)

| Req | Source | Test/existing pin |
|---|---|---|
| R1 migration chain v1..11 verbatim (employees, runtime_bindings, tasks, approvals, audit_events, provider_records, app_settings, executions, capability_approvals, task_results, graph_nodes, graph_edges, federation_negotiations, collection_policies, collection_records, financial_signals, contacts) | v1 `persistence/db.py:24-323` MIGRATIONS dict; census §4 (20 tables) | v1 `Database.migrate()` db.py:390-414 (BEGIN IMMEDIATE per version, schema_migrations(version, applied_at)) |
| R2 transactional spine: WAL + foreign_keys + BEGIN IMMEDIATE writers + single shared connection | db.py:377-388 (PRAGMAs, check_same_thread=False rationale docstring db.py:8-15) | mandate GO-1.7 |
| R3 timestamp semantics `_now()` = `%Y-%m-%dT%H:%M:%S.000Z` UTC; `short_hash` = prefix+sha256[:12] | db.py:364-370 | census §1 |

### Store contracts (behavioral parity, exact error strings)

| Req | Source | Behavior pins |
|---|---|---|
| R4 TaskStore create/get/transition/attach | store.py:204-298; census §4 tasks | idempotent create (existing row untouched; IntegrityError → re-read return); CAS `UPDATE ... WHERE task_id=? AND status=?` rowcount guard; TASK_TRANSITIONS map db.py:338-361 incl. `blocked→blocked` evidence update (G35-A R1), `waiting→completed/failed` (C3), `completed→verified` (G23-3b); terminal failed/cancelled/verified sets empty; errors exact: "unknown task: %s", "illegal transition %s -> %s", "stale transition raced for %s", "stale attach raced for %s"; payload merge non-dict→{} store.py:279-283 |
| R5 TaskStore semantics from mandate §GO-1.2 | mandate | dispatched ≠ running is inherent (transition map: dispatched→running only via explicit CAS); unavailable-after-dispatch never auto-retries (executor chain, GO-2 — store level: no transition exists without caller) |
| R6 EmployeeStore upsert/get/all/set_lifecycle/_write | store.py:41-113 | EMPLOYEE_LIFECYCLE_TRANSITIONS db.py:325-336; CAS WHERE lifecycle=?; errors exact "unknown employee: %s", "stale or illegal update for %s (lifecycle now %s)" |
| R7 EmployeeStore bind/revoke_binding/verify_binding | store.py:115-201 | impersonation guard partial unique idx (migration 2, db.py:101-103): IntegrityError → "impersonation refusal: %harness:%id is already bound"; revoke withdraws verified_binding via CAS; verify only for owned active binding (expected id formula store.py:193); binding_id `binding.{employee_id}.{harness}.{native_agent_id}`; unsupported harness "unsupported harness: %s" |
| R8 ApprovalStore create/decide/get | store.py:301-341 | decisions approved|denied only ("invalid decision: %s"); CAS pending-only ("approval %s not pending") |
| R9 AuditStore append/count | store.py:369-395 + db.py:78-85 | INSERT OR REPLACE event_id; defaults actor system/action event/outcome allow/detail {} |
| R10 SettingsStore get/set | store.py:344-366 | INSERT OR REPLACE app_settings |

### Identity and authorization (GO-1.4)

| Req | Source | Pins |
|---|---|---|
| R11 session-cookie + bearer interop unchanged | security/auth.py (GO-0 port, tests/cookie_test.go) | GO-0 fixtures stay green (mandate GO-1.4) |
| R12 auth boundaries: require_auth (CHO/session+bearer), office_write_auth (kiosk via PIXEL_ALLOW_NO_PASSWORD) | office_compat.py:354-360 + GO-0 census §1 | missing/invalid auth → 401 envelope; kiosk bypass |
| R13 onboard lifecycle chain: upsert→bind→verify→activate(registered→available) | api/office_state.py:36-105 OnboardRequest model + handler; StoreError → 409 exact detail; unsupported harness → 400 before store call | harness probes (presence) are harness-adapter dependent → presence {"online": None} in slice (empty registry = honest; adapters are GO-2) |
| R14 revoked bindings kill identity proof | store.py:167-181 | store-level executor refusal is GO-2; revocation behavior pinned store-level |

### Route family (GO-1.5) — census §2 subset that depends ONLY on the families above

| Req | Route (auth) | Source | Pins |
|---|---|---|---|
| R15 GET /api/v1/org/readiness (require_auth) | capabilities/bootstrap.py:60-140 | four independent booleans; bound = verified_binding + harness in (hermes, openclaw); grants = "delegate.<h>.task" in authorization_context; counts collection_policies/financial_signals/graph_nodes(goal,company,active); app_settings key='startup' chief_channels; live blockers = env KEY-NAME presence (OPENCLAW_GATEWAY_URL/TOKEN, HERMES_HOME) when that harness is bound; response keys exact incl. ready_to_plan_note/minimum_viable strings |
| R16 POST /api/v1/org/bootstrap (office_write_auth) | capabilities/bootstrap.py:142-197 | nine-step queue `_BOOTSTRAP_STEPS`; per-step sha1 seeds `h(*parts)[:10]` over pipe-joined names-only inputs (empty lists → sha1 of empty string); task_id `bootstrap-{step:02d}-{key}-{seed}`; TaskStore.create idempotent; response {plan_id, created, reused, task_ids, seeds, note} exact |
| R17 GET /api/v1/office/state (PUBLIC — unauthenticated by design) | api/office_state.py:130-280 | employees projection (binding_id included only when grant present); task counts GROUP BY status; active = dispatched/running/waiting LIMIT 10 ORDER updated_at DESC; organizational = created/authorized/planning/blocked with json_extract blocker/blocked_reason; approvals pending counts; provider_records ORDER provider_id; audit activity LIMIT 20 ORDER occurred_at DESC, event_id DESC; generated_at _now(); observations [] (registry adapters GO-2) |
| R18 GET /api/v1/tasks/reconcile-candidates (require_auth) | api/office_state.py:282-293 | cancelled tasks LIMIT 50 ORDER updated_at DESC; last audit outcome='deny' detail LIKE %task_id% containing "blocker"; detail JSON → blocker/reason fields; objective truncated 160 |
| R19 POST /api/v1/office/onboard (require_auth) | api/office_state.py:36-105 | field constraints (OnboardRequest: employee_id/display_name 1-120, native ids 1-160, defaults sprite char_2, profile_label "", grants or _DEFAULT_GRANTS per harness office_state.py:20-23); 409 StorageError passthrough; response {employee{...binding_verified:true}, binding_id, presence{"online":null}} for empty registry |

### Login rate limiting (GO-1.6) — closes the GO-0 deferral

| Req | Source | Pins |
|---|---|---|
| R20 rate limit | office_compat.py:33-34 (LIMIT=5, WINDOW_MS=900_000) + _rate_limited/_register_failure office_compat.py (login handler block) | per client ip (`request.client.host`, "unknown" fallback), count ≥ LIMIT and now < until → 429; each failure sets until = now+WINDOW (per-failure expiry extension, not sliding); success POPS the counter; kiosk path checked BEFORE limiting (no rate limit in kiosk mode); response body exact `{"success": false, "error": "too many attempts, retry later"}` status 429; forwarded XFF headers never consulted (v1 does not; mandate forbids) | tests/test_office_compat.py:89-101 (5 wrong → 401s; 5-strike locks even good password; error string exact) |

### Concurrency + data parity (GO-1.7/1.8)

| Req | Source | Pins |
|---|---|---|
| R21 concurrency: idempotent concurrent create → one row; concurrent CAS → exactly one winner; illegal transitions always refused; rollback leaves no partial state; restart preserves; PRAGMAs on every connection | mandate §GO-1.7; v1 db.py:8-15, 390-414, store.py docstring 1-8 | `go test -race` battery; single-writer emulation via serialized connection pool matching v1's one shared connection |
| R22 data parity on a representative v1-built database (built by RUNNING v1 code, sanitized synthetic rows) | mandate §GO-1.8; census §4 | python builds DB via real migrations + representative rows (employees incl. blocked lifecycle, tasks incl. blocked chain + payload evidence, approvals, audit incl. blocker-deny evidence, provider_records, app_settings); Go opens the SAME file: migrate() is a no-op for applied versions, counts match, office_state/reconcile-candidates read real rows, later-gate tables untouched (no silent discard) |

### Framework economics (GO-1.9)

| Req | Pins |
|---|---|
| R23 measure LOC split, build time, binary size, deps, startup, idle memory, representative persistence latency; retain GO-0 numbers | mandate §GO-1.9; control extends ONLY where comparison is useful (readiness/office_state SQL vs stdlib — no second app) |

## Belonging to LATER gates (recorded, not silently skipped)

- GO-2 delegation/execution chain: DelegationFlow plan/review (delegation.py 475),
  CapabilityExecutor + verified-binding identity proof + 403 boundaries +
  executions store behavior + Mattermost notify (executor.py 339,
  api/capabilities.py 6 routes: delegate/{id}/plan+review+result,
  capabilities/execute, federation/events) — includes mandate GO-1.2's
  "unavailable after dispatch must not auto-retry" route-level qualification.
- GO-3 reconcile engine: queue/work-life/reconcile POST
  (reconcile.py 919, proposals.py 217, schedules.py 308 tick — pinned by
  tests/test_g35a-*.py dispatch/blocked rows).
- GO-4 GraphStore + graph routes (store.py:553-811, api/graph.py 7 routes).
- GO-5 federation/negotiation/provider lifecycle (negotiation.py 922,
  federation.py 115; move-in route rides negotiators).
- GO-6 collection/financial/contacts stores + routes (census §5 inputs).
- GO-7 memory palace (chroma adapter, G11).
- GO-8 deploy: TrustHosts allowlist edge policy, PORT env, k8s surface
  (census §7); carries unresolved proxy/host policy from GO-1.6 explicitly.

## Execution record (2026-12-08) — all requirements qualified

- R1 schema: 11 migrations ported VERBATIM into internal/pixel/orgstore/orgstore.go
  (`migrations` map = db.py:24-323); `Migrate()` reproduces db.py:390-414
  (schema_migrations(version, applied_at), BEGIN IMMEDIATE per version).
  Later-gate tables (graph/federation/collection/financial/contacts) exist
  for COMPATIBILITY; their stores+routes are GO-3..GO-6.
- R2/R21 transactional spine: framework-baked DSN pragmas (WAL,
  foreign_keys, busy_timeout 5000, _txlock=immediate) + MaxOpenConns(1)
  pool — replicating v1's deliberate single shared connection (db.py
  docstring). `go test -race` CLEAN over store + route batteries.
  Concurrent duplicate create → ONE row (20 goroutines); concurrent CAS →
  exactly one winner + one "stale transition raced for" refusal; invalid
  transitions always refused. Honest unmeasured: cross-process write
  contention (single-process race scope only) → GO-8 qualification.
- R4-R10 stores: green with exact pinnable error strings ("illegal
  transition planning -> running", "stale transition raced for cas",
  "impersonation refusal: openclaw:agent.1 is already bound", "approval r1
  not pending", "binding does not belong to this employee", "unknown or
  already-revoked binding: …"). blocked→blocked evidence-merge, terminal
  integrity (failed/cancelled/verified dead ends), employee map has NO
  self-transition (working→working refused), pending-only decisions.
- R11-R14 auth: GO-0 fixtures unchanged; org routes gate require_auth /
  office_write_auth INSIDE handlers (v1 Depends parity); 401 envelope on
  missing/invalid bearer; kiosk bootstrap bypass covered; revocation kills
  verified_binding at store level (route executor refusal is GO-2).
- R15-R19 routes — org battery green against the framework app:
  readiness empty-state booleans + minimum_viable verbatim + env
  KEY-NAME blockers (B5 forced despite ambient env); bootstrap nine-step
  materialization with sha1-of-empty seeds + idempotent rerun (created 0 /
  reused 9 / stable task_ids); onboard chain upsert→bind→verify→available
  with binding_id format + presence {"online": null} (empty registry is
  honest) + 400 harness whitelist + 409 impersonation passthrough + 422
  field-limit envelope; office_state read model (PUBLIC by design) reads
  GROUP BY counts and includes binding_id only when the grant exists;
  candidates require durable blocker-denial evidence and exclude
  intentionally-cancelled tasks.
- R20 rate limit: guard ports office_compat exactly (5 strikes, 15-min
  window EXTENDING per failure, success pops, kiosk checked before
  limiting, socket-address identity, forwarded headers never consulted).
  BOTH stacks: 5×401 → good-password-429 with the exact v1 body.
  Constants pinned (TestLoginWindowConstants). Production reverse-proxy
  behavior (XFF trust) → carried to GO-8 explicitly.
- R22 data parity: a database BUILT BY THE RUNNING v1 PYTHON
  (real Database()+migrate()+representative rows across all 17 tables,
  including later-gate tables) read by the Go port: schema_migrations=11
  (migrate no-op), EVERY table count matches python counts, payload and
  audit evidence survive verbatim, the route family reads the real rows
  (candidates → tC with blocker B1; office_state → e1 + pending_tasks=1),
  restart (fresh open) preserves state. Zero live-data contact.
- R23 economics: GO-1 adds ≈1810 code LOC (orgstore 1106 incl. verbatim
  SQL) + ≈733 test LOC; app binary 50.7MB; build 2.7s; full suite ~2.4s;
  58 test RUNs total (43 GO-0 cases unchanged + GO-1); go.mod 40 direct
  requires. Startup/idle-memory/persistence-latency instrumenting deferred
  to the GO-8 perf pass (recorded, not skipped silently).
- Named deferrals: onboard 422 detail strings are pydantic-flavored
  equivalents (not byte-pinned by v1 tests); control does not mirror org
  routes (mandate GO-1.9: no second app — the parity package is shared);
  login 429 test resets the shared guard per subtest (documented).

## Acceptance (mandate GO-1.10, 13 criteria) → all PASSES map to evidence above: 1,3,4,5,6 → R4/R21; 2 → R22; 7 → R11-R14 (CHO/worker executor boundaries route-level = GO-2, store-level enforced); 8 → R15-R19; 9 → R20; 10 → R22 restart; 11 → GO-0 battery green; 12,13 → by construction (synthetic DBs, no external calls, nothing outside the module touched).

## Verdict: GO-1 CLOSES — GO. Stop for evidence review before GO-2
(delegation/execution chain) registration, per mandate Delivery.
