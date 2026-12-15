// Package orgstore is the verbatim Go port of v1.8.x persistence/db.py (G6):
// versioned sqlite migrations, WAL + foreign_keys, BEGIN IMMEDIATE writers,
// CAS-guarded updates. Registered in docs/GO-1.md (R1-R3, R21, R22); every
// SQL statement below is copied from the v1 source.
package orgstore

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Now is the v1 _now(): UTC, millisecond-zero ISO-8601 (db.py:364-365).
// v1's strftime pattern forces literal ".000" — the golden battery
// (tests/reconcile_test.go) caught the first honest drift here: ".000" in a
// Go time layout formats ACTUAL milliseconds, so the zero is appended.
func Now() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05") + ".000Z"
}

// ShortHash is the v1 short_hash: "<prefix><sha256[:12]>" (db.py:368-370).
func ShortHash(payload, prefix string) string {
	sum := sha256.Sum256([]byte(payload))
	return prefix + hex.EncodeToString(sum[:])[:12]
}

// Error is the v1 StorageError: persistence-layer misuse or a stale atomic
// transition. Messages are byte-pinned by the store contracts (docs/GO-1.md).
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func storageErrorf(format string, args ...any) *Error {
	return &Error{msg: fmt.Sprintf(format, args...)}
}

// IsStorageError reports whether err is an orgstore.StorageError.
func IsStorageError(err error) bool {
	_, ok := err.(*Error)
	return ok
}

// NewStorageError builds a StorageError from outside the package
// (executor _finish's "execution record missing" guard lives there).
func NewStorageError(msg string) *Error { return &Error{msg: msg} }

