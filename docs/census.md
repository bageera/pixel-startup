# pixel-startup → Laravel Go full swap: live surface census

Generated 2026-12-07, session census at HEAD `adc9c1f` (main, clean tree).
Source of truth: repo grep/static extraction + live gate runs; nothing inferred from memory.
Purpose: the checklist a full Laravel-Go rewrite must reproduce, section by section.

---

## 1. Runtime shape today

- One FastAPI process (`src/pixel_startup/`, ~10.5k lines py): HTTP API + static file host. uvicorn on **:19000** (Settings `PORT`, k8s containerPort 19000, Service 80→19000).
- Serves the built frontend: `/`, `/index.html`, `/dashboard.html` from `frontend/dist/` (vite, two entries) with root-level HTML fallback; `/assets/{rest:path}` serves repo `assets/` first, then `dist/assets`, traversal-guarded; `/favicon.ico` intentionally 404s with the error envelope (node-era byte parity).
- SQLite: **`data/pixel_startup.sqlite3`** (`PIXEL_DATA_DIR`, default `./data`), `PRAGMA journal_mode=WAL`, `PRAGMA foreign_keys=ON`, migrations stamped in a `schema_migrations(version, applied_at)` table.
- No websockets served, no broadcast channel. HUD/dashboard are HTTP-polling (fetch cycles). The OpenClaw gateway integration is an outbound WebSocket-RPC **client** (`harnesses/openclaw.py`, default `http://127.0.0.1:18789`), not a served surface.
- Error envelope on every path: `{"error":{"code","message"}}`; 422 returns validation locations only (input never echoed); 500 opaque; no catch-all proxy (G36-C5b removed it).
- Auth (`security/auth.py`): cookie **`pixel_session`** verified as EITHER legacy-node format `<issued_ms>.<hmac-sha256 hex>` over `"pixel-office-session:ts"` (12h TTL) OR python `v1.<expiry_ms>.<hex>` — both fail closed (secret unset ⇒ always 401) — OR `Authorization: Bearer` byte-match on `PIXEL_API_TOKEN`. Second dependency `office_write_auth` (office_compat.py:354) = kiosk bypass when `PIXEL_ALLOW_NO_PASSWORD=true`, else `require_auth`.

## 2. Routes — 101 total, 18 routers + page routes (no prefixes; unknown → 404 envelope)

