# G36 — Frontend workstream (owner: Jon)

## Context

DX pain: ~3.8k lines of inline JS split across two HTML files (index 2791 total,
dashboard 1666 total), no modules, no types, no build step. The backend is the
python FastAPI surface; the node tier persists only because 5 HUD-called legacy
shapes route through gateway.py's catch-all to the `pixel-legacy-node` service
(census: `/api/auth/check`, `/api/briefing/ai`, `/api/contacts/:id` +
`/:id/interactions`, `/api/sync/status`, `/api/version` — 2 of these have
python twins at `/api/v1/*` already).

## Decisions (owner-set 2026-12-03)

- **Repo layout: `frontend/`** (toolchain + src + built dist).
- **Ladder: Vite + TypeScript modules, NO UI framework.** ~80% of the frontend
  is canvas/rAF game code that stays imperative; components (Preact) only per
  view if DOM-state pain persists after the module split (dashboard first).
- **Typed API client derives from the FastAPI routes offline**
  (`fastapi.openapi.utils.get_openapi()` — public docs stay disabled per
  main.py) → `tools/gen-api-types.py` → `openapi-typescript` → `schema.d.ts`.
- Rejected: Laravel Go v0.1.1 / Inertia (second runtime, day-1 0.x framework,
  full UI rewrite, zero new capability for this app); no-build ESM+JSDoc
  (weaker editor/API typing; the typed client is the point).

## Steps (phase 1 — multiple commits, one commit per step, real build + gates before each)

- [C1] `frontend/` toolchain scaffold: vite + typescript, stub entry, `npm run
  build` proven. No repo-serving-surface changes; root HTMLs untouched.
- [C2] Typed API client: `tools/gen-api-types.py` + generated `schema.d.ts` +
  thin `client.ts`; typecheck green.
- [C3] Dashboard split: dashboard markup/CSS unchanged; inline JS →
  `frontend/src/` modules behind one entry; verified in vite dev against the
  running containers.
- [C4] HUD split: canvas/rAF loop → modules; office-loop behavior pins that
  bind the UI carried unchanged.
- [C5] Production cutover: Dockerfile gains a vite build stage; python serves
  `frontend/dist/`; root `index.html`/`dashboard.html` retire with the node
  tier (2,305 JS lines + node test suites + node Dockerfile +
  `pixel-legacy-node` service + express/dotenv/ssh2).

Drift-window note: until C5, the root HTMLs keep being the served source while
`frontend/` becomes the maintained source — each split commit re-verifies the
vite dev page against the served page to keep them honest.

## Shipped

### C5a — production cutover (2026-12-03)

- `Dockerfile.python` gains a `ui` stage (node:22-slim, `npm ci` + `npm run
  build`) and the runtime image ships `frontend/dist/` — one self-contained
  image: python + built UI, no node runtime at serve time.
- `main.py`: `/` and `/dashboard.html` serve `frontend/dist/*.html` when a
  build exists, falling back to the root HTMLs for no-build boots (tests and
  local dev) — the served source is now the vite bundle and the drift window
  (root HTMLs as served source) closes. `/assets/{rest:path}` replaces the
  StaticFiles mount with a dual-root handler: repo `assets/` first (office
  art + office-loop/render modules, ownership unchanged), then
  `frontend/dist/assets/` (hashed vite bundles). The StaticFiles traversal
  guard is kept explicitly (the suite pins `..` → 404).
- `test_office_compat.py` pins the cutover conditionally: with a dist build,
  `/` serves the hashed module tag and the bundle resolves; CI checkouts
  without a build pass via the fallback.
- Verified against the true production shape (uvicorn only, no vite):
  `/` = dist html + hashed module js 200, office-loop.js 200, traversal 404,
  `/dashboard.html` 200. Browser: the HUD boots from the served bundle
  (chars 6, rooms 3, policy live, ~18 draws on load) and the dashboard
  logs in to the authed view (v1.8.0 tag, tabs, Startup & Move-in live).
  Note: the backend strip line "api/v1 not reachable — node-only dev mode"
  is the module's designed honest degradation when the session cannot read
  `/api/v1/health/services` (requireAuth, 401) — pre-existing, identical
  before the cutover.
