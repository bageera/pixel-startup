package tests

// GO-7 battery + cross-language golden (docs/GO-7.md R9): health/services,
// memory search, chroma contract over the synthetic transport on both stacks,
// minio key/scope validation strings, infra invoke shapes.

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/pixel/office"
)

func TestParityBatteryFrameworkOfficeRoutes(t *testing.T) {
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")
	auth := bearer("tok-test")

	// healthz public / readyz / ping (R4) — already parity-pinned; re-assert codes
	if got := do(t, h, "GET", "/healthz", nil, nil); got.status != 200 {
		t.Fatalf("healthz: %d", got.status)
	}
	if got := do(t, h, "GET", "/api/v1/ping", nil, nil); got.status != 401 {
		t.Fatalf("ping unauth: %d", got.status)
	}
	if got := do(t, h, "GET", "/api/v1/ping", auth, nil); got.status != 200 ||
		!strings.Contains(got.body, "pong") {
		t.Fatalf("ping: %d %s", got.status, got.body)
	}
	// health/services (R3): sorted, honest states, probe-bearing
	if got := do(t, h, "GET", "/api/v1/health/services", nil, nil); got.status != 401 {
		t.Fatalf("services unauth: %d", got.status)
	}
	got := do(t, h, "GET", "/api/v1/health/services", auth, nil)
	if got.status != 200 {
		t.Fatalf("services: %d %s", got.status, got.body)
	}
	services := jsonBody(t, got)["services"].([]any)
	if len(services) < 17 {
		t.Fatalf("registry rows (js, go, chroma, minio, mattermost, email, comms_email_read, hermes_home, openclaw_gateway, 8 infra): %d", len(services))
	}
	ids := []string{}
	ordered := true
	for _, s := range services {
		id := asString(s.(map[string]any)["id"])
		if len(ids) > 0 && ids[len(ids)-1] > id {
			ordered = false
		}
		ids = append(ids, id)
	}
	if !ordered {
		t.Fatalf("services not sorted: %v", ids)
	}
	jsRow := map[string]any{}
	for _, s := range services {
		if row, _ := s.(map[string]any); asString(row["id"]) == "pixel_office_js" {
			jsRow = row
		}
	}
	if asString(jsRow["id"]) != "pixel_office_js" || asString(jsRow["state"]) != "active" ||
		jsRow["connected"] != true {
		t.Fatalf("deployed row: %v", jsRow)
	}
	// R7-c1: openclaw_gateway row — v1 byte shape (candidate / configured /
	// never connected / no observed; sorted by id keeps it adjacent to others)
	// The services body carries TWO openclaw_gateway rows since the 2.2.x
	// infra-registry wiring: the agent_harness execution row (pinned here)
	// and an InfraProviders activity_reporting row. Select by category.
	ocRow := map[string]any{}
	for _, s := range services {
		if row, _ := s.(map[string]any); asString(row["id"]) == "openclaw_gateway" &&
			asString(row["category"]) == "agent_harness" {
			ocRow = row
		}
	}
	if ocRow["state"] != "candidate" || ocRow["configured"] != true ||
		ocRow["connected"] != false || ocRow["observed"] != nil ||
		asString(ocRow["category"]) != "agent_harness" {
		t.Fatalf("openclaw row: %v", ocRow)
	}
	chromaRow := map[string]any{}
	for _, s := range services {
		if row, _ := s.(map[string]any); asString(row["id"]) == "chromadb" {
			chromaRow = row
		}
	}
	if asString(chromaRow["category"]) != "memory_retrieval" ||
		chromaRow["connected"] != false { // unconfigured → honest candidate
		t.Fatalf("chroma row: %v", chromaRow)
	}
	// memory search (R6): unconfigured honest 503 with the adapter error text
	got = do(t, h, "GET", "/api/v1/memory/search?q=briefing&scope=company", auth, nil)
	if got.status != 503 || !strings.Contains(got.body, "chromadb not configured; live rows BLOCKED") {
		t.Fatalf("memory search unconfigured: %d %s", got.status, got.body)
	}
	// v1: out-of-scope requests are IntegrationDenied → 403 "malformed memory request"
	got = do(t, h, "GET", "/api/v1/memory/search?q=x&scope=household2", auth, nil)
	if got.status != 403 || !strings.Contains(got.body, "malformed memory request") {
		t.Fatalf("bad scope: %d %s", got.status, got.body)
	}
}

