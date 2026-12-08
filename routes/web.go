package routes

// The GO-0 slice serves no HTML: v1 responds at "/" with the built vite
// index (census §2 statics) — that wiring is GO-5 scope. Web group exists
// only for the fallback: unmatched paths abort 404 and render through the
// v1 error envelope hook (bootstrap/app.go Errors.Respond).

import (
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func Web(route *routing.Router, _ *config.Config) {
	route.Fallback(func(*web.Request) *web.Response {
		return web.Abort(http.StatusNotFound)
	})
}
