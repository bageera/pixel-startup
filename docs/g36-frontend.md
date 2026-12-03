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

- C3 (dashboard split), C4 (HUD split), C5 (cutover + node retirement, in
  order; C5 coordinates with the 5-shape node port). Resume record: last green
  commit is C2.
