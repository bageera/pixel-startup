package feature_test

import (
	"testing"

	"app/tests"
)

// GO-0 contract flip: the scaffold's GET /version route was removed; the
// v1.8.x surface is authoritative (census §2). Pins a real slice route end
// to end through the test client.
func TestHealthzPublicOk(t *testing.T) {
	client := tests.New(t)

	client.GetJSON("/healthz").AssertOK().AssertJSON(map[string]string{"status": "ok"})
}