// migrations verbatim from db.py MIGRATIONS (1..11).
var migrations = map[int][]string{
	1: {
		`CREATE TABLE IF NOT EXISTS employees (
            employee_id TEXT PRIMARY KEY,
            display_name TEXT NOT NULL,
            sprite_id TEXT NOT NULL,
            harness TEXT NOT NULL,
            native_harness_id TEXT NOT NULL DEFAULT '',
            harness_instance_id TEXT NOT NULL DEFAULT '',
            session_id TEXT NOT NULL DEFAULT '',
            current_task_id TEXT NOT NULL DEFAULT '',
            operational_scope TEXT NOT NULL DEFAULT 'shared',
            authorization_context TEXT NOT NULL DEFAULT '[]',
            lifecycle TEXT NOT NULL DEFAULT 'registered',
            asserted_id TEXT,
            verified_binding TEXT,
            updated_at TEXT NOT NULL
        )`,
		`CREATE TABLE IF NOT EXISTS runtime_bindings (
            binding_id TEXT PRIMARY KEY,
            employee_id TEXT NOT NULL REFERENCES employees(employee_id),
            harness TEXT NOT NULL,
            harness_instance_id TEXT NOT NULL,
            native_agent_id TEXT NOT NULL,
            profile_label TEXT NOT NULL DEFAULT '',
            bound_at TEXT NOT NULL,
            active INTEGER NOT NULL DEFAULT 1
        )`,
		`CREATE TABLE IF NOT EXISTS tasks (
            task_id TEXT PRIMARY KEY,
            kind TEXT NOT NULL,
            objective TEXT NOT NULL,
            operational_scope TEXT NOT NULL,
            requested_by TEXT NOT NULL,
            assigned_employee_id TEXT,
            status TEXT NOT NULL,
            correlation_id TEXT NOT NULL,
            created_at TEXT NOT NULL,
            payload TEXT,
            updated_at TEXT NOT NULL
        )`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_correlation ON tasks(correlation_id)`,
		`CREATE TABLE IF NOT EXISTS approvals (
            request_id TEXT PRIMARY KEY,
            task_id TEXT NOT NULL REFERENCES tasks(task_id),
            requested_by TEXT NOT NULL,
            reason TEXT NOT NULL,
            operational_scope TEXT NOT NULL,
            status TEXT NOT NULL DEFAULT 'pending',
            created_at TEXT NOT NULL,
            decided_by TEXT,
            decided_at TEXT
        )`,
		`CREATE TABLE IF NOT EXISTS audit_events (
            event_id TEXT PRIMARY KEY,
            occurred_at TEXT NOT NULL,
            actor TEXT NOT NULL,
            action TEXT NOT NULL,
            outcome TEXT NOT NULL,
            detail TEXT NOT NULL DEFAULT '{}'
        )`,
		`CREATE TABLE IF NOT EXISTS provider_records (
            provider_id TEXT PRIMARY KEY,
            category TEXT NOT NULL,
            implementation TEXT NOT NULL,
            state TEXT NOT NULL,
            endpoint TEXT,
            capabilities TEXT NOT NULL DEFAULT '[]',
            priority INTEGER NOT NULL DEFAULT 0,
            updated_at TEXT NOT NULL
        )`,
	},
	2: {
		`ALTER TABLE employees ADD COLUMN kind TEXT NOT NULL DEFAULT 'operational'`,
		// G9: impersonation guard — one native harness identity binds to one employee
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_employees_unique_native\n           ON employees (harness, native_harness_id)\n           WHERE harness != 'none' AND native_harness_id != ''",
		`ALTER TABLE runtime_bindings ADD COLUMN provenance TEXT NOT NULL DEFAULT ''`,
	},
	3: {
		`CREATE TABLE IF NOT EXISTS app_settings (
            key TEXT PRIMARY KEY,
            value TEXT NOT NULL,
            updated_at TEXT NOT NULL
        )`,
	},
	4: {
		`CREATE TABLE IF NOT EXISTS executions (
            request_key TEXT PRIMARY KEY,
            employee_id TEXT NOT NULL REFERENCES employees(employee_id),
            capability TEXT NOT NULL,
            scope TEXT NOT NULL,
            status TEXT NOT NULL,
            result TEXT NOT NULL DEFAULT '{}',
            workload TEXT NOT NULL DEFAULT '',
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
        )`,
		`CREATE INDEX IF NOT EXISTS idx_executions_employee ON executions(employee_id)`,
		`CREATE TABLE IF NOT EXISTS capability_approvals (
            approval_id TEXT PRIMARY KEY,
            capability TEXT NOT NULL,
            scope TEXT NOT NULL,
            requested_by TEXT NOT NULL,
            status TEXT NOT NULL DEFAULT 'pending',
            decided_by TEXT,
            created_at TEXT NOT NULL
        )`,
	},
	5: {
		`CREATE TABLE IF NOT EXISTS task_results (
            task_id TEXT PRIMARY KEY REFERENCES tasks(task_id),
            status TEXT NOT NULL,
            result TEXT NOT NULL,
            updated_at TEXT NOT NULL
        )`,
	},
	6: {
		`CREATE TABLE IF NOT EXISTS graph_nodes (
            id TEXT PRIMARY KEY,
            kind TEXT NOT NULL CHECK (kind IN
                ('organization','goal','idea','project','milestone','task')),
            title TEXT NOT NULL,
            status TEXT NOT NULL DEFAULT 'active'
                CHECK (status IN ('active','paused','done','archived')),
            parent_id TEXT REFERENCES graph_nodes(id) ON DELETE CASCADE,
            priority INTEGER NOT NULL DEFAULT 2 CHECK (priority BETWEEN 1 AND 5),
            due_at TEXT,
            cadence TEXT,
            verified INTEGER NOT NULL DEFAULT 0 CHECK (verified IN (0,1)),
            scope TEXT NOT NULL DEFAULT 'company' CHECK (scope IN ('company','household')),
            detail TEXT,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
        )`,
		`CREATE TABLE IF NOT EXISTS graph_edges (
            id TEXT PRIMARY KEY,
            from_id TEXT NOT NULL REFERENCES graph_nodes(id) ON DELETE CASCADE,
            to_id TEXT NOT NULL REFERENCES graph_nodes(id) ON DELETE CASCADE,
            kind TEXT NOT NULL CHECK (kind IN ('depends_on','related','evidence')),
            created_at TEXT NOT NULL,
            UNIQUE (from_id, to_id, kind)
        )`,
		`CREATE INDEX IF NOT EXISTS ix_graph_nodes_parent ON graph_nodes(parent_id)`,
		`CREATE INDEX IF NOT EXISTS ix_graph_edges_to ON graph_edges(to_id)`,
	},
	7: {
		`CREATE TABLE graph_nodes_stage AS SELECT * FROM graph_nodes`,
		`CREATE TABLE graph_edges_stage AS SELECT * FROM graph_edges`,
		`DROP TABLE graph_edges`,
		`DROP TABLE graph_nodes`,
		`CREATE TABLE IF NOT EXISTS graph_nodes (
            id TEXT PRIMARY KEY,
            kind TEXT NOT NULL CHECK (kind IN
                ('organization','goal','idea','project','milestone','task',
                 'decision','commitment','contact','capability','outcome')),
            title TEXT NOT NULL,
            status TEXT NOT NULL DEFAULT 'active'
                CHECK (status IN ('active','paused','done','archived')),
            parent_id TEXT REFERENCES graph_nodes(id) ON DELETE CASCADE,
            priority INTEGER NOT NULL DEFAULT 2 CHECK (priority BETWEEN 1 AND 5),
            due_at TEXT,
            cadence TEXT,
            verified INTEGER NOT NULL DEFAULT 0 CHECK (verified IN (0,1)),
            scope TEXT NOT NULL DEFAULT 'company' CHECK (scope IN ('company','household')),
            owner_role TEXT CHECK (owner_role IN
                ('cho','employee','client','vendor','external')),
            detail TEXT,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
        )`,
		`CREATE TABLE IF NOT EXISTS graph_edges (
            id TEXT PRIMARY KEY,
            from_id TEXT NOT NULL REFERENCES graph_nodes(id) ON DELETE CASCADE,
            to_id TEXT NOT NULL REFERENCES graph_nodes(id) ON DELETE CASCADE,
            kind TEXT NOT NULL CHECK (kind IN ('depends_on','related','evidence','soft_depends')),
            created_at TEXT NOT NULL,
            UNIQUE (from_id, to_id, kind)
        )`,
		`INSERT INTO graph_nodes (id, kind, title, status, parent_id, priority,
             due_at, cadence, verified, scope, detail, created_at, updated_at)
           SELECT id, kind, title, status, parent_id, priority,
             due_at, cadence, verified, scope, detail, created_at, updated_at
           FROM graph_nodes_stage`,
		`INSERT INTO graph_edges (id, from_id, to_id, kind, created_at)
           SELECT id, from_id, to_id, kind, created_at FROM graph_edges_stage`,
		`DROP TABLE graph_nodes_stage`,
		`DROP TABLE graph_edges_stage`,
		`CREATE INDEX IF NOT EXISTS ix_graph_nodes_parent ON graph_nodes(parent_id)`,
		`CREATE INDEX IF NOT EXISTS ix_graph_edges_to ON graph_edges(to_id)`,
	},
	8: {
		`ALTER TABLE provider_records ADD COLUMN scope TEXT NOT NULL DEFAULT 'company'`,
		`ALTER TABLE provider_records ADD COLUMN dimensions TEXT NOT NULL DEFAULT '{}'`,
		`ALTER TABLE provider_records ADD COLUMN verification TEXT NOT NULL DEFAULT '{}'`,
		`CREATE TABLE IF NOT EXISTS federation_negotiations (
            negotiation_id TEXT PRIMARY KEY,
            capability TEXT NOT NULL,
            provider TEXT NOT NULL DEFAULT '',
            harness TEXT NOT NULL,
            requirement TEXT NOT NULL,
            result TEXT NOT NULL,
            requested_by TEXT NOT NULL DEFAULT '',
            created_at TEXT NOT NULL
        )`,
	},
	9: {
		`CREATE TABLE IF NOT EXISTS collection_policies (
            policy_id TEXT PRIMARY KEY,
            account TEXT NOT NULL,
            scope TEXT NOT NULL DEFAULT 'company' CHECK (scope IN ('company','household')),
            lookback_days INTEGER NOT NULL DEFAULT 30,
            max_records INTEGER NOT NULL DEFAULT 25 CHECK (max_records BETWEEN 1 AND 50),
            retention_days INTEGER NOT NULL DEFAULT 180,
            enabled INTEGER NOT NULL DEFAULT 1,
            created_at TEXT NOT NULL,
            last_run_at TEXT
        )`,
		`CREATE TABLE IF NOT EXISTS collection_records (
            policy_id TEXT NOT NULL,
            account TEXT NOT NULL,
            message_id TEXT NOT NULL,
            subject TEXT NOT NULL DEFAULT '',
            from_addr TEXT NOT NULL DEFAULT '',
            collected_at TEXT NOT NULL,
            PRIMARY KEY (account, message_id)
        )`,
	},
	10: {
		`CREATE TABLE IF NOT EXISTS financial_signals (
            signal_id TEXT PRIMARY KEY,
            scope TEXT NOT NULL DEFAULT 'company' CHECK (scope IN ('company','household')),
            kind TEXT NOT NULL,
            source_refs TEXT NOT NULL DEFAULT '[]',
            counterparty TEXT NOT NULL DEFAULT '',
            amount_cents INTEGER,
            currency TEXT,
            relevant_date TEXT,
            due_date TEXT,
            recurrence TEXT,
            category TEXT,
            confidence REAL NOT NULL DEFAULT 0,
            verification TEXT NOT NULL DEFAULT 'unverified' CHECK (verification IN
                ('unverified','confirmed_obligation','confirmed_payment','conflicting','superseded')),
            record_ref TEXT,
            amount_basis TEXT NOT NULL DEFAULT 'reported',
            dedup_key TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
        )`,
	},
	11: {
		`CREATE TABLE IF NOT EXISTS contacts (
            contact_id TEXT PRIMARY KEY,
            scope TEXT NOT NULL DEFAULT 'company' CHECK (scope IN ('company','household')),
            origin TEXT NOT NULL,
            emails TEXT NOT NULL DEFAULT '[]',
            org TEXT NOT NULL DEFAULT '',
            display_name TEXT NOT NULL DEFAULT '',
            urls TEXT NOT NULL DEFAULT '[]',
            phones TEXT NOT NULL DEFAULT '[]',
            groups TEXT NOT NULL DEFAULT '[]',
            tags TEXT NOT NULL DEFAULT '[]',
            source_refs TEXT NOT NULL DEFAULT '[]',
            external_id TEXT,
            confidence REAL NOT NULL DEFAULT 0,
            dedup_key TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
        )`,
		`CREATE INDEX IF NOT EXISTS idx_contacts_origin ON contacts(origin)`,
	},
}

// DB mirrors v1 Database: ONE shared serialized connection (db.py docstring:
// check_same_thread=False single connection), WAL + foreign_keys, writes via
// BEGIN IMMEDIATE transactions. The connection pool is capped at one open
// connection, which serializes exactly like the v1 shared connection; the
// DSN carries the framework driver's pragmas (journal WAL, foreign_keys,
// busy_timeout 5000, immediate tx lock).
type DB struct {
	db         *sql.DB
	defaultOrg bool
}

func buildDSN(path string) string {
	if path == "" {
		path = ":memory:"
	}
	// _pragma= is the only modernc DSN form that executes pragmas; bare
	// `busy_timeout(5000)` params are silently ignored (GO-8 finding — the
	// GO-0 "5s busy timeout" was applied nowhere until this fix).
	q := "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(wal)&_txlock=immediate&_dqs=0&_time_format=sqlite&_timezone=UTC"
	if strings.Contains(path, "?") {
		return path + "&" + q
	}
	return path + "?" + q
}

// Open registers the driver and opens the database at path.
func Open(path string) (*DB, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." && path != ":memory:" && !strings.Contains(path, "?") {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	handle, err := sql.Open("sqlite", buildDSN(path))
	if err != nil {
		return nil, err
	}
	// ONE connection: serialized exactly like the v1 shared connection
	// (db.py: check_same_thread=False + WAL/IMMEDIATE discipline).
	handle.SetMaxOpenConns(1)
	handle.SetMaxIdleConns(1)
	d := &DB{db: handle}
	return d, nil
}

func (d *DB) Close() error { return d.db.Close() }

func (d *DB) Exec(query string, args ...any) (int64, error) {
	res, err := d.db.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Tx wraps fn in a transaction (dsn-level _txlock=immediate → BEGIN
// IMMEDIATE), rolling back on error and leaving no partial state.
func (d *DB) Tx(fn func(tx *sql.Tx) error) error {
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Migrate applies pending migrations in transactions; returns the latest
// version (db.py:390-414, verbatim semantics incl. schema_migrations table).
func (d *DB) Migrate() (int, error) {
	if _, err := d.db.Exec(
		"CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)",
	); err != nil {
		return 0, err
	}
	applied := map[int]bool{}
	rows, err := d.db.Query("SELECT version FROM schema_migrations")
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return 0, err
		}
		applied[v] = true
	}
	rows.Close()
	versions := make([]int, 0, len(migrations))
	for v := range migrations {
		versions = append(versions, v)
	}
	sort.Ints(versions)
	for _, version := range versions {
		if applied[version] {
			continue
		}
		err := d.Tx(func(tx *sql.Tx) error {
			for _, statement := range migrations[version] {
				if _, err := tx.Exec(statement); err != nil {
					return err
				}
			}
			_, err := tx.Exec("INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)", version, Now())
			return err
		})
		if err != nil {
			return 0, err
		}
	}
	return versions[len(versions)-1], nil
}

// Query returns rows as []map[string]any (v1 sqlite3.Row dict semantics).
func (d *DB) Query(query string, args ...any) ([]map[string]any, error) {
	rows, err := d.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	return drainRows(rows)
}

// TxQuery decodes rows from an open transaction with the same dict semantics
// (R1/GO-9: atomic check+write sequences read their gate inside the txn).
func TxQuery(tx *sql.Tx, query string, args ...any) ([]map[string]any, error) {
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	return drainRows(rows)
}

func drainRows(rows *sql.Rows) ([]map[string]any, error) {
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			m[c] = vals[i]
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (d *DB) QueryOne(query string, args ...any) (map[string]any, error) {
	rows, err := d.Query(query, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return rows[0], nil
}

func (d *DB) Count(table string) (int, error) {
	row, err := d.QueryOne("SELECT COUNT(*) AS n FROM " + table)
	if err != nil {
		return 0, err
	}
	n, _ := row["n"].(int64)
	return int(n), nil
}

// default database keyed by PIXEL_DATA_DIR (v1 main.py: data/pixel_startup.sqlite3).
var (
	defaultMu   sync.Mutex
	defaultDB   *DB
	defaultPath string
)

// OrgPath resolves the v1 org database path from PIXEL_DATA_DIR.
func OrgPath() string {
	base := os.Getenv("PIXEL_DATA_DIR")
	if base == "" {
		base = "./data"
	}
	return filepath.Join(base, "pixel_startup.sqlite3")
}

// Default opens (once per path) the org database; tests call ResetDefault to
// re-key after changing the environment. Mirrors v1's app-lifetime Database.
func Default() (*DB, error) {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	path := OrgPath()
	if defaultDB != nil && defaultPath == path {
		return defaultDB, nil
	}
	if defaultDB != nil {
		_ = defaultDB.Close()
	}
	d, err := Open(path)
	if err != nil {
		return nil, err
	}
	if _, err := d.Migrate(); err != nil {
		_ = d.Close()
		return nil, err
	}
	defaultDB = d
	defaultPath = path
	return d, nil
}

// ResetDefault closes and forgets the process-wide default database (tests).
func ResetDefault() {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	if defaultDB != nil {
		_ = defaultDB.Close()
	}
	defaultDB = nil
	defaultPath = ""
}