```
api/ai_compat.py        GET  /api/ai/status                                    (no auth)
                        GET  /api/briefing/ai                                  (office_write_auth)
                        POST /api/ai/chat                                      (office_write_auth)
                        GET  /api/v1/chief/channels                            (office_write_auth)
                        POST /api/v1/chief/channels                            (office_write_auth)
api/capabilities.py     GET  /api/v1/delegate/{task_id}/plan
                        GET  /api/v1/delegate/{task_id}/result
                        GET  /api/v1/federation/harness-manifests
                        GET  /api/v1/federation/manifest
                        GET  /api/v1/providers
                        POST /api/v1/capabilities/execute
                        POST /api/v1/delegate/{task_id}/review
                        POST /api/v1/federation/events
                        POST /api/v1/federation/negotiate
api/chief.py            GET  /api/v1/chief/advise
api/config_v1.py        GET  /api/v1/auth/check
                        GET  /api/v1/collision
                        GET  /api/v1/config
                        GET  /api/v1/move-in
                        GET  /api/v1/rooms
                        GET  /api/v1/version
                        POST /api/v1/auth/logout
                        POST /api/v1/collision
                        POST /api/v1/config
                        POST /api/v1/rooms
api/email_compat.py     GET  /api/email/accounts
                        GET  /api/email/inbox
                        GET  /api/email/unread/all
                        GET  /api/email/{message_id}
                        GET  /api/v1/email/accounts
                        GET  /api/v1/email/check
                        GET  /api/v1/email/message
api/environment.py      GET  /api/environment
                        PUT  /api/environment
api/graph.py           DELETE /api/v1/graph/edges/{edge_id}
                        GET  /api/v1/graph
                        GET  /api/v1/graph/impact
                        GET  /api/v1/scene
                        PATCH /api/v1/graph/nodes/{node_id}
                        POST /api/v1/graph/edges
                        POST /api/v1/graph/nodes
api/health.py           GET  /api/v1/health/services
                        GET  /api/v1/ping
                        GET  /healthz
                        GET  /readyz
api/memory.py           GET  /api/v1/memory/search                             (owner-authed, scope-required; G11)
api/office_compat.py    GET  /api/agent/{agent_id}/command
                        GET  /api/collision
                        GET  /api/config
                        GET  /api/contacts/search
                        GET  /api/contacts/{contact_id}
                        GET  /api/environments
                        GET  /api/log
                        GET  /api/messages
                        GET  /api/orgs/search
                        GET  /api/presence
                        GET  /api/rooms
                        GET  /api/sync/status
                        GET  /api/v1/contacts/search
                        GET  /api/v1/contacts/snapshot
                        GET  /api/v1/contacts/{contact_id}
                        GET  /api/vault/item/{item_id}
                        POST /api/agent/{agent_id}/arrived
                        POST /api/agent/{agent_id}/command
                        POST /api/agent/{agent_id}/command/ack
                        POST /api/agent/{agent_id}/move
                        POST /api/auth/login
                        POST /api/collision
                        POST /api/config
                        POST /api/email/send
                        POST /api/log/clear
                        POST /api/rooms
                        POST /api/v1/contacts/ingest
api/office_layout.py    GET  /api/v1/office/layout
                        POST /api/v1/office/layout/apply
                        POST /api/v1/office/layout/theme
api/office_state.py     GET  /api/v1/office/state
                        GET  /api/v1/tasks/reconcile-candidates
                        POST /api/v1/office/onboard
api/onboard.py          GET  /api/v1/org/move-in
capabilities/bootstrap.py   GET  /api/v1/org/readiness
                            POST /api/v1/org/bootstrap
capabilities/collection.py  GET  /api/v1/collection/policies
                            POST /api/v1/collection/policies
                            POST /api/v1/collection/run/{policy_id}
capabilities/financial.py   GET  /api/v1/finance/company-budget
                            GET  /api/v1/finance/reconciliation
                            GET  /api/v1/finance/signals
                            POST /api/v1/finance/extract
                            POST /api/v1/finance/signals/{signal_id}/confirm
capabilities/focus.py       GET  /api/v1/org/focus
                            POST /api/v1/org/focus/{item_id}/accept
capabilities/reconcile.py   GET  /api/v1/org/queue
                            GET  /api/v1/org/work-life
                            POST /api/v1/org/discover
                            POST /api/v1/tasks/{task_id}/reconcile
main.py (pages)         GET  /  | /index.html | /dashboard.html | /assets/{rest:path} | /favicon.ico
```

Route inventory precedent on disk: `docs/migration/api-inventory.md` (node→python migration corpus).

## 3. Environment surface (names only; values never recorded)

A. Settings fields (config.py, read from env/.env — env name = field uppercased):
- Memory: CHROMA_URL*, CHROMA_API_TOKEN*, CHROMA_TIMEOUT_SECONDS=5.0, CHROMA_MEMORY_COLLECTION=botmarley, CHROMA_EMBED_URL*, CHROMA_EMBED_MODEL=nomic-embed-text
- Object storage: MINIO_ENDPOINT*, MINIO_BUCKET=pixel-artifacts, MINIO_ACCESS_KEY*, MINIO_SECRET_KEY*
- Comms: MATTERMOST_URL*, MATTERMOST_TOKEN*, MATTERMOST_CHANNELS="", MATTERMOST_TEAM=""
- Read-only infra: ODOO_URL*/ODOO_API_KEY*, HOMEASSISTANT_URL*/_TOKEN*, RUNDECK_URL*/_TOKEN*, GRAFANA_URL*/_TOKEN*, GITHUB_URL=api.github.com/GITHUB_TOKEN*, FRESHRSS_URL*/_TOKEN*
- AI: LITELLM_URL (alias LITELLM_API_URL)*, LITELLM_TOKEN (alias LITELLM_API_KEY)*, LITELLM_MODEL*
- Calendar: CALENDAR_URL*, CALENDAR_TOKEN*
- Ops: PORT=19000, PIXEL_DATA_DIR=./data, PIXEL_SESSION_SECRET*, PIXEL_API_TOKEN*, DASHBOARD_PASSWORD*, PIXEL_ALLOW_NO_PASSWORD=false
- Harnesses: OPENCLAW_GATEWAY_URL*, OPENCLAW_GATEWAY_TOKEN*, HERMES_HOME*
(* = secret/capability with no default; presence flags is_*_set gate behavior)

