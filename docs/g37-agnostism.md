# G37 — Infrastructure Agnosticism and Harness-Assisted Configuration

Census date: 2026-12-04. Foundation: v1.8.1 tagged (`f2c8998`); working head
`dee8659` (v1.8.2-era: chief compose thread fix `94071e2`, comms provider
agnosticism `dee8659`). Read-only census per the memo; no census finding
establishes operational support (catalog invariant).

## Objective (as shipped)

Extend the provider-agnostic architecture beyond communications so Pixel
Startup adapts to infrastructure already available through registered
harnesses — **without** becoming an infrastructure management platform. The
office discovers, records, authorizes and references; the harness resolves
credentials and executes natively.

## Governing requirements → verbatim status

| Requirement | Status |
|---|---|
| Discover before configuring | DONE — G35-D bootstrap `discover` step runs only on an authorized row, probes harness manifests fresh (`discover_resources`, reconcile.py) |
| Reuse before provisioning | DONE — nine-step bootstrap queue ends in "gaps (only justified additions)"; D8 scope claims are proposals only |
| Reference credentials, never duplicate | DONE — catalog `credential_refs` carries env-name globs only; availability = key-name presence, never contents; leak guards assert values absent from results and audit rows (`test_capabilities.py:339,344`) |
| Preserve native service permissions | DONE — native permissions never imported: mailboxes/teams labels ride as F4/F6 labels, each needing its own ownership decision; native tool access stays harness-side |
| Organizational authorization, no external permission systems | DONE — one organizational owner per resource (reconcile F3), CAS-guarded; no external directory is recreated |
| Deterministic configuration decisions | DONE — D4 deterministic discovery, D9 same-provider cross-harness ambiguity surfaces for a targeted CHO decision, zero inference |
| No task, no inference | DONE — existing invariant (catalog `known_limitations`) |

## Minimum viable office (DONE, pinned)

SQLite + CHO + one registered harness + native chat. Comms, object storage
(MinIO), ChromaDB and email degrade to honest-empty/unavailable states
(`test_comms_agnostic.py` pins; access-log skip on unreachable storage;
chat-only delivery when no extra channels are configured).

## Credential providers census (the memo's list, corrected)

The office **recognizes reference types; resolution belongs to the harness**.
No office-side resolver is built for any external manager (that would be the
credential manager the memo forbids). Contract after G37-E1:

- `credential_refs` entries may declare `"resolver"`: `env` (default),
  `harness`, `sops`, `vaultwarden`, `os`. Still names-only; values never ride.
- Harness manifests may declare per-platform `credential_authority` slugs
  (G37-E2, below) — the census record shows **which authority resolves a
  resource** without touching values.
- Vaultwarden: catalogued (`secrets.vaultwarden`), honest BLOCKED stub
  (`BlockedVaultwardenProvider`). The live leg stays harness-side (B2).
- SOPS: recognized as a resolver label; office-local decryption is a DECISION
  point (E3, default-skip). Nothing reads decrypted values at rest.
- Native OS / Kubernetes credentials: resolver labels only; no office code
  resolves them (they never enter the office process).
- Optional encrypted local storage: out of office scope; the office keeps
  zero secrets. Owner-side hygiene stays with the harness tooling.

## Revocation without insecure fallback (G37-E1, DONE)

Rule: **never silently substitute an alternative credential source following
revocation or an authorization failure.** Implementation:

- `authority_changed(recorded, observed)` (reconcile.py): a record whose
  observed harness-reported authority differs from the recorded one is
  flagged `authority_changed` in discovery evidence; the office surfaces it
  for re-authorization instead of treating it as the same binding. Unclaimed
  (unknown) authorities never produce a substitution verdict — awareness only.
- Office-side adapter creds behave fail-closed today (absent env key →
  `configured: False` → honest unavailable; `CommsDenied`/`Unavailable`;
  S-02 raw retrieval 403). No fallback path exists to remove.

## Credential authorities census (G37-E2, DONE)

Harness manifests extend the existing D2 resource facet with an optional
`credential_authority` slug per resource (gateway-file declared, label
validated `[a-z][a-z0-9_-]{0,23}`; values cannot ride — the slug cap and
charset reject secret-shaped strings). Discovery merges it into the provider
lifecycle record (evidence merge, never erase). The chief/briefing harness
line appends `credential authorities: <labels>` when reported so the advisory
loop sees the census without new surfaces.

## Acceptance criteria → mechanisms

| Acceptance | Mechanism |
|---|---|
| Harness-only operation | honest degradation pins (`test_comms_agnostic.py`) |
| Existing vault discovery and reuse | catalog entry + harness-declared authority labels; no office vault client |
| Optional SOPS-backed configuration | resolver label; office decryption deferred (decision point) |
| Secure local credential storage where required | office keeps zero secrets; harness-side only |
| No duplicate credential entry when a binding exists | discovery evidence merge (never erase) + one-owner CAS |
| Provider-independent configuration projections | catalog single-source channel/provider derivation; provider_records facets |
| Revocation without insecure fallback | `authority_changed` flag + fail-closed adapters |
| No secret leakage | name-only refs (env-name globs), `_nonsecret_revision` value-shape drop, leak-guard asserts |
| Restart persistence | schema migrations (v11 pins), lifecycle evidence merge |
| No unnecessary infrastructure provisioning | bootstrap ends in justified gaps; discovery provisions nothing |
| Zero idle inference | no-task-no-inference invariant |
| Regression gates | pytest/406+ pins, ruff/pyright 0, npm clean |

## Decision points (open)

- **E3 (default-skip):** office-local SOPS decryption of config. Only build if
  the owner wants office-resident secrets; today resolution stays harness-side.
- Live Vaultwarden leg (B2 blocker) — harness-side; office keeps the reference.

## G37 closure (2026-12-04, E1/E2 accepted, E3 = SKIP)

E1 and E2 accepted at the shipped implementation level. Office-local SOPS
decryption remains SKIP (decision point) — no demonstrated office-owned
responsibility requires it; revisit only when such a responsibility exists.

Narrow closure verification (each pinned in `tests/test_g37_credentials.py`):

1. Authority identifiers cannot carry secret values — slug validation enforces
   at the shared facet chokepoint AND the hermes adapter (charset + ≤24 chars;
   value-shaped labels drop to unclaimed, never stored).
2. Changed authorities invalidate execution eligibility — the lifecycle state
   routes to `unavailable` (legally reachable from every state; full recovery
   walk), `authorization` reverts to required, and the flag records the
   prior authority; recovery asserts on same-authority re-census.
3. Rotation within one authority supports targeted revalidation — rotation
   evidence rides the E5 capability facet; the affected record's fact set
   refreshes while the authority label (and the org owner) stays put.
4. Unknown vs explicitly declared absence stays distinct — `None` (unclaimed)
   vs `"none"` (declared) are different evidence values and surface differently.
5. Unrelated bindings byte-identical — the per-resource facts digest is
   unchanged for providers the rotation does not touch (verified equality).

Architecture freeze retained: no configuration engine, credential manager,
permissions system or secret-resolution protocol was added. Harness-assisted
configuration proposals continue to ride the G35-I/J proposal machinery
(`resource_manifest` claims + `suggested_scope` proposals + D4 discovery).
Final gate evidence: pytest 414/0, ruff/pyright 0, npm PASSED 0.

## Extended, not parallel

Everything here extends: catalog (`credential_refs` resolver tags),
negotiation D2 facets (`credential_authority` label), the D4 discovery merge,
the chief compose harness line, and `provider_records` evidence. No new
protocol, ledger, scheduler or credential manager is introduced.
