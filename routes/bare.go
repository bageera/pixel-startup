package routes

// Bare registers the GO-0 parity slice: verbatim v1.8.x paths, no URL
// prefix, no web/API middleware (framework sessions and Inertia are
// deliberately out of the slice — see census §1 auth model and the GO-0
// ledger; §13 corrections #2/#3 of the v2.0 review).

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	pixelapi "app/handlers/pixel"
)

func Bare(route *routing.Router, _ *config.Config) {
	route.Get("/healthz", pixelapi.Healthz)
	route.Get("/readyz", pixelapi.Readyz)
	route.Get("/api/v1/version", pixelapi.Version)
	route.Get("/api/v1/ping", pixelapi.Ping)
	route.Get("/api/v1/auth/check", pixelapi.AuthCheck)
	route.Post("/api/v1/auth/logout", pixelapi.AuthLogout)
	route.Post("/api/auth/login", pixelapi.AuthLogin)
	route.Get("/favicon.ico", pixelapi.NotFound) // node parity: explicit 404 envelope (main.py:629)
}