B. Direct os.environ reads (15): EMAIL_DOMAIN, EMAIL_IMAP_HOST, EMAIL_IMAP_PORT, EMAIL_IMAP_TLS, EMAIL_USER, EMAIL_PASSWORD, MAIL2_HOST, MAIL2_USER, SSH_KEY_PATH, OPENCLAW_DEFAULT_MODEL, OPENCLAW_GATEWAY_URL, OPENCLAW_GATEWAY_TOKEN, HERMES_HOME, PIXEL_HERMES_LIVENESS, PIXEL_STARTUP_ENV_FILE.

C. `.env.example` tracked keys: PORT, LITELLM_API_URL, LITELLM_MODEL, PIXEL_DATA_DIR, DASHBOARD_PASSWORD, PIXEL_API_TOKEN.

D. k8s: Secret `pixel-secrets` — keys DASHBOARD_PASSWORD, PIXEL_SESSION_SECRET, PIXEL_API_TOKEN.

## 4. SQLite schema — 20 tables (22 CREATE stmts incl. IF-NOT-EXISTS variants)

employees, runtime_bindings, tasks, approvals, audit_events, provider_records, app_settings, executions, capability_approvals, task_results, graph_nodes, graph_edges, graph_nodes_stage, graph_edges_stage, federation_negotiations, collection_policies, collection_records, financial_signals, contacts, schema_migrations.
Latest schema version on disk: v11 (CRM contact substrate, per v1.8.2 changelog). Continuity requirement: office state must survive cutover — same sqlite file, or a one-shot data migration into whatever the Go side uses.

## 5. Outbound integrations (all capability-gated on env presence)

| Integration | Module | Talks to |
|---|---|---|
| Chroma institutional memory | integrations/chromadb.py | /api/v2/heartbeat, tenant-scoped /api/v2/tenants/{t}/databases/{d} (v1.0.0-v2 adapter); client-side embeddings via CHROMA_EMBED_URL Ollama /api/embed with /v1/embeddings fallback (G11) |
| MinIO object storage | integrations/minio.py | S3-compatible endpoint, bucket pixel-artifacts (G12) |
| Mattermost comms | integrations/comms.py | url+token, channel allowlist; team is reference-only (harness owns channels) (G13) |
| Infra providers (read-only) | integrations/infra.py | odoo / homeassistant / rundeck / grafana / github-api / freshrss — probe/health/invoke shapes (G15) |
| LITELLM AI | ai_compat, providers | chat/briefing (aliases keep ONE secret feeding node-era names) |
| Email read | integrations/email_read.py | IMAP4 (EMAIL_IMAP_HOST/PORT/TLS, EMAIL_USER/PASSWORD, EMAIL_DOMAIN); MAIL2_* secondary |
| Email send | api/office_compat.py POST /api/email/send | provider-dependent path |
| OpenClaw gateway | harnesses/openclaw.py | WebSocket RPC client (hello-ok, snapshot.presence), default 127.0.0.1:18789 (G7) |
| Hermes harness | harnesses/hermes.py | filesystem HERMES_HOME (default ~/.hermes), read-only (G8) |
| Calendar | calendar_url/token | scheduling surface |

## 6. In-process background work

