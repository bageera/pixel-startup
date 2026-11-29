# G34 — Operational Move-In Gauntlet (2026-11-28)

Work-order memo received in conversation (bidirectional provider negotiation,
evidence gathering, budget awareness, organizational focus). Registration and
delta check against the live tree; measured outcomes land here as phases run.

Release baseline: **not v1.5.0** — the memo's baseline predates G36 (v1.6.0,
dcdb601) and this week's chat/HUD/mail increments (tip be62797). All census
below is against tip; ledger reconciliation vs v1.5.0 happens in §A.

## Phase-1 delta check (A–C) as of registration

| Area | Memo requires | Tree state |
|---|---|---|
| A census | Move-in condition reproduced + cause evidenced | §A below — reproduced live, cause evidenced, NOT assumed |
| A census | v1.5.0 reconciliation | Tip is 1.6.0+; ledger covers G31/G32/G33/G36 + 2026-11 chat/mail work |
| B catalog | Versioned provider requirement catalog (per-family prerequisites) | ABSENT — no catalog file/module; only per-provider env contract in email_read.py + comms adapters |
| C negotiation | Capability manifest (harness→office) | PARTIAL: G23 federation manifest ships one-way (GET /api/v1/federation/manifest, POST events); no per-provider availability/verification fields |
| C negotiation | Organizational requirement manifest (office→harness) | ABSENT |
| C negotiation | Negotiation result states (9 states) + execution envelope | PARTIAL: execution envelope exists (G36-4 executor, request_key idempotent, approval reference, audited); result-state vocabulary is two-valued (dispatched/not), not the 9-state contract |

## §A — Move-in condition reconciliation (evidenced, sanitized)

Memo scenario: "Charon appears online; OpenClaw gateway info empty; platforms
empty; email reported configured by owner; no tracked verification task."

Reproduced against the live stack (2026-11-28, container restarted from tip):

1. **OpenClaw gateway info empty — cause evidenced.** `.env` census (names
   only): no `OPENCLAW_*` keys exist on this host. G36-4 shipped gateway
   discovery + audit `deleg.task.*` rows consistently recording
   `outcome=deny/gateway offline`; every dispatch path (executor and chief
   OFFER loop) answers honestly without inventing gateway data. Cause:
   owner-controlled credentials not yet provisioned (B1 of the openclaw
   blockers), not an incomplete/discovery/auth bug.
2. **Platforms empty — cause evidenced.** Comms adapters (G13) read
   `configured` from the adapters themselves: office chat is inherent and
   live; mattermost has no credentials on this host → reported
   "configured=no, not configured". Cause: missing creds; not probe failure.
3. **Email "reported configured" — superseded by this week's work.** The
   memo's premise (owner report, nothing verified) is older than the tree:
   the office now has a live demo mailbox (`pixel-mail` GreenMail sidecar,
   10 accounts, seeded mail), the adapter reads it over real IMAP,
   `GET /api/v1/email/check` answers live, and chief-mode context carries a
  MAIL block. **However**: verification ran through the OWNER path (owner
   session routes), not through harness (Charon/OpenClaw) execution — the
   harness path stays pending on the gateway blocker. Honest status for the
   memo's E08: PASS for the demo provider via owner path; harness-path
   verification PENDING (B1).
4. **No tracked verification task — reconciled.** True in the memo's era
   (2026-11-23 rows all cancelled, zero execute-route hits — evidenced in
   the 2026-11-28 chat-dispatch census). Now fixed: the chief OFFER →
   Approve & dispatch loop creates the task row BEFORE dispatch, so any
   asked-for verification work lands on the board and is trackable. The
   missing piece is the harness-side execution, not the tracking.

**G34-A status: reproduction + cause evidence complete; full A PASS still
needs the formal inventory sweep items (credential-reference mechanisms,
budget models, scene integration) recorded below as §A inventory.**

## G34 gate status vs memo (A–P)

- A — census/reconciliation: DONE (this section, evided causes; v1.5.0..tip reconciled).
- B — provider requirement catalog: SHIPPED (catalog.py, CATALOG_VERSION=1, 8
  families; no values, names only; entries never qualify providers).
- C — bidirectional negotiation: SHIPPED (harness manifests probed per call;
  requirement manifest; 9-state results; repeat-safe persistence; envelope at
  the execute route with credential-ref NAME validation + expiration).
- D — provider lifecycle: SHIPPED (10 states x 7 tri-state dimensions,
  legality graph + shortest-path walker, evidence-merge, restart-durable via
  migration 8; GET /api/v1/providers).
- E — live email verification via harness: BLOCKED pending OpenClaw
  gateway credentials (B1); owner-path demo verification exists. The
  office-side E loop (owner report → negotiate → durable task row →
  lifecycle update) shipped with v1.7.0; only the harness dispatch leg
  waits on B1.
- F — CHO move-in experience: SHIPPED — GET /api/v1/org/move-in assembles
  mode/goals/providers/policies/accounts + next steps in human terms
  (api/onboard.py). No federation internals surfaced.
