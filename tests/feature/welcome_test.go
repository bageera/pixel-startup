package feature_test

import (
	"testing"

	"app/tests"
)

// GO-0 scope flip: the welcome page is scaffold scaffolding, removed with
// Inertia (v2.0 review §13 #2). v1 serves the built vite index at "/" — that
// static wiring is GO-5 scope, pinned NOW as the documented slice behavior
// (404 envelope) so the suite stays honest about what the slice serves.
func TestRootIsBeyondSliceScope(t *testing.T) {
	client := tests.New(t)

	client.Get("/").AssertNotFound().AssertSee(`"code":404`)
}
