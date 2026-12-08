# GO-2 — Delegation and execution chain

Baseline: 83d84b2 (GO-0, GO-1 accepted). Mandate: v2.0 proposal §GO-2.
Authority: v1.8.x sole production authority; synthetic credentials + fake
executors only.

## GO-2.0 — Registered requirements (source+census+test cited; nothing from memory)

| Req | Source | Test evidence |
|---|---|---|
| R1 capability registry (declared-only) | registry.py:1-103 (7 capabilities verbatim: synthetic.report, synthetic.restricted.write, synthetic.credential.op, delegate.hermes.task, delegate.openclaw.task, email.check, email.read) + census §5 | tests/test_capabilities.py (unknown capability fails closed) |
| R2 executor pipeline 9 steps G10 | executor.py:96-269 (authenticate → resolve_identity → authorize → credential → adapter → redact → finish → audit) + census §1 | tests/test_capabilities.py executor fixtures; tests/test_integration_delegation.py |
| R3 workload-token auth (step 1; no default identity; compare_digest) | executor.py:103-109 + main.py:164 workload_tokens={pixel_api_token or "": "workload.automation"}; session → pre_authenticated_workload "workload.owner" | api/capabilities.py:174-185 |
| R4 identity via VERIFIED binding (G9); caller employee_id = corroboration only | executor.py:111-130 (mismatch → deny) | G9 quals; test_capabilities identity-mismatch pins |
| R5 authorize: grants + capability scopes + operational scope + approval rows | executor.py:132-155; scope lifecycle F2 executor.py:158-170 (company active / household decision-only / shared never activates alone) | E3/E4/E9 decision reuse + revoke |
| R6 credential isolation (G37): declared provider only, no fallback, scope-prefixed refs, provider failure terminal, vaultwarden honestly BLOCKED, redaction at boundary (_SECRET_KEYS + value replacement), secrets never in payloads | executor.py:157-176, 186-210 (_redact), providers.py (Synthetic + BlockedVaultwarden), federation/event payloads sanitized summaries; redact set = the credential value | G37 pins (tests); test_capabilities credential tests |
| R7 execution state + idempotency: request_key UNIQUE; completed replays (replayed:true); non-blocked in-flight refused; 'blocked' retryable (G35-A R1); dispatched=false → blocked not completed; attempt correlation = delegated-dispatch audit count + 1; execution_uncertain facet on dispatch | executor.py:210-275 (_finish/StorageError "execution record missing"); delegation.py:83-150 (_dispatch_task, C-H2 no auto-running, C2/C-H1 native_id+attempt) | G35-A pins (tests/test_g35a.py R1/R4/R5); C-H2 pins |
| R8 delegation adapter (G14): deterministic task id sha256(f"{correlation}|{target}|{objective}")[:12]; terminal replay (replayed:true, dispatched:null); in-flight replay; blocked → retry via authorized path; plan gate (planning + pending approval, plan TEXT inert); persist BEFORE dispatch; B1/B5 honest blockers; never re-run uncertain side effects | delegation.py:1-218 | tests/test_integration_delegation.py; test_g35a.py |
| R9 plan flow (G23-3a): plan_for fetch-or-generate (litellm via provider registry); approval_state; review approved/denied/invalid ('decision must be approved or denied'); deny → cancelled + deny audit; already-decided replay; decide race → "approval no longer pending: <err>" → 409 | delegation.py:220-300 | tests/test_integration_delegation.py plan/review pins |
| R10 result retriever (G23-3b): completed/verified → task_results + verification; dispatched → running transition then probe; uncertain stays uncertain ("uncertain": true + reason); verify = one fresh re-poll vs stored (NEVER re-dispatch; verdicts verified/divergent/unavailable/skipped); non-JSON stored blob passthrough | delegation.py:302-400 | G23-3b pins |
| R11 federation ingest (G23): MANIFEST email.send/email.classify/messaging.post/memory.share; resolve unknown → "capability not in manifest: %s"; pixel-owner short-circuit; no active employee bound → onboarding-gap DelegationFailure; correlation = event_id (retries replay, never re-dispatch); plan gate when approval==cho; manifest route | federation.py; api/capabilities.py:88-96 (events), 99-103 (manifest) | G23 pins |
| R12 route family (census §2 GO-2 slice): GET /api/v1/delegate/{task_id}/plan (require_auth; 503 "delegation service unavailable"; 404 "task not found"; mattermost notify surface = config-dependent), POST /api/v1/delegate/{task_id}/review (404 unknown task / 409 DelegationFailure detail), GET /api/v1/delegate/{task_id}/result (404 task not found), POST /api/v1/capabilities/execute (403 generic "capability execution denied", 400 DelegationFailure detail, 400 credential_refs validation, 400 expiration ISO-8601 + already-expired), POST /api/v1/federation/events (400 detail), GET /api/v1/federation/manifest | api/capabilities.py:17-40 (plan), 42-66 (review), 68-87 (result), 88-96 (events), 99-103 (manifest), 174-214 (execute) | test_capabilities route-level + test_integration_delegation |
| R13 execute envelope (G34-C contract 4): provider_ref<=120, expected_evidence<=200, credential_refs <=8 ENV KEY NAMES regex ^[A-Z][A-Z0-9_]{0,63}$, expiration ISO-8601 with past → 400 | api/capabilities.py:176-196 | G34-C pins |
| R14 delegated dispatch harness contract: HARNESS_PROVIDER {openclaw→openclaw_gateway, hermes→hermes_home}; handler.invoke("task.submit"/"task.result"); no provider/no handler → honest B1/B5 blocked rows | delegation.py:21, 84-134 | test_integration_delegation fake handlers; G14 pins |
| R15 reconcile_stale (D0 C-H1): dispatched rows at restart → execution_uncertain:true + since + reason; NEVER cancelled, NEVER re-run | delegation.py:400-420 | G35-A uncertainty pins |

