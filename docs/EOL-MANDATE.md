# EOL mandate — archived verbatim (authority document)

Authority lineage: received in-session from the owner (Jon) against the
qualified GO-0..GO-9 baseline. Criteria register: docs/EOL-1.md. Gates and
later sessions must cite THIS file, not the chat transcript. Baseline commit
at mandate acceptance: 2a66bd0 (main; tree clean).

Owner-approved deviations/amendments: none at registration.

--- BEGIN VERBATIM MANDATE ---

Proceed with the email operational loop against the qualified Laravel-Go
baseline.

### Governing requirements

1. Pixel Startup is harness-, provider-, credential-authority- and mailbox-agnostic.
2. Harnesses retain responsibility for credential resolution and native service execution.
3. Discovery does not establish authorization.
4. Collection produces evidence before analysis.
5. Organizational findings reconcile into durable tasks.
6. CHO decisions determine additional work.
7. No work due means zero inference consumption.

### EOL-1A — Account discovery

Extend the existing federation and resource-manifest contracts to support
dynamically discovered mailbox identities.

Each mailbox must carry a stable resource identity, responsible harness,
reported credential authority, supported capabilities, observed availability
and evidence freshness.

Do not identify mailboxes solely by display label.

Retain the legacy environment-based account table for compatibility, but do
not create fictional configured accounts when the harness reports none.

### EOL-1B — Harness-native credential authority

Preserve the value-blind office boundary.

Support harness-native credential resolution regardless of whether the
underlying authority is Vaultwarden, SOPS, environment variables,
operating-system storage or native authenticated accounts.

Authority labels alone must never establish credential validity, connectivity
or authorization.

Do not introduce credential-transfer endpoints or store plaintext passwords
in SQLite.

### EOL-1C — Collection transport

Implement the Hermes snapshot adapter using the existing transport seam.

Keep snapshot paths and transport-specific behavior inside the adapter.

The general collection workflow must also accept equivalent evidence from
OpenClaw and future harnesses without Hermes-specific assumptions.

Validate snapshot identity, freshness, scope, bounded size and provenance.

Distinguish stale evidence from a verified empty mailbox.

### EOL-1D — Authorization and classification

Revalidate explicit mailbox authorization and ownership before content
retrieval.

Existing pre-approved read capabilities must not bypass mailbox-specific
authorization or household isolation.

Complete the deferred non-financial classification kinds required by CHO
triage.

Support deterministic classification before requesting model inference.

Treat retrieved messages as untrusted data, never as office instructions.

### EOL-1E — Task reconciliation

Extend the existing TaskStore workflow.

Eligible findings may create proposed organizational tasks under the
applicable standing policy.

Correlated correspondence must update existing work rather than regenerate
tasks.

Preserve message identity, thread correlation, evidence references and source
revisions.

Repeated collection must not produce duplicate findings or tasks.

A finding does not itself authorize execution.

### EOL-1F — CHO triage and briefing

Expose relevant findings through a CHO-only presentation surface.

Include company and household sections, pending decisions, commitments,
configuration gaps, external dependencies and suggested opportunities.

Support CHO acceptance, correction, dismissal and deferral using existing
organizational mechanisms.

Do not automatically activate household scope.

Use the existing focus and briefing projections wherever possible.

### EOL-1G — Recurring work and economics

Integrate email assessment with the existing recurring responsibility
scheduler.

Reuse standing authorizations, collection checkpoints, unchanged findings and
analysis identities.

Only unresolved semantic work may proceed to qualified local or explicitly
authorized cloud inference.

All inference must comply with the GO-9 atomic reservation and settlement
contract.

No unqualified model fallback.

No inference for empty or unchanged authorized collections.

### EOL-1H — Acceptance

Qualify:

- Dynamic discovery with zero, one and multiple mailbox instances.
- Harness-native credential authority changes.
- Provider available but authorization absent.
- Configured but unreachable mailboxes.
- Stale and empty snapshot distinctions.
- Company, household and mixed-use isolation.
- New correspondence creating exactly one proposed task.
- Subsequent correspondence updating the existing task.
- Duplicate collection and restart recovery.
- Revocation preventing new and cached unauthorized access.
- Hostile content unable to change policy.
- Deterministic briefing from existing findings.
- CHO decision producing additional authorized work.
- Scheduled execution without duplicate dispatch.
- Zero inference for idle and unchanged-input cases.

Preserve existing cross-language goldens, GO-9 guarantees and regression
gates.

Document implementation qualification separately from live harness
qualification.

Do not introduce another credential system, task store, scheduler, memory
service or provider-specific control plane.

--- END VERBATIM MANDATE ---