- `capabilities/schedules.py` — `tick(db, now_ms)`: the schedule sweep (exercised in tests/test_g35j.py, test_g35n.py, test_g35o.py).
- proposals.py / reconcile.py perform staged task processing within request flow (no daemon loops found; no k8s CronJobs in the stack).
- No external cron surfaces in this repo; the Hermes-groomed memory palace (botmarley collection) is groomed OUTSIDE this app (G11 note: groomer stamps scope=company; `--backfill-scope` exists).

## 7. Deploy surfaces (deploy/pixel-stack.yaml, k8s kind)

- PVC `pixel-data` (5Gi, RWO) — sqlite volume; comment: shared PVC, only ONE backend mounts read-write.
- Deployment `pixel-backend-python` — ghcr.io/bageera/pixel-startup-backend:latest, containerPort 19000, runAsUser 1001, envFrom pixel-secrets, HERMES_HOME hostPath /data/hermes-home (Directory).
- Deployment `pixel-office-js` — ghcr.io/bageera/pixel-startup:latest, containerPort 19000, runAsUser 1000 — legacy node image STILL DECLARED (replicas 1) as rollback baseline; Service no longer selects it ("live presence until retirement").
- Service `pixel-office` — selector app=pixel-backend-python, port 80 → 19000.
- NetworkPolicy `pixel-default-deny` — Ingress deny for both app labels (edge / same-namespace only); no egress policy.
- No CronJobs. `scripts/restart-stack.sh` is the only host script.
- CI: `.github/workflows/python-image.yml` — triggers: push + `build-push` (manual); runs `make python` (build/push backend image).
- Makefile vars: IMAGE=pixel-startup, BACKEND_IMAGE=ghcr.io/bageera/pixel-startup-backend, ENVFILE=$(wildcard .env), VERSION=$(package.json). Targets: help pixelnet test build push-image pull start stop restart minio run tag mail seed-mail contracts python-setup python-test.

## 8. Gates (recorded 2026-12-07, HEAD adc9c1f)

- npm gate: LIVE GREEN — `npm run test` (node tests/office-loop.js): PASSED, 0 failed.
- pytest gate: LIVE-CONFIRMED at HEAD — **416 tests collected** (`env -u PYTHONPATH uv run pytest --collect-only`). Earlier in-session failure was environmental, NOT repo: Hermes CLI shells export `PYTHONPATH=<harness 3.14 site-packages>`, which shadows the project 3.12 venv (phantom `pydantic_core` ImportError). Repo venv healthy after `unset PYTHONPATH`. From Hermes-managed shells, run gates as `env -u PYTHONPATH uv run pytest`. 416 passing last green at HEAD commit.
- Lint/type: ruff 0 / pyright 0 last green; HEAD commit notes a pre-existing separate HEAD-gate red (4 pyright + 12 format drift; CI failure on v1.8.2) — unrelated to this census.
- Contract layer: contracts/README.md + 15 JSON schemas (ActivityEvent, AgentCapability, AgentIdentity, AgentStatus, ApprovalRequest/Result, AuditEvent, CredentialReference, DocumentReference, HealthStatus, MemoryReference, ProviderDescriptor, RuntimeBinding, Task, TaskReceipt, TaskResult) + Makefile `contracts` target — the behavioral parity anchor for any rewrite.
- Typed-client regeneration: tools/gen-api-types.py (FastAPI OpenAPI → frontend/src/api/schema.d.ts, 3621 lines).

## 9. Frontend inventory (frontend/ — vite two-entry SPA, no framework)

- src/main.ts (3), src/api/client.ts (39), src/api/schema.d.ts (3621, generated), src/hud/main.ts (2625), src/dashboard/main.ts (1336), src/dashboard/assetProbe.ts (15) — 7,639 TS lines.
- Dev: proxies /api + /assets → localhost:19000 (VITE_API_UPSTREAM override). Build: outDir dist, entries index.html + dashboard.html; repo root HTMLs remain the no-build fallback.
- package.json: version 1.8.2, single script `test` = node tests/office-loop.js.

## 10. Existing migration corpus (direct precedent)