- G — authorized evidence gathering: SHIPPED — collection policies
  (account/scope/lookback ≤90d/max ≤50/retention) + collection runs that
  persist MESSAGE METADATA ONLY (id/subject/from — provenance, dedup via
  (account, message_id) PK, schema v9). Live on the demo box: run1
  collected 10, repeat run new=0 duplicates=10, zero inference. Household
  policies require explicit household_authorized confirmation and never
  enter the company view (scope-filtered move-in).
- H — financial signal extraction: SHIPPED — deterministic extraction over
  collected message metadata (capabilities/financial.py; no mailbox access,
  no inference): kind detection, conservative amount regex (ambiguous
  subjects stay unpriced), counterparty from the collected from-address;
  unknown amount/currency/due/recurrence stay NULL, never invented; signal
  identity = hash of the dedup key, so a duplicate reminder merges into one
  obligation (source_refs evidence merges). Live: created=2 merged=2
  skipped=6 over 10 demo records; invoice $482.90 reported with
  confidence 0.9.
- I — financial reconciliation: SHIPPED — evidence states
  (unverified/confirmed_obligation/confirmed_payment/conflicting/superseded);
  CHO explicit confirm is the only authoritative source on this host
  (POST /api/v1/finance/signals/<id>/confirm); same-counterparty amount
  disagreements surface as conflicts, never auto-resolved; email-derived
  signals never posted as accounting transactions.
- J — company budget view: SHIPPED — GET /api/v1/finance/company-budget:
  priced obligations/recurring/confirmed payments with per-signal traceability,
  cash unknown (runway explicitly not calculated), receivables empty, coverage
  report naming missing authoritative sources (Odoo/Paperless) and unpriced
  signals; mailbox-derived expenses labeled NOT a complete budget.
- K — household budget view: BLOCKED — household authorization model
  undefined on this host (owner decision pending). Extraction/reconciliation
  scope plumbing accepts 'household' behind explicit authorization when the
  decision lands.
- L — organizational focus engine: SHIPPED — GET /api/v1/org/focus converts
  evidence into explainable attention items ranked by explicit policy
  (decisions first, then dated, then confidence): CHO decisions (pending
  approvals, overdue G31 commitments), missing prerequisites (lifecycle
  states), vendor dependencies (financial signals). Every item carries
  reason/urgency/impact/responsibility/confidence/actionability and a
  suggested action that stays a suggestion until accepted; external
  counterparties rank as dependencies, never CHO failures.
- M — delegation/execution closure: PARTIAL — the office leg is live:
  POST /api/v1/org/focus/<item>/accept creates an idempotent durable task
  row (verified on the demo box, focus-9e65c100a3) queued for dispatch via
  the chief RUN protocol. The native harness execution leg stays
  BLOCKED-B1; office-native examples (budget summary, renewals) work
  without it. No financial transaction fixtures used.
- N — living office integration: SHIPPED — the scene manifest now carries
  bounded additive overlays fed by live office truth: a budget board
  ("N unverified obligations, M confirmed"), an honest harness station
  indicator ("OpenClaw gateway offline, Hermes online"), and a decision
  blocker chip (pending approvals count). Chip positions stay derived from
  ids (seed 42) so the layout never regenerates; the revision fingerprint
  includes the operations state so presentations refresh. Textual views
  (focus/move-in/budget/reconciliation) complete the lightweight surface.
  Live: post-restart scene shows 'Budget board: 1 unverified obligations,
  1 confirmed'.
- O — economic discipline: PARTIAL (see earlier note).
- P — security/adversarial gauntlet: NOT STARTED.

## Blockers to live qualification (owner-controlled, per blocker register)

1. **B1** OpenClaw gateway URL + token (harness-path verification, E).
2. Real mailbox host + per-account credentials (swap `EMAIL_IMAP_HOST`
   demo → real; one env change end).
3. Household scope authorization decision before any G34-K work.

## Sequence

Phase 1 next: G34-B catalog (small, no inference) then G34-C negotiation on
top of the G23 manifest. No automatic background inference at any point;
qualification through the demo provider is labeled demo, never "live
integration success".

## Phase status

- Phase 1 (A–D): SHIPPED (v1.7.0, edb3d42).
- Phase 2 (E–G): SHIPPED except the E harness-dispatch leg (BLOCKED-B1) —
  0188cd2.
- Phase 3 (H–K): SHIPPED except K (household authorization decision pending) —
  a1d45c2.
- Phase 4 (L–N): SHIPPED except the M harness-execution leg (BLOCKED-B1).
- Phase 5 (O–P): **SUPERSEDED** — folded into the G35 gauntlet
  (M→G35-M inference economics, P→G35-N credential boundaries/scope
  isolation). Successor: docs/g35-discovery.md (discovery-driven
  configuration; G35-A audits and extends v1.7.0, no replacement).

Durability note: one CHO confirm was observed lost across a container rebuild
during pre-release testing; re-confirmed and verified durable across two
subsequent full restarts (E23 scenario). Watched, not silently resolved.
