# G35 — Discovery-driven configuration (harness-assisted move-in)

> Registered 2026-11-29 from the owner's design memo (byte-accurate digest;
> the memo lives in conversation, outcomes land here). Position: G34 phase 4
> shipped (L/M; E/M harness legs BLOCKED-B1), phase 5 (O/P) SUPERSEDED by this
> memo's gauntlet. G35 begins by auditing and extending v1.7.0, not replacing it.

## Thesis

**Discovery-driven configuration, not configuration-driven discovery.**
The harnesses are not starting from an empty environment: they arrive with
configured credentials, live service connections, historical context, tools and
established workflows. The office should inherit awareness of existing
capabilities — without inheriting unrestricted access to credentials — and use
that awareness to propose its own configuration, with the CHO confirming
boundaries. As context accumulates the office should require fewer questions,
fewer configuration steps and less redundant inference.

"The CHO provides direction. The harnesses provide capabilities and context.
The office brings them together into an operating organization."

## Flow (owner's §1)

Charon/OpenClaw (existing tools, credentials, services, workflows) + Hermes
(existing tools, credentials, services, workflows) → Pixel Startup discovery
and reconciliation (what exists · usable · authorized · missing) → proposed
company configuration (business services + objectives) and household
configuration (personal services + objectives) → CHO reviews, confirms
boundaries, resolves gaps, authorizes operations.

## Credential awareness without duplication (owner's §3 contract)

| Information                    | Pixel Startup            | Harness                            |
| ------------------------------ | ------------------------ | ---------------------------------- |
| Provider identity              | Yes                      | Yes                                |
| Available operations           | Yes                      | Yes                                |
| Credential availability status | Yes                      | Yes                                |
| Opaque credential reference    | Where necessary          | Yes                                |
| Raw passwords and tokens       | No                       | Through authorized secret handling |
| Authentication execution       | No                       | Yes                                |
| Organizational authorization   | Authoritative            | Enforced                           |
| Execution evidence             | Persisted                | Produced                           |

Two rules: (1) the office can learn a credential is configured and usable
without reading the credential; (2) a credential's existence never
auto-authorizes a new purpose — **technical capability and organizational
permission are separate.**

## Harness resource manifest (owner's §4 — extension of the G34 manifest, no new protocol)

Illustrative response (illustrative — the real shape is negotiated):

```json
{
  "harness_id": "hermes",
  "discovery_status": "complete",
  "resources": [
    {
      "provider": "home_assistant",
      "configuration": "present",
      "credential_status": "available",
      "verification": "unverified",
      "operations": ["read_entities", "read_history"],
      "suggested_scope": "household",
      "office_authorization": "required"
    },
    {
      "provider": "mattermost",
      "configuration": "present",
      "credential_status": "available",
      "verification": "unverified",
      "operations": ["read_channels", "send_message"],
      "suggested_scope": "unclassified",
      "office_authorization": "required"
    }
  ]
}
```

Harness-suggested scopes stay proposals until reconciled with CHO policy.

## Bootstrap queue (owner's §5 — durable tasks with dependencies, not nine prompts)

01 Inventory registered harnesses · 02 Discover existing provider resources ·
03 Reconcile existing organizational context · 04 Establish business and
personal boundaries · 05 Propose organizational configuration · 06 Resolve
missing permissions (targeted CHO decisions) · 07 Gather authorized baseline
evidence · 08 Establish initial budgets and focus · 09 Identify remaining
service gaps (only justified additions).
Deterministic discovery and reconciliation as much as possible.

## Capability routing (owner's §6)

One task, one accountable execution owner, one reconciled result. Overlapping
capabilities (e.g. both Charon and Hermes reaching Paperless) reconcile to a
primary/alternative routing decided by discovered capabilities, permissions,
reliability, cost and CHO policy — never duplicate dispatch of identical
analytical work.

## Gauntlet