- Gates: pytest 393 exit 0; npm test 65 passed 0 failed; docker build green
  including the new vite stage.
- The rest of C5 (node-tier retirement) rides the 5-shape port: python twins
  for `/api/briefing/ai`, `/api/contacts/:id(+/:id/interactions)`,
  `/api/sync/status`, `/api/version` — then gateway.py's catch-all proxy,
  the `NODE_UPSTREAM` settings, `pixel-legacy-node` in the deploy stack, the
  node Dockerfile and the root node baseline (server.js + modules +
  express/dotenv/ssh2) retire in one commit. CRM access is the owner
  decision inside the port: node read the CRM from the openclaw workspace
  (`/home/node/.openclaw/workspace/crm/crm.db`); python has no such mount.

### C4 — HUD module split (2026-12-03)

- `frontend/index.html`: markup byte-identical, one module tag;
  `frontend/src/hud/main.ts` — BOTH inline scripts merged in order (i18n +
  game glue, ~2.4k lines), 69 `getElementById` sites through the narrow `$()`
  helper, window bridge for the 10 markup `onclick` handlers (C3 pattern).
  `assets/office-loop.js` + `office-render.js` stay classic scripts loaded
  before the module — the tests require them directly; office-loop pins carry.
- **Cross-script scope, fixed honestly:** office-render.js resolves
  `spriteManager`/`characters`/`startTime`/`canvas`/`ctx` lexically at call
  time (its docstring) — in classic pages those were shared global-lexical
  bindings; modules don't share scope, so `characters` writes moved to
  `window.characters` (ESM strict mode throws on bare global writes — that
  killed the first boots), `spriteManager`/`ctx`/`startTime` mirror onto
  window right after init, and `canvas` is passed as `opts.canvas` in the
  `OfficeRenderer.start` call. The blank-canvas root cause was caught by an
  early console trap: `ReferenceError: canvas is not defined @ office-render
  .js:63` (`createEnvLayer(opts.canvas || canvas)`), which aborted the module
  eval and cascaded (no policy handle, no rooms, TDZ on `logFilters` from the
  later config continuation).
- Same-family fixes: the `interface Window` augmentation lives at top level
  (the file is a script, `declare global` is invalid there) and covers the
  window-read names; the voice-detection line `const SpeechRecognition =
  SpeechRecognition || …` is a TDZ throw in modules — the faithful rewrite
  reads `(window).SpeechRecognition` first (the same object the classic
  page resolved); strict-mode `roomsInfo` bare writes rewritten as
  `window.roomsInfo =`.
- tsconfig for phase 1: `noImplicitAny: false` (C5 re-tightens per view
  carve; `strictNullChecks` stays on as the bug-catcher) +
  `useUnknownInCatchVariables: false` carried from C3.
- Verified (vite dev :5173 → uvicorn :19000): boot → presence/office status
  strip (gateway, mattermost connected, worker bindings "registered"),
  chat panels, briefing button; canvas loop PAINTS through the module
  (`__pixelDraws` increments, `update()` calls clean, zero uncaught errors);
  pixel-state comparison against the served classic page at `/` (which
  paints — its office/status/channels all render, so the office HUD is a
  parity check, not just a dashboard). Local bare-uvicorn boot has no
  `DASHBOARD_PASSWORD` binding (any password logs in locally) — production
  keeps the gate via `.env` injection, pinned by test_auth.
- Gates: `tsc --noEmit` clean; `npm run build` green (HUD JS 51.1 kB); npm
  test 65 passed 0 failed; pytest 393 collected (junit), exit 0.

### C3 — dashboard module split (2026-12-03)

- `frontend/dashboard.html`: markup/CSS byte-identical, one module tag;
  `frontend/src/dashboard/main.ts` — the 1,251-line dashboard script as a
  typed module (82 `getElementById` sites through one narrow-cast `$()`
  helper), `assetProbe.ts` — the office-art probe script.
