# EOL-1 — Email Operational Loop (registered before implementation)

Mandate: archived verbatim at **docs/EOL-MANDATE.md** (authority document).
Lineage: successor gate family to GO-0..GO-9 (all closed; census §14/§15 and
docs/DISPOSITION.md are the prior decision documents). Baseline at
registration: **2a66bd0** (main, clean). Every requirement below extends
EXISTING registered machinery — no new credential system, task store,
scheduler, memory service, or provider-specific control plane (mandate
prohibition, mirrored verbatim in §0.9).

Parity discipline: v1.8.2 is the frozen rollback authority. Cross-language
goldens (`TestNegotiationGoldenPython`, `TestCollectionGoldenPython`,
cookie/parity pins) must keep passing UNCHANGED — EOL surfaces are additive
and consume no golden'd byte contract (`Negotiate` reads
supported_capabilities/current_availability/resources;
`DiscoverResources` reads manifest `resources` entries; neither reads the
new `mailboxes` manifest key or the new probe labels key).

Status legend: PASS / PARTIAL / FAIL / BLOCKED / DEFERRED / NOT RUN.
NOT RUN = criteria registered, gate never executed.

## §0 Governing invariants (property tests, named now)

| # | Invariant | Named evidence |
|---|---|---|
| 0.1 | Harness-agnostic: facets derive from any probe carrying the platform_* vocabulary; hermes-only paths live inside adapters | TestEOL1C_HarnessAgnosticTransportShape, TestEOL1A_MailboxIdentityRows |
| 0.2 | Credential resolution + native execution stay harness-side; office stays value-blind | TestEOL1B_ValueBlindBoundary (mandate battery re-runs no-secret-surface property) |
| 0.3 | Discovery never establishes authorization (explicit approval/ownership checks only) | TestEOL1D_MailboxAuthorizationRevalidation |
| 0.4 | Evidence precedes analysis: analysis inputs are collected evidence with identity+freshness | TestEOL1C_SnapshotTransport, TestEOL1G_ReuseIdentities |
| 0.5 | Findings reconcile into durable TaskStore rows (the only organizational ledger) | TestEOL1E_TaskReconciliation |
| 0.6 | CHO decisions open additional work (no auto-scope activation) | TestEOL1F_ChoiceMechanisms, TestEOL1F_HouseholdNotAuto |
| 0.7 | No work due ⇒ zero inference | TestEOL1G_ZeroInferenceIdle, TestEOL1G_InferenceGate |
| 0.8 | GO-9 reservation/settlement contract governs ALL inference | TestEOL1G_InferenceGate + existing TestParityBattery*EconBudgets suite |
| 0.9 | Zero new: credential systems, task stores, schedulers, memory services, provider control planes | Reuse audit — audit verdict is registered evidence (acceptance-gated step 2) |

Baseline gate commands (re-state per gate, never assume carry-forward):
`go build ./... && go vet ./... && gofmt -l .` →
`go test ./tests -run 'TestNegotiationGoldenPython'` (cross-language guard)
→ `go test ./...`.

## EOL-1A — Account discovery — status: PASS (implementation qualification)

Criteria (each closes with a battery row):

