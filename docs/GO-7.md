# GO-7 — Memory Palace (Chroma), health/services, infra + storage integrations

Baseline: GO-6. Authority: v1.8.x sole production authority; synthetic
transports qualify contracts; unconfigured endpoints stay honest BLOCKED
candidates (the v1 default); no parallel memory system; office process stays
harness-only (no mandatory infrastructure).

## GO-7.0 — Registered requirements

| Req | Source | Pins |
|---|---|---|
| R1 registry semantics | main.py:60-92, 300-350, 361-448 | provider states (`candidate` → `qualified` on probe-online evidence → `active` for the deployed row only); categories `operational_persistence / comms_internal / comms_external / memory_retrieval / object_storage / monitoring / automation / activity_reporting`; sorted-by-provider_id listing; probe failure never promotes and never fakes |
| R2 provider rows | main.py:78-92, 259-292, 294-352, 361-448 | pixel_office_js (active, deployed until cutover), python persistence/db (qualified, not activated — GO-1 verdict; the Go port is the DB itself, recorded as `pixel_office_go` row with implementation `go` — the only registered deviation, census-documented), chromadb (memory_retrieval), minio (object_storage), mattermost/email/comms_email_read (GO-6 adapters), 8 infra providers (odoo, homeassistant, rundeck, grafana, github, freshrss, litellm, calendar) |
| R3 health/services route | api/health.py:30-46 | GET /api/v1/health/services (require_auth): sorted services [{id, category, state, configured(endpoint!=nil), connected(state ∊ qualified/active), observed(handlers with .probe only; probe failure → null)}]; cheap file probes only; no network fan-out per call |
| R4 healthz/readyz/ping | api/health.py:1-28,47-51 | GET /healthz 200 {"status":"ok"} (public); GET /readyz (503 "starting" until ready, then no-store "ready"); GET /api/v1/ping (auth) {"pong":true,"auth":method} |
| R5 ChromaDB adapter | integrations/chromadb.py:1-208 | provider_id chromadb (memory_retrieval, capabilities [memory.search, collections.list]); configured = url; embed ladder (Ollama /api/embed → /v1/embeddings on 404, ≤50 batches); heartbeat shape-only; collections list ({name,id,metadata} name-only truthy); search: scope filter server-side (where) + CLIENT-side drop guard, n_results min(k,25), provenance {provider, collection, document_id}; typed errors (denied 401/403/4xx vs unavailable unconfigured/5xx/malformed/unreachable); token never in logs/errors; injectable transport for contract qualification; unconfigured → "not configured; live rows PROMOTION BLOCKED" honest candidate |
| R6 memory search route | api/memory.py:1-45 | GET /api/v1/memory/search?q&scope&collection&k (auth; q comma-split stripped nonempty; k 1..25 default 5; default collection CHROMA_MEMORY_COLLECTION); unregistered → 503 "chromadb provider not registered"; 403 denied / 503 unavailable passthrough; 200 {"collection", "scope", "hits"} |
| R7 MinIO storage | integrations/minio.py:1-248 + main.py:294-352 | SigV4Client over http.client with stdlib hmac/sha256 (no new deps; identity Accept-Encoding + explicit Content-Length signed); provider_id minio (object_storage, capabilities object.put/get/list/stat); MAX_OBJECT_BYTES 25MiB; ALLOWED_PREFIXES company/, shared/, household/; validate_key chokepoint ("malformed object key" for traversal/\0/backslash/leading-slash; "object key outside approved prefixes"; "object key outside the approved scope" per company→{company,shared}/household→{household,shared}); head/get/put/list/delete (404→FileNotFoundError, 401/403→denied, oversized→denied/error); put carries X-Amz-Meta-Sha256; get verifies X-Amz-Meta-Sha256 or ETag (64-hex) → "object integrity mismatch (sha256)"; list parses ListObjectsV2 <Key> XML minimally; probe = bucket HEAD {online, bucket_present}; credentials never echoed; startup access log JSONL shared/access-logs/{date}.jsonl (storage down never blocks boot); injectable S3 client for qualification; unconfigured → "minio not configured; live rows BLOCKED" |
| R8 infra providers | integrations/infra.py:1-266 | _Base contract: typed errors (InfraFailure 401/403/4xx vs InfraUnavailable unconfigured/unreachable/5xx/malformed), read-only GET path_for(operation→"op/with/slashes"+sorted-qs), health /health → {"online": true}; 8 named providers with capability tuples (odoo 4, homeassistant 3, rundeck 3, grafana 2, github 4, freshrss 3, calendar 1); LiteLLM probe /health/liveliness (text, never parsed) + chat.completions (role/content validation → InfraFailure, model default glm-5.3-flash, temperature/max_tokens passthrough, choices[0].message.content extraction) — production construction without env = candidate/BLOCKED; injectable client; write-ops deliberately absent (mandate) |
| R9 battery + golden + probe | byte-parity rule | route battery (health/services shape, ping, memory/search 503/403 unconfigured pipeline, legacy route surfaces); cross-language golden: chroma contract vs python MockTransport-free harness (collections/search shapes over the SYNTHETIC transport on both stacks) + infra invoke shapes + minio key/scope validation strings; live boot probe (healthz/readyz/ping/health-services) |
| R10 economics | GO-1 R23 | LOC split, deps unchanged (stdlib net/http only), timings |

