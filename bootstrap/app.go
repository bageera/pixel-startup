package bootstrap

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/middleware"
	"go.laravel.com/web"

	"app/commands"
	"app/database/migrations"
	"app/database/schema"
	"app/database/seeders"
	"app/internal/pixel"
	"app/jobs"
	"app/listeners"
	"app/resources"
	"app/routes"
	"app/services"
)

func Options() laravel.Options {
	return laravel.Options{
		Routes: laravel.Routes{
			Web: routes.Web,
			// Bare: the GO-0 parity slice — verbatim v1.8.x paths, no
			// prefix, no web/API middleware. Framework sessions and Inertia
			// are deliberately out of the slice (v2.0 review §13 #2/#3):
			// auth is the ported pixel_session algorithm, not session
			// storage, and the frontend stays static two-page vite.
			Bare: routes.Bare,
			// /up is scaffold default; v1 has no /up — the parity surface
			// is /healthz + /readyz (census §2).
			Health: "",
		},
		// GO-0 slice: replace the default web middleware (EncryptCookies +
		// StartSession + ValidateCSRFToken) — the fallback route must 404
		// through the v1 envelope without a sessions table, and auth parity
		// lives in app/internal/pixel, not framework sessions.
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web = nil
			// v1 parity (GO-0 live-boot finding): FastAPI never validated
			// the Host header — the k8s edge owns host routing. The default
			// TrustHosts{} trusts only APP_URL's host and 400s the rest in
			// production env, behavior v1 never had. Trust the edge; re-scope
			// with the real edge host allowlist when GO-8 wires deploy.
			m.Replace(middleware.TrustHosts{Hosts: []string{"*"}})
		},
		Views: resources.Views,

		// GO-0 G-0.2: SQLite driver (framework-baked WAL + foreign keys +
		// five-second busy timeout) — matches v1 journal_mode=WAL semantics.
		Drivers: []db.Driver{sqlite.Driver},

		// GO-0 G-0.3: framework-rendered errors carry the v1 envelope
		// (unknown path -> "not found", panic -> "internal error"); handler
		// responses bypass this hook, matching v1's exception handlers.
		Errors: web.Errors{
			Respond: func(_ *web.Request, res *web.Response, _ error) *web.Response {
				switch {
				case res.Status == 404:
					return web.JSON(pixel.ErrorEnvelope(404, "not found")).WithStatus(404)
				case res.Status >= 500:
					return web.JSON(pixel.ErrorEnvelope(500, "internal error")).WithStatus(500)
				}
				return res
			},
		},
		Migrations: migrations.All,
		Schema:     schema.Dumps,
		Seeders:    seeders.All,

		Commands:  commands.All,
		Schedule:  commands.Schedule,
		Listeners: listeners.All,
		Jobs:      jobs.All,

		Services: laravel.BuildServices(services.New),
	}
}
