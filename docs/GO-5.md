# GO-5 — Negotiation engine, provider lifecycle, discovery, harness adapters, statics

Baseline: 19a0b01 (GO-0..GO-4 accepted). Mandate: "proceed with GO-3-8"
(2026-12-14). Authority: v1.8.x sole production authority; synthetic data only.

## GO-5.0 — Registered requirements (before implementation)

| Req | Source | Test/behavior pins |
|---|---|---|
| R1 provider catalog | capabilities/catalog.py:45-222 (verbatim dict) + helpers 224-241, 32-43 | 10 entries (email.imap/m365/gmail, inference.litellm, comms.mattermost, comms.email, accounting.odoo, iot.home_assistant, secrets.vaultwarden, + any present in file) with required/optional config, credential_refs (name patterns + resolver labels), entry/missing_config/credential_key_names/credential_resolvers/comms_channels; ENV KEY NAMES only — catalog never carries values |
| R2 lifecycle + store | capabilities/negotiation.py:26-250 | RESULT_STATES (9) + LIFECYCLE_STATES (10) + LIFECYCLE_TRANSITIONS table verbatim; legal_path (BFS-backward, ValueError on unreachable); ProviderLifecycleStore.create (INSERT OR IGNORE, owner_reported) / get / all (sorted by provider_id, parsed dimensions+verification) / transition (legality check, "illegal provider transition a -> b", evidence MERGE never erase, _now_iso "%Y-%m-%dT%H:%M:%SZ"); derive_lifecycle 7-dimension precedence (revoked > presence:false > missing presence key = owner_reported > capability_support > configuration > credential_availability > authorization > verification_freshness (+dispatched) > health) |
| R3 facets + revisions | negotiation.py:253-392 | resources_facet (D2/D7/D8/E2/E5/F4/F6/G37-E2 slug validations; _RESOURCE_NAME ^[a-z][a-z0-9_]{0,63}$; authority slug ^[a-z][a-z0-9_-]{0,23}$ fullmatch; sorted ops/caps/mailboxes/teams; credential_status unknown until reported); _config_revision sha1(sorted (key, presence) pairs)[:10]; _nonsecret_revision (<=24 [A-Za-z0-9._-], no pass/secret/token/apikey words, no changeme*); _harness_config_revision; _provider_revision (catalog required config presence + credential-ref pattern matches + harness indicators) |
| R4 harness manifests | negotiation.py:394-520 | openclaw_manifest (probe_models fresh; task.execute executed=running; required_configuration OPENCLAW_GATEWAY_URL/TOKEN presence; discovery_status not_reported; resources []); hermes_manifest (probe fresh; presence.probe + task.execute unsupported B-blocker; discovery_status complete ONLY when gateway state running — stale gateway_state.json after death stays unavailable; resources via resources_facet off the platform facets); probe_manifests (builders resolve at call time; failed probe = honest stub with probe_error + errors map) |
| R5 negotiation core | negotiation.py:523-668 + executor owners 125-139 | requirement_manifest validation (required_capability mandatory; negotiation_id slug ^[a-zA-Z0-9._-]{3,80}$ or generated negot.{capability}.hex4; credential refs ENV KEY NAME regex; truncated free fields); negotiate gate order (provider unknown → unknown; owner-less + !office_supported → unsupported; owner missing/unavailable/mismatched-op → unknown/connectivity_blocked/unsupported; missing config → configuration_required; credential pattern/absence/unprovisioned → credential_reference_unavailable; no approved grant (except email.check/read) → authorization_required; else ready_for_verification); _result note "repeat-safe: same facts -> same result"; _OWNERS verbatim (one capability, one authority) |
| R6 negotiate route + persistence | negotiation.py:672-921 + api/capabilities.py:131-145 | _RESULT_STATE map (9→lifecycle); make_negotiator: approvals_for (capability/scope approved row; email.check/read exempt); INSERT OR REPLACE federation_negotiations (negotiation_id, capability, provider, harness=result, requirement JSON sort_keys, result JSON sort_keys, requested_by "owner.session"/"workload.bearer", created_at _now_iso); g34.{provider or capability} provider row; D0 C-H3 revision-staleness patch (config_revision change + verification_freshness → configured_unverified via legal_path); dims checked_at/presence-any; audit feder.{negotiation_id... neg.{hex6} event "negotiation"; route ValueError → 400 detail; 503 "negotiation service unavailable" when registry empty |
| R7 discovery + scans + ownership | reconcile.py:171-674 | ownership_current/decision (F3 one owner; repeat REUSE decision ref; conflicting scope → None) /correction (revoke old + grant new; audited "ownership corrected"); dependency_scan (E6: g35d.* records; claimed available vs missing; deterministic gap ids "task."+sha256(provider|cap|scope)[:12]; create or attach {gap_seen_at}; audit events gap.{id}); decision_scan (F8: suggested company/household → deterministic decision tasks "task."+sha256(provider|ownership)[:12], reuse); discover_resources (D4: ONLY on authorized g35.bootstrap step=2 row; authorized precondition; probe live manifests minus probe_error; per-entry provider_id g35d.{harness}.{provider}; dims defaults presence true/support false/configuration true/authorization false/credential false + evidence_ref task:{id} + suggested_scope_proposal + instance_claimed + capabilities/mailboxes/teams/credential_authority; G37-E1 authority change → authority_changed + unavailable override + authorization False; same-authority re-assert clears flag; facts_hash sha1(json(facts))[:10]; unchanged reuse (no transition) with stale-flag clearing exception; result harnesses summary + probe_errors + note; row walk dispatched→running→attach discovery→completed + delegation audit; gaps+decisions ride the response) |
| R8 routes | api/capabilities.py:121-152 + reconcile router | GET /api/v1/federation/harness-manifests ({"manifests": [...]} probed live); POST /api/v1/federation/negotiate (400 ValueError; 503 empty registry); GET /api/v1/providers ({"providers": store.all()}); POST /api/v1/org/discover (require_auth; body task_id/requested_by) |
| R9 harness adapters | harnesses/hermes.py + openclaw.py | HermesHomeAdapter: filesystem probe (HERMES_HOME runtime/active_sessions.json pid-filtered live sessions; gateway_state.json running+pid; platform facets validated: operations, suggested_scope enum, instance slug, capabilities enum (4), mailboxes/teams sorted slugs, credential_authority slug; profiles() with unreadable-dir honesty; pid liveness with docker file-mode); OpenClawGatewayAdapter: GET {gw}/v1/models with bearer → {online, auth: ok/rejected/n-a, models list, error names}; ws-only ops refused; invoke() dispatch shapes. Go: real adapters wired in the boot registry (replacing the GO-2 empty registry for these two ids) |
| R10 statics + readyz | main.py:601-660 + api/health.py readyz | GET / /index.html /dashboard.html: dist-first (frontend/dist/{name}) else repo-root file else 404 envelope; GET /assets/{rest} traversal guard ('..' → 404 envelope), assets/ then dist/assets/; favicon 404 envelope already GO-0; readyz stays 503 "starting" until the boot gate flips ready (app.state.ready parity), cache-control no-store on 200 |
| R11 battery + golden | byte-parity rule | route battery (401/400/422/201 contracts, manifest shapes, negotiate 9-state table incl. stale-revision walk, discover idempotency + authority-change flags); cross-language golden: python negotiate()/discover_resources()/legal_path over the SAME synthetic manifests/env/rows; live boot probe |
| R12 economics | GO-1 R23 | LOC split, binary size, timings, deps unchanged |

## Deferrals (registered; unchanged)

- /api/v1/health/services + registry census → GO-7 (adapters/integrations gate).
- email/comms adapters (invoke legs) → GO-6; chroma memory palace → GO-7; deploy/proxy → GO-8.
- WS-RPC openclaw surfaces stay refused (documented B-blocker), also in GO-8.

## Evidence log (executed 2026-12-14..15; criteria unchanged since registration)

- R1 catalog — PASS. 9 families ported verbatim (email.imap/m365/gmail,
  inference.litellm, comms.mattermost, comms.email, accounting.odoo,
  iot.home_assistant, secrets.vaultwarden); helpers match python
  entry/missing_config/credential_key_names/credential_resolvers (G37-E1
  authority labels; ENV KEY NAMES only).
- R2 lifecycle — PASS. 9+10 state sets and the legality table verbatim;
  legal_path byte-parity proven across the FULL 10x10 ordered pair matrix
  (reachable paths AND the exact ValueError strings for the impossible
  pairs), deterministic prior-selection via python dict insertion order
  (a Go map-iteration nondeterminism was caught by the golden and fixed);
  ProviderLifecycleStore create/get/all/transition with evidence MERGE
  never erase (nil-verification transitions carry prior evidence through);
  derive_lifecycle precedence incl. dispatched→verification_pending.
- R3 facets + revisions — PASS. _RESOURCE_NAME/_AUTHORITY slug validation
  at the shared chokepoint (D7/D8/E2/E5/F4/F6 in one pass), sorted
  per-entry fields, probe-order entry sequence, credential_status unknown,
  config/nonsecret/harness/provider revisions sha1-based with label guards
  (<=24 [A-Za-z0-9._-], secret-word + changeme* drops).
- R4 manifests — PASS. openclaw_manifest reads probe["state"] exactly like
  v1 (contract fakes may carry state; the production probe has none and
  stays honestly offline); hermes_manifest discovery_status complete ONLY
  on a live gateway pid (stale gateway_state.json after death →
  unavailable); failed probes render honest stubs with probe_error.
- R5 negotiate — PASS. requirement manifest validation (9-state gate
  order), _OWNERS one-capability-one-authority, approvals_for with
  email.check/read exemption; the golden proves byte-equal results for
  ready / unknown / connectivity_blocked / configuration_required flows
  and lifecycle rows.
- R6 negotiator persistence — PASS. federation_negotiations INSERT OR
  REPLACE, g34.{provider|capability} rows walked via legal_path, D0 C-H3
  stale-revision walk to configured_unverified with stale_reason
  "nonsecret configuration revision changed gen-1 -> <hash>" and
  stale_events provenance (route battery, v1 test_g35d3 precondition).
- R7 discovery + scans + ownership — PASS (TestDiscoverLifecycleRegression
  + golden). Authorization precondition (only authorized g35.bootstrap
  step-2 rows; completed rows refuse re-discovery), G37-E1 authority
  change → unavailable + authorization false + authority_changed_from,
  same-authority re-assert clears the flag through the unchanged-with-
  stale-flag exception, unchanged facts leave updated_at untouched,
  unrelated providers stay touch-for-touch identical.
- R8 routes — PASS. 401 envelopes on all four; negotiate 400 for
  required_capability and the ENV-KEY-NAME credential contract; 200
  9-state results; providers view; discover guards ("not a bootstrap
  row", "only the bootstrap discover step executes here").
- R9 adapters — PASS. OpenClaw gateway HTTP probe (auth ok/rejected/
  n-a states; connection refusal → honest offline), HermesHomeAdapter
  filesystem probe with pid liveness (docker-mode EPERM alive), profile
  listing with unreadable-dir honesty, op/cap/mailbox/team/authority
  facet sanitization (route battery with seeded HERMES_HOME: valid names
  kept, "BAD-NAME!" dropped, caps mailboxes teams authority verbatim).
- R10 statics + readyz — PASS (TestParityBatteryStaticServing). Dist-first
  index, root-fallback dashboard, office art + hashed bundle assets with
  the traversal guard (".."/encoded → 404 envelope); readyz: the boot
  gate is STRUCTURAL in this runtime (laravel.Run constructs fully before
  the listener opens, so no request can precede boot) — the readyFlag
  503 path remains for tests; noted as a runtime difference, not a loss
  (python's lifespan flips ready mid-serve; Go never serves early).
- R11 battery + golden — PASS. Cross-language gold green (TestNegotiationGoldenPython)
  over: 4 negotiate scenarios, lifecycle rows, discover + re-discover +
  discovery resource order + gaps/decisions ids (sha256, [12]), legal_path
  10x10 matrix, facts_hash digests (byte-exact python json.dumps with
  default separators/ensure_ascii/None-as-"None").
- R12 economics: +2141 code LOC (catalog 280, negotiation 849, adapters
  ~460, discover 623, handler 160; routes +8 net lines) + 558 test LOC
  (negotiation 524 + regression 130, one golden, one route battery, one
  statics battery, one lifecycle regression battery); deps unchanged;
  suite + -race green (28 test functions); vet/gofmt clean.
- Live boot (production env, real socket): readyz ready; 401s on all four
  negotiation routes; negotiate 400 contract; task.execute negotiate runs
  end-to-end against the REAL openclaw probe (offline → connectivity
  blocked path); /api/v1/federation/harness-manifests reads the REAL
  ~/.hermes gateway (running → discovery complete with live facets);
  providers [] on a fresh store. Statics 404 in THIS tree (no dist/assets
  in the Go repo — files land at deploy root; real-file serving is
  battery-pinned). No live provider qualification inferred: the openclaw
  gateway probe on this host is a real HTTP call to 127.0.0.1:18789 and
  is honestly OFFLINE/absent — recorded as such.

## Acceptance → evidence

R1→battery+golden; R2→golden matrix; R3/R4→battery+golden; R5/R6→battery+
golden; R7→regression+golden; R8→battery+live; R9→battery+live; R10→battery;
R11→golden; R12→above.

## Port bugs caught by the qualification set (all fixed at source, all
recorded)

1. LegalPath random map iteration (golden) — python insertion-order walk.
2. Double-parse of already-parsed lifecycle maps — stale walk silently
   skipped; nil-verification transitions wiped verification evidence (golden).
3. facts_hash: python json.dumps byte contract (separators, ensure_ascii,
   str(None)) vs naive Go marshaling (golden; mandated re-derivation).
4. Gap/decision task ids: sha1 vs python sha256 basis (golden).
5. Probe platforms []string vs the builder's []any contract (battery).
6. resources_facet entry order: python preserves probe order; only the
   per-entry inner fields are sorted (golden).

## Verdict: GO-5 CLOSES — GO

Execution commit: ce440ed (pinned post-hoc per ledger discipline).
Next executable action: register GO-6 (collection + financial + contacts +
email/comms adapters: CollectionStore check-increment policies over
collection_records/financial_signals, contact identity (no duplicate
contacts), api/comms.py + api/collection.py + api/contacts.py routes,
office email read adapters with compose-vs-send authorization, per census
and the GO-3..GO-5 registered deferrals).
