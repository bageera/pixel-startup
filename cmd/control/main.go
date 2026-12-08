// Command control is the GO-0 plain net/http comparison: the same parity
// slice as the Laravel Go app, stdlib only. The mux and handlers live in
// app/internal/pixel (shared with the test battery).
package main

import (
	"log"
	"net/http"
	"os"

	pixelauth "app/internal/pixel"
)

func main() {
	addr := os.Getenv("CONTROL_ADDR")
	if addr == "" {
		addr = ":19000"
	}
	log.Printf("control slice listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, pixelauth.NewControlMux()))
}
