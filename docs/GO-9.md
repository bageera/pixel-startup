# GO-9 — Parity and Promotion Closure (registered before implementation)

Mandate baseline: **8af5b74** (GO-0..GO-8 accepted/closed; census §14/§15 +
docs/DISPOSITION.md are the decision documents). Production authority stays
v1.8.x. Promotion: HOLD. THIS IS NOT AN ARCHITECTURAL EXPANSION — every
requirement below ports or corrects EXISTING registered functionality and is
derived from v1 source + census, per the mandate.

Requirements (each closes only with a battery + evidence row):

- **R1 (P1) — Budget TOCTOU correction (economic correctness).**
  v1 `models.py charge()` reads `_spent` outside a write transaction; two
  simultaneous in-flight charges share the window (registered GO-8 finding,
  census §14 note). Required Go behavior: an ATOMIC pre-execution reservation
  — `reserve()` performs check+insert in one `BEGIN IMMEDIATE` transaction
  and persists a distinct `g35.reservation` row (`pending`); one authorized
  dispatch per reservation (consume = explicit state transition
  `pending→settled`, single-shot: a second dispatch of a settled/consumed
  reservation is refused); idempotent measured settlement (`charge()` stays
  the measured-usage writer keyed `usage.<id>`, never double-counting a ref);
  cancel() releases a pending reservation; uncertain execution (dispatch
  outcome unknown) conservatively reconciles: pending+settled reservations
  count toward the spend gate (bounded by reservation expiry so a crashed
  pending row cannot burn the budget forever — expiry releases).
  Restart: reservation rows are durable TaskStore rows — a fresh process
  sees them. The reservation-vs-settlement distinction is the hard line:
  reserved tokens are NEVER rendered as measured usage. No unauthorized
  cloud fallback (M5 ladder unchanged). The v1 TOCTOU implication is recorded
  separately (census) — v1 is frozen, not patched.
- **R2 (P2) — Classification port (v1 classification.py, 154 L).**
  `PolicyVersion` (sha256 of python-dumps sorted policy, 10 hex),
  `ClassificationID` (short_hash "cls." over resource|message|version),
  `Classify` (idempotent g35.classification row: CHO-curated restricted/
  irrelevant lists → recorded mailbox ownership → "ambiguous"; reuse carries
  prior dims + `reused:true`; never writes approvals; audit on create),
  `Correction` (unknown values refused; unknown rows refused; proposed_result
  preserved; `corrected_by: owner`; attach-merge; audit `cls… .correction`).
- **R3 (P2) — Analysis reuse + incremental invalidation (v1 analysis.py, 279 L).**
  `SourceRevision` (provider|label → facts_hash:label; identity@rev →
  caller-declared; provider → facts_hash; else "external"), `AnalysisID`
  (short_hash "find." over python-dumps of purpose/scope/sorted-source-
  revisions/policy/contract "h1"), `RecordFinding` (idempotent g35.finding;
  N-pin revision_basis caller_declared iff any "@" source), `ReuseFindings`
  (freshness = recorded vs CURRENT revisions only; stale flag + reusable;
  authorization revalidation callback), `Invalidate` (source-key scoped,
  history untouched), `DailyReport` (zero-analysis assembly, urgent by due
  date ≤ today, FinanceStore conflicts count, `analysis_repeated:false`),
  `ResidualWork` (bounded package, model_authorized:false, "resid."+sha256
  [:12] of purpose|scope|sorted evidence; idempotent).
  NOTE: this upgrades the census correction #5 to also govern hash identity:
  finding IDs are hashes over python-dumps bytes.
- **R4 (P2) — Scoped context resolution (v1 context.py, 489 L).**
  `MakeContextRequest` (bounds: 20 required, max_records ≤200,
  max_context ≤200000, scope whitelist), `ResolveContext` (deterministic
  assembly: local finance facts; taskstore evidence slice; documents missing;
  historical knowledge operation-gated; targeted retrieval ONLY for
  permitted capability sources with ownership boundary + capability-exact
  route gate + email collection-checkpoint gate; G10 cache: unchanged
  source revision → prior source block REUSED without adapter call, changed
  revision re-retrieves only that source; route gate re-runs every time so
  revocation invalidates cache; every source records status; records sliced
  to max_records; cost block; conflicts preserved; zero model usage),
  `PersistResolution` (idempotent g35.context row). G10 cache auth-rule: the
  cached block is reused only under the CURRENT route gate.
- **R5 (P2) — Route projection (v1 negotiation.py:687-796) — complete the
  negotiation surface in Go**: `RouteProjection` (E3 deterministic walk of
  the same gates WITHOUT lifecycle writes; owner from the standing Owners
  policy; fallback candidates informational only; recorded CHO decision
  reused; E4 decision reuse; credential_ready = no-creds-needed or refs
  present; resource-side evidence from provider records, owner-first pick;
  cho_decision_required for ambiguous ownership / missing grant / unknown
  policy; repeat-safe, zero inference).
  Census correction: delegation PLANNING (v1 delegation.py) is ALREADY fully
  ported in Go (MakePlanFlow/ResultRetriever/verifyResult/ReconcileStale/
  dispatchTask — capexec/delegation.go 686 L); the census §14 row is amended
  in this gate's ledger, and #3 of the mandate's seven disposes as
  ALREADY-PASS with new qualification evidence.