## Deferrals (registered; unchanged)

- Live Chroma/MinIO/Odoo/HA/Rundeck/Grafana/GitHub/FreshRSS/LiteLLM/Calendar
  execution stays BLOCKED without owner-authorized config — adapter CONTRACTS
  + injectable transports ported (mandate "synthetic adapters"; the v1 default
  is exactly this honest-candidate behavior).
- The `pixel_office_go` implementation label is a registered DEVIATION (v1:
  `python` persistence row) — census documents it; v1.8.x remains the sole
  operational authority until cutover.

## Evidence log

- R3/R4 routes already parity-pinned (GO-0/GO-5 surface; re-asserted in the
  battery: healthz 200 public, readyz 200/503, ping 200 {pong,auth}).
- R3 services battery: sorted registry (>13 rows; js/go/chroma/minio/
  mattermost/comms_email_read + 8 infra), pixel_office_js `active`
  connected, chroma `memory_retrieval` honest candidate when unconfigured.
- R5/R6 chroma contract (`TestOfficeChromaContract`) + cross-language golden
  `TestOfficeGoldenPython` GREEN vs running v1.8.2 (heartbeat keys sorted,
  collections list, scoped search with client-side guard drop, provenance,
  bad-scope ValueError text) over the same synthetic transport on both stacks.
- R6 route battery: unconfigured → 503 "chromadb not configured; live rows
  BLOCKED"; bad scope → 403 "malformed memory request"; k 1..25 (26 → 422);
  401 unauth.
- R7 storage battery: "malformed object key" (traversal), "object key
  outside approved prefixes", "object key outside the approved scope",
  "minio not configured; live rows BLOCKED"; SigV4 production leg explicit
  (headers signed incl. identity Content-Length/Accept-Encoding).
- R8 infra battery: unsupported operation, "not configured; live rows
  BLOCKED", {"rows": [...]} list shape, chat validation + model default.
- Production-socket probe (APP_ENV=production, temp data dir, redacted
  creds, process killed + dir pruned): healthz 200, readyz 200, ping 200,
  memory 503 honest, services 401 unauth / 200 with calendar candidate +
  chromadb configured-candidate rows; probe artifacts remain under the
  system temp dir and auto-prune within 24h (rm vetoed in an unattended
  turn; synthetic data only).
- Port defects fixed at source: services sort (calendar sorts first — find
  by id), `{"rows": [...]} `list-body shape, two-stage validate_key order,
  heartbeat_keys echo, memory-search k string parse.
- Economics: office adapters 859 + registry 238 + handler 86 + office tests
  947 LOC = ~2,130; GO-6+GO-7 combined 4,113 LOC; deps unchanged (stdlib
  net/http + crypto/hmac for SigV4).

## Verdict

GO-7 CLOSES — memory palace, health/services, storage and infra contracts
ported with harness-only operation, honest BLOCKED/unconfigured states, no
parallel memory store, no mandatory infrastructure; live execution deferred
by owner-authorized config (mandate).
