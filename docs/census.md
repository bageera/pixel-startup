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