docs/migration/: MANDATE.md, MIGRATION-LEDGER.md, G0-repository-inventory.md, G1-baseline.md, api-inventory.md, integration-inventory.md, security-findings.md, fixtures/ — the node→python strangler record. A Laravel-Go swap is the same exercise with a bigger surface delta; the ledger discipline (gates per step, cutover rehearsals via tools/cutover_rehearsal.sh, tools/backup.py) is the established house style.

## 11. The swap checklist (derived — what must survive)

1. All 101 routes with the exact error envelope, auth matrix (require_auth / office_write_auth kiosk bypass / deliberate publics), and response shapes pinned by tests.
2. Cookie auth byte-parity: BOTH accepted cookie formats + bearer + fail-closed semantics.
3. SQLite data continuity: 20 tables, WAL, schema_migrations stamping; owner state survives cutover.
4. Env surface: ~41 settings + 15 direct reads under the SAME NAMES (owner secrets unchanged; LITELLM_API_URL/KEY alias compat is explicit house policy).
5. Integration behaviors: chroma v2 tenant-scoped adapter + client-side embeds, minio, mattermost, IMAP read, litellm, infra probes, openclaw WS-RPC client, hermes filesystem harness.
6. Static/file semantics: dist-first with assets/ override and favicon-404 parity; two-page (HUD + dashboard) shape.
7. schedules.tick sweep semantics.
8. Deploy parity: :19000, Service/NetworkPolicy/PVC/secret names, HERMES_HOME mount, securityContext (non-root 1000/1001).
9. A Go-side gate set that pins what pytest pins (416) — contracts/ schemas are the cross-language anchor; npm office-loop behavior needs a Go or node-side equivalent.
10. Ops workflow: Makefile targets, restart-stack.sh, image build/push CI, gen-api-types equivalent for typed client continuity.

## 12. Open items

- RESOLVED 2026-12-07: the full v2.0 architecture proposal arrived (608-line doc, archived at ~/.hermes/pastes/paste_2_082006.txt) — reviewed against this census in §13.
- Gates live status at census time: npm PASSED 0 failed; pytest 416 collected (PYTHONPATH caveat, §8).

## 13. Review: v2.0 proposal vs census (2026-12-07)

Verdict: the proposal's shape is sound and matches house precedent — docs/migration/ ledger discipline, strangler-style cutover, TaskStore-stays-authoritative, credential references stay value-free (mirrors G37 and contracts/CredentialReference.schema.json exactly). GO-0 vertical slice + go/no-go + plain-net/http control is the right next step, and v1.8.x stays operational throughout. The doc honestly discloses it had no source-level census — this file IS that census, and GO-0 should cite it per requirement row.

Corrections before GO-0 starts (doc claims vs repo truth):

1. §1/§2 "Legacy Express/Node.js" rows are STALE: the node tier was fully retired at v1.8.1 (server.js deleted; the `pixel-office-js` Deployment in §7 is a declared-but-unselected rollback baseline). The consolidation argument survives, but v2.0 must port zero compatibility surfaces that no longer exist. The 101-route census table (§2) is authoritative.
2. Inertia tension (§1 "HTML templates or Inertia" vs §3/GO-0/GO-5 "preserve Canvas/UI behavior", "Existing Pixel Office renders against Go"): the frontend is 2 static vite pages (§9, 7.6k TS lines incl. 3.6k generated schema). Keep them static and serve from Go — Inertia would rewrite the UI the doc otherwise vows to preserve. Drop Inertia unless a later GO-5 decision reopens it.
3. §4 auth: "Laravel should handle application authentication" — current auth is a signed, self-expiring `pixel_session` cookie accepted in TWO byte-formats (legacy-node + python v1) plus bearer, fail-closed, with kiosk bypass (PIXEL_ALLOW_NO_PASSWORD → office_write_auth). A framework session store is a behavioral change to pin; cutover must reproduce the G20 dual-format-verify trick so the owner's session survives the runtime swap.
4. §5 broadcasting is the largest genuinely NEW surface (today: HTTP polling only; no websockets served; OpenClaw gateway is an outbound WS-RPC client). Polling-fallback + snapshot reconciliation is the right call; budget it as new qualification work, not a port.
5. §9 DB: agree — SQLite retained, concurrent-write/WAL/busy_timeout qualification required; known debt already on record (WAL busy_timeout=0). Keeping TaskStore's explicit SQL over an ORM abstraction matches TaskStore-as-truth.