- **G36 window bridge**: the markup and innerHTML templates address handlers
  via inline `onclick`/`onchange` attributes (global-scope semantics); the
  interaction surface (22 handler names) is bridged with
  `Object.assign(window, ...)` until per-view wiring converts the attributes
  (C4+). Attribute handlers keep working unchanged.
- `vite.config.ts`: `/assets` dev proxy + both build inputs; build emits
  `dist/dashboard.html` (26.9 kB) + dashboard JS 40.4 kB. tsconfig gains
  `useUnknownInCatchVariables: false` (legacy `e.message` catch sites).
- **Two latent bugs surfaced by typing, fixed in BOTH sources** (root
  dashboard.html + module): (1) `plantIdea`/`connectNodes` passed the payload
  in `pathLegacy`, so the POST body was never sent — plant seed / edge link
  silently no-oped; the v1 path now repeats as the legacy arg so the body
  rides `payloadBody`. (2) `selectGraphNode` referenced the renderGraph-local
  `esc` and threw ReferenceError on every node click (detail panel never
  rendered) — a module-level `esc` serves all render paths.
- Verified in the browser (vite dev :5173 → uvicorn :19000): module boot →
  login screen from module code alone; bridged `onsubmit` login works
  end-to-end; authed dashboard renders tabs/backend strip/chief/move-in with
  live config data (version tag v1.8.0); the `switchTab` bridge drives all
  four views (grid = 500 cells; Living/Scene degrade honestly at 401).
  Diagnosis note: the first boot blank-screen was a `$()` self-recursion
  landmine from the mechanical regex pass (it rewrote the helper's own body);
  fixed, and the temp boot instrumentation used to find it is removed.
- Gates: `tsc --noEmit` clean; `npm run build` green; npm test 65 passed
  0 failed; pytest 393 collected (junit), exit 0.

### C2 — typed API client (2026-12-03)

- `tools/gen-api-types.py`: offline `get_openapi()` dump →
  `frontend/src/api/openapi.json` (77 paths). `PIXEL_DATA_DIR` is a throwaway
  dir so factory-time reads/seeding never touch live `data/`; app never served
  (no lifespan). Regen is `npm run gen-api` — rerun whenever the API changes.
- `openapi-typescript` → `schema.d.ts` (3,621 lines); `client.ts` is thin:
  `jsonFetch` passthrough of the backend error envelope (status rides the
  Error), plus three typed helpers (`config`/`rooms`/`messages`) proving the
  pattern. Surface helpers land per C3/C4 need, never speculatively.
- Version note: typescript pinned `^5.9.2` — TS 7.0.2 (native) conflicts with
  `openapi-typescript@7`'s `typescript@^5.x` peer range.
- Verified: gen green; `npm run build` (tsc --noEmit over `src` incl.
  `client.ts`) green.

### C1 — toolchain scaffold (2026-12-03)

- `frontend/package.json` (devDeps: vite, typescript; `dev`/`build` scripts —
  build = `tsc --noEmit && vite build`).
- `frontend/tsconfig.json` (strict, ES2022, moduleResolution bundler,
  noEmit — vite emits).
- `frontend/vite.config.ts`: `/api` dev proxy → `VITE_API_UPSTREAM` or
  `http://localhost:19000` (the python container port); `outDir: dist`.
- Stub `frontend/index.html` + `frontend/src/main.ts` proving the toolchain;
  replaced by the real HUD at C4.
- Root `.gitignore` gains `frontend/dist/` (node_modules/ already matches any
  depth).

## Pending

- C5b (the 5-shape node port → node-tier retirement; see the C5a section for
  the exact retirement list and the CRM-access owner decision). Resume
  record: last green commit is C5a.
- C5b debt notes: the C3/C4 window bridges stay until per-view wiring
  converts the inline attributes to addEventListener; `noImplicitAny`
  re-tightens per view during the carve; the root HTMLs delete at C5b (after
  the cutover they are only the no-build fallback).
