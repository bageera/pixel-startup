# G35-A — Task queue alignment audit

> Baseline v1.7.0 @ 0565ec9, main even with origin, gates green
> (248 passed / 1 skipped / 2 xfailed incl. this audit's own file).
> A2–A7 executed in-process against the application (TestClient over the
> real routers, `tests/test_g35a.py`) — the running demo container is
> currently wedged at the Docker-daemon level (see Runtime blockers) and the
> in-process reproduction exercises the exact code paths the container
> runs. Demo/lab evidence; never labeled live qualification.

## A2 — Task lifecycle map (authoritative ownership)

**Authoritative store: `TaskStore`** (`persistence/store.py`) over the
`tasks` table — every creation, transition and payload merge CASes through
`TASK_TRANSITIONS` (`persistence/db.py:305`). All other surfaces are
projections. Single writer, no parallel store exists.

Status graph:

```
created → authorized | planning | cancelled
planning → authorized | cancelled
authorized → dispatched | cancelled
dispatched → running | cancelled
running → completed | failed | cancelled | waiting
waiting → running | cancelled
completed → verified
failed / cancelled / verified: terminal
```

State sources and who is authoritative for each:

| state source | component | authoritative for |
|--------------|-----------|-------------------|
| task rows | TaskStore | status, payload (plans, verifier verdicts), idempotency by request_key |
| plan/review/verify gates | capabilities/delegation.py | transitions only, via TaskStore |
| dispatch + blockers | `_dispatch_task` (delegation.py:62) | honest refusal: auditted, blocker B1/B5 recorded **by cancelling the row** |
| approvals | ApprovalStore | pending/decided |
| employee bindings | EmployeeStore | binding_verified, binding_id |
| provider/lifecycle state | ProviderLifecycleStore | configuration/credential dimensions |
| focus suggestions | capabilities/focus.py | derived view (zero inference) |
| CHO conversation | api/ai_compat.py + index.html RUN/OFFER | triggers execute calls; renders responses |
| board projections | api/office_state.py `_TASK_ACTIVE` + dashboard tasksStrip | presentation only |

Frontend rendering: dashboard `refreshTasksStrip()` shows **counts for all
statuses** plus the top-5 `tasks.active` rows (server-filtered to
dispatched/running/waiting). index.html renders no board at all — it only
makes the chat claim "(task row is on the board for tracking)"
(index.html:1665).

## A3 — Reproduction (the reported visibility issue, reproduced and localized)

Evidence lines from `pytest -rx` (exact):

```
XFAIL test_s78_blocked_task_is_not_absent
  - blocked row not on the board (active=[], counts={'cancelled': 1})
XFAIL test_task_accepted_visible_before_dispatch
  - accepted row invisible before dispatch (task_id=focus-7181789371, active=[])
```

Scenario walk (each trace intent → visible state):

| # | Scenario | observed | verdict |
|---|----------|----------|---------|
| S1 | CHO configured, no harness | focus names `missing_prerequisite` (honest) | PASS |
| S2 | CHO + harness, no email | no evidence, queue inputs empty, office boots clean | PASS |
| S3 | CHO + harness + email | signals show the $482.90 invoice; projections populated | PASS |
| S5 | Objective via conversation | row persists before dispatch; replay is idempotent (same task_id) | PASS |
| S6 | Discovery awaiting authorization | non-actionable suggestion refuses acceptance (400); visible in focus view only | PASS |
| S7 | Task blocked by provider requirements | **row → `cancelled` (terminal); board = one count; active=[]** | **FAIL** |
| S8 | Task dispatched to a harness | same path as S7 without gateway (B1 honest cancel) | FAIL (same root) |
| S9 | Harness completion, evidence pending | `completed` not in `_TASK_ACTIVE`; invisible until verified | FAIL (same projection filter) |
| S10 | Office restart with outstanding work | rows persist (SQLite) but stay invisible: loss is presentation, not persistence | BLOCKED (daemon wedged; durability otherwise verified twice in G34) |
| S4 | — | — | SKIP (covered by S1/S2 substrate) |

**First breaking boundary:** not the TaskStore (the row survives) — the
**presentation layer**. `_dispatch_task` converts "blocked by harness" into
terminal `cancelled`, and `office_state.tasks.active` filters
`_TASK_ACTIVE = (dispatched, running, waiting)`. A blocked task is therefore
absent from every durable visible surface, and the chat message claiming
"the task row is on the board" is false in every state the CHO can inspect.

## A4 — Queue alignment invariants

| invariant | status |
|-----------|--------|
| Organizational tasks remain visible before dispatch | **VIOLATED** (repro: focus-7181789371 invisible in `created`) |
| Harness execution records reference durable organizational tasks | PASS (task_id is the correlation id; remote_id stored in audit row) |
| A blocked task is not an absent task | **VIOLATED** (repro: active=[], counts={'cancelled': 1}) |
| A proposed task is not an executing task | PASS (created/planning refuse dispatch transitions; review gate holds) |
| Harness online ≠ execution readiness | PASS (availability stays separate from binding_verified + capability gates) |
| Harness completion ≠ verified organizational completion | PASS (verify-before-done: completed → verified only through the independent verify) |
| Existing valid evidence reused before new analysis | PASS (collection dedup PK, lifecycle evidence MERGE, signal dedup) |
| Queue inspection/projection require zero inference | PASS (pure SQL; byte-identical repeated reads pinned by test) |
| Company/household scopes isolated | PASS (scope guards; household behind explicit confirmation) |

## Root cause

`TASK_TRANSITIONS` lacks a `blocked` state; `_dispatch_task` collapses every
non-dispatch result into terminal `cancelled`, and the single presentation
filter then drops it. One missing state + one filter — not an architectural
fault: the store, CAS graph, audit trail, idempotency and evidence reuse all
hold.

## Minimal corrections proposed (await owner authorization — the memo forbids corrective implementation inside G35-A)

1. Add `blocked` to `TASK_TRANSITIONS` (reachable from created/planning/
   authorized/dispatched/running/waiting on honest refusal; blocked →
   running/cancelled). `_dispatch_task`: not-supported → `attach(blocker)`
   + `transition("blocked")` instead of cancel. ~8 lines.
2. `office_state.tasks.active`: include `blocked` (+ its blocker + objective
   snippet, ≤160 chars). ~3 lines. Dashboard strip renders it unchanged
   (it renders whatever active carries).
3. Regression tests in `tests/test_g35a.py` flip from xfail to pass
   (the two XFAIL lines are the acceptance criteria).

Explicitly rejected for now (no evidence of need): parallel task store,
federation protocol replacement, frontend board redesign.

## Disposition

- PASS: S1–S3, S5, S6 + 7 of 10 A4 invariants (pinned green in
  tests/test_g35a.py).
- FAIL: A4 invariants 1, 3 (presentation), S7, S8; S9 by the same filter.
- BLOCKED: S10's container-level runtime confirmation (demo daemon wedged —
  not an application fault); B1 blocks dispatch-leg live legs as recorded.
- SKIP: none material; S4 folded into S1/S2.

## Runtime blockers (non-application)

- Demo container `pixel-startup` is stuck `Up 13 hours (unhealthy)`;
  `docker rm -f` cannot reap it ("did not receive an exit event"). Recovery
  requires restarting the Docker Desktop daemon, which also restarts
  pixel-mail/minio — **awaiting owner approval** before doing that. The
  office is reachable on HTTP until the wedge (healthz 000), so demo access
  is already down; no data loss (SQLite on the mounted volume).
- B1 (gateway credentials) and the household decision remain as previously
  recorded.