GO-0 amendments:

- Regression bar = census §8: 416 pytest pins + 65 office-loop behaviors + 15 contracts/ JSON schemas as the cross-language anchor. GO-0's "Regression: behavioral parity with fixtures" should name file+section per requirement row (e.g. §2 route, §4 env name).
- Add byte-level pins to the GO-0 requirement table: dual-format cookie verify + fail-closed, /favicon.ico 404 envelope, assets/-before-dist precedence, error envelope shape everywhere — all already test-pinned in v1.8.x.
- Parallel-run rule (§11): one backend selected at a time (Service selector), separate DB copies, fake external adapters — census §1/§7 names the exact knobs.

Placement recommendation: sibling directory (~/projects/blacktech/pixel-startup-go) so v1.8.x's Makefile/package.json/gates stay untouched; copy census + contracts/ schemas in as the seed parity index.

## 14. Master implementation disposition (2026-12-15, GO-8 close)

Mapping of every qualified v1.8.2 capability to implementation evidence.
Baseline: v1.8.2 @adc9c1f; execution @GO-8 (see docs/GO-0..GO-8.md ledgers).
Verdict scale: PASS (ported, gated) / FAIL (ported, broken) / BLOCKED
(contract ported; live execution withheld by mandate) / Approved SKIP
(surface absent in v1's own production) / UNPORTED (v1 behavior without a
Go implementation; impact + smallest correction stated).

