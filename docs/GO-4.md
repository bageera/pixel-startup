# GO-4 — GraphStore + graph/scene routes

Baseline: 0692559 (GO-0..GO-3 accepted). Mandate: "proceed with GO-3-8"
(2026-12-14). Authority: v1.8.x sole production authority; synthetic data only.

## GO-4.0 — Registered requirements (before implementation)

| Req | Source | Test/behavior pins |
|---|---|---|
| R1 GraphStore | persistence/store.py:553-811 (G30-A); census §4 graph_nodes/graph_edges (schema verbatim, GO-1 migrations) | KIND_PARENTS verbatim (10 kinds); _ensure_org seeds id 'org'; create: default parent 'org', household root parent_id None (org row stays single), cross-scope parenting refused, parent-kind whitelist, scope inherits parent, id `{kind}-{12hex}`, priority `or 2` (falsy→2), BEGIN IMMEDIATE; patch: allowed fields (title/status/priority/due_at/cadence/detail/owner_role) with value guards (status whitelist, priority 1-5, non-empty title, owner_role whitelist incl. None), verified only on milestone/task/capability (verified → status done; false + current done → status active), paused→active stamps detail.resumed_at (date), nothing-to-change returns current row, 422 ValueError passthrough; add_edge: kind whitelist (4 kinds), endpoints exist, cross-scope refused, self-edge refused, idempotent (from,to,kind), depends_on cycle guard (DFS over ALL graph_edges rows like v1), id `edge-{12hex}`; remove_edge: 404 when missing; list(scope): nodes ORDER created_at,id / edges JOIN from-node scope ORDER e.created_at,e.id |
| R2 attention (G31-C) | graph/attention.py:41-153 | ownership model (decision→cho default; task/milestone/project→employee default; explicit owner_role wins); done/archived→resolved, paused→dormant with exact explanations; overdue actionable (overdue flag + explanation with due date); deadline-bearing actionable; no deadline cho/employee actionable-kinds → "unknown" no-inference; client/vendor/external → waiting ("silence alone is not a failure") with follow-up policy (business_days = Mon-Fri count else plain days) flipping to actionable; contact/capability/organization → unknown; `_d` parses first 10 chars ISO |
| R3 dependency_impact (G31-D) | graph/attention.py:156-235 | distinct outputs: blockers (sorted by id; directly_blocked count, direct_ids sorted, downstream_affected = parent-chain + chained depends_on minus direct, shared flag), risks (soft_depends → unresolved), unblocked = blocked-from minus blocker ids; done/verified/superseded resolve; reversed index built once |
| R4 project_health (G30-B) | graph/health.py:79-280 | STATES tuple verbatim ordering; _WORST severity ladder; archived→archived, paused→dormant, done/verified→completed; blocked names dependencies (progress 0.0); leaf overdue→withering; cadence-only→needs-attention; due-soon→growing; resumed ≤14d→recovering (detail.resumed_at); external owner→waiting-external; idea/goal childless→seed; parent aggregation: all-children-completed→completed else worst-child bubbling (severity ≥ needs-attention), cadence+weeks≥1+progress<0.75 → needs-attention, thriving at ≥0.5, stable at ≥0.5 unpressed, else growing with n_done/len(explanations); progress = round-to-even share of completed/thriving ACTIVE children (python round(x,2), bankers) |
| R5 scene manifest (G31-F/G + G34-N) | graph/scene.py:25-339 | MODES whitelist; caps 10/5/10; deterministic md5 grid (_grid: x=(h%12)*52+12, y=layer*96+((h>>6)%4)*22, bump y+40 while taken, in component order) so same state ⇒ same positions; org root component; stations by (-priority,id) bounded with blockades + outcomes (evidence edges + done children) + G32-C rest-summary; ideation: curious renders ≤10 seeds else count-summary; driven renders ≤5 decision stations + risks summary; attention components (requires_action, bounded, sorted by id); capability chips (verified → "verified", else "suggestion"; archived → "unavailable") bounded + summary; operations overlays (budget board label, harness indicator, decision blockers) with seed-42 unchanged layout; schema_version 1, layout_seed 42, types sorted unique, scene_revision md5(scope|mood|nnodes|nedges|max_updated|ops_fp)[:16] |
| R6 routes (census §2) | api/graph.py:99-239 | GET /api/v1/graph (require_auth; 422 bad scope; ETag = md5(scope\|policy\|len\|max_updated)[:16] W/"", If-None-Match → 304 + ETag; response scope/policy/states(STATES)/nodes(node + views + attention)/edges); GET /api/v1/graph/impact (require_auth; dependency_impact); GET /api/v1/scene (require_auth; theme echo; etag sc-<md5(revision)> 304); POST /api/v1/graph/nodes (office_write_auth; 201; 422 ValueError detail); PATCH /api/v1/graph/nodes/{node_id} (office_write_auth; 422); POST /api/v1/graph/edges (office_write_auth; 201; 422); DELETE /api/v1/graph/edges/{edge_id} (office_write_auth; 404 "edge not found"; {"removed": id}) |
| R7 mood + live truth (G34-N) | api/graph.py:35-55, 133-147 | mood = app_settings 'startup' JSON .mood lowercased in (curious, focused, driven) else "focused"; budget_board unverified = kind invoice_received ∧ amount_cents NOT NULL; confirmed = verification LIKE 'confirmed%'; harness_indicator = "Harness station: OpenClaw gateway <offline when no openclaw adapter>, Hermes <unknown when no hermes adapter>" (empty registry is the honest GO-4 state; adapters GO-5/GO-8); decision_blockers = pending approvals count |
| R8 cross-language golden | byte-parity rule | python executes scene_manifest + project_health + dependency_impact on fixed raw rows (fixed ids/timestamps, fixed today=2027-01-15, fixed operations) — Go reproduces the full manifest + health dict decoded-JSON equal (uuid fields and wall clocks excluded from the seeded rows) |
| R9 live boot probe | GO-0 precedent | production binary: graph GET 401/200 + scene + node POST/PATCH + edge POST/DELETE cycles on a real socket |
| R10 economics | GO-1 R23 | LOC split, binary size, timings, deps unchanged |

