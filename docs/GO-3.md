# GO-3 — Reconcile engine, schedules tick, configuration proposals

Baseline: df86669 (GO-0, GO-1, GO-2 accepted). Mandate (2026-12-14, chat,
verbatim): "proceed with GO-3-8" — sequential gate execution GO-3→GO-8; the
"stop for evidence review" step of the prior mandate is superseded by this
owner directive; verdicts still recorded per gate. Authority: v1.8.x stays
sole production authority; synthetic data only.

## GO-3.0 — Registered requirements (before implementation)

Scope note (from the GO-1/GO-2 assignment lines, not reinterpreted):
GO-3 = reconcile.py's queue/work-life/reconcile routes + proposals.py +
schedules.py tick. reconcile.py's `discover_resources`, `dependency_scan`,
`decision_scan` and the `ownership_*` helpers import ProviderLifecycleStore /
probe_manifests / derive_lifecycle from negotiation.py — the ledger assigned
those to GO-5; they are deferred there (registered, not skipped). The
`/api/v1/org/discover` route is therefore a GO-5 surface.

| Req | Source | Test/behavior pins |
|---|---|---|
| R1 GET /api/v1/org/queue (require_auth) | capabilities/reconcile.py:63-72 + queue_view 862-919 + scheduled_view (schedules.py:281-308); census §2 | items = non-verified tasks LIMIT 20 ORDER updated_at DESC; audit correlation = action='delegation' detail LIKE '%"task_id"%' ORDER occurred_at DESC, event_id DESC LIMIT 1; harness from employees map ("none" default); native_execution_id/last_native_state fallback progress.remote_id/native_state; execution_uncertain forced bool; required_action = _UNCERTAIN_ACTION when uncertain else _REQUIRED_ACTION[status] ("cho_attention" default); objective[:160]; D9/E8 payload keys discovery_resources/gap/decision/context_sources best-effort JSON; scheduled = scheduled_view rows; policy string exact |
| R2 GET /api/v1/org/work-life (require_auth) | reconcile.py:75-168 (F9 projection); census §2 | contract_version "f9.v1", audience "cho-only", sections 6 fixed keys ([] when empty); in_flight tuple (created..blocked); kinds (g35.gap, g35.decision, g35.classification, g35.bootstrap, delegation) LIMIT 50 ORDER updated_at DESC; entry {scope, kind, ref, summary[:120], status}; household/business buckets by scope for in-flight; pending_decisions = g35.decision created; configuration_gaps key present ONLY when a g35.gap created entry exists; deadlines from kind='g35.finding' payload (finding.stale skip; due = finding.payload.due_date) sorted by due; scheduling_conflicts = same due across >1 scopes (scopes sorted); financial_obligations = financial_signals scope company ORDER created_at with truthy amount_cents → {ref, basis} (FinanceStore.all parity, financial.py:166-172) |
| R3 POST /api/v1/tasks/{task_id}/reconcile (require_auth) | reconcile.py:677-843 (observe_execution); NATIVE_STATE_MAP 28-42; _REQUIRED_ACTION 45-60; census §2 | native_state→target map verbatim (incl. dispatch_refused→blocked, intentionally_cancelled→cancelled, unmapped→observation-only); post set (dispatched, running, waiting, completed, failed, unavailable); C-H1/C4 uncorrelated: post AND remote_id AND native_execution_id != remote_id → reconciled:false + exact reason, audit "uncorrelated observation, not applied"; native unavailable: remote_id && !terminal → uncertain facet attach (execution_uncertain/uncertain_since/uncertain_reason/last_native_state) + reason "execution outcome UNCERTAIN: harness unavailable after dispatch - investigate the remote outcome before any retry; automatic retry is barred", audit "outcome uncertain"; terminal → audit + reason f"task already terminal ({status})"; pre-dispatch unavailable → blocked; unknown state → audit + reason f"unknown native state '{s}'"; already-in-target → merge-progress attach, transition null, reason "already in target state"; dispatched→completed walks via running (two attaches); else mapped attach; CAS loss → reconciled:false "stale observation refused: {err}"; correlated correlated observation clears execution_uncertain; every outcome auditted (action delegation; outcome info; event_id deleg.{task}.{digest8(task+detail)} — delegation._audit verbatim, GO-2 parity) |
| R4 create_responsibility (J7) | schedules.py:18-97; context.py:274-288 (_verify_auth_refs) | 16 REQUIRED_FIELDS verbatim; missing → {"created":false,"reason":"missing contract fields: <list>"}; scope whitelist; standing authorization must resolve to approved capability_approval OR existing task ("standing authorization does not resolve (no task, no schedule)"); sid "sched."+sha256(name|scope|objective)[:12]; body = all fields + timezone default UTC + anchor_bucket + discovered_external + enabled/expires_at/revoked; kind g35.schedule status authorized; idempotent ("already registered (stable identity)") |
| R5 schedules.tick | schedules.py:163-263; census §6 | revoked/disabled skip ("revoked or disabled"); expires_at ISO parse → "expired" / malformed → "unparseable expiration"; EVERY tick re-verifies standing authorization (missing → notif. decision row + "standing authorization missing"); due buckets from max(last_bucket+1, anchor) to current; latest_only/skip/skip_missed → last bucket only; else last max_backlog; concurrency: active && !concurrency_allowed && bucket==current → skip "previous occurrence still in flight (contract forbids overlap)"; oid "occ."+sha256(sid|bucket)[:12] → duplicate tick idempotent; occurrence payload exact (bucket_iso from bucket*interval*60s UTC isoformat, +00:00 suffix); created appends; lane ownership (active=False after first create); result {"occurrences":[], "skipped":[], "notifications":[]} |
| R6 set_enabled | schedules.py:266-278 | unknown schedule → {"ok":false,"reason":"unknown schedule"}; else toggles revoked/enabled on the stored responsibility body via attach |
| R7 proposals (G35-I) | proposals.py:1-217 | DEMONSTRATED_NEEDS 6 entries verbatim; _gap_row: kind g35.gap ORDER task_id, substring match over json blob (claim + optional capability fragment); unknown need refuse; no demonstrated gap refuse ("no demonstrated gap: nothing to configure (no evidence, no proposal)"); capability-less needs anchor "decision."+need_id; proposal payload exact keys + status "awaiting_authorization" + evidence=_verify_auth_refs([anchor]); pid "proposal."+need_id; create-or-attach idempotent; reconcile_external: provider_records.dimensions.capabilities_reported[capability] must be "available" (read-only SQL — full lifecycle store is GO-5); resolution marks resolved_external + resolution_evidence (provider/capability/facts_hash) and is NEVER re-proposed |
| R8 cross-language goldens | byte-parity rule (skill) | tests shell uv-run python in ../../pixel-startup: python builds fixture (schedules create+tick at fixed now, twice for idempotency; observe_execution scenarios incl. uncorrelated/uncertain/unknown/stale) → Go port reproduces same rows/outputs, parsed-JSON equality (key-order nit carried) |
| R9 live boot probe | GO-0 precedent | production-env binary on a real socket: /api/v1/org/queue + reconcile POST answered (env-gated middleware active) |
| R10 economics | GO-1 R23 precedent | LOC split, binary size, build/test timings, deps unchanged; recorded |

