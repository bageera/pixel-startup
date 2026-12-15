package main

import (
	"os"

	laravel "go.laravel.com"

	"app/bootstrap"
)

func main() {
	// GO-8 R1 (docs/GO-8.md): PORT parity. v1 binds settings.port — PORT
	// env, default 19000 (config.py:59). The framework binder reads
	// SERVER_PORT, so alias it once here: PORT wins; when neither variable
	// is set the v1 default applies; an explicit SERVER_PORT still wins.
	if os.Getenv("PORT") != "" && os.Getenv("SERVER_PORT") == "" {
		_ = os.Setenv("SERVER_PORT", os.Getenv("PORT"))
	} else if os.Getenv("SERVER_PORT") == "" {
		_ = os.Setenv("SERVER_PORT", "19000")
	}
	laravel.Run(bootstrap.Options())
}