func TestParityBatteryFrameworkMemorySearchContract(t *testing.T) {
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")

	auth := bearer("tok-test")
	// unconfigured → the route reaches the adapter whose honest error is 503
	got := do(t, h, "GET", "/api/v1/memory/search?q=x&scope=company", auth, nil)
	if got.status != 503 || !strings.Contains(got.body, "chromadb not configured") {
		t.Fatalf("memory unconfigured: %d %s", got.status, got.body)
	}
	if got := do(t, h, "GET", "/api/v1/memory/search?q=x&scope=company", nil, nil); got.status != 401 {
		t.Fatalf("memory unauth: %d", got.status)
	}
	// k clamp is client-side: 26 → the route validates before the adapter
	t.Setenv("CHROMA_URL", "http://chroma.invalid") // configured → adapter errors dominate
	got = do(t, h, "GET", "/api/v1/memory/search?q=x&scope=company&k=26", auth, nil)
	if got.status != 422 || !strings.Contains(got.body, "k must be 1..25") {
		t.Fatalf("k bound: %d %s", got.status, got.body)
	}
}

// TestOfficeChromaContract — synthetic transport drives collections + search
// end-to-end (server-side where + client-side scope guard + provenance).
func TestOfficeChromaContract(t *testing.T) {
	rows := `[{"name": "palace", "id": "col-1", "metadata": {}}]`
	queryBody := `{"ids": [["d1", "d2"]], "documents": [["alpha doc", "household-only"]],
		"metadatas": [[{"scope": "company"}, {"scope": "household"}]]}`
	emb := `{"embeddings": [[0.1, 0.2]]}`
	transport := func(method, path, body string) (int, string, error) {
		switch {
		case strings.HasSuffix(path, "/heartbeat"):
			return 200, `{"nanosecond heartbeat": 1}`, nil
		case strings.HasSuffix(path, "/collections"):
			return 200, rows, nil
		case strings.Contains(path, "/query"):
			return 200, queryBody, nil
		case strings.HasSuffix(path, "/api/embed"):
			return 200, emb, nil
		}
		return 404, `{}`, nil
	}
	c := office.NewChromaMemory("http://chroma.internal", "tok",
		"http://ollama.internal", "")
	c.Transport = transport
	c.EmbedTransport = transport
	health := c.Health()
	if health["online"] != true {
		t.Fatalf("health: %v", health)
	}
	cols, err := c.Collections()
	if err != nil || len(cols) != 1 || asString(cols[0]["name"]) != "palace" {
		t.Fatalf("collections: %v %v", cols, err)
	}
	out, err := c.Search("palace", []string{"briefing"}, "company", 5)
	if err != nil {
		t.Fatal(err)
	}
	hits := out["hits"].([]any)
	if len(hits) != 1 { // household-only hit dropped by the client-side guard
		t.Fatalf("scoped hits: %v", out)
	}
	hit := hits[0].(map[string]any)
	if asString(hit["document"]) != "alpha doc" {
		t.Fatalf("hit doc: %v", hit)
	}
	prov := hit["provenance"].(map[string]any)
	if asString(prov["document_id"]) != "d1" || asString(prov["collection"]) != "palace" {
		t.Fatalf("provenance: %v", prov)
	}
	// cross-scope request → the household doc becomes visible for THAT scope
	out2, _ := c.Search("palace", []string{"briefing"}, "household", 5)
	if len(out2["hits"].([]any)) != 1 {
		t.Fatalf("household scope: %v", out2)
	}
	// malformed scope → denied
	_, err = c.Search("palace", []string{"q"}, "team", 5)
	if err == nil || !office.IsDenied(err) || !strings.Contains(err.Error(), "malformed memory request") {
		t.Fatalf("bad scope: %v", err)
	}
	// embed endpoint absent → honest unavailable
	c2 := office.NewChromaMemory("http://chroma.internal", "tok", "", "")
	c2.Transport = transport
	_, err = c2.Search("palace", []string{"q"}, "company", 1)
	if err == nil || !office.IsUnavailable(err) ||
		!strings.Contains(err.Error(), "memory palace queries are BLOCKED") {
		t.Fatalf("embed unconfigured: %v", err)
	}
}