- **R6 (P2) — Dispositions for all seven mandate capabilities.** Each
  registers either: UNPORTED→PORTED with battery (classification, context,
  analysis, route_projection), or ALREADY-PASS + evidence
  (recurring responsibilities → reconcile/schedules.go Tick battery;
  config proposals → reconcile/proposals.go battery; delegation planning →
  capexec fixtures). No new protocols/stores/memory/permissions/credential
  managers. Laravel-Go jobs/events are NOT used for organizational truth
  (TaskStore stays the only ledger).
- **R7 (P3) — End-to-end organizational acceptance (the 14-step synthetic
  flow).** One battery: scheduled occurrence → durable work (Tick) →
  capability selection via current authorization (route projection) →
  scoped context resolution within scope → classification preserving
  company/household boundaries → valid findings reused → deterministic
  completion without inference → residual semantic work requiring qualified
  eligibility + budget RESERVATION (atomic) → native execution correlated to
  the attempt (injectable transport) → measured usage + evidence reconciled
  (reservation consumed; usage measured) → projections reflect outcome →
  unchanged subsequent occurrence requires ZERO redundant analysis
  (context cache + finding reuse; provider_requests == 0) → changed source
  invalidates ONLY affected findings → restart preserves relevant state
  (fresh store instance on the same file sees reservation+findings+cache).
  All transports synthetic; no model expenditure; no external side effects.
- **R8 (P4) — Final security and persistence.** Credential-authority change
  (revocation → route gate refuses + cached context invalidated before
  return), scope isolation, cached-context authorization, concurrent
  scheduling (two Ticks), duplicate dispatch refusal, uncertain execution
  (unknown result stays uncertain; no usage row invented), budget
  enforcement over reservations, telemetry sanitized (no secrets in logs/
  bodies), forward+reverse DB compatibility: synthetic Go writes on a
  representative v1 DB copy; v1 (python) reopens and consumes the
  resulting records after Go stops; hashes of the copy recorded before and
  after (evidence); no competing execution engines on a live DB.
- **R9 (P5) — Comparative economics requalification.** Same host, equivalent
  workloads; persistent in-process load generator (python http.client
  keep-alive, no process-spawn ceiling); startup, idle RSS/CPU, API latency,
  sustained throughput, scene generation, SQLite contention, scheduler
  overhead (Tick timing), context reuse hit-rate, image size, deps,
  telemetry overhead. GO-8 measurements preserved as the initial reference
  (docs/GO-8.md R13).
- **R10 (P6) — Deployment rehearsal pack (docs/REHEARSAL.md, not applied).**
  Image build definition; manifests (existing + rehearsal notes); probes;
  PVC; migration procedure; secret-reference config; network policy;
  trusted-host config; rollback; scheduler/executor cutover interlock
  (single active engine per data dir — TaskStore stamp check); local-only
  telemetry defaults. Harness/infra-agnostic; no new mandatory services.
- **R11 (P7) — Housekeeping.** Delete production-derived DB copies and
  fixtures AFTER evidence + sha256 preserved in the ledger; do not rely on
  temp auto-prune; never commit production data. Recorded hash of the GO-8
  copy: f3d0dc8c81cd237f8e78b6d007047dfe8423f2a0fe4437ed7350a05dc190cdb3.
- Final delivery: updated census (§16), unported-capability dispositions,
  budget-race correction evidence, regression+race results, E2E acceptance,
  bidirectional DB compatibility, updated measurements, rehearsal
  instructions, remaining live blockers, atomic commit chain, working-tree
  status. No push/publish/deploy/cutover. Stop for rehearsal authorization.

Evidence log

- P0: baseline 8af5b74 clean; census §14/§15 read; five goldens in-tree intact.
- P1 root cause demonstrated: reconcile.toInt(schedules.go) decoded int64/
  float64/bool but NOT go-native int — a literal 60 arrived as int, decoded 0,
  Bucket(anchor, 0) → divide by zero. Fixed at the shared decoder + new shared
  intervalMinutes() validation (missing/zero/negative/fractional/garbage are
  explicit refusals in CreateResponsibility, per-schedule skip reasons in
  Tick; no default substitution, no suppression). Qualified by
  TestScheduleIntervals: native int, JSON float64, persisted+reloaded,
  invalid classes refused, duplicate ticks idempotent, restart across
  boundary, corrupt persisted row skipped honestly.
