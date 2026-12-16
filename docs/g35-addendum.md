# G35 Addendum — Partial Service Maturity and Cross-Service Dependency Discovery

Registered 2026-11-29 from the owner's addendum (byte-faithful digest; the memo
lives in conversation, outcomes land here). Extends docs/g35-discovery.md.

## Objective

Pixel Startup must discover partially configured services, reuse their
operational capabilities and identify missing integrations that can be resolved
using existing organizational resources.

## Initial acceptance scenario

An existing self-hosted OpenProject instance:

- Has an available API.
- Is being used for project management and partial CRM functionality.
- Does not have SMTP configured.
- Exists within an organization that already has email infrastructure.

## Per-gate disposition

- **G35-D (Discovery)**: discover OpenProject through authorized harness
  resource manifests. Identify available capabilities, existing configuration,
  credential readiness and missing functionality. If SMTP configuration cannot
  be established through the available API or authorized administrative
  inspection, its status is **unknown or owner-reported** — never inferred
  solely from absent API fields.
- **G35-E (Routing)**: identify the authorized harness able to access
  OpenProject and the existing email infrastructure; one accountable execution
  owner per task.
- **G35-G/H (Context and reuse)**: retrieve authorized existing project and CRM
  records before proposing new analysis or infrastructure; reuse previous
  findings, process incremental changes; never duplicate OpenProject work
  packages as independent organizational tasks without a defined correlation.
- **G35-I/J (Configuration and integration)**: durable, dependency-aware
  proposals for missing capabilities — for this scenario: discover available
  SMTP providers, determine OpenProject compatibility, identify required
  NONSECRET configuration and credential references, request only missing
  decisions/permissions, propose an authorized configuration task, verify
  outbound notifications after configuration. No container modification,
  credential exposure or test messages without applicable approval. Missing
  SMTP must not prevent use of verified OpenProject API capabilities.
- **G35-M (Economic discipline)**: deterministic capability/configuration
  checks first; repeated discovery of an unchanged configuration gap reuses the
  EXISTING task — no duplicate rows, no repeated analysis (extends C6/C-H3 +
  D4/D6 incremental guarantees with gap-task identity).
- **G35-N (Security)**: service-specific identities, credential isolation,
  organizational authorization. Existing email credentials do NOT automatically
  authorize their use by OpenProject.
- **G35-O (Acceptance)**: the office can 1. discover a partially operational
  service, 2. reuse its available capabilities, 3. identify a missing
  integration, 4. locate a compatible existing organizational resource, 5.
  create a visible integration task, 6. obtain authorization, 7. delegate
  configuration through an appropriate harness, 8. verify the resulting
  capability, 9. update organizational state, 10. avoid duplicate tasks and
  redundant analysis on subsequent discovery.

## Mechanism constraints

Extend the existing federation negotiation, provider lifecycle, TaskStore and
context-resolution mechanisms. No parallel orchestration infrastructure.

## D-track inheritance (D6-D11)

- Honest absence handling: a capability the harness cannot establish (e.g. no
  SMTP visibility through the API) is `unknown` or `owner-reported` in the
  resource facet — absent API fields never downgrade to "missing".
- Missing-integration gaps become durable, dependency-aware TaskStore rows
  with deterministic identity so re-discovery REUSES them (G35-M).
- Service identities stay isolated: one provider's credentials never imply
  another provider's authorization (D3 already pins the general rule).