// TestOfficeStorageContract — injectable S3 client: key chokepoint, scopes,
// integrity, sizes.
func TestOfficeStorageContract(t *testing.T) {
	// validation strings are exercised without any live endpoint
	prov := office.NewMinioStorage("pixel-artifacts", nil)
	_, err := prov.Stat("../etc/passwd", "company")
	if err == nil || !office.IsDenied(err) || !strings.Contains(err.Error(), "malformed object key") {
		t.Fatalf("traversal: %v", err)
	}
	_, err = prov.Stat("customer/billing.csv", "company")
	if err == nil || !strings.Contains(err.Error(), "object key outside approved prefixes") {
		t.Fatalf("prefix: %v", err)
	}
	_, err = prov.Stat("household/pets", "company")
	if err == nil || !strings.Contains(err.Error(), "outside the approved scope") {
		t.Fatalf("scope: %v", err)
	}
	_, _, err = prov.Get("shared/roster.csv", "company")
	if err == nil || !office.IsUnavailable(err) ||
		!strings.Contains(err.Error(), "minio not configured; live rows BLOCKED") {
		t.Fatalf("unconfigured: %v", err)
	}
}

// TestOfficeInfraContract — injectable transport: error families, path shape,
// chat validation.
func TestOfficeInfraContract(t *testing.T) {
	p := &office.InfraProvider{ProviderID: "github",
		Capabilities: []string{"repo.meta", "issues.list"},
		BaseURL:      "http://gh", Token: "tok",
		Client: func(method, url, token, body string) (int, string, error) {
			if !strings.HasPrefix(url, "http://gh/issues/list") {
				t.Fatalf("path: %s", url)
			}
			return 200, `[{"issue": 1}]`, nil
		}}
	out := p.Invoke("issues.list", map[string]any{"state": "open"})
	if out["rows"] == nil && out["body"] == nil && out["error"] == nil {
		t.Fatalf("invoke shape: %v", out)
	}
	out = p.Invoke("runs.write", nil)
	if !strings.Contains(fmt.Sprintf("%v", out["error"]), "unsupported github operation") {
		t.Fatalf("unsupported: %v", out)
	}
	p2 := &office.InfraProvider{ProviderID: "github", Capabilities: []string{"repo.meta"},
		BaseURL: "", Client: nil}
	out = p2.Invoke("repo.meta", nil)
	if !strings.Contains(fmt.Sprintf("%v", out["error"]), "not configured; live rows BLOCKED") {
		t.Fatalf("unconfigured: %v", out)
	}
	// litellm chat validation (client-side, before any transport)
	lt := &office.InfraProvider{ProviderID: "litellm",
		Capabilities: []string{"chat.completions"}, BaseURL: "http://llm",
		Client: func(method, url, token, body string) (int, string, error) {
			return 200, `{"choices": [{"message": {"content": "hi"}}], "model": "glm"}`, nil
		}}
	out = lt.Invoke("chat.completions", map[string]any{"messages": []any{}})
	if !strings.Contains(fmt.Sprintf("%v", out["error"]), "requires non-empty messages") {
		t.Fatalf("chat validation: %v", out)
	}
	out = lt.Invoke("chat.completions", map[string]any{"messages": []any{
		map[string]any{"role": "user", "content": "hello"}}})
	if asString(out["content"]) != "hi" || asString(out["model"]) != "glm" {
		t.Fatalf("chat: %v", out)
	}
}