- P2: R1 reservation surface preserved and extended per mandate —
  CancelReservation now REFUSES active (dispatched) reservations until
  settled or reconciled (uncertain liability); TestEconomicGuarantees and
  reservation battery green (atomic, one-dispatch, idempotent settle,
  honest refusal beyond room, expiry/release/reconcile, restart, ~5 runs).
- R2 classification (reconcile/classification.go) — TestClassificationParity.
- R3 analysis (organalysis/analysis.go) — TestAnalysisReuseInvalidation.
- R4 context (orgcontext/context.go) — TestContextResolutionParity.
- R5 route projection (negotiation/projection.go) — TestRouteProjectionParity
  (projection == negotiate results, owner/candidate/credential basis).
- R7 TestIntegratedAcceptance (14 steps) + TestOperationalInvariants (idle
  office zero tokens; due+authorized only; reuse over reprocessing;
  discovery grants nothing; qualification+authorization+atomic reservation;
  company/household isolation; dispatch != execution; duplicate execution
  refused; expiry never asserts non-consumption — reconciled ids surfaced,
  dispatched_at evidence retained; revocation blocks retrieval + cache;
  work visible without workers).
- R8 TestBidirectionalCompat: v1 copy → Go read/write (lifecycle provider,
  reservations incl. one expired-reconciled + one outstanding, finding row,
  audit 158 rows intact) → Go stopped → v1 python (uv run Database) reads
  all Go rows; outstanding liability count visible to python. DATA
  compatibility proven; ENFORCEMENT compatibility stated NOT AVAILABLE in
  v1 — rollback preconditions in docs/rehearsal-go.md §12.
- R9 (persistent keep-alive generator, NO curl spawning; equivalent matched
  mixes, capability differences disclosed): readiness ~10s v1 vs <=2s Go;
  idle RSS 31648B→38512B v1 vs 25616→36224B Go (KB); sustained c=10 matched
  mix 1147-1152/s p50 7.9ms p95 15.4ms p99 16.9ms (v1) vs 47108-48895/s
  p50 0.17ms p95 0.40ms p99 0.56ms (Go); 2-path sustained 10470/s vs
  45980/s; recovery post-load v1 10260/s p50 0.30ms vs Go 25079/s p50
  0.11ms; SQLite contention 32 concurrent refs = 10.75ms (unit-timed);
  context cache cold 115µs vs warm 96µs; CPU returns to 0.0 post-load.
  GO-8 measurements remain the initial reference (docs/GO-8.md R13);
  extrapolations beyond measured points NOT made.
- R10 rehearsal pack: docs/rehearsal-go.md (backup/verify, isolated
  candidate, harness probes, CHO config, queue visibility, scheduled email
  assessment, mattermost ownership stays v1, credential REF-only discovery,
  optional services, qualification, budget, rollback + uncertain-execution
  reconciliation preconditions, unauthorized operations list).
- R11 housekeeping: /tmp/g8-mirror.sqlite3 (sha256
  f3d0dc8c81cd237f8e78b6d007047dfe8423f2a0fe4437ed7350a05dc190cdb3, recorded
  above) deleted after evidence; /tmp/psg-go8, /tmp/psg-go9, /tmp/rgen*,
  bench/boot logs deleted; zero residual processes.
- Gates: gofmt clean; go build ./... OK; go vet ./... OK; go test -race
  ./tests/ -count=1 = ok 27.285s FULL (includes GO-8 gates + migration +
  all new batteries). Atomic commit chain at the tail of this document.

Verdict

- Implementation: PASS (all four registered ports complete, R1 preserved).
- Functional parity: PASS (v1 contracts byte-pinned; one registered
  deviation class: Go decodes numeric vocabulary that python cannot
  encounter — documented, plus interval-validation hardening that v1
  crashes on; both are Go-side corrections recorded in the ledger).
- Economic discipline: PASS (reservation lifecycle + measured-only usage;
  uncertain liability surfaced, never silently dropped).
- Security: PASS (no value capture; auth refs verified against recorded
  decisions; revocation invalidates retrieval and cache; classification
  never creates authorization).
- Database compatibility: PASS as DATA compatibility both directions;
  enforcement compatibility explicitly NOT proven (v1 lacks reservations).
- Rollback safety: CONDITIONAL (preconditions are the 5 steps in
  docs/rehearsal-go.md §12; single-writer discipline + reconciliation
  required before v1 resumes inference).
- Live operational readiness: NOT CLAIMED — rehearsal not executed;
  promotion remains HOLD; v1.8.x is the sole operational authority.

Commit chain (GO-9)

1. GO-9 P1/P2: schedule interval root-fix; R1 additions (cancel-of-active
   refusal); reservation battery.
2. GO-9 R2-R5: classification, analysis, context, route_projection ports +
   qualification batteries.
3. GO-9 R7: integrated acceptance + operational invariants.
4. GO-9 R8: bidirectional compatibility + enforcement preconditions.
5. GO-9 R9-R11: bench evidence, rehearsal pack, ledger + census §16.