| Gate  | Objective                                           | Disposition at registration |
| ----- | --------------------------------------------------- | ---------------------------- |
| G35-A | Audit v1.7.0 task queue alignment                   | First — see audit below      |
| G35-B | Minimum viable office readiness                     | New                          |
| G35-C | Organizational and harness queue reconciliation     | New                          |
| G35-D | Harness resource and credential-awareness discovery | Partial substrate (manifests exist; resource/credential facets new) |
| G35-E | Existing service inventory and capability routing   | Routing registry new         |
| G35-F | Business and personal email separation              | Partial (scopes exist in v9/v10; mailbox classification new) |
| G35-G | Scoped context resolution                           | Partial (graph scope isolation exists; cross-service context new) |
| G35-H | Previous analysis reuse and incremental updates     | Partial (collection dedup + lifecycle evidence-merge exist; analysis reuse new) |
| G35-I | Harness-assisted configuration proposals            | New (move-in view exists as output surface) |
| G35-J | Progressive service onboarding                      | Partial (per-provider lifecycle exists; sequence automation new) |
| G35-K | CHO work-life balance                               | New (blocked until household decision) |
| G35-L | Procedural office and task visibility               | Substantial substrate (G33/G34-N shipped) — extend, don't rebuild |
| G35-M | Inference economics and duplicate-work prevention   | Partial (zero-inference rules + E10 dedup; economics reporting new; folds G34-O) |
| G35-N | Security, credential boundaries and scope isolation | Partial (ENV-KEY-NAME refs, scope isolation, 400/403 surfaces; folds G34-P) |
| G35-O | Live end-to-end move-in qualification               | Final gate (demo box; never labeled live-integration-success) |

## What v1.7.0 already provides (audit — extend these)

- **Bidirectional negotiation** (`POST /api/v1/federation/negotiate`,
  `GET /api/v1/federation/harness-manifests`): catalog ⇄ harness manifest
  exchange with result states, persisted in `federation_negotiations` — the
  extension point for resource manifests (add resource/credential facets, not a
  second protocol).
- **Credential awareness without duplication**: catalog credential refs are ENV
  KEY NAMES only, availability = key presence, values never read; envelope
  rejects value-like refs. Matches §3's first four rows already.
- **Evidence-gated lifecycle**: 10-state provider lifecycle from 7 independent
  dimensions (presence tri-state, capability, configuration, credential,
  authorization, verification, health), evidence MERGEs, never erases;
  `GET /api/v1/providers` view.
- **Organizational authorization authoritative**: one capability one execution
  authority; capability execution 403s without verified binding + request_key.
- **Durable task queue with dependencies**: TaskStore rows (+ planning/review/
  verify gates), G34-M acceptance turns focus suggestions into tasks, RUN
  protocol dispatches; office restart recovers rows (SQLite) — E23 verified.
- **Zero-inference deterministic paths**: extraction, focus ranking, budget
  assembly are deterministic; E10 incremental-with-dedup on repeats.
- **Scope isolation**: company/household scope on providers/policies/signals;
  household behind explicit authorization; graph cross-scope parenting refused.
- **CHO surfaces**: move-in view, focus view, budget with coverage report —
  the §8 concierge experience renders through these + the G34-N scene overlays.

## Critical acceptance tests (owner's §7)

| Scenario                                      | Required behavior                                                     |
| --------------------------------------------- | ---------------------------------------------------------------------- |
| Harness already has a configured provider     | Discover it rather than request duplicate configuration                |
| Two harnesses expose the same service         | Reconcile resource identity and select an authorized execution owner   |
| Harness has valid credentials                 | Discover readiness without exposing secrets                            |
| Harness has historical findings               | Retrieve and reuse permitted context                                   |
| New harness joins                             | Incrementally discover its resources                                   |
| Existing provider changes                     | Reconcile only affected configuration                                  |
| Office restarts                               | Recover configuration, context and task queue                           |
| No information has changed                    | No redundant analytical inference                                      |
| Credential exists but authorization is absent | No unauthorized execution                                              |
| Service ownership is ambiguous                | Request a targeted CHO decision                                        |

## Blockers carried

- B1 (OpenClaw gateway credentials) — unchanged; harness-side discovery legs
  (G35-D live legs, G35-C reconciliation with real harness manifests) stay
  BLOCKED-B1 until the gateway is provisioned. Office-side schema/mechanics can
  build and be demo-tested meanwhile, labeled demo.
- Household authorization decision — still gates G35-K and every
  `suggested_scope: household` reconciliation.

## Intended move-in experience (owner's §8, verbatim target)

> I've discovered the services already available through your connected
> harnesses. I can use those resources to establish your business and household
> workspaces without requiring you to configure everything again.
>
> My first priority is separating business and personal commitments,
> establishing your financial baseline and identifying where your attention is
> needed.
>
> I'll reuse existing records and previous findings. I'll only ask you for
> missing information, decisions or permissions that I cannot resolve through
> authorized resources.