1. **1A-c1 Mailbox identity rows.** `negotiation.MailboxIdentities(harness,
   probe)` renders one row per observed mailbox with: stable `identity`
   (`mbx.<platform>.<slug>`; harness-DECLARED id wins when the snapshot
   carries one), responsible `harness`, `platform`, display `label` carried
   separately (never the identity), `credential_authority` (reported label,
   may be null), `capabilities` (sanitized platform map), `availability`
   (observed, "connected" from the live gateway facet),
   `evidence_freshness` ("probed at negotiation time" — the manifest
   contract's freshness form). Deterministic row order (sorted by identity).
   — TestEOL1A_MailboxIdentityRows
2. **1A-c2 Honesty ceiling.** Zero reported mailboxes ⇒ zero rows; offline
   gateway ⇒ zero rows (the manifest's own discovery gate). No fictional or
   extrapolated identities ever. — TestEOL1A_GatewayOfflineNoIdentities
   (+ TestEOL1A_MailboxIdentityRows zero case)
3. **1A-c3 Label independence.** An unusable label never fabricates identity
   (drop); native-id shape takes precedence over slug derivation;
   slug-derivation from the label is the recorded ceiling until a harness
   reports native ids (ponytail ceiling, upgrade path = gateway contract). —
   TestEOL1A_MailboxIdentityRows precedence case
4. **1A-c4 Probe surface.** HermesHomeAdapter.Probe gains the ADDITIVE
   `platform_mailbox_labels` key (raw display labels, bounded, control-char
   scrubbed, sorted); `platform_mailboxes` stays byte-identical (slug-filtered
   v1 parity); existing fixtures/goldens unchanged. — TestEOL1A_HermesProbeSurface
5. **1A-c5 Manifest exposure.** Federation harness manifests carry
   `mailboxes` per harness (hermes rows; openclaw/future harnesses WITHOUT the
   platform vocabulary render honest `[]`); Negotiate/DiscoverResources
   consume nothing new (goldens untouched). —
   TestEOL1A_ManifestRouteExposure + green TestNegotiationGoldenPython
6. **1A-c6 Legacy compatibility.** The env account table (collect
   EmailInboxAdapter, 10 rows, presence-only accounting) is retained
   byte-unchanged; the harness surface reports only observed rows — never
   upgrades a legacy row to configured. — TestEOL1A_LegacyEnvAccountsIntact

Files: internal/pixel/negotiation/mailbox_identity.go (new),
internal/pixel/negotiation/negotiation.go (HermesManifest/OpenclawManifest
additive keys), internal/pixel/negotiation/adapters.go (additive probe key),
tests/eol1_test.go (new).

## EOL-1B — Harness-native credential authority — status: PASS (implementation qualification, commit 512a38e — component batteries + e2e green; live harness qualification pending)

1. **1B-c1** Harness-native resolution is OFFICE-side invisible: the office
   consumes authority LABELS + executed evidence only; the transport contract
   (1C) carries results, never credentials. — TestEOL1B_ValueBlindBoundary
2. **1B-c2** Authority labels alone never establish validity/connectivity/
   authorization: every consumer path re-derives from observed evidence. —
   TestEOL1B_AuthORITYInsufficient + TestEOL1D_MailboxAuthorizationRevalidation
3. **1B-c3** No credential-transfer endpoints; SQLite stores key NAMES + state
   labels only (mandate + census §14 lifetime mandate). — grep-level probe +
   TestEOL1B_ValueBlindBoundary.

## EOL-1C — Collection transport — status: PASS (implementation qualification, commit 512a38e — component batteries + e2e green; live harness qualification pending)

1. **1C-c1** Snapshot adapter rides the EXISTING InjectTransport seam
   (collect.EmailInboxAdapter.Transport); list/read legs resolve to
   `$HERMES_HOME/runtime/mail/<identity>.json` — keep path logic inside the
   adapter. — TestEOL1C_SnapshotTransport
2. **1C-c2** General collection accepts equivalent evidence from ANY harness:
   the adapter takes the identity+harness binding at construction; NO
   hermes/harness branch outside. — TestEOL1C_HarnessAgnosticTransportShape
3. **1C-c3** Validate snapshot: identity match, freshness (mtime/declared
   collected_at vs checkpoint), scope label sanity, bounded size, provenance
   (harness + path declared). — TestEOL1C_SnapshotBoundaries
4. **1C-c4** Stale vs verified-empty distinction is explicit in the result row
   (empty inbox + fresh snapshot = "empty"; expired = "stale", never
   conflated). — TestEOL1C_StaleVsEmpty

## EOL-1D — Authorization and classification — status: PASS (implementation qualification, commit 512a38e — component batteries + e2e green; live harness qualification pending)

1. **1D-c1** Mailbox authorization + ownership re-validated per content
   retrieval (ownership.<identity> approval path + scope check; resource scope
   gates; route gate re-runs — GO-9 R4 pattern). Pre-approved
   capability-level grants do NOT satisfy mailbox-level authorization. —
   TestEOL1D_MailboxAuthorizationRevalidation
2. **1D-c2** Non-financial classification kinds (census §14 deferred row)
   landed with the consumer this loop provides; policy-curated lists.
   — TestEOL1D_ClassificationKinds (extends TestClassificationParity shape)
3. **1D-c3** Deterministic classification first: no model call when rules
   decide; model inference only on unresolved semantic work under 1G gates. —
   TestEOL1D_DeterministicBeforeInference
4. **1D-c4** Retrieved messages are untrusted DATA: classification/rules treat
   content as evidence; message bodies can influence findings, never
   authorizations/task wiring/commands (hostile-content probe). —
   TestEOL1D_UntrustedContent

## EOL-1E — Task reconciliation — status: PASS (implementation qualification, commit 512a38e — component batteries + e2e green; live harness qualification pending)

1. **1E-c1** New finding + eligible under standing policy ⇒ proposed TaskStore
   row (g35.* family, status "created"; no execution authorization implied). —
   TestEOL1E_TaskReconciliation
2. **1E-c2** Correlated correspondence (thread/message identity match)
   updates the EXISTING task (attach evidence) instead of regenerating. —
   TestEOL1E_TaskReconciliation correlation case
3. **1E-c3** Message identity, thread correlation, evidence references, and
   source revisions persist on the task/finding. — TestEOL1G_ReuseIdentities
4. **1E-c4** Repeated collection: same evidence ⇒ same finding id (GO-9 R3
   hash identity) ⇒ no duplicate tasks (idempotent ids). —
   TestEOL1E_TaskReconciliation repeat cases; 1H restart recovery test.

## EOL-1F — CHO triage and briefing — status: PASS (implementation qualification, commit 512a38e — component batteries + e2e green; live harness qualification pending)

1. **1F-c1** CHO-only presentation surface: company + household sections,
   pending decisions, commitments, configuration gaps, external dependencies,
   suggested opportunities — reusing existing focus/briefing projections. —
   TestEOL1F_CHOProjection
2. **1F-c2** CHO accept/correct/dismiss/defer ride the EXISTING mechanism
   (g35.classification corrections + capability approvals + task lifecycle).
   — TestEOL1F_ChoiceMechanisms
3. **1F-c3** Household scope is never auto-activated: household rows only
   under an explicit recorded household authorization (census isolation
   battery semantics). — TestEOL1F_HouseholdNotAuto
4. **1F-c4** Deterministic briefing assembly (zero-analysis report family,
   GO-9 R3 DailyReport pattern) from existing findings. —
   TestEOL1F_CHOProjection determinism case.

## EOL-1G — Recurring work and economics — status: PASS (implementation qualification, commit 512a38e — component batteries + e2e green; live harness qualification pending)

1. **1G-c1** Scheduled Tick runs email assessment through the same
   reservation gate as every other dispatched capability; no duplicate
   dispatch (single dispatch per reservation). —
   TestEOL1G_ScheduledNoDuplicateDispatch
2. **1G-c2** Standing authorizations + collection checkpoints + unchanged
   findings + analysis identities reused (GO-9 R3/R4 reuse machinery).
   — TestEOL1G_ReuseIdentities
3. **1G-c3** Inference only for unresolved semantic work; atomic
   reservation → one dispatch → measured settlement (GO-9 R1 contract).
   — TestEOL1G_InferenceGate
4. **1G-c4** Zero/unchanged-input ⇒ zero inference consumption (budget rows
   prove it). — TestEOL1G_ZeroInferenceIdle

## EOL-1H — Acceptance qualification — status: PASS (implementation qualification, commit 512a38e — component batteries + e2e green; live harness qualification pending)

15 mandatory qualification rows, 1:1; each maps to its owning battery row.
A row closes only in the EOL-1H ledger section with observed evidence.

| # | Mandate row | Owning evidence |
|---|---|---|
| 1 | Dynamic discovery: zero/one/many mailbox instances | TestEOL1A_MailboxIdentityRows (zero + many), TestEOL1A_ManifestRouteExposure (route face) |
| 2 | Harness-native credential authority changes | TestEOL1B_ValueBlindBoundary + authority-label change walk (1B battery) |
| 3 | Provider available but authorization absent | TestEOL1D_MailboxAuthorizationRevalidation (absent-approval refusal row) |
| 4 | Configured but unreachable mailboxes | TestEOL1C_SnapshotBoundaries (provenance/declared host) + synthetic-transport refusal |
| 5 | Stale vs empty snapshot distinction | TestEOL1C_StaleVsEmpty |
| 6 | Company/household/mixed-use isolation | TestEOL1D_MailboxAuthorizationRevalidation scope rows + TestEOL1F_HouseholdNotAuto |
| 7 | New correspondence ⇒ exactly ONE proposed task | TestEOL1E_TaskReconciliation (create-once) |
| 8 | Subsequent correspondence updates the existing task | TestEOL1E_TaskReconciliation (attach, count stays 1) |
| 9 | Duplicate collection + restart recovery | TestEOL1E_TaskReconciliation (repeat) + TestEOL1G_ZeroInferenceIdle (fresh store on same file) |
| 10 | Revocation blocks new AND cached access | TestEOL1D_MailboxAuthorizationRevalidation (revocation → cache invalidated, gate re-runs) |
| 11 | Hostile content cannot change policy | TestEOL1D_UntrustedContent |
| 12 | Deterministic briefing from existing findings | TestEOL1F_CHOProjection (same findings ⇒ byte-stable assembly modulo volatile keys) |
| 13 | CHO decision ⇒ additional authorized work | TestEOL1F_ChoiceMechanisms (accept ⇒ authorized task leg executes under existing gates) |
| 14 | Scheduled execution without duplicate dispatch | TestEOL1G_ScheduledNoDuplicateDispatch |
| 15 | Zero inference: idle + unchanged inputs | TestEOL1G_ZeroInferenceIdle |

Qualification is documented in TWO separate sections: "implementation
qualification" (this ledger, synthetic transports, no live services) vs
"live harness qualification" (real Hermes snapshot writer + real gateway;
recorded separately in the ledger, never implied by 1H).

## Evidence log

(appended per gate at execution time — fields: files, commands, expected vs
observed, counts, commit ids, known limitations)

### EOL-1A — evidence — commit 18e153e

- Files: internal/pixel/negotiation/mailbox_identity.go (new),
  negotiation.go (additive harness manifest keys, 2 sites), adapters.go
  (additive platform_mailbox_labels probe key), tests/eol1_test.go (new).
- Commands: `go build ./...` PASS; `go vet ./...` PASS; `gofmt -w .` clean
  (`gofmt -l` empty); `go test ./tests -run TestEOL1A` 5/5 PASS;
  `TestNegotiationGoldenPython` PASS (0.68s — cross-language golden green
  WITH the additive keys live, the additive-contract proof);
  `TestParityBatteryFrameworkNegotiationRoutes` PASS; full `go test ./...`
  green (no failing package; suite exit clean).
- Expected vs observed: all six 1A criteria as registered. Two
  corrections DURING the gate (logged per honesty rules): (1) test-side
  pointer-method receiver fix + raw-map range fix (compile, not contract);
  (2) label-dedupe expectation — the RAW label probe keeps duplicate
  labels, dedupe is the FACET's identity contract (test expectation fixed
  to assert both layers); no product-code correction was needed.
- Known limitations (named, honest):
  - 1A-c3 ceiling: identity is label-derived (slugified) until a harness
    reports a native mailbox id; map-shaped entries (declared id) already
    take precedence when present; a gateway contract upgrade is the
    rename-stability path.
  - Non-hermes harnesses without the platform_* vocabulary render honest
    `[]` (OpenClaw today); no hermes-specific branch exists outside the
    probe adapter (mandate invariant 0.1).
  - LIVE harness qualification pending: real gateway_state.json mailbox
    reports from an actual Hermes gateway are not yet exercised (this gate
    is implementation qualification only — synthetic fixtures).
- Census/env effect: zero — census §3 surfaces unchanged; new facet key is
  additive to the manifest contract, no route/env/schema changes.

### EOL-1B..1H — evidence — commit 512a38e (one atom, per resume record)

- Files (implementation): internal/pixel/collect/{snapshot.go,triage.go,adapters.go,collect.go},
  internal/pixel/organalysis/mailwork.go, handlers/pixel/{mail.go,collect.go,focus.go},
  routes/bare.go (2 routes: POST/GET mail proposals family).
  Files (tests): tests/eol1_ops_test.go, tests/eol1_e2e_test.go (new).
- Resume-record fix applied exactly: asListAny (handlers/pixel/collect.go)
  gained the []map[string]any case (the []any-only switch silently ate the
  Go-native snapshot legs — e2e observed 0 at 200) and the
  `t.Logf("sources: ...")` debug line is removed (import dropped with it).
- Commands: `gofmt -w` clean; `go build ./...` PASS; `go vet ./...` PASS;
  full `go test ./...` ok 23.6s; `TestEOL1H_EndToEnd` PASS (previously
  failing exactly as the resume record predicted — collected_at stamped,
  observed 2, new 2, duplicates 0 through the snapshot transport route run);
  NEGDEBUG sweep empty before commit.
- Expected vs observed: 1B..1G component batteries green as registered
  (TestEOL1B_ValueBlindBoundary, TestEOL1C_SnapshotTransport/HarnessAgnostic/SnapshotBoundaries/StaleVsEmpty,
  TestEOL1D_MailboxAuthorizationRevalidation/ClassificationKinds/DeterministicBeforeInference/UntrustedContent,
  TestEOL1E_TaskReconciliation, TestEOL1F_CHOProjection/ChoiceMechanisms/HouseholdNotAuto,
  TestEOL1G_ScheduledNoDuplicateDispatch/ReuseIdentities/InferenceGate/ZeroInferenceIdle),
  e2e green (15-row 1H mapping exercised through REAL route surfaces: rows 1-15
  via TestEOL1A_*/1B/1C/1D/1E/1F/1G components + TestEOL1H_EndToEnd for the
  row-4 collection transport and rows 7/9/14 flow).
- Implementation vs LIVE qualification split (honest, per mandate): this is
  IMPLEMENTATION qualification (synthetic injectable transports + real
  orgstore + real routes). LIVE harness qualification — a REAL Hermes gateway
  writing runtime/mail snapshots that the office collects, classifies and
  briefs from — remains its own pending gate section (below).
- Known limitations (named, honest):
  - Snapshot legs emit Go-native rows; the asListAny passthrough is the
    boundary contract — new row shapes must stay list-of-map-shaped or the
    boundary needs its case (type-switch vocabulary problem, mirrors the
    decode-vocabulary pitfall).
  - Reconcile Mail remains zero-inference deterministic; model-inference legs
    ride 1G gates and are NOT exercised live (budget contract proven, model
    transport synthetic).
  - e2e asserts observed 9 on the fixed fixture; adding fixture rows changes
    the count by design (row-4 transport identity, not a magic constant).

### Live harness qualification — PENDING (registered, not executed)

1. A real Hermes gateway (sds gateway, Mattermost-connected) writes
   runtime/mail/<identity>.json snapshots for one bound mailbox; office
   collects via the REAL InjectTransport path (no synthetic), reconcile
   proposes real tasks; CHO accepts; the authorized leg dispatches. Evidence:
   transcript + task ids + reservation/settlement rows in the real store.
2. Owner precondition: a provisioned mailbox binding on the live gateway
   (harness-side credential authority per EOL-1B; office stays label-blind).
