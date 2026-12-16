# Pixel Startup — Go

Go port of the Pixel Startup office (v2.0 line), built on
[Laravel for Go](https://laravel.com/go/docs) with an Inertia + React +
TypeScript frontend. Ports the v1.8.x Python office 1:1 — organizational
store, budgets, delegation, negotiation, schedules, classification, context,
analysis and route projection — with verified backwards-compatible SQLite.

## Status

- GO-0…GO-9 closed; implementation baseline `d7bacd2`; packaging DEP-1
  → `ghcr.io/bageera/pixel-startup-go:2.0.0-rc.1`.
- Ledger: `docs/GO-*.md`; census + dispositions: `docs/census.md`;
  packaging/rollback: `docs/DEP-1.md`, `docs/rehearsal-go.md`.
- Rollback authority: the v1.8.2 Python deployment (`../pixel-startup`).

## Layout

- `main.go`, `bootstrap/` — app options, drivers, migrations registration.
- `routes/`, `handlers/`, `internal/pixel/` — API surface (`/api/v1/*`,
  `/healthz`, `/readyz`) and the office engine (orgstore, office economics,
  reconcile, negotiation, organalysis, orgcontext).
- `resources/`, `public/` — Inertia pages and built assets; `frontend/dist`
  + `assets/` carry the vendored v1 office UI.
- `tests/` — feature, parity, reservation and bidirectional-compat batteries.

## Commands

- Test: `env -u PYTHONPATH go test ./tests/ -count=1` (race: add `-race`).
- Vet / format: `go vet ./...`, `gofmt -w .`
- Frontend: `npm run ci` / `npm run build` / `npm run types:check`.
- Run: `go run .` — port 19000 (`PORT` / `SERVER_HOST` to override); data in
  `PIXEL_DATA_DIR` (default `./data/pixel_startup.sqlite3`, migrates on boot).
- Container: `docker build --platform linux/amd64 -t office .` (multi-stage
  `Dockerfile`, non-root, `/app/data`, `/healthz`, `/readyz`).
- CI: `.github/workflows/go-image.yml` — gofmt/vet/test gate → trivy gate →
  push to GHCR (tags `commit-<sha>` and semver for `v*`; never `latest`).

## Env

`APP_ENV`, `PORT`, `SERVER_HOST`, `SESSION_DRIVER=cookie`,
`PIXEL_API_TOKEN`, `DASHBOARD_PASSWORD`, `PIXEL_SESSION_SECRET`,
`PIXEL_DATA_DIR`, `HERMES_HOME` — real values via secret / deployment env
(`deploy/pixel-stack-go.yaml`, secret `pixel-secrets`).