## Dependencies assigned to later gates (registered, not premature)

- GO-3: reconcile engine + queue/work-life/reconcile routes + schedules tick
  (reconcile_stale's periodic invocation rides the tick there).
- GO-4: GraphStore + graph routes. GO-5: negotiation.py (922),
  harness-manifest probing, negotiate, providers lifecycle view
  (api/capabilities.py:106-121 routes), provider records lifecycle states.
- GO-6: comms_email_read adapters (email.check/email.read adapters return
  "email reader not registered" honestly in the slice — registry rows exist,
  adapters fail closed), collection/financial/contacts.
- GO-7: memory palace. GO-8: deploy/proxy/TrustHosts.
- No second task queue / state machine / permission system / credential
  resolver / provider protocol introduced (mandate GO-2.8): TaskStore +
  executions table remain the only truth; no framework jobs/workflows used.

## Qualification plan (GO-2.9 fixtures → tests)

Invalid requesting identity · incorrect harness binding · revoked binding ·
unauthorized operation · cross-scope request · forged authorization reference ·
missing credential reference · revoked credential access · malicious executor
result (secret-bearing) · replayed execution · concurrent duplicate execution ·
disconnect after dispatch (reconcile_stale uncertainty) · uncertain outcome ·
all at the executor/route boundary with synthetic credentials + fake handlers.

## Execution record (2026-12-08) — all requirements qualified

- R1 registry: 7 capabilities declared verbatim (registry.py); unknown ids
  fail closed before any resolution ("unknown capability" pinned).
- R2-R5 pipeline: authenticate (workload token map, compare_digest, no
  default) → resolve_identity (VERIFIED binding chain, caller claim =
  corroboration only, mismatch deny) → authorize (grants + capability scopes
  + operational scope + approval row) — all pinned at the boundary
  (TestExecutorFixtures). No discovered/reachable provider grants execution.
- R6 credential isolation: scope-prefixed refs; declared provider only, no
  fallback; provider failure TERMINAL ("credential provider failed; operation
  refused (...)"); vaultwarden honestly BLOCKED; synthetic seeding/revocation;
  value never leaves the boundary — both the audit/store rows and route
  outputs asserted free of the secret; malicious-adapter leak redacted
  (key-level "[REDACTED]" + value replacement); no duplicate secret store; no
  office-local SOPS dependency.
- R7 execution state + idempotency: completed replays with recorded result +
  "replayed"; non-blocked in-flight keys refused ("request_key X is running;
  refused"); 'blocked' keys stay retryable (G35-A R1); dispatched=false lands
  'blocked' never 'completed'; _finish rowcount guard → StorageError
  "execution record missing"; execution_id = request_key. Concurrent
  duplicate executes → one authoritative side effect (race-detector clean);
  the loser's refusal is v1's get-then-CAS outcome (stale-raced or
  observed-status illegal — both pinned).
- R8/R14 delegation (G14): deterministic task id sha256(correlation|target|
  objective)[:12]; persist BEFORE dispatch; dispatch handoff lands
  'dispatched' — 'running' NEVER auto-assigned (C-H2); B1/B5 honest blocked
  rows (no provider / unsupported task.submit); adapter-level duplicate
  suppression: terminal replays (replayed, dispatched:null), in-flight
  replays, blocked rows retry via the authorized path (re-execution
  revalidates everything first).
- R15/PRESERVED-QUIRK attempt derivation: v1's `detail LIKE '%"dispatched":
  true%'` never matches the double-encoded strings AuditStore.append stores
  (verified by RUNNING the v1 python: json.dumps(json.dumps(result)));
  attempt stays 1 on every dispatch. The Go port reproduces the exact stored
  format AND the exact query — same quirk, byte-faithful. Recorded as
  preserved v1 behavior; reconciling the pattern/format drift is a
  dedicated-gate migration, not a GO-2 rewrite.
- R9 plan flow (G23-3a): plan TEXT inert (litellm via provider registry);
  approval_state/plan_for fetch-or-generate; review approved→dispatched via
  _dispatch_task, denied→cancelled+deny audit, "approval no longer pending:
  …" on raced decisions (409), invalid decision refused; replay branch when
  already approved and past planning.
- R10 retriever (G23-3b): task_results for completed; dispatched→running on
  probe (fetchable rows); genuinely uncertain branches preserved
  ("uncertain": true with reason; harness unavailable); G23-3b verification =
  one fresh re-poll vs stored (verified/divergent/unavailable/skipped — never
  a re-dispatch); non-JSON stored blob passthrough.
- R11 federation: manifest declared (4 capabilities, pixel/openclaw owners);
  unknown → "capability not in manifest: %s"; pixel-owned short-circuit;
  missing roster binding → onboarding-gap refusal ("…an onboarding gap, not
  an integration bug to code around"); correlation=event_id idempotency
  (replay never re-dispatch); cho-gated events land planning+pending approval.
- R12/R13 routes: go.laravel/wired six routes; session →
  pre_authenticated_workload("workload.owner"), bearer → token re-verified
  through the workload map; 403 GENERIC envelope on every CapabilityDenied
  (nothing sensitive echoed); DelegationFailure → honest 400 details;
  404/409 contract pins; envelope validation (provider_ref≤120,
  expected_evidence≤200, credential_refs ≤8 ENV KEY NAMES ^[A-Z][A-Z0-9_]{0,63}$,
  expiration ISO-8601 + already-expired 400s). Route battery green
  (TestParityBatteryFrameworkCapRoutes): auth 401s on all six, 404/409/403/
  400 contracts, happy path + replay, manifest, events.
- GO-2.8 framework non-invasions: no second task queue, no parallel state
  machine, no separate permission system, no duplicate credential resolver, no
  new provider protocol, NO framework jobs/workflows — TaskStore + executions
  remain the only execution truth.
- GO-2.10 acceptance → evidence: 1) R8/R9/R10 tests; 2,3) TestExecutorFixtures
  order pins (refusal before any adapter/credential side effect); 4) R6 pins;
  5) R7 concurrent pins; 6) framework jobs unused, TaskStore owns states; 7)
  dispatched≠running pinned; 8) uncertain facets pinned (reconcile_stale +
  retriever); 9) sanitized attributed audit events pinned (actor = resolved
  employee); 10) route battery; 11) GO-1 restart pin unchanged; 12) full
  suite green (58+14 new RUNs = 72); 13) `go test -race ./tests` CLEAN; 14,15)
  synthetic only, no live contact.