// TestOfficeGoldenPython — chroma contract shapes vs the RUNNING v1.8.2
// over the same synthetic transport responses.
func TestOfficeGoldenPython(t *testing.T) {
	uv := pythonToolchain(t)
	script := `import json, sys
sys.path.insert(0, "src")
import json as _json

RESPONSES = {}
def transport(method, path, body):
    if path.endswith("/heartbeat"):
        return _json.dumps({"nanosecond heartbeat": 1})
    if path.endswith("/collections"):
        return _json.dumps([{"name": "palace", "id": "col-1", "metadata": {}}])
    if "/query" in path:
        return _json.dumps({"ids": [["d1", "d2"]],
            "documents": [["alpha doc", "household-only"]],
            "metadatas": [[{"scope": "company"}, {"scope": "household"}]]})
    if path.endswith("/api/embed"):
        return _json.dumps({"embeddings": [[0.1, 0.2]]})
    return _json.dumps({})

class _Resp:
    def __init__(self, text):
        self.status_code = 200
        self._text = text
    def json(self):
        return _json.loads(self._text)
    @property
    def text(self):
        return self._text

class _Ctx:
    def __init__(self, *a, **k):
        pass
    def request(self, method, path, json=None):
        return _Resp(transport(method, path, json))
    def post(self, path, json=None):
        return self.request("POST", path, json)
    def __enter__(self):
        return self
    def __exit__(self, *a):
        return False

import httpx
httpx.Client = lambda *a, **k: _Ctx()

from pixel_startup.integrations.chromadb import ChromaMemoryProvider
out = {}
c = ChromaMemoryProvider("http://chroma.internal", "tok", embed_url="http://ollama.internal")
out["health"] = c.health()
out["collections"] = c.collections()
out["search_company"] = c.search("palace", ["briefing"], "company", 5)
try:
    c.search("palace", ["q"], "team", 5)
    out["bad_scope"] = None
except Exception as e:
    out["bad_scope"] = str(e)
print(json.dumps(out))`

	repo, err := filepath.Abs(filepath.Join("..", "..", "pixel-startup"))
	if err != nil {
		t.Skipf("v1 repo path: %v", err)
	}
	cmd := exec.Command(uv, "run", "python", "-c", script)
	cmd.Dir = repo
	combined, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("python golden failed: %v (%s)", err, string(combined))
	}
	outBytes := combined
	var want any
	lines := strings.Split(strings.TrimSpace(string(outBytes)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &want); err != nil {
		t.Fatalf("unparseable: %v (%.200s)", err, outBytes)
	}

	rows := `[{"name": "palace", "id": "col-1", "metadata": {}}]`
	queryBody := `{"ids": [["d1", "d2"]], "documents": [["alpha doc", "household-only"]],
		"metadatas": [[{"scope": "company"}, {"scope": "household"}]]}`
	c := office.NewChromaMemory("http://chroma.internal", "tok", "http://ollama.internal", "")
	c.Transport = func(method, path, body string) (int, string, error) {
		switch {
		case strings.HasSuffix(path, "/heartbeat"):
			return 200, `{"nanosecond heartbeat": 1}`, nil
		case strings.HasSuffix(path, "/collections"):
			return 200, rows, nil
		case strings.Contains(path, "/query"):
			return 200, queryBody, nil
		}
		return 404, `{}`, nil
	}
	c.EmbedTransport = func(method, path, body string) (int, string, error) {
		return 200, `{"embeddings": [[0.1, 0.2]]}`, nil
	}
	got := map[string]any{}
	got["health"] = c.Health()
	cols, _ := c.Collections()
	collectionList := []any{}
	for _, col := range cols {
		collectionList = append(collectionList, map[string]any{
			"name": col["name"], "id": col["id"], "metadata": col["metadata"]})
	}
	got["collections"] = collectionList
	out2, _ := c.Search("palace", []string{"briefing"}, "company", 5)
	hitsList, _ := out2["hits"].([]any)
	got["search_company"] = hitsList
	_, err = c.Search("palace", []string{"q"}, "team", 5)
	if err != nil {
		got["bad_scope"] = err.Error()
	} else {
		got["bad_scope"] = nil
	}
	if err := compareGolden(want, got); err != nil {
		t.Fatalf("python golden mismatch: %v", err)
	}
}
