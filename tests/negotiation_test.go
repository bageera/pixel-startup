package tests

// GO-5 battery (docs/GO-5.md): negotiation engine, provider lifecycle,
// discovery, harness adapters, statics. Route-level cases mirror v1
// test_g34*/g35* families; the cross-language golden shells the RUNNING
// v1.8.2 python (byte-parity rule, parsed-JSON equality, volatile keys
// scrubbed).

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/pixel/capexec"
	"app/internal/pixel/negotiation"
	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"
)

type fakeOpenclaw struct{ online bool }

func (f *fakeOpenclaw) ProbeModels() map[string]any {
	if !f.online {
		return map[string]any{"online": false, "auth": "n/a", "models": []any{},
			"error": "ConnectError"}
	}
	return map[string]any{"online": true, "auth": "ok", "models": []any{"gpt-x"}}
}

type fakeHermes struct{ authority string }

func (f *fakeHermes) Probe() map[string]any {
	authority := "env"
	if f.authority != "" {
		authority = f.authority
	}
	return map[string]any{
		"home": "/opt/hermes", "online": true,
		"gateway":                         map[string]any{"state": "running", "pid": 1},
		"platforms":                       []any{"openproject", "mattermost"},
		"platform_operations":             map[string]any{"openproject": []any{"project.read"}},
		"platform_scope_suggestions":      map[string]any{"openproject": "company", "mattermost": "household"},
		"platform_instances":              map[string]any{"openproject": "acme"},
		"platform_capabilities":           map[string]any{"openproject": map[string]any{"api": "available", "smtp": "missing"}, "mattermost": map[string]any{"messaging.post": "available"}},
		"platform_mailboxes":              map[string]any{"openproject": []any{"ops@acme"}},
		"platform_teams":                  map[string]any{"mattermost": []any{"ops"}},
		"platform_credential_authorities": map[string]any{"openproject": authority, "mattermost": "sops"},
		"sessions":                        []any{},
		"profiles":                        []any{"default"},
	}
}

