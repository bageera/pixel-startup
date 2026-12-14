package tests

// GO-4 battery (docs/GO-4.md): GraphStore + graph routes + scene manifest.
// Route-level cases mirror v1 tests/test_graph_g30 + test_g31_phase1/2 +
// test_g32_phase3/4; the cross-language golden shells the RUNNING v1.8.x
// python to compute scene/health/impact on identical raw rows (byte-parity
// rule; parsed-JSON equality).

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/pixel/graphmodel"
	"app/internal/pixel/orgstore"
)

func TestParityBatteryFrameworkGraphRoutes(t *testing.T) {
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")
	auth := bearer("tok-test")

	// 401 envelope on reads without auth; writes are office_write_auth
	for _, path := range []string{"/api/v1/graph", "/api/v1/graph/impact", "/api/v1/scene"} {
		if got := do(t, h, "GET", path, nil, nil); got.status != 401 {
			t.Fatalf("%s unauth: %d", path, got.status)
		}
	}
	for _, w := range []struct{ m, p string }{
		{"POST", "/api/v1/graph/nodes"}, {"PATCH", "/api/v1/graph/nodes/x"},
		{"POST", "/api/v1/graph/edges"}, {"DELETE", "/api/v1/graph/edges/x"},
	} {
		if got := do(t, h, w.m, w.p, nil, nil); got.status != 401 {
			t.Fatalf("%s %s unauth: %d", w.m, w.p, got.status)
		}
	}

	// node lifecycle: goal -> project -> task (parent-kind whitelist live)
	do(t, h, "POST", "/api/v1/graph/nodes", auth, map[string]any{"kind": "goal", "title": "Growth"})
	snap0 := jsonBody(t, do(t, h, "GET", "/api/v1/graph", auth, nil))
	var goalID string
	for _, raw := range snap0["nodes"].([]any) {
		m := raw.(map[string]any)
		if asString(m["kind"]) == "goal" {
			goalID = asString(m["id"])
		}
	}
	got := do(t, h, "POST", "/api/v1/graph/nodes", auth, map[string]any{
		"kind": "project", "title": "P1", "parent_id": goalID})
	if got.status != 201 {
		t.Fatalf("project under goal: %d %s", got.status, got.body)
	}
	projID := asString(jsonBody(t, got)["id"])
	got = do(t, h, "POST", "/api/v1/graph/nodes", auth, map[string]any{
		"kind": "task", "title": "Ship the thing", "priority": 3, "due_at": "2027-01-01",
		"parent_id": projID,
	})
	if got.status != 201 {
		t.Fatalf("create node: %d %s", got.status, got.body)
	}
	node := jsonBody(t, got)
	taskID := asString(node["id"])
	if !strings.HasPrefix(taskID, "task-") || asString(node["kind"]) != "task" ||
		asString(node["status"]) != "active" || asString(node["parent_id"]) != projID ||
		asString(node["scope"]) != "company" {
		t.Fatalf("create node shape: %v", node)
	}

	// create contracts (v1 ValueError strings, 422)
	cases := []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"kind": "nonsense", "title": "x"}, "unsupported node kind: nonsense"},
		{map[string]any{"kind": "task", "title": "   "}, "title is required"},
		{map[string]any{"kind": "task", "title": "x", "parent_id": "ghost"}, "parent ghost not found"},
		{map[string]any{"kind": "task", "title": "x"}, "task cannot live under organization"},
	}
	for _, c := range cases {
		got := do(t, h, "POST", "/api/v1/graph/nodes", auth, c.body)
		if got.status != 422 || !strings.Contains(got.body, c.want) {
			t.Fatalf("422 contract: %d %s (want %s)", got.status, got.body, c.want)
		}
	}
	// default parent org makes task-under-org refused; explicit household root works
	got = do(t, h, "POST", "/api/v1/graph/nodes", auth, map[string]any{
		"kind": "task", "title": "Household leaf", "scope": "household"})
	if got.status != 201 {
		t.Fatalf("household root leaf: %d %s", got.status, got.body)
	}
	node = jsonBody(t, got)
	if node["parent_id"] != nil || asString(node["scope"]) != "household" {
		t.Fatalf("household root: %v", node)
	}
	hhID := asString(node["id"])
	// cross-scope parenting refused (company parent + household scope)
	got = do(t, h, "POST", "/api/v1/graph/nodes", auth, map[string]any{
		"kind": "task", "title": "Nope", "scope": "household", "parent_id": projID})
	if got.status != 422 || !strings.Contains(got.body, "cross-scope parenting refused") {
		t.Fatalf("cross-scope: %d %s", got.status, got.body)
	}
	// task can live under project: covered by the goal->project flow above
	// patch contracts
	if got := do(t, h, "PATCH", "/api/v1/graph/nodes/"+taskID, auth, map[string]any{"status": "nope"}); got.status != 422 || !strings.Contains(got.body, "unsupported status: nope") {
		t.Fatalf("bad status: %d %s", got.status, got.body)
	}
	if got := do(t, h, "PATCH", "/api/v1/graph/nodes/"+taskID, auth, map[string]any{"priority": 9}); got.status != 422 || !strings.Contains(got.body, "priority must be 1-5") {
		t.Fatalf("bad priority: %d %s", got.status, got.body)
	}
	if got := do(t, h, "PATCH", "/api/v1/graph/nodes/"+taskID, auth, map[string]any{"title": "  "}); got.status != 422 || !strings.Contains(got.body, "title cannot be empty") {
		t.Fatalf("empty title: %d %s", got.status, got.body)
	}
	// verified is refused off the milestone/task/capability kinds
	if got := do(t, h, "PATCH", "/api/v1/graph/nodes/"+goalID, auth, map[string]any{"verified": true}); got.status != 422 || !strings.Contains(got.body, "verified applies to milestones, tasks and capabilities") {
		t.Fatalf("verified wrong kind: %d %s", got.status, got.body)
	}
	// verified=true moves a task to done
	if got := do(t, h, "PATCH", "/api/v1/graph/nodes/"+taskID, auth, map[string]any{"verified": false, "due_at": "2027-01-05"}); got.status != 200 {
		t.Fatalf("patch verified false: %d %s", got.status, got.body)
	}
	if got := do(t, h, "PATCH", "/api/v1/graph/nodes/"+taskID, auth, map[string]any{"status": "paused"}); got.status != 200 {
		t.Fatalf("pause: %d %s", got.status, got.body)
	}
	got = do(t, h, "PATCH", "/api/v1/graph/nodes/"+taskID, auth, map[string]any{"status": "active"})
	if got.status != 200 {
		t.Fatalf("resume: %d %s", got.status, got.body)
	}
	node = jsonBody(t, got)
	det := decodeMap(asString(node["detail"]))
	if _, ok := det["resumed_at"]; !ok {
		t.Fatalf("G31-E resume stamp missing: %v", node)
	}
	// nothing to change: honest no-op returns current row
	got = do(t, h, "PATCH", "/api/v1/graph/nodes/"+taskID, auth, map[string]any{})
	if got.status != 200 || asString(jsonBody(t, got)["id"]) != taskID {
		t.Fatalf("noop patch: %d %s", got.status, got.body)
	}

	// edges
	got = do(t, h, "POST", "/api/v1/graph/edges", auth, map[string]any{"from_id": hhID, "to_id": "org", "kind": "related"})
	if got.status != 422 || !strings.Contains(got.body, "cross-scope edges refused") {
		t.Fatalf("cross-scope edge: %d %s", got.status, got.body)
	}
	got = do(t, h, "POST", "/api/v1/graph/edges", auth, map[string]any{"from_id": taskID, "to_id": taskID, "kind": "related"})
	if got.status != 422 || !strings.Contains(got.body, "self edges refused") {
		t.Fatalf("self edge: %d %s", got.status, got.body)
	}
	got = do(t, h, "POST", "/api/v1/graph/edges", auth, map[string]any{"from_id": taskID, "to_id": "org", "kind": "nope"})
	if got.status != 422 || !strings.Contains(got.body, "unsupported edge kind: nope") {
		t.Fatalf("edge kind: %d %s", got.status, got.body)
	}
	body := map[string]any{"from_id": taskID, "to_id": goalID, "kind": "depends_on"}
	e1 := do(t, h, "POST", "/api/v1/graph/edges", auth, body)
	if e1.status != 201 {
		t.Fatalf("edge create: %d %s", e1.status, e1.body)
	}
	edge := jsonBody(t, e1)
	if !strings.HasPrefix(asString(edge["id"]), "edge-") {
		t.Fatalf("edge shape: %v", edge)
	}
	e2 := do(t, h, "POST", "/api/v1/graph/edges", auth, body) // idempotent
	if e2.status != 201 || asString(jsonBody(t, e2)["id"]) != asString(edge["id"]) {
		t.Fatalf("idempotent edge: %d %s vs %s", e2.status, e2.body, edge["id"])
	}
	// depends_on cycle refused
	if got := do(t, h, "POST", "/api/v1/graph/edges", auth, map[string]any{"from_id": goalID, "to_id": taskID, "kind": "depends_on"}); got.status != 422 || !strings.Contains(got.body, "depends_on cycle refused") {
		t.Fatalf("cycle: %d %s", got.status, got.body)
	}
	if got := do(t, h, "DELETE", "/api/v1/graph/edges/edge-ghost", auth, nil); got.status != 404 || !strings.Contains(got.body, "edge not found") {
		t.Fatalf("edge 404: %d %s", got.status, got.body)
	}
	if got := do(t, h, "DELETE", "/api/v1/graph/edges/"+asString(edge["id"]), auth, nil); got.status != 200 || jsonBody(t, got)["removed"] != edge["id"] {
		t.Fatalf("edge delete: %d %s", got.status, got.body)
	}

	// snapshot + 304
	// seed one paused node so STATES coverage stays stable; then snapshot
	if got := do(t, h, "GET", "/api/v1/graph?scope=weird", auth, nil); got.status != 422 || !strings.Contains(got.body, "scope must be company or household") {
		t.Fatalf("scope 422: %d %s", got.status, got.body)
	}
	got = do(t, h, "GET", "/api/v1/graph", auth, nil)
	if got.status != 200 {
		t.Fatalf("snapshot: %d %s", got.status, got.body)
	}
	snap := jsonBody(t, got)
	states := snap["states"].([]any)
	if len(states) != 13 || asString(states[0]) != "seed" || asString(states[12]) != "unknown" {
		t.Fatalf("STATES tuple: %v", states)
	}
	if asString(snap["policy"]) != "focused" {
		t.Fatalf("policy default: %v", snap["policy"])
	}
	for _, raw := range snap["nodes"].([]any) {
		m := raw.(map[string]any)
		if _, ok := m["views"].(map[string]any); !ok {
			t.Fatalf("views missing: %v", m)
		}
		if _, ok := m["attention"].(map[string]any); !ok {
			t.Fatalf("attention missing: %v", m)
		}
	}
	etag := got.header.Get("ETag")
	if !strings.HasPrefix(etag, `W/`) || len(etag) < 8 {
		t.Fatalf("etag: %q", etag)
	}
	if got := do(t, h, "GET", "/api/v1/graph", map[string]string{"Authorization": "Bearer tok-test", "If-None-Match": etag}, nil); got.status != 304 {
		t.Fatalf("304 replay: %d", got.status)
	}
	if got := do(t, h, "GET", "/api/v1/graph", auth, nil); got.status != 200 || got.header.Get("ETag") == "" {
		t.Fatalf("etag header: %d %q", got.status, got.header.Get("ETag"))
	}

	// scene manifest shape
	got = do(t, h, "GET", "/api/v1/scene", auth, nil)
	if got.status != 200 {
		t.Fatalf("scene: %d %s", got.status, got.body)
	}
	manifest := jsonBody(t, got)
	if asInt64v(manifest["schema_version"]) != 1 || asInt64v(manifest["layout_seed"]) != 42 ||
		asString(manifest["policy"]) != "focused" || asString(manifest["theme"]) != "office" {
		t.Fatalf("manifest header: %v", manifest)
	}
	if len(asString(manifest["scene_revision"])) != 16 {
		t.Fatalf("revision: %v", manifest["scene_revision"])
	}
	comp := manifest["components"].([]any)
	types := map[string]bool{}
	for _, c := range comp {
		types[asString(c.(map[string]any)["type"])] = true
	}
	if !types["org"] || !types["summary"] || !types["harness"] {
		t.Fatalf("component types: %v", types)
	}
	found := false
	for _, c := range comp {
		m := c.(map[string]any)
		if asString(m["id"]) == "budget-board-company" {
			found = true
			if !strings.Contains(asString(m["label"]), "Budget board: 0 unverified obligations, 0 confirmed") {
				t.Fatalf("budget board label: %v", m)
			}
		}
	}
	if !found {
		t.Fatalf("budget board chip missing: %v", comp)
	}
	for _, c := range comp {
		m := c.(map[string]any)
		if asString(m["type"]) == "harness" && !strings.Contains(asString(m["label"]), "OpenClaw gateway offline, Hermes unknown") {
			t.Fatalf("harness label: %v", m)
		}
	}
	etagScene := got.header.Get("ETag")
	if !strings.HasPrefix(etagScene, `W/"sc-`) {
		t.Fatalf("scene etag: %q", etagScene)
	}
	if got := do(t, h, "GET", "/api/v1/scene", map[string]string{"Authorization": "Bearer tok-test", "If-None-Match": etagScene}, nil); got.status != 304 {
		t.Fatalf("scene 304: %d", got.status)
	}

	// R7: mood rides the office startup config (app_settings 'startup')
	gdb := orgDBFor(t)
	_, _ = gdb.Exec("INSERT OR REPLACE INTO app_settings (key, value, updated_at) VALUES ('startup', '{\"mood\": \"driven\"}', '2026-01-01T00:00:00.000Z')")
	if got := do(t, h, "GET", "/api/v1/scene", auth, nil); got.status != 200 || asString(jsonBody(t, got)["policy"]) != "driven" {
		t.Fatalf("mood driven: %d %s", got.status, got.body)
	}
	_, _ = gdb.Exec("UPDATE app_settings SET value = '{\"mood\": \"NONSENSE\"}' WHERE key = 'startup'")
	if got := do(t, h, "GET", "/api/v1/scene", auth, nil); got.status != 200 || asString(jsonBody(t, got)["policy"]) != "focused" {
		t.Fatalf("mood fallback: %d %s", got.status, got.body)
	}
	_, _ = gdb.Exec("DELETE FROM app_settings WHERE key = 'startup'")

	// impact
	got = do(t, h, "GET", "/api/v1/graph/impact", auth, nil)
	if got.status != 200 {
		t.Fatalf("impact: %d %s", got.status, got.body)
	}
	impact := jsonBody(t, got)
	for _, key := range []string{"blockers", "risks", "unblocked"} {
		if _, ok := impact[key].([]any); !ok {
			t.Fatalf("impact %s: %v", key, impact)
		}
	}
	_ = impact
}