## Named deferrals (registered at registration, executed in later gates)

- /api/v1/org/discover + discover_resources + dependency_scan + decision_scan
  + ownership_current/decision/correction → GO-5 (negotiation.py substrate:
  ProviderLifecycleStore, probe_manifests, derive_lifecycle; ownership_*
  also feeds classification.py/context.py ownership-claim paths there).
- context.py full finding/context machinery + analysis.py/classification.py
  (no routes among the 101; only _verify_auth_refs is needed by R4/R7) —
  revisited only when a later gate consumes them.
- Mattermost notify adapter (R12 GO-2 "not configured" shape) → GO-6;
  comms adapters → GO-6; memory palace (chroma) → GO-7; deploy/proxy → GO-8.

## Evidence log (executed 2026-12-14; criteria unchanged since registration)

- R1 queue — PASS. Route battery (TestParityBatteryFrameworkReconcileRoutes):
  auth 401 envelope; correlation row = audit action 'delegation' detail
  LIKE '%"task_id"%' newest by (occurred_at, event_id); harness from the
  employees map with "none" fallback; attempt 1 carried from the dispatch
  payload; required_action flips deterministically
  (running → "no action; awaiting harness completion", completed → "verify
  against organizational evidence (or reject)"); empty registry responds
  items [] + scheduled [] (live probe confirmed).
- R2 work-life — PASS. contract_version "f9.v1" + audience "cho-only" +
  six fixed sections [] when empty; household/company buckets, pending
  g35.decision rows, deadlines sorted by due from kind='g35.finding'
  payloads, scheduling_conflicts = same due across >1 scope, obligations =
  financial_signals (company, ORDER created_at, amount_cents truthy — a 0
  amount excluded, matching python truthiness).
- R3 observe — PASS. Every branch mapped: legal walks (running→waiting,
  waiting→completed); duplicate completion → "already in target state"
  + transition null; out-of-order late 'dispatched' and stale observations
  after terminal → "stale observation refused"; intentional cancellation
  sticks; unknown state → "unknown native state '<s>'"; uncorrelated post-
  dispatch observation (incl. native_execution_id None — python f-string
  'None' rendered via pyStr) → exact reason + audit "uncorrelated
  observation, not applied"; unavailable-after-dispatch → UNCERTAIN facet
  attach (execution_uncertain/uncertain_since/uncertain_reason/
  last_native_state), no transition, "automatic retry is barred"; terminal +
  unavailable → "task already terminal (<status>)"; pre-dispatch
  unavailable → "authorized -> blocked"; correlated completion walks
  dispatched→running→completed and CLEARS the uncertainty facet; every
  outcome auditted under delegation._audit's event scheme.
- R4 create_responsibility — PASS (golden): J7 refusal
  "missing contract fields: name"; scope whitelist;
  "standing authorization does not resolve (no task, no schedule)";
  "already registered (stable identity)"; sid = "sched."+sha256(name|scope|
  objective)[:12]; body carries timezone default UTC + anchor_bucket +
  enabled/expires_at/revoked.
- R5 tick — PASS (golden + TestSchedulesTickExpiry): duplicate tick at the
  same bucket → no duplicate occurrence; bucket advance creates the next
  occurrence (occ.+sha256(sid|bucket)[:12], bucket_iso +00:00 suffix);
  disable → "revoked or disabled"; expired-with-injected-now → "expired";
  malformed stamp → "unparseable expiration"; standing authorization
  re-verified every tick. (latest_only is the exercised missed-run policy;
  bounded catch-up rides max_backlog — the code path is one branch, pinned
  indirectly by the policy constant.)
- R6 set_enabled — PASS (golden): toggles revoked/enabled on the stored body.
- R7 proposals — PASS (golden + TestProposalsExternalStates): unknown need;
  "no demonstrated gap: nothing to configure (no evidence, no proposal)";
  capability-less needs anchor decision.<need_id> and still materialize;
  re-propose appends idempotently; reconcile_external refusal chain
  (unknown provider record / not claimed available / no proposal for this
  service / already reconciled) + resolved_external evidence with
  facts_hash.
- R8 cross-language golden — PASS (TestReconcileGoldenPython): the v1.8.2
  python implementation (uv run in ../../pixel-startup) executes the same
  30-step scenario on its own sqlite file; the Go port reproduces every
  create/tick/scheduled/propose/observe output, decoded-JSON equality
  (key-order nit carried; wall-clock created_at/updated_at compared for
  presence, not value). Command: `env -u PYTHONPATH go test ./tests/ -run
  TestReconcileGoldenPython`.
- FOUNDING FIX (GO-1 R3 drift): the golden caught orgstore.Now() formatting
  actual milliseconds — v1's _now() pattern forces literal ".000Z". Fixed at
  the single source (orgstore.Now appends the literal); prior gates only
  compared timestamp presence/shape, so no stored pin changes (counts and
  verbatim payloads unaffected).
- R9 live boot — PASS. Production-env binary (APP_ENV=production) on a real
  socket: healthz 200; /api/v1/org/queue 401 unauth / 200 + envelope with
  bearer; work-life 200 sections; reconcile POST 401 unauth / 200
  {"task_id":"ghost","reconciled":false,"reason":"unknown task"};
  unknown path 404 envelope. TrustHosts "*" (GO-0 decision) in effect.
- R10 economics: +1268 code LOC (reconcile 534, schedules 419, proposals
  231, handler 68, routes +4 lines, capexec +7 audit shim) + 649 test LOC;
  binary 48.6MB (fresh `go build`); build ~2s; full suite ~1.7s (race
  3.7s); deps unchanged (no new requires). 23 test functions total
  (21 prior + 2 new; TestParityBatteryFrameworkReconcileRoutes + golden +
  expiry/external pins). go vet clean; gofmt clean.
- Named deferrals holding (registered above): discover route + scans +
  ownership_* → GO-5; mattermost notify + comms/email adapters → GO-6;
  chroma memory palace → GO-7; deploy/proxy → GO-8. The work-life
  financial_obligations section reads financial_signals directly (the
  FinanceStore SQL shape financial.py:166-172); the full finance store +
  ingest/confirm arrives with GO-6 without changing this read.

## Acceptance → evidence

R1→battery+live; R2→battery+live; R3→battery subtests + golden observe
family; R4→golden; R5→golden + expiry pin; R6→golden; R7→golden + external
states pin; R8→golden green; R9→live socket probe; R10→recorded above.

## Verdict: GO-3 CLOSES — GO

Execution commit: cf7b3eb (pinned post-hoc per ledger discipline).
Next executable action: register GO-4 (GraphStore + graph routes,
store.py:553-811 + api/graph.py 7 routes, census §2), with /api/v1/scene
read — /api/v1/org/discover stays GO-5 as registered.