func TestNegotiationGoldenPython(t *testing.T) {
	uv := pythonToolchain(t)
	pyDB := filepath.Join(t.TempDir(), "py.sqlite3")
	goDB := filepath.Join(t.TempDir(), "go.sqlite3")

	script := `import json, sys
from pixel_startup.persistence.db import Database
db = Database(sys.argv[1])
db.migrate()
from pixel_startup.capabilities import negotiation
from pixel_startup.capabilities.reconcile import discover_resources
from pixel_startup.capabilities.executor import grant_capability_approval
from pixel_startup.persistence.store import AuditStore, TaskStore

class FakeOpenclaw:
    def probe_models(self):
        return {"online": True, "auth": "ok", "models": ["gpt-x"]}
class FakeHermes:
    def probe(self):
        return {
            "home": "/opt/hermes", "online": True,
            "gateway": {"state": "running", "pid": 1},
            "platforms": ["openproject", "mattermost"],
            "platform_operations": {"openproject": ["project.read"]},
            "platform_scope_suggestions": {"openproject": "company", "mattermost": "household"},
            "platform_instances": {"openproject": "acme"},
            "platform_capabilities": {"openproject": {"api": "available", "smtp": "missing"}, "mattermost": {"messaging.post": "available"}},
            "platform_mailboxes": {"openproject": ["ops@acme"]},
            "platform_teams": {"mattermost": ["ops"]},
            "platform_credential_authorities": {"openproject": "env", "mattermost": "sops"},
            "sessions": [], "profiles": ["default"],
        }

adapters = {"openclaw": FakeOpenclaw(), "hermes": FakeHermes()}
out = {}
negotiator = negotiation.make_negotiator(db, AuditStore(db), adapters)
grant_capability_approval(db, "email.compose", "company", "owner")
out["ready"] = negotiator({"negotiation_id": "neg.demo.0001", "required_capability": "email.compose", "provider": "comms.email", "authorized_credential_refs": ["SMTP_PASS1"]}, "owner.session")
out["unknown"] = negotiator({"negotiation_id": "neg.demo.0002", "required_capability": "task.execute", "provider": "nope"}, "owner.session")
out["blocked"] = negotiator({"negotiation_id": "neg.demo.0003", "required_capability": "task.execute"}, "owner.session")
out["config_required"] = negotiator({"negotiation_id": "neg.demo.0004", "required_capability": "email.check", "provider": "email.imap"}, "owner.session")
out["lifecycle"] = negotiation.ProviderLifecycleStore(db).all()
tasks = TaskStore(db)
tasks.create({"task_id": "d1", "kind": "g35.bootstrap", "objective": "discover", "operational_scope": "company", "requested_by": "owner", "status": "authorized", "correlation_id": "d", "payload": {"step": 2}})
out["discover"] = discover_resources(db, adapters, AuditStore(db), "d1", "owner")
out["discover2"] = discover_resources(db, adapters, AuditStore(db), "d1", "owner")
out["lifecycle2"] = negotiation.ProviderLifecycleStore(db).all()
out["legal_path"] = []
for _s in negotiation.LIFECYCLE_STATES:
    for _t in negotiation.LIFECYCLE_STATES:
        try:
            out["legal_path"].append({"from": _s, "to": _t, "path": negotiation.legal_path(_s, _t)})
        except ValueError as _e:
            out["legal_path"].append({"from": _s, "to": _t, "error": str(_e)})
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
	adapters := map[string]any{"openclaw": &fakeOpenclaw{online: true}, "hermes": &fakeHermes{}}
	audit := orgstore.NewAuditStore(db)
	got := map[string]any{}
	negotiator := negotiation.MakeNegotiator(db, audit, adapters)
	grant, err := capexec.GrantCapabilityApproval(db, "email.compose", "company", "owner")
	if err != nil {
		t.Fatal(err)
	}
	_ = grant
	runNeg := func(id, capability, provider string, refs []any) any {
		body := map[string]any{"negotiation_id": id, "required_capability": capability}
		if provider != "" {
			body["provider"] = provider
		}
		if refs != nil {
			body["authorized_credential_refs"] = refs
		}
		res, rerr := negotiator(body, "owner.session")
		if rerr != nil {
			t.Fatalf("negotiate %s: %v", id, rerr)
		}
		return normalizeAny(t, res)
	}
	got["ready"] = runNeg("neg.demo.0001", "email.compose", "comms.email", []any{"SMTP_PASS1"})
	got["unknown"] = runNeg("neg.demo.0002", "task.execute", "nope", nil)
	got["blocked"] = runNeg("neg.demo.0003", "task.execute", "", nil)
	got["config_required"] = runNeg("neg.demo.0004", "email.check", "email.imap", nil)
	lifecycleRows, err := negotiation.NewLifecycleStore(db).All()
	if err != nil {
		t.Fatal(err)
	}
	got["lifecycle"] = normalizeAny(t, lifecycleRows)
	tasks := orgstore.NewTaskStore(db)
	if _, err := tasks.Create(map[string]any{
		"task_id": "d1", "kind": "g35.bootstrap", "objective": "discover",
		"operational_scope": "company", "requested_by": "owner",
		"status": "authorized", "correlation_id": "d", "payload": map[string]any{"step": 2},
	}); err != nil {
		t.Fatal(err)
	}
	d1 := normalizeAny(t, reconcileDiscoverFor(db, adapters, audit, "d1", "owner"))
	got["discover"] = d1
	got["discover2"] = normalizeAny(t, reconcileDiscoverFor(db, adapters, audit, "d1", "owner"))
	rows2, err := negotiation.NewLifecycleStore(db).All()
	if err != nil {
		t.Fatal(err)
	}
	got["lifecycle2"] = normalizeAny(t, rows2)
	paths := []any{}
	for _, from := range negotiation.LifecycleStates {
		for _, to := range negotiation.LifecycleStates {
			p, err := negotiation.LegalPath(from, to)
			if err != nil {
				// python raises ValueError(message) for unreachable pairs
				paths = append(paths, map[string]any{
					"from": from, "to": to, "error": err.Error()})
				continue
			}
			pathAny := make([]any, 0, len(p))
			for _, s := range p {
				pathAny = append(pathAny, s)
			}
			paths = append(paths, map[string]any{
				"from": from, "to": to, "path": pathAny})
		}
	}
	got["legal_path"] = paths

	if err := compareGolden(want, got); err != nil {
		t.Fatalf("python golden mismatch: %v", err)
	}
}

func reconcileDiscoverFor(db any, adapters map[string]any, audit *orgstore.AuditStore, taskID, requestedBy string) map[string]any {
	return reconcile.DiscoverResources(db.(*orgstore.DB), adapters, audit, taskID, requestedBy)
}

// TestParityBatteryFrameworkNegotiationRoutes exercises the four GO-5 API
// routes end to end on the framework app.
func TestParityBatteryFrameworkNegotiationRoutes(t *testing.T) {
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")
	auth := bearer("tok-test")

	// 401 envelope without auth
	for _, c := range []struct{ m, p string }{
		{"GET", "/api/v1/federation/harness-manifests"},
		{"POST", "/api/v1/federation/negotiate"},
		{"GET", "/api/v1/providers"},
		{"POST", "/api/v1/org/discover"},
	} {
		if got := do(t, h, c.m, c.p, nil, nil); got.status != 401 {
			t.Fatalf("%s %s unauth: %d", c.m, c.p, got.status)
		}
	}
	// negotiation ValueError → 400 with the mandated message
	got := do(t, h, "POST", "/api/v1/federation/negotiate", auth, map[string]any{})
	if got.status != 400 || !strings.Contains(got.body, "required_capability is mandatory") {
		t.Fatalf("400 contract: %d %s", got.status, got.body)
	}
	got = do(t, h, "POST", "/api/v1/federation/negotiate", auth, map[string]any{
		"required_capability": "email.compose", "authorized_credential_refs": []any{"not-a-key"}})
	if got.status != 400 || !strings.Contains(got.body, "credential references must be ENV KEY NAMES only") {
		t.Fatalf("credential-name contract: %d %s", got.status, got.body)
	}
	// unknown provider stays unknown (9-state table)
	got = do(t, h, "POST", "/api/v1/federation/negotiate", auth, map[string]any{
		"negotiation_id": "neg.route.1", "required_capability": "task.execute", "provider": "nope"})
	if got.status != 200 || asString(jsonBody(t, got)["result"]) != "unknown" {
		t.Fatalf("unknown provider: %d %s", got.status, got.body)
	}
	// ready path: comms.email + SMTP creds + approved grant
	t.Setenv("SMTP_PASS_RT", "sentinel")
	db := orgDBFor(t)
	if _, err := capexec.GrantCapabilityApproval(db, "email.compose", "company", "owner"); err != nil {
		t.Fatal(err)
	}
	got = do(t, h, "POST", "/api/v1/federation/negotiate", auth, map[string]any{
		"negotiation_id": "neg.route.2", "required_capability": "email.compose",
		"provider": "comms.email", "authorized_credential_refs": []any{"SMTP_PASS_RT"}})
	res := jsonBody(t, got)
	if got.status != 200 || asString(res["result"]) != "ready_for_verification" {
		t.Fatalf("ready path: %d %s", got.status, got.body)
	}
	if asString(res["note"]) != "repeat-safe: same facts -> same result" {
		t.Fatalf("note: %v", res["note"])
	}
	// lifecycle row materialized for g34.comms.email
	got = do(t, h, "GET", "/api/v1/providers", auth, nil)
	providers := jsonBody(t, got)["providers"].([]any)
	var lrow map[string]any
	for _, raw := range providers {
		if m := raw.(map[string]any); asString(m["provider_id"]) == "g34.comms.email" {
			lrow = m
		}
	}
	if lrow == nil || asString(lrow["state"]) != "configured_unverified" {
		t.Fatalf("lifecycle row: %v", lrow)
	}
	// same facts → same result; repeat-safe
	got = do(t, h, "POST", "/api/v1/federation/negotiate", auth, map[string]any{
		"negotiation_id": "neg.route.2", "required_capability": "email.compose",
		"provider": "comms.email", "authorized_credential_refs": []any{"SMTP_PASS_RT"}})
	if asString(jsonBody(t, got)["result"]) != "ready_for_verification" {
		t.Fatalf("repeat safety: %s", got.body)
	}
	// D0 C-H3: config revision change invalidates verification, legally walked.
	// v1 pin (test_g35d3): seed a verified row whose verification carries an
	// OLD revision ("gen-1") + freshness; any changed revision (env or harness)
	// fires the walk to configured_unverified with a stale_reason.
	_ = os.Unsetenv("SMTP_PASS_RT")
	store := negotiation.NewLifecycleStore(db)
	prev, _ := store.Get("g34.comms.email")
	prevVer := decodeMap(marshalAny(prev["verification"]))
	prevVer["verification_freshness"] = true
	prevVer["config_revision"] = "gen-1"
	_, _ = store.Transition("g34.comms.email", "configured_unverified",
		map[string]any{"verification_freshness": true}, prevVer)
	_, _ = store.Transition("g34.comms.email", "verification_pending", nil, nil)
	_, _ = store.Transition("g34.comms.email", "verified", nil, nil)
	got = do(t, h, "POST", "/api/v1/federation/negotiate", auth, map[string]any{
		"negotiation_id": "neg.route.2", "required_capability": "email.compose",
		"provider": "comms.email", "authorized_credential_refs": []any{"SMTP_PASS_RT"}})
	res = jsonBody(t, got)
	if got.status != 200 || asString(res["result"]) != "credential_reference_unavailable" {
		t.Fatalf("stale path result: %s", got.body)
	}
	got = do(t, h, "GET", "/api/v1/providers", auth, nil)
	found := false
	for _, raw := range jsonBody(t, got)["providers"].([]any) {
		m := raw.(map[string]any)
		if asString(m["provider_id"]) == "g34.comms.email" {
			found = true
			dims := m["dimensions"].(map[string]any)
			ver := m["verification"].(map[string]any)
			if asString(m["state"]) != "configured_unverified" ||
				dims["verification_freshness"] != false {
				t.Fatalf("stale walk: state %v freshness %v", m["state"], dims["verification_freshness"])
			}
			if ver["stale_reason"] == nil ||
				!strings.Contains(asString(ver["stale_reason"]),
					"nonsecret configuration revision changed gen-1") {
				t.Fatalf("stale_reason: %v", ver)
			}
			if _, ok := ver["stale_events"].([]any); !ok || len(ver["stale_events"].([]any)) != 1 {
				t.Fatalf("stale_events: %v", ver["stale_events"])
			}
		}
	}
	if !found {
		t.Fatalf("g34 row missing after stale walk")
	}
	// discovery route contracts
	got = do(t, h, "POST", "/api/v1/org/discover", auth, map[string]any{"task_id": "ghost"})
	if got.status != 200 || asString(jsonBody(t, got)["reason"]) != "not a bootstrap row" {
		t.Fatalf("discover guard: %d %s", got.status, got.body)
	}
	// wrong step refuses
	if _, err := orgstore.NewTaskStore(db).Create(map[string]any{
		"task_id": "step1", "kind": "g35.bootstrap", "objective": "x",
		"operational_scope": "company", "requested_by": "owner",
		"status": "authorized", "correlation_id": "s", "payload": map[string]any{"step": 1},
	}); err != nil {
		t.Fatal(err)
	}
	got = do(t, h, "POST", "/api/v1/org/discover", auth, map[string]any{"task_id": "step1"})
	if got.status != 200 || asString(jsonBody(t, got)["reason"]) != "only the bootstrap discover step executes here" {
		t.Fatalf("step guard: %d", got.status)
	}
	// authorized discover row: offline adapters → discovered empty, row completes
	if _, err := orgstore.NewTaskStore(db).Create(map[string]any{
		"task_id": "d2", "kind": "g35.bootstrap", "objective": "d",
		"operational_scope": "company", "requested_by": "owner",
		"status": "authorized", "correlation_id": "d", "payload": map[string]any{"step": 2},
	}); err != nil {
		t.Fatal(err)
	}
	got = do(t, h, "POST", "/api/v1/org/discover", auth, map[string]any{"task_id": "d2"})
	body := jsonBody(t, got)
	if body["discovered"] != true || body["office_executed"] != true {
		t.Fatalf("discover: %v", body)
	}
	row, _ := orgstore.NewTaskStore(db).Get("d2")
	if asString(row["status"]) != "completed" {
		t.Fatalf("discover walk: %v", row["status"])
	}
	payload := decodeMap(asString(row["payload"]))
	d := payload["discovery"].(map[string]any)
	if d["office_executed"] != true {
		t.Fatalf("discovery attach: %v", payload)
	}

	// harness manifests: hermes filesystem facets live
	hm := t.TempDir()
	pid := os.Getpid()
	gw := map[string]any{
		"gateway_state": "running", "pid": pid,
		"platforms": map[string]any{
			"openproject": map[string]any{
				"state": "connected", "operations": []any{"project.read", "BAD-NAME!"},
				"suggested_scope": "company", "instance": "acme",
				"capabilities":         map[string]any{"api": "available", "smtp": "missing"},
				"mailboxes":            []any{"ops@acme", "B@d"},
				"teams":                []any{"ops"},
				"credential_authority": "env",
			},
		},
	}
	writeJSON(t, filepath.Join(hm, "gateway_state.json"), gw)
	writeJSON(t, filepath.Join(hm, "runtime", "active_sessions.json"), map[string]any{"entries": []any{}})
	t.Setenv("HERMES_HOME", hm)
	got = do(t, h, "GET", "/api/v1/federation/harness-manifests", auth, nil)
	if got.status != 200 {
		t.Fatalf("manifests: %d %s", got.status, got.body)
	}
	manifests := jsonBody(t, got)["manifests"].([]any)
	var hermes map[string]any
	for _, raw := range manifests {
		if m := raw.(map[string]any); asString(m["harness"]) == "hermes" {
			hermes = m
		}
	}
	if hermes == nil || asString(hermes["discovery_status"]) != "complete" {
		t.Fatalf("hermes discovery: %v", hermes)
	}
	entries := hermes["resources"].([]any)
	if len(entries) != 1 {
		t.Fatalf("invalid platform names must drop: %v", entries)
	}
	e := entries[0].(map[string]any)
	if asString(e["provider"]) != "openproject" || asString(e["instance"]) != "acme" {
		t.Fatalf("facet: %v", e)
	}
	ops := e["operations"].([]any)
	if len(ops) != 1 || asString(ops[0]) != "project.read" {
		t.Fatalf("D7 op sanitize: %v", ops)
	}
	if asString(e["credential_authority"]) != "env" {
		t.Fatalf("G37-E2 authority: %v", e["credential_authority"])
	}
	caps := e["capabilities"].(map[string]any)
	if asString(caps["api"]) != "available" || asString(caps["smtp"]) != "missing" {
		t.Fatalf("E5 caps: %v", caps)
	}
	// openclaw manifest quirk is byte-faithful (probe carries no "state")
	for _, raw := range manifests {
		if m := raw.(map[string]any); asString(m["harness"]) == "openclaw" {
			if m["current_availability"] != false {
				t.Fatalf("openclaw quirk parity: %v", m["current_availability"])
			}
		}
	}
	// stale gateway_state after death: a dead pid keeps discovery honest
	gw["gateway_state"] = "running"
	gw["pid"] = 2147480000 // almost-certainly-dead pid
	writeJSON(t, filepath.Join(hm, "gateway_state.json"), gw)
	got = do(t, h, "GET", "/api/v1/federation/harness-manifests", auth, nil)
	for _, raw := range jsonBody(t, got)["manifests"].([]any) {
		if m := raw.(map[string]any); asString(m["harness"]) == "hermes" {
			if asString(m["discovery_status"]) != "unavailable" {
				t.Fatalf("stale gateway must stay unavailable: %v", m["discovery_status"])
			}
		}
	}
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := jsonMarshalIndent(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func jsonMarshalIndent(v any) ([]byte, error) {
	return json.Marshal(v)
}

func marshalAny(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// TestParityBatteryStaticServing pins the G20-B family with real files.
func TestParityBatteryStaticServing(t *testing.T) {
	h := frameworkApp(t)
	tmp := t.TempDir()
	// seed the deploy-root shape: dist-first + root fallback + office art
	mk := func(rel string, content string) {
		p := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk(filepath.Join("frontend", "dist", "index.html"), "<html>dist-index</html>")
	mk(filepath.Join("frontend", "dist", "assets", "app.js"), "console.log(1)")
	mk("index.html", "<html>root-index</html>")
	mk("dashboard.html", "<html>root-dash</html>")
	mk(filepath.Join("assets", "char_1.png"), "PNG")

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })

	// dist wins for index
	if got := do(t, h, "GET", "/", nil, nil); got.status != 200 || got.body != "<html>dist-index</html>" {
		t.Fatalf("index dist-first: %d %s", got.status, got.body)
	}
	if got := do(t, h, "GET", "/index.html", nil, nil); got.status != 200 || got.body != "<html>dist-index</html>" {
		t.Fatalf("index by name: %d %s", got.status, got.body)
	}
	// root fallback for dashboard (no dist copy)
	if got := do(t, h, "GET", "/dashboard.html", nil, nil); got.status != 200 || got.body != "<html>root-dash</html>" {
		t.Fatalf("dashboard fallback: %d %s", got.status, got.body)
	}
	// office art served from assets/, hashed bundles from dist/assets
	if got := do(t, h, "GET", "/assets/app.js", nil, nil); got.status != 200 || got.body != "console.log(1)" {
		t.Fatalf("dist assets: %d %s", got.status, got.body)
	}
	if got := do(t, h, "GET", "/assets/char_1.png", nil, nil); got.status != 200 || got.body != "PNG" {
		t.Fatalf("office art: %d %s", got.status, got.body)
	}
	// traversal guard: '..' never escapes
	if got := do(t, h, "GET", "/assets/..%2F..%2Fgo.mod", nil, nil); got.status != 404 {
		t.Fatalf("traversal: %d %s", got.status, got.body)
	}
	if got := do(t, h, "GET", "/assets/../../../etc/passwd", nil, nil); got.status != 404 {
		t.Fatalf("traversal 2: %d", got.status)
	}
	if got := do(t, h, "GET", "/assets/ghost.png", nil, nil); got.status != 404 {
		t.Fatalf("missing asset: %d", got.status)
	}
}
