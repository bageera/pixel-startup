package main

import (
	"os"

	laravel "go.laravel.com"

	"app/bootstrap"
	pixel "app/internal/pixel"
	"app/internal/pixel/office"
	"app/internal/pixel/orgstore"
)

// Version is overridden at link time by the Dockerfile ldflags.
var Version = "0.0.0+local"

func main() {
	pixel.SetAppVersion(Version)
	syncProviderRecords()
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

// syncProviderRecords mirrors v1's boot-time provider registry sync:
// probe every configured provider and persist its state into provider_records
// so /api/v1/office/state reflects live evidence.
func syncProviderRecords() {
	db, err := orgstore.Default()
	if err != nil {
		return
	}
	_, _ = office.BootRegistry(db).SyncProviderRecords(db)
}