- GO-2.11 economics: +≈1500 code LOC (capexec registry/providers/executor/
  delegation ~1000, handlers ~250, boot glue) + ≈830 test LOC; binary
  50.85MB (GO-1: 50.70MB); build 4.0s; full test suite ~3.4s; deps unchanged
  (40 direct requires — no new platform additions). Execution-contract
  complexity concentrated in executor.go (~450 LOC for the qualified 9-step
  chain). No performance claims from language choice.
- Named deferrals: email.check/email.read adapters → GO-6 (registry rows
  exist; adapters fail closed honestly — "adapter not provisioned (fail
  closed)" is exercised by the unknown capability refusal); mattermost notify
  surface → GO-6 (config-dependent notified shape pinned at "not configured");
  negotiation/harness-manifests/providers-lifecycle routes → GO-5; reconcile
  engine + schedules tick invoking reconcile_stale → GO-3 (the function is
  ported + pinned here); openclaw gateway chat-completions HTTP adapter →
  GO-8 deploy (honest B1 refusal pinned in the boot registry).
- Named preserved v1 quirks: attempt derivation LIKE/double-encoding drift
  (above); JSON key-order nit carried; plan_for with unregistered litellm
  → provider-registry error → 500 envelope (v1 parity).

## Verdict: GO-2 CLOSES — GO. Stop for evidence review before GO-3
(reconcile engine) registration, per mandate Delivery.