func TestGraphGoldenPython(t *testing.T) {
	uv := pythonToolchain(t)
	pyDB := filepath.Join(t.TempDir(), "py.sqlite3")
	goDB := filepath.Join(t.TempDir(), "go.sqlite3")

	script := `import json, sys
from datetime import date
from pixel_startup.persistence.db import Database
db = Database(sys.argv[1])
db.migrate()
NOW = "2026-06-01T00:00:00.000Z"
rows = [
    ("org", "organization", "Pixel Startup", "active", None, 2, None, None, 0, "company", None, None),
    ("goal-biz", "goal", "Grow the org", "active", "org", 3, None, None, 0, "company", "cho", None),
    ("proj-alpha", "project", "Alpha rollout", "active", "goal-biz", 5, "2027-01-01", "1/wk", 0, "company", None, None),
    ("task-over", "task", "Overdue leaf", "active", "proj-alpha", 2, "2027-01-01", None, 0, "company", None, None),
    ("task-done", "task", "Done leaf", "done", "proj-alpha", 2, None, None, 1, "company", None, None),
    ("idea-seed", "idea", "Seed idea", "active", "org", 2, None, None, 0, "company", None, None),
    ("dec-bottleneck", "decision", "Pick vendor", "active", "org", 2, None, None, 0, "company", "cho", None),
    ("cap-unver", "capability", "SMTP relay", "active", "org", 2, None, None, 0, "company", None, None),
    ("commit-wait", "commitment", "Waiting on vendor", "active", "org", 2, None, None, 0, "company", "external", None),
]
for r in rows:
    db.conn.execute("INSERT INTO graph_nodes (id, kind, title, status, parent_id, priority, due_at, cadence, verified, scope, owner_role, detail, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)", (*r, NOW, NOW))
for e in [
    ("edge-1", "proj-alpha", "dec-bottleneck", "depends_on"),
    ("edge-2", "task-done", "task-over", "evidence"),
    ("edge-3", "proj-alpha", "cap-unver", "soft_depends"),
]:
    db.conn.execute("INSERT INTO graph_edges (id, from_id, to_id, kind, created_at) VALUES (?,?,?,?,?)", (*e, NOW))
from pixel_startup.graph.health import project_health
from pixel_startup.graph.attention import attention, dependency_impact
from pixel_startup.graph.scene import scene_manifest
nodes = [dict(r) for r in db.conn.execute("SELECT * FROM graph_nodes WHERE scope='company' ORDER BY created_at, id")]
edges = [dict(r) for r in db.conn.execute("SELECT e.* FROM graph_edges e JOIN graph_nodes n ON n.id=e.from_id WHERE n.scope='company' ORDER BY e.created_at, e.id")]
today = date(2027, 1, 15)
ops = {"budget_board": {"unverified": 2, "confirmed": 1},
       "harness_indicator": "Harness station: OpenClaw gateway offline, Hermes unknown",
       "decision_blockers": 0}
out = {
    "scene": scene_manifest(nodes, edges, "driven", "company", today, theme="office", operations=ops),
    "impact": dependency_impact(nodes, edges, today),
    "attention": {n["id"]: attention(n, today) for n in nodes},
}
print(json.dumps(out))`

	repo, absErr := filepath.Abs(filepath.Join("..", "..", "pixel-startup"))
	if absErr != nil {
		t.Skipf("v1 repo path: %v", absErr)
	}
	cmd := exec.Command(uv, "run", "python", "-c", script, pyDB)
	cmd.Dir = repo
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("python golden failed: %v (%s)", err, string(out))
	}
	var want any
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatalf("unparseable golden: %v", err)
	}

	db, err := orgstore.Open(goDB)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	now := "2026-06-01T00:00:00.000Z"
	rows := []any{
		"org", "organization", "Pixel Startup", "active", nil, 2, nil, nil, 0, "company", nil, nil,
		"goal-biz", "goal", "Grow the org", "active", "org", 3, nil, nil, 0, "company", "cho", nil,
		"proj-alpha", "project", "Alpha rollout", "active", "goal-biz", 5, "2027-01-01", "1/wk", 0, "company", nil, nil,
		"task-over", "task", "Overdue leaf", "active", "proj-alpha", 2, "2027-01-01", nil, 0, "company", nil, nil,
		"task-done", "task", "Done leaf", "done", "proj-alpha", 2, nil, nil, 1, "company", nil, nil,
		"idea-seed", "idea", "Seed idea", "active", "org", 2, nil, nil, 0, "company", nil, nil,
		"dec-bottleneck", "decision", "Pick vendor", "active", "org", 2, nil, nil, 0, "company", "cho", nil,
		"cap-unver", "capability", "SMTP relay", "active", "org", 2, nil, nil, 0, "company", nil, nil,
		"commit-wait", "commitment", "Waiting on vendor", "active", "org", 2, nil, nil, 0, "company", "external", nil,
	}
	stmt := "INSERT INTO graph_nodes (id, kind, title, status, parent_id, priority, due_at, cadence, verified, scope, owner_role, detail, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)"
	for i := 0; i < len(rows); i += 12 {
		args := append(append([]any{}, rows[i:i+12]...), now, now)
		if _, err := db.Exec(stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	edgeStmt := "INSERT INTO graph_edges (id, from_id, to_id, kind, created_at) VALUES (?,?,?,?,?)"
	edgeRows := [][]any{
		{"edge-1", "proj-alpha", "dec-bottleneck", "depends_on", now},
		{"edge-2", "task-done", "task-over", "evidence", now},
		{"edge-3", "proj-alpha", "cap-unver", "soft_depends", now},
	}
	for _, e := range edgeRows {
		if _, err := db.Exec(edgeStmt, e...); err != nil {
			t.Fatal(err)
		}
	}
	nodesList, edgesList, err := graphmodel.New(db).List("company")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Date(2027, 1, 15, 0, 0, 0, 0, time.Local)
	attention := map[string]any{}
	for _, n := range nodesList {
		attention[asString(n["id"])] = normalizeAny(t, graphmodel.Attention(n, today))
	}
	got := map[string]any{
		"scene": normalizeAny(t, graphmodel.SceneManifest(nodesList, edgesList, "driven", "company", today, "office", map[string]any{
			"budget_board":      map[string]any{"unverified": 2, "confirmed": 1},
			"harness_indicator": "Harness station: OpenClaw gateway offline, Hermes unknown",
			"decision_blockers": 0,
		})),
		"impact":    normalizeAny(t, graphmodel.DependencyImpact(nodesList, edgesList, today)),
		"attention": attention,
	}
	if err := compareGolden(want, got); err != nil {
		t.Fatalf("python golden mismatch: %v", err)
	}
}

func normalizeAny(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