| Capability | Disposition | Evidence |
|---|---|---|
| 101-route parity (envelope/auth/matrix) | PASS | gates GO-0..GO-8; every family battery + goldens (collection/contacts/focus/memory/negotiation/scene/graph/statics) |
| Cookie+bearer auth, dual-format verify, kiosk bypass | PASS | internal/pixel/auth.go (G20 cutover parity) + auth batteries |
| SQLite continuity (20 tables, WAL, stamps, owner state) | PASS after GO-8 defect fix | `TestMigrationV1Continuity`/`TestRollbackProcedure` (real-copy open + no-op migrate + rollback re-point); census §13 #5 named the WAL/busy_timeout debt — buildDSN now applies it via `_pragma=` |
| Frontend statics (dist-first, two pages, favicon-404) | PASS | G20-B statics battery |
| Chroma memory palace + client-side embeds | PASS (contract) / BLOCKED (live) | GO-7 golden + `TestOfficeChromaContract`; production unconfigured → honest 503 |
| MinIO storage (SigV4, scope chokepoint, integrity) | PASS (contract) / BLOCKED (live) | GO-7 storage battery |
| Infra providers (odoo/HA/rundeck/grafana/github/freshrss/calendar) + LiteLLM chat | PASS (contract) / BLOCKED (live) | GO-7 infra batteries |
| Mattermost + comms email adapters, allowlist/replay | PASS (contract) / BLOCKED (live) | GO-6 comms batteries; synthetic transport gate |
| Email imap read (10 accounts, HUD shapes) | PASS (contract) / BLOCKED (live) | GO-6 email battery + synthetic transport |
| Collection store + policies + run | PASS | GO-6 collect gates + golden |
| Financial signals (7 kind rules, dedup, confirm, reconciliation, budget) | PASS | GO-6 golden + stability pins (0.45 half-even) |
| Contacts (identity dedup, merge, snapshot, deferred proxies) | PASS | GO-6 contact gates |
| OpenClaw execution adapter (health/discovery/submit/result + WS refusals) | PASS (contract) / BLOCKED (live) | `TestOfficeOpenClawContract` |
| Hermes filesystem harness (read-only presence) | PASS (contract) / BLOCKED (live) | GO-5 herms harness gate (probe shape) |
| Model qualification + charge/reservation + M5 routing | PASS | `TestParityBatteryFrameworkEconBudgets` |
| Focus projection + accept-as-task + work-life (F9) + org queue (F2) | PASS | focus golden battery + GO-2 reconcile gates |
| Budget view (K2/K3) | PASS (with the reproduced `verified:false` upstream quirk) | econ battery |
| Schedules tick (recurring responsibilities sweep) | PASS | GO-3 j-schedule gates |
| Reconcile/proposal/discover chains (C7/J7, G35-C) | PASS | GO-3 reconcile gates + golden |
| Negotiation (G36) | PASS (with the REGISTERED dims/verification key-order byte deviation) | GO-5 goldens; semantics parsed-equal |
| Delegation — foundational contracts (authorize, credential references, audit emission, execution chain) | PASS | GO-2 (delegation+execution chain closed, verified) |
| route_projection | UNPORTED | v1 reconcile.py consumer of graph projection; no Go route reads it. Impact: the CHO graph surface loses one derived-view helper (no route consumer in the Go stack; the underlying TaskStore is intact). Correction: port ~40 lines of pure projection if/when the graph UI consumes it. |
| Context resolution (context.py, 489 L) | UNPORTED | Impact: CHO context threading (G35 thread assembly) absent; no consumer wired in the Go stack (the threads route carries queued payloads instead). Correction: port `_assemble_thread` + cache fields before G35-N CHO-thread UI work. |
| Analysis reuse + invalidation (analysis.py) | UNPORTED | Impact: daily_report-derived focus inputs (organizational_focus K4) degrade to empty sections rather than reusing findings. Correction: port `analysis.reports` + reuse/invalidation before enabling K4's analysis consumption. |
| Organizational focus K4 (budgets.py:75) | UNPORTED (depends on analysis+schedules views of §analysis row) | Impact: CHO priority view missing; nothing consumes it in Go routes today. Correction: port after the analysis row. |
| Configuration proposals (proposals.py API surface) | PARTIAL → see GO-3 (proposal STAGE machinery ported; the g35b bootstrap API family = UNPORTED) | The G35-B bootstrap routes (/api/v1/org/bootstrap, /org/readiness) have no Go consumer; correction: single small handler family, port when CHO bootstrap UI ships. |
| Delegation — higher-level dispatch/workflows (delegation.py:475 L: multi-step delegation planning + worker assignment engine) | UNPORTED | Reconciliation with GO-2's closure: GO-2 ported and verified the FOUNDATION (auth relationships, delegation authorization, audit, credential authority lifecycle, execution chain). The unported part is the PLANNING/dispatch layer that turns a delegation intent into multiple worker tasks (v1's `plan_*`/assignment strategies). Impact: multi-worker delegations can be authorized and audited but not auto-planned; CHO plans them manually. Correction: port the planning strategy functions (~150-200 LOC pure logic) before any multi-worker UI; no existing gate assumed them. |
| Classification models (classification.py) | UNPORTED | v1 uses it for mailbox message classification beyond the 7 financial kinds; the Go collection store consumes the SAME classification kinds it needs (invoice/renewal) via the ported rules. Impact: non-financial mailbox kinds are not auto-classified. Correction: port the remaining kind regexes when a consumer (CHO triage UI) needs them. |
| Broadcasting (census §11 #4 as review noted) | Approved SKIP (new-scope, not a port) | v1 serves no websockets; polling fallback is today's behavior and is what the Go stack reproduces. |
| Company/household isolation | PASS | scope guards across collection/finance/contacts/memory/graph/work-life batteries (intra-tenant privacy: household rows only in the CHO-only projection; company rows out of household views) |
| Communication agnosticism (comms surface pluggable) | PASS (contract) | GO-6 comms batteries: Mattermost/email compose-vs-send adapters share the interface; transports injectable; live legs BLOCKED without owner creds |
| Credential authority lifecycle (env-key refs, never values) | PASS | GO-1/GO-2/GO-7 gates: provider_records carry states only; secrets stay env-keyed; adapter batteries pin the no-secret-surface property |

Counts: PASS 27 rows (incl. 8 BLOCKED-live contracts), UNPORTED 7, Approved
SKIP 1. GO-0..GO-8 all CLOSE per their ledgers; live integration (external
executions, k8s apply, image push) remains BLOCKED by mandate, not by code.

## 15. Required parity corrections (registered, no feature scope)

1. Delegation planning layer (smallest: strategy functions + gate) — after
   the census correction table above; no route consumer today, so no ship
   blocker.
2. analysis/reports + organizational_focus K4 + context threading — port
   when the CHO dashboard consumes them; sections degrade honestly today.
3. Non-financial classification kinds — port with the triage consumer.
4. route_projection — port with the graph UI that reads it.

## 16. GO-9 close — corrected dispositions (2026-12-15)

GO-9 completed the four registered missing ports and re-qualified the three
already-ported capability families this section had listed as UNPORTED from
census §14. Corrections to §14 (this section is the disposition authority;
§14 rows above are retained as historical evidence):

| Capability | §14 row said | Corrected disposition | Evidence |
|---|---|---|---|
| Delegation planning/dispatch (delegation.py 686 L) | UNPORTED planning/dispatch layer | **ALREADY PORTED at GO-2/GO-8** (`capexec/delegation.go`: MakePlanFlow, dispatch, result verification, stale reconciliation) — qualified against the v1 planning contract without new features | delegation gates green (this cycle + GO-2 battery) |
| Recurring responsibilities (schedules.py Tick/Create) | PASS (unchanged) | PASS + interval-validity hardening (GO-9 P1: numeric vocabulary + explicit refusals; v1 crashes on zero interval) | TestScheduleIntervals |
| Configuration proposals (proposals.py stage machinery) | PARTIAL | PASS for the dispositioned scope (stage machinery; the g35b bootstrap API family remains out, unchanged verdict from §14) | reconcile gates |
| Classification models (classification.py) | UNPORTED | **PORTED (GO-9 R2)** — policy-curated restricted/irrelevant, recorded ownership, ambiguous-CHO, corrections with evidence, idempotent rows | TestClassificationParity |
| Context resolution (context.py, 489 L) | UNPORTED | **PORTED (GO-9 R4)** — bounded requests, _verify_auth_refs, office/openclaw route gates, G10 cache (revocation invalidates), persist_resolution idempotent | TestContextResolutionParity |
| Analysis reuse + invalidation (analysis.py) | UNPORTED | **PORTED (GO-9 R3)** — stable analysis identity (contract h1), revision-based reuse/stale, scoped invalidation, zero-analysis daily report, bounded residual work (model_authorized:false) | TestAnalysisReuseInvalidation |
| Organizational focus K4 | UNPORTED (depended on analysis views) | Inputs now exist (daily report is zero-analysis; findings reusable); K4's CHO view remains UNWIRED — unchanged UI verdict, new data surface available | DailyReport evidence |
| route_projection (reconcile 40 L) | UNPORTED (graph UI consumer) | **PORTED (GO-9 R5)** as the negotiation projection (route_projection v1, negotiation.py:687-796) — E3 deterministic, repeat-safe, zero persist; still no graph UI consumer (UI work out of scope) | TestRouteProjectionParity |

New in GO-9 beyond §14: atomic budget RESERVATION layer (dispatch/settle/
cancel/reconcile with uncertain-execution liability, GO-9 R1) answering the
P0 budget-race correction; bidirectional DB compatibility with the explicit
statement that v1 has NO reservation enforcement (rehearsal preconditions
govern); rehearsal pack docs/rehearsal-go.md. Economic measurements (R9)
recorded in docs/GO-9.md. Promotion remains HOLD; v1.8.x is the sole
operational authority until rehearsal evidence review.

## 17. GO-8 gap-table deviations (this section is the deviation authority)

- **R10-c4 email transport failures** (registered docs/GO-8.md R10):
  v1's direct IMAP leg propagates transport failures to an uncaught 500
  while its SSH leg's script prints {"error": …} → 503; this stack renders
  the script-shaped error json on BOTH legs ⇒ route 503 (fail-honest,
  no auth-scope change). Evidence: tests/email_imap_test.go +
  TestParityBatteryFrameworkCollection (the flipped EOL pin).