## Named deferrals (registered)

- health.dimensions (G31-E three-dimension view) has NO route consumer in
  the 101-route census (grep: zero src callers) — not ported; revisit when a
  consumer appears.
- graph/office_gen.py (layout generation module) likewise has no consumer in
  the graph router — not ported.
- /api/v1/org/discover + provider lifecycle → GO-5 (unchanged).

## Evidence log (executed 2026-12-14; criteria unchanged since registration)

- R1 GraphStore — PASS. Route battery: create/patch/add-edge/remove-edge
  contracts with v1 ValueError strings at 422 ("task cannot live under
  organization", cross-scope parenting, cycle refusal, verified-kind rule,
  "priority must be 1-5", owner_role/edge-kind whitelists, self-edge,
  idempotent edge replay (same edge id), 404 "edge not found" + removed
  payload); household root (parent_id null), honest no-op patch, G31-E
  resume stamp on paused→active, verified=false clears verification (and
  reverts a done row to active). Two test-authoring learnings recorded:
  (a) org+household scope ⇒ household ROOT creation, not refusal (both
  stacks agree — refusal is only for non-org cross-scope parenting);
  (b) verified IS valid on milestone/task/capability (False ∈ (0,1,..) in
  python) — port bug "verified must be 0/1" on plain false was found by the
  battery and fixed at the source.
- R2 attention — PASS (route battery + golden): full dict for all 9 seeded
  nodes matched against running python (incl. employee-default task,
  cho-default decision, external waiting, overdue actionable explanation
  with due date, unknown no-inference strings).
- R3 dependency_impact — PASS (golden): blockers sorted by id with
  direct_ids/downstream_affected/shared; risks (soft_depends); unblocked.
- R4 project_health — PASS (golden): healths for the 9-node/3-edge fixture —
  blocked (names dependency), completed (done+verified), seed (idea),
  aggregation (org under active children), growing parents, overdue leaf
  withering (via station states); progress round-half-even parity.
- R5 scene — PASS (golden): full manifest decoded-JSON equal — org root,
  bounded stations with blocked_by/outcomes, G32-C rest summaries (none at
  this size), driven decision stations (none: no blockers), capability
  "suggestion", attention chips (actionable task), budget-board/harness/
  decision-blockers ops chips, md5 grid positions, layout_seed 42, types
  sorted, scene_revision md5(scope|mood|nnodes|nedges|max_updated|ops_fp)
  [:16]. One port bug found here: toInt64 rejected Go `int` (plain-int
  ops values) → ops fingerprint zeros → revision drift; fixed at helper.
- R6 routes — PASS: 401 envelopes on all three reads + four writes; 422
  scope validation on graph/scene (impact has none — v1 parity); ETag
  W/"<16>" + If-None-Match 304 replay (graph + scene sc-<12>); POST/PATCH
  422 ValueError passthrough; 201 created; DELETE {"removed": id}/404.
- R7 mood + live truth — PASS: app_settings 'startup'.mood=driven → scene
  policy "driven"; "NONSENSE" → "focused" fallback; missing key → focused;
  budget_board counts read financial_signals with v1 thresholds
  (invoice_received ∧ amount_cents NOT NULL / verification LIKE 'confirmed%');
  empty harness registry → "Harness station: OpenClaw gateway offline,
  Hermes unknown" (honest state; adapters GO-5/GO-8); pending approvals →
  decision_blockers.
- R8 cross-language golden — PASS (TestGraphGoldenPython): identical raw
  rows (fixed ids + timestamps), injected today=2027-01-15, fixed ops dict;
  python runs scene_manifest/project_health/dependency_impact/attention on
  its own sqlite; Go reproduces decoded-JSON equal (uuid fields absent from
  seeded rows; wall clocks absent by construction). Command: `env -u
  PYTHONPATH go test ./tests/ -run TestGraphGoldenPython`.
- R9 live boot — PASS. Production-env binary on a real socket: graph GET
  401 unauth / 200 with views+attention; scene 200 + ETag → 304 replay;
  node POST 201; impact honest-empty; TrustHosts "*" in effect.
- R10 economics: +1508 code LOC (graphmodel 728 + views 607 + handler 275;
  routes +8 net lines) + 411 test LOC; binary 48.75MB; deps unchanged. Full
  suite + -race green; go vet clean; gofmt clean. 24 test functions with
  the two new GO-4 tests (26 -v PASS lines incl. subtests).
- Deferrals holding: health.dimensions + graph/office_gen.py have no route
  consumer (grep: zero src callers) — unported, revisit on consumer;
  discover/negotiation → GO-5; comms/email → GO-6; chroma → GO-7; deploy →
  GO-8.

## Acceptance → evidence

R1→battery; R2/R3/R4/R5→golden + battery; R6→battery+live; R7→battery;
R8→golden; R9→live socket; R10→above.

## Verdict: GO-4 CLOSES — GO

Execution commit: 1f4f73d (pinned post-hoc per ledger discipline).
Next executable action: register GO-5 (negotiation engine: ProviderLifecycle
Store + negotiate + harness-manifest probing + /api/v1/org/discover +
ownership helpers + negotiation routes + "/" dist statics + readyz boot
gate, per census §2/§6 and the GO-3 registered deferrals).
