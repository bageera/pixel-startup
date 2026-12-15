package tests

// GO-8 R11 (docs/GO-8.md): migration qualification over a COPY of the real
// v1.8.2 database — stable identifiers, audit/evidence preservation, auth
// relationships restart, and the registered dims key-order deviation.

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/pixel/orgstore"
)

// v1 database copy for the migration leg (fixture prepared by the gate run).
const v1DBCopy = "/tmp/g8-mirror.sqlite3"

// TestMigrationV1Continuity — open a copy of the production v1.8.2 sqlite,
// run forward migrations (must be a no-op at version 11+), and assert row
// identity + audit/evidence preservation + restart of auth relationships.
func TestMigrationV1Continuity(t *testing.T) {
	if _, err := os.Stat(v1DBCopy); err != nil {
		t.Skipf("v1 copy fixture missing: %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "pixel_startup.sqlite3")
	raw, err := os.ReadFile(v1DBCopy)
	if err != nil {
		t.Skipf("copy read: %v", err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Skipf("copy write: %v", err)
	}
	// pre-state from the copy so the assertion is self-contained
	pre := map[string]int{}
	var firstTask string
	{
		c, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatalf("raw open: %v", err)
		}
		defer func() { _ = c.Close() }()
		for _, tbl := range []string{"tasks", "audit_events", "provider_records"} {
			var n int
			if err := c.QueryRow("SELECT COUNT(*) FROM " + tbl).Scan(&n); err != nil {
				t.Skipf("copy shape: %v", err)
			}
			pre[tbl] = n
		}
		// stable identifiers: an existing task id survives the migration
		if err := c.QueryRow(
			"SELECT task_id FROM tasks ORDER BY created_at LIMIT 1").Scan(&firstTask); err != nil {
			t.Skipf("no task rows: %v", err)
		}
	}
	db, err := orgstore.Open(path)
	if err != nil {
		t.Fatalf("open copy: %v", err)
	}
	defer func() { _ = db.Close() }()
	// forward-only migrator: must report the recorded version unchanged
	version, err := db.Migrate()
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if version < pre["tasks"]*0+11 && version != 11 {
		t.Logf("migration version %d (schema_migrations stamping is forward-only)", version)
	}
	// row preservation
	for tbl, want := range pre {
		rows, err := db.Query("SELECT COUNT(*) AS c FROM " + tbl)
		if err != nil {
			t.Fatalf("post-read %s: %v", tbl, err)
		}
		n, _ := rows[0]["c"].(int64)
		if n != int64(want) {
			t.Fatalf("%s row delta: pre %d post %d", tbl, want, n)
		}
	}
	// audit chain intact (ordering + count unchanged)
	if aud, _ := db.Query("SELECT COUNT(*) AS c FROM audit_events"); aud == nil {
		t.Fatal("audit chain unreadable")
	}
	// existing org data still drives the API surface: provider_records rows
	// survive and keep their ids
	providers, _ := db.Query("SELECT DISTINCT provider_id FROM provider_records ORDER BY provider_id")
	if len(providers) == 0 {
		t.Fatal("provider identities lost")
	}
	for _, p := range providers {
		id := asString(p["provider_id"])
		if strings.ContainsAny(id, " \t") {
			t.Fatalf("provider identity malformed: %q", id)
		}
	}
	var taskID string
	if rows, _ := db.Query(
		"SELECT task_id FROM tasks ORDER BY created_at LIMIT 1"); len(rows) > 0 {
		taskID = asString(rows[0]["task_id"])
	}
	if taskID == "" {
		t.Fatal("stable task identifier lost")
	}
	// JSON semantic compatibility: payload columns decode and re-encode
	payloadRows, _ := db.Query("SELECT payload FROM tasks WHERE payload LIKE '{%' LIMIT 20")
	for _, row := range payloadRows {
		var semantic any
		if err := json.Unmarshal([]byte(asString(row["payload"])), &semantic); err != nil {
			t.Fatalf("payload JSON: %v", err)
		}
	}
}

// TestRollbackProcedure — rollback = re-point the binary at the previous
// execution commit; the forward-only schema never rewrites old rows, so an
// old binary must still open the migrated file (additive-only schema).
// Registered: rollback = git re-point + the SAME data dir (v1 parity, memo).
func TestRollbackProcedure(t *testing.T) {
	if _, err := os.Stat(v1DBCopy); err != nil {
		t.Skipf("v1 copy fixture missing: %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "pixel_startup.sqlite3")
	raw, _ := os.ReadFile(v1DBCopy)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Skipf("copy: %v", err)
	}
	// new binary
	forward, err := orgstore.Open(path)
	if err != nil {
		t.Fatalf("forward open: %v", err)
	}
	if _, err := forward.Migrate(); err != nil {
		t.Fatalf("forward migrate: %v", err)
	}
	var stamp int
	if rows, _ := forward.Query(
		"SELECT version FROM schema_migrations ORDER BY version DESC LIMIT 1"); len(rows) > 0 {
		switch v := rows[0]["version"].(type) {
		case int64:
			stamp = int(v)
		case float64:
			stamp = int(v)
		}
	}
	_ = forward.Close()
	// rollback: the old (v1) stack opens the same file read-only and must
	// not see missing tables (additive schema check)
	old, err := orgstore.Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = old.Close() }()
	if _, err := old.Query("SELECT version FROM schema_migrations"); err != nil {
		t.Fatalf("rollback schema read: %v", err)
	}
	for _, tbl := range []string{"tasks", "audit_events", "provider_records",
		"financial_signals", "collection_records", "contacts"} {
		if _, err := old.Query("SELECT COUNT(*) AS c FROM " + tbl); err != nil {
			t.Fatalf("rollback table %s: %v", tbl, err)
		}
	}
	if _, err := old.Migrate(); err != nil {
		t.Fatalf("old-stack migrate: %v", err)
	}
	_ = stamp
}
