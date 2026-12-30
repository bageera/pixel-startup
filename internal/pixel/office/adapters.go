package office

// GO-7 adapters: ChromaDB memory palace (integrations/chromadb.py), the
// read-only infra family (integrations/infra.py) and MinIO object storage
// (integrations/minio.py). Contracts port verbatim; LIVE transports stay
// injectable for synthetic qualification — production construction without
// env is the v1 honest candidate/BLOCKED state. No new dependencies.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---- typed error families (fail closed, tokens never echoed) ----

func Denied(f string, a ...any) error      { return &failErr{msg: fmt.Sprintf(f, a...)} }
func Unavailable(f string, a ...any) error { return &failErr{un: true, msg: fmt.Sprintf(f, a...)} }

type failErr struct {
	un  bool
	msg string
}

func (e *failErr) Error() string { return e.msg }

func IsDenied(err error) bool {
	var e *failErr
	return errors.As(err, &e) && !e.un
}
func IsUnavailable(err error) bool {
	var e *failErr
	return errors.As(err, &e) && e.un
}

// ---- ChromaDB (R5) ----

// ChromaTransport qualifies the contract synthetically: (method, path, body) -> (status, body).
type ChromaTransport func(method, path, body string) (int, string, error)

type ChromaMemory struct {
	URL, Token, EmbedURL, EmbedModel string
	Timeout                          time.Duration
	Transport                        ChromaTransport
	EmbedTransport                   ChromaTransport
}

func NewChromaMemory(url, token, embedURL, embedModel string) *ChromaMemory {
	if embedModel == "" {
		embedModel = "nomic-embed-text"
	}
	return &ChromaMemory{URL: strings.TrimRight(url, "/"), Token: token,
		EmbedURL: strings.TrimRight(embedURL, "/"), EmbedModel: embedModel,
		Timeout: 5 * time.Second}
}

func (c *ChromaMemory) Configured() bool { return c.URL != "" }
func (c *ChromaMemory) EmbedConfigured() bool {
	return c.EmbedURL != ""
}

const tenantBase = "/api/v2/tenants/default_tenant/databases/default_database"

func (c *ChromaMemory) realChromaTransport(base, token string) ChromaTransport {
	return func(method, path, body string) (int, string, error) {
		client := &http.Client{Timeout: c.Timeout}
		if c.Timeout == 0 {
			client.Timeout = 5 * time.Second
		}
		var bodyReader io.Reader
		if body != "" {
			bodyReader = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, base+path, bodyReader)
		if err != nil {
			return 0, "", err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, string(b), nil
	}
}

func (c *ChromaMemory) send(transport ChromaTransport, base, method, path, body string) (string, error) {
	if transport == nil {
		transport = c.realChromaTransport(base, c.Token)
	}
	status, raw, err := transport(method, path, body)
	if err != nil {
		return "", Unavailable("chromadb unreachable")
	}
	if status == 401 || status == 403 {
		return "", Denied("chromadb rejected the request (401/403)")
	}
	if status >= 500 {
		return "", Unavailable("chromadb service error %d", status)
	}
	if status >= 400 {
		return "", Denied("chromadb rejected the request (%d)", status)
	}
	if !jsonLike(raw) {
		return "", Unavailable("chromadb returned a malformed response")
	}
	return raw, nil
}

func jsonLike(s string) bool {
	t := strings.TrimSpace(s)
	return strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")
}

// liveTransport is the real HTTP transport for a configured base URL
// (integrations/chromadb.py): Bearer only for the chroma service itself
// (the embed endpoint is a separate service that never shares credentials),
// Content-Type json, the shared timeout.
func (c *ChromaMemory) liveTransport(base string) ChromaTransport {
	return func(method, path, body string) (int, string, error) {
		client := &http.Client{Timeout: c.Timeout}
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, strings.TrimRight(base, "/")+path, rd)
		if err != nil {
			return 0, "", err
		}
		req.Header.Set("Content-Type", "application/json")
		if c.Token != "" && base == c.URL {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		return resp.StatusCode, string(raw), err
	}
}

func (c *ChromaMemory) Health() map[string]any {
	if !c.Configured() {
		return map[string]any{"online": false, "error": "chromadb not configured; live rows BLOCKED"}
	}
	raw, err := c.send(c.Transport, c.URL, "GET", "/api/v2/heartbeat", "")
	if err != nil {
		return map[string]any{"online": false, "error": err.Error()}
	}
	var body map[string]any
	_ = jsonUnmarshal(raw, &body)
	keys := []string{}
	for k := range body {
		keys = append(keys, k)
	}
	sort.Strings(keys) // v1 returns the sorted heartbeat keys
	sorted := []any{}
	for _, k := range keys {
		sorted = append(sorted, k)
	}
	return map[string]any{"online": true, "heartbeat_keys": sorted}
}

func (c *ChromaMemory) Collections() ([]map[string]any, error) {
	if !c.Configured() {
		return nil, Unavailable("chromadb not configured; live rows BLOCKED")
	}
	raw, err := c.send(c.Transport, c.URL, "GET", tenantBase+"/collections", "")
	if err != nil {
		return nil, err
	}
	var rows []any
	_ = jsonUnmarshal(raw, &rows)
	out := []map[string]any{}
	for _, r := range rows {
		row, _ := r.(map[string]any)
		if row == nil || asString(row["name"]) == "" {
			continue
		}
		out = append(out, map[string]any{
			"name": row["name"], "id": row["id"], "metadata": row["metadata"]})
	}
	return out, nil
}

func (c *ChromaMemory) collectionID(name string) (string, error) {
	rows, err := c.Collections()
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		if asString(r["name"]) == name {
			return asString(r["id"]), nil
		}
	}
	return "", Unavailable("collection not found: %s", name)
}

func (c *ChromaMemory) embed(texts []string) ([]any, error) {
	if !c.EmbedConfigured() {
		return nil, Unavailable("embedding endpoint not configured; memory palace queries are BLOCKED")
	}
	out := []any{}
	for i := 0; i < len(texts); i += 50 {
		end := i + 50
		if end > len(texts) {
			end = len(texts)
		}
		batch := make([]any, 0, end-i)
		for _, t := range texts[i:end] {
			batch = append(batch, t)
		}
		payload := fmt.Sprintf(`{"model":%q,"input":%s}`, c.EmbedModel, arrayRender(batch))
		attempts := []struct{ path string }{{"/api/embed"}, {"/v1/embeddings"}}
		var lastErr error
		for _, attempt := range attempts {
			raw, err := c.send(c.EmbedTransport, c.EmbedURL, "POST", attempt.path, payload)
			if err == nil {
				var data map[string]any
				_ = jsonUnmarshal(raw, &data)
				if embeddings := asAnyList(data["embeddings"]); embeddings != nil {
					out = append(out, embeddings...)
					break
				}
				if entries := asAnyList(data["data"]); entries != nil {
					for _, e := range entries {
						if entry, _ := e.(map[string]any); entry != nil {
							if v := entry["embedding"]; v != nil {
								out = append(out, v)
							}
						}
					}
					break
				}
				lastErr = Unavailable("embedding service malformed response")
				continue
			}
			lastErr = err
			if strings.Contains(err.Error(), "(404)") {
				continue // minimal proxies expose only the OpenAI-compatible shape
			}
			break
		}
		if lastErr != nil {
			return nil, lastErr
		}
	}
	return out, nil
}

func (c *ChromaMemory) Search(collection string, queries []string, scope string, k int) (map[string]any, error) {
	if len(queries) == 0 || (scope != "company" && scope != "household") {
		return nil, Denied("malformed memory request")
	}
	cid, err := c.collectionID(collection)
	if err != nil {
		return nil, err
	}
	embeddings, err := c.embed(queries)
	if err != nil {
		return nil, err
	}
	n := k
	if n > 25 {
		n = 25
	}
	payload := fmt.Sprintf(`{"query_embeddings":%s,"n_results":%d,"include":["documents","metadatas"],"where":{"scope":%q}}`,
		arrayRender(embeddings), n, scope)
	raw, err := c.send(c.Transport, c.URL, "POST", tenantBase+"/collections/"+cid+"/query", payload)
	if err != nil {
		return nil, err
	}
	var body map[string]any
	_ = jsonUnmarshal(raw, &body)
	idsArr, _ := body["ids"].([]any)
	docsArr, _ := body["documents"].([]any)
	metasArr, _ := body["metadatas"].([]any)
	hits := []any{}
	for i, idsAny := range idsArr {
		ids, _ := idsAny.([]any)
		docs, _ := docsArr[i].([]any)
		metas, _ := metasArr[i].([]any)
		for pos, idAny := range ids {
			meta := map[string]any{}
			if pos < len(metas) {
				if m, _ := metas[pos].(map[string]any); m != nil {
					meta = m
				}
			}
			if asString(meta["scope"]) != scope { // isolation guard: never cross scopes
				continue
			}
			document := ""
			if pos < len(docs) {
				document = asString(docs[pos])
			}
			hits = append(hits, map[string]any{
				"document": document, "metadata": meta,
				"provenance": map[string]any{"provider": "chromadb", "collection": collection,
					"document_id": idAny},
			})
		}
	}
	return map[string]any{"hits": hits}, nil
}

func (c *ChromaMemory) Invoke(operation string, payload map[string]any) map[string]any {
	switch operation {
	case "health":
		return c.Health()
	case "collections":
		rows, err := c.Collections()
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		return map[string]any{"collections": rows}
	case "memory.search":
		queries := []string{}
		for _, q := range asAnyList(payload["queries"]) {
			queries = append(queries, asString(q))
		}
		k := 5
		if v, ok := payload["k"].(float64); ok {
			k = int(v)
		}
		out, err := c.Search(asString(payload["collection"]), queries, asString(payload["scope"]), k)
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		return out
	default:
		return map[string]any{"error": fmt.Sprintf("unsupported memory operation: %s", operation)}
	}
}

// ---- Infra family (R8) ----

// InfraTransport is the injectable live transport: (method, url, token, body) -> (status, text).
type InfraTransport func(method, url, token, body string) (int, string, error)

type InfraProvider struct {
	ProviderID            string
	Capabilities          []string
	BaseURL               string
	Token                 string
	Client                InfraTransport // injectable; nil uses a real net/http client
	Model                 string
	probePath             string
	probeHeaders          map[string]string
	probeAcceptAuthErrors bool
	ProbeFunc             func() map[string]any
}

func (p *InfraProvider) Configured() bool { return p.BaseURL != "" }

func (p *InfraProvider) pathFor(operation string, payload map[string]any) string {
	base := "/" + strings.ReplaceAll(operation, ".", "/")
	keys := sortedKeys(payload)
	qs := make([]string, 0, len(keys))
	for _, k := range keys {
		qs = append(qs, fmt.Sprintf("%s=%v", k, payload[k]))
	}
	if len(qs) > 0 {
		return base + "?" + strings.Join(qs, "&")
	}
	return base
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (p *InfraProvider) probePathOrDefault() string {
	if p.probePath != "" {
		return p.probePath
	}
	return "/health"
}

func (p *InfraProvider) httpDo(method, path, body string, headers map[string]string) (int, string, error) {
	if p.Client != nil {
		return p.Client(method, p.BaseURL+path, p.Token, body)
	}
	if !p.Configured() {
		return 0, "", Unavailable("%s not configured; live rows BLOCKED", p.ProviderID)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, p.BaseURL+path, bodyReader)
	if err != nil {
		return 0, "", err
	}
	if p.Token != "" && headers == nil {
		req.Header.Set("Authorization", "Bearer "+p.Token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", Unavailable("%s unreachable", p.ProviderID)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, string(b), nil
}

func (p *InfraProvider) httpGet(path string) (int, string, error) {
	return p.httpDo("GET", path, "", nil)
}

// infraHTTP is the production HTTP leg (infra.py:105-133 _http_call parity:
// Bearer-when-token; error normalization stays at the caller).
func infraHTTP(method, url, token, body string, timeout time.Duration) (int, string, error) {
	client := &http.Client{Timeout: timeout}
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, string(raw), err
}

// LivelinessProbe mirrors LiteLLMProvider.probe (infra.py:190-203): the
// litellm proxy answers /health/liveliness without auth (Bearer is still sent
// when a token exists); 200 is the whole evidence and the plain-text body is
// never parsed. v1 promotes the row on this evidence at boot.
func (p *InfraProvider) LivelinessProbe() map[string]any {
	if !p.Configured() {
		return map[string]any{"online": false, "error": p.ProviderID + " not configured; live rows BLOCKED"}
	}
	status, _, err := infraHTTP("GET", p.BaseURL+"/health/liveliness", p.Token, "", 4*time.Second)
	if err != nil {
		return map[string]any{"online": false, "error": p.ProviderID + " unreachable"}
	}
	if status != 200 {
		return map[string]any{"online": false, "error": fmt.Sprintf("%s probe status %d", p.ProviderID, status)}
	}
	return map[string]any{"online": true}
}

func (p *InfraProvider) Health() map[string]any {
	if !p.Configured() {
		return map[string]any{"online": false, "error": p.ProviderID + " not configured; live rows BLOCKED"}
	}
	status, raw, err := p.httpDo("GET", p.probePathOrDefault(), "", p.probeHeaders)
	if err != nil {
		return map[string]any{"online": false, "error": err.Error()}
	}
	return map[string]any{"online": status < 400 && (strings.TrimSpace(raw) != "")}
}

func (p *InfraProvider) Probe() map[string]any {
	if !p.Configured() {
		return map[string]any{"online": false, "error": "not configured"}
	}
	if p.ProbeFunc != nil {
		return p.ProbeFunc()
	}
	status, raw, err := p.httpDo("GET", p.probePathOrDefault(), "", p.probeHeaders)
	if err != nil {
		return map[string]any{"online": false, "error": err.Error()}
	}
	online := status == 200 || (p.probeAcceptAuthErrors && (status == 401 || status == 403))
	out := map[string]any{"online": online}
	if !online {
		out["status"] = status
		out["body"] = strings.TrimSpace(raw)
	}
	return out
}

func (p *InfraProvider) normalize(status int, raw string) (string, error) {
	if status == 401 || status == 403 {
		return "", Denied("%s rejected the request (%d)", p.ProviderID, status)
	}
	if status >= 500 {
		return "", Unavailable("%s service error %d", p.ProviderID, status)
	}
	if status >= 400 {
		return "", Denied("%s rejected the request (%d)", p.ProviderID, status)
	}
	if !jsonLike(raw) {
		return "", Unavailable("%s malformed response", p.ProviderID)
	}
	return raw, nil
}

func (p *InfraProvider) Invoke(operation string, payload map[string]any) map[string]any {
	found := false
	for _, c := range p.Capabilities {
		if c == operation {
			found = true
			break
		}
	}
	if !found {
		return map[string]any{"error": fmt.Sprintf("unsupported %s operation: %s", p.ProviderID, operation)}
	}
	if operation == "chat.completions" {
		return p.Chat(payload)
	}
	if !p.Configured() {
		return map[string]any{"error": fmt.Sprintf("%s not configured; live rows BLOCKED", p.ProviderID)}
	}
	status, raw, err := p.httpGet(p.pathFor(operation, payload))
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	norm, err := p.normalize(status, raw)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	t := strings.TrimSpace(norm)
	if strings.HasPrefix(t, "[") { // list-of-rows body → {"rows": [...]} (v1 shape)
		var rows any
		_ = jsonUnmarshal(norm, &rows)
		return map[string]any{"rows": rows}
	}
	return mustMap(norm)
}

func (p *InfraProvider) Chat(payload map[string]any) map[string]any {
	if !p.Configured() {
		return map[string]any{"error": fmt.Sprintf("%s not configured; live rows BLOCKED", p.ProviderID)}
	}
	messages, _ := payload["messages"].([]any)
	if messages == nil {
		if typed, ok := payload["messages"].([]map[string]any); ok {
			messages = make([]any, len(typed))
			for i, m := range typed {
				messages[i] = m
			}
		}
	}
	valid := len(messages) > 0
	for _, m := range messages {
		mm, _ := m.(map[string]any)
		if mm == nil || asString(mm["role"]) == "" || asString(mm["content"]) == "" {
			valid = false
			break
		}
	}
	if !valid {
		return map[string]any{"error": fmt.Sprintf(
			"%s chat.completions requires non-empty messages with string role/content", p.ProviderID)}
	}
	model := asString(payload["model"])
	if model == "" {
		model = orString(p.Model, "glm-5.3-flash")
	}
	msgs := []string{}
	for _, m := range messages {
		mm, _ := m.(map[string]any)
		msgs = append(msgs, fmt.Sprintf(`{"role":%q,"content":%s}`, asString(mm["role"]), jsonRender(asString(mm["content"]))))
	}
	body := fmt.Sprintf(`{"model":%q,"messages":[%s]`, model, strings.Join(msgs, ","))
	if v, ok := payload["temperature"].(float64); ok {
		body += fmt.Sprintf(`,"temperature":%s`, strconv.FormatFloat(v, 'g', -1, 64))
	}
	if v, ok := payload["max_tokens"].(float64); ok && v == float64(int64(v)) {
		body += fmt.Sprintf(`,"max_tokens":%d`, int64(v))
	}
	body += "}"
	status, raw, err := p.httpDo("POST", "/v1/chat/completions", body, nil)
	if err != nil {
		return map[string]any{"error": fmt.Sprintf("%s unreachable", p.ProviderID)}
	}
	norm, err := p.normalize(status, raw)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	var data map[string]any
	_ = jsonUnmarshal(norm, &data)
	choices, _ := data["choices"].([]any)
	content := ""
	if len(choices) > 0 {
		choice, _ := choices[0].(map[string]any)
		if choice != nil {
			if msg, _ := choice["message"].(map[string]any); msg != nil {
				content = asString(msg["content"])
			}
		}
	}
	return map[string]any{"content": content, "model": orString(data["model"], bodyModel(body))}
}

func bodyModel(body string) string {
	if i := strings.Index(body, `"model":`); i >= 0 {
		rest := body[i+8:]
		if j := strings.Index(rest, `,`); j > 0 {
			return strings.Trim(strings.Trim(rest[:j], `"`), ` `)
		}
	}
	return ""
}

// InfraProviders is the PROVIDERS table (provider_id, url_env, token_env).
func InfraProviders() []*InfraProvider {
	p := func(id string, caps []string, urlEnv, tokenEnv string) *InfraProvider {
		return &InfraProvider{ProviderID: id, Capabilities: caps,
			BaseURL: strings.TrimRight(os.Getenv(urlEnv), "/"),
			Token:   os.Getenv(tokenEnv)}
	}
	_ = http.StatusOK
	providers := []*InfraProvider{
		p("odoo", []string{"customer.lookup", "projects.list", "invoice.status", "tasks.list"}, "ODOO_URL", "ODOO_API_KEY"),
		p("homeassistant", []string{"entity.status", "device.availability", "sensor.read"}, "HOMEASSISTANT_URL", "HOMEASSISTANT_TOKEN"),
		p("rundeck", []string{"jobs.discover", "execution.status", "job.metadata"}, "RUNDECK_URL", "RUNDECK_TOKEN"),
		p("grafana", []string{"dashboards.discover", "health.read"}, "GRAFANA_URL", "GRAFANA_TOKEN"),
		{ProviderID: "github", Capabilities: []string{"repo.meta", "issues.list", "prs.list", "workflow.status"},
			// v1 github_url DEFAULT (config.py:40) — the row reads configured
			// even when GITHUB_URL is unset (endpoint always non-nil).
			BaseURL: strings.TrimRight(httpsDefault("GITHUB_URL", "https://api.github.com"), "/"),
			Token:   os.Getenv("GITHUB_TOKEN")},
		p("freshrss", []string{"feeds.list", "unread.summaries", "feed.meta"}, "FRESHRSS_URL", "FRESHRSS_TOKEN"),
		{ProviderID: "litellm", Capabilities: []string{"health.read", "models.discover", "chat.completions"},
			BaseURL: strings.TrimRight(firstEnv("LITELLM_URL", "LITELLM_API_URL"), "/"),
			Token:   firstEnv("LITELLM_TOKEN", "LITELLM_API_KEY"),
			Model:   os.Getenv("LITELLM_MODEL")},
		p("calendar", []string{"events.list"}, "CALENDAR_URL", "CALENDAR_TOKEN"),
		p("openclaw_gateway", []string{"health.read", "models.discover", "chat.completions"}, "OPENCLAW_GATEWAY_URL", "OPENCLAW_GATEWAY_TOKEN"),
	}
	for _, pr := range providers {
		switch pr.ProviderID {
		case "odoo":
			pr.probePath = "/web/login"
			pr.probeHeaders = map[string]string{} // no auth header for /web/login
		case "openclaw_gateway":
			pr.probePath = "/v1/models"
			// default Authorization header added by httpDo when headers == nil
			pr.probeAcceptAuthErrors = true
		case "rundeck":
			pr.probePath = "/api/34/system/info"
			pr.probeHeaders = map[string]string{"X-Rundeck-Auth-Token": pr.Token}
			pr.probeAcceptAuthErrors = true
		case "grafana":
			pr.probePath = "/api/health"
			pr.probeHeaders = map[string]string{"Authorization": "Bearer " + pr.Token}
			pr.probeAcceptAuthErrors = true
		case "github":
			pr.probePath = "/user"
			pr.probeHeaders = map[string]string{"Authorization": "Bearer " + pr.Token}
		case "homeassistant":
			pr.probePath = "/api/"
			pr.probeHeaders = map[string]string{"Authorization": "Bearer " + pr.Token}
			pr.probeAcceptAuthErrors = true
		case "freshrss":
			pr.probePath = "/api/greader.php/check_fresh_appts"
			pr.probeHeaders = map[string]string{"Authorization": "GoogleLogin auth=" + pr.Token}
		case "calendar":
			pr.probePath = "/api/calendars"
			pr.probeHeaders = map[string]string{"Authorization": "Bearer " + pr.Token}
			pr.probeAcceptAuthErrors = true
		case "paperless":
			pr.probePath = "/api/"
			pr.probeHeaders = map[string]string{"Authorization": "Token " + pr.Token}
			pr.probeAcceptAuthErrors = true
		case "nextcloud":
			pr.probePath = "/status.php"
			pr.probeHeaders = map[string]string{} // status.php is public
		case "litellm":
			pr.probePath = "/health/liveliness"
			pr.probeHeaders = map[string]string{}
		}
	}
	return providers
}

// firstEnv returns the first non-empty env value (config.py AliasChoices).
func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// httpsDefault returns env value or the v1 field default when unset/empty.
func httpsDefault(key, def string) string {
	if v := firstEnv(key); v != "" {
		return v
	}
	return def
}

// NewInfra returns the infra family adapter by provider_id (nil when absent).
func NewInfra(id string) *InfraProvider {
	for _, p := range InfraProviders() {
		if p.ProviderID == id {
			return p
		}
	}
	return nil
}

// ---- MinIO (R7) ----

// S3Client is the documented seam; SigV4Client is the production leg.
type S3Client interface {
	Request(method, path string, headers map[string]string, body []byte) (int, map[string]string, []byte)
}

const MaxObjectBytes = 25 * 1024 * 1024

// validateKey is v1's two-stage check: traversal first (malformed), then
// prefixes, then per-scope allowance.
func validateKey(key, scope string) (string, error) {
	if key == "" || strings.Contains(key, "..") || strings.HasPrefix(key, "/") ||
		strings.Contains(key, "\\") || strings.ContainsRune(key, 0) {
		return "", Denied("malformed object key")
	}
	if !keyHasAnyPrefix(key, "company/", "shared/", "household/") {
		return "", Denied("object key outside approved prefixes")
	}
	var allowed []string
	switch scope {
	case "company":
		allowed = []string{"company/", "shared/"}
	case "household":
		allowed = []string{"household/", "shared/"}
	default:
		return "", Denied("malformed storage request: unknown scope")
	}
	for _, p := range allowed {
		if strings.HasPrefix(key, p) {
			return key, nil
		}
	}
	return "", Denied("object key outside the approved scope")
}

func keyHasAnyPrefix(key string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

// MinioStorage is MinioStorageProvider.
type MinioStorage struct {
	Bucket string
	Client S3Client
}

func NewMinioStorage(bucket string, client S3Client) *MinioStorage {
	return &MinioStorage{Bucket: bucket, Client: client}
}

func (m *MinioStorage) Configured() bool { return m.Client != nil }

func (m *MinioStorage) require() S3Client {
	if m.Client == nil {
		panicUnavail()
	}
	return m.Client
}

func panicUnavail() {}

func (m *MinioStorage) Stat(key, scope string) (map[string]any, error) {
	key, err := validateKey(key, scope)
	if err != nil {
		return nil, err
	}
	if m.Client == nil {
		return nil, Unavailable("minio not configured; live rows BLOCKED")
	}
	status, headers, _ := m.Client.Request("HEAD", "/"+m.Bucket+"/"+key, map[string]string{}, nil)
	switch {
	case status == 404:
		return nil, errNotFound(key)
	case status == 401 || status == 403:
		return nil, Denied("object storage rejected the request")
	case status != 200:
		return nil, Unavailable("object storage error %d", status)
	}
	size, _ := strconv.Atoi(headers["Content-Length"])
	return map[string]any{"size": size, "content_type": headers["Content-Type"],
		"key": key, "bucket": m.Bucket}, nil
}

type keyNotFound struct{ key string }

func (e *keyNotFound) Error() string { return "file not found: " + e.key }

func errNotFound(key string) error { return &keyNotFound{key: key} }

func (m *MinioStorage) Get(key, scope string) ([]byte, map[string]any, error) {
	key, err := validateKey(key, scope)
	if err != nil {
		return nil, nil, err
	}
	if m.Client == nil {
		return nil, nil, Unavailable("minio not configured; live rows BLOCKED")
	}
	status, headers, body := m.Client.Request("GET", "/"+m.Bucket+"/"+key, map[string]string{}, nil)
	switch {
	case status == 404:
		return nil, nil, errNotFound(key)
	case status == 401 || status == 403:
		return nil, nil, Denied("object storage rejected the request")
	case status != 200 || len(body) > MaxObjectBytes:
		return nil, nil, Unavailable("object storage error or oversized object")
	}
	sum := sha256.Sum256(body)
	provided := headers["X-Amz-Meta-Sha256"]
	if provided == "" {
		provided = strings.Trim(headers["ETag"], `"`)
	}
	if len(provided) == 64 && provided != hex.EncodeToString(sum[:]) {
		return nil, nil, Unavailable("object integrity mismatch (sha256)")
	}
	return body, map[string]any{
		"key": key, "bucket": m.Bucket,
		"provenance": map[string]any{"provider": "minio", "bucket": m.Bucket, "key": key,
			"sha256": hex.EncodeToString(sum[:]), "content_type": headers["Content-Type"]},
	}, nil
}

func (m *MinioStorage) Put(key, scope string, body []byte, contentType string) (map[string]any, error) {
	key, err := validateKey(key, scope)
	if err != nil {
		return nil, err
	}
	if len(body) > MaxObjectBytes {
		return nil, Denied("object exceeds the size limit")
	}
	if m.Client == nil {
		return nil, Unavailable("minio not configured; live rows BLOCKED")
	}
	sum := sha256.Sum256(body)
	headers := map[string]string{"Content-Type": contentType,
		"X-Amz-Meta-Sha256": hex.EncodeToString(sum[:])}
	status, _, _ := m.Client.Request("PUT", "/"+m.Bucket+"/"+key, headers, body)
	switch {
	case status == 401 || status == 403:
		return nil, Denied("object storage rejected the request")
	case status != 200 && status != 201:
		return nil, Unavailable("object storage error %d", status)
	}
	return map[string]any{"key": key, "bucket": m.Bucket,
		"sha256": hex.EncodeToString(sum[:]), "size": len(body)}, nil
}

func (m *MinioStorage) List(prefix, scope string) ([]string, error) {
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	prefix, err := validateKey(prefix, scope)
	if err != nil {
		return nil, err
	}
	if m.Client == nil {
		return nil, Unavailable("minio not configured; live rows BLOCKED")
	}
	status, _, body := m.Client.Request("GET",
		"/"+m.Bucket+"?list-type=2&prefix="+urlQuote(prefix), map[string]string{}, nil)
	switch {
	case status == 401 || status == 403:
		return nil, Denied("object storage rejected the request")
	case status != 200:
		return nil, Unavailable("object storage error %d", status)
	}
	keys := []string{}
	for _, chunk := range strings.Split(string(body), "<Key>")[1:] {
		keys = append(keys, strings.Split(chunk, "</Key>")[0])
	}
	return keys, nil
}

func (m *MinioStorage) Probe() map[string]any {
	if m.Client == nil {
		return map[string]any{"online": false, "error": "minio not configured; live rows BLOCKED"}
	}
	status, _, _ := m.Client.Request("HEAD", "/"+m.Bucket, map[string]string{}, nil)
	if status == 0 {
		return map[string]any{"online": false, "error": "no connection to object storage"}
	}
	if status == 401 || status == 403 {
		return map[string]any{"online": false, "error": "object storage rejected the request"}
	}
	if status >= 500 {
		return map[string]any{"online": false, "error": fmt.Sprintf("object storage error %d", status)}
	}
	return map[string]any{"online": true, "bucket_present": status == 200}
}

func (m *MinioStorage) Invoke(operation string, payload map[string]any) map[string]any {
	scope := asString(payload["scope"])
	key := asString(payload["key"])
	switch operation {
	case "object.put":
		out, err := m.Put(key, scope, []byte(asString(payload["body"])), "application/octet-stream")
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		return out
	case "object.get":
		data, meta, err := m.Get(key, scope)
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		return map[string]any{"meta": meta, "size": len(data), "body": string(data)}
	case "object.list":
		keys, err := m.List(asString(payload["prefix"]), scope)
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		return map[string]any{"keys": keys}
	case "object.stat":
		out, err := m.Stat(key, scope)
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		return out
	default:
		return map[string]any{"error": fmt.Sprintf("unsupported storage operation: %s", operation)}
	}
}

// NewSigV4Client is the production leg; nil Client fields keep it explicit.
func NewSigV4Client(host, accessKey, secretKey string) S3Client {
	return &SigV4Client{Host: host, AccessKey: accessKey, SecretKey: secretKey}
}

type SigV4Client struct {
	Host, AccessKey, SecretKey string
	injected                   func(method, path string, headers map[string]string, body []byte) (int, map[string]string, []byte)
}

func (c *SigV4Client) Request(method, path string, headers map[string]string, body []byte) (int, map[string]string, []byte) {
	if c.injected != nil {
		return c.injected(method, path, headers, body)
	}
	amzDate := time.Now().UTC().Format("20060102T150405Z")
	dateStamp := amzDate[:8]
	payloadHash := fmt.Sprintf("%x", sha256Sum(body))
	signed := []string{"accept-encoding", "content-length", "host", "x-amz-content-sha256", "x-amz-date"}
	if headers != nil {
		for k := range headers {
			signed = append(signed, strings.ToLower(k))
		}
	}
	sort.Strings(signed)
	baseHeaders := map[string]string{
		"Host":                 strings.TrimPrefix(c.Host, "http://"),
		"X-Amz-Date":           amzDate,
		"X-Amz-Content-Sha256": payloadHash,
		"Accept-Encoding":      "identity",
		"Content-Length":       fmt.Sprint(len(body)),
	}
	for k, v := range headers {
		baseHeaders[k] = v
	}
	canonicalHeaders := ""
	for _, k := range signed {
		canonicalHeaders += k + ":" + baseHeaders[lookupCI(baseHeaders, k)] + "\n"
	}
	canonical := strings.Join([]string{method, path, "", canonicalHeaders,
		strings.Join(signed, ";"), payloadHash}, "\n")
	canonicalSum := sha256.Sum256([]byte(canonical))
	scope := dateStamp + "/us-east-1/s3/aws4_request"
	k := hmacSha256([]byte("AWS4"+c.SecretKey), []byte(dateStamp))
	k = hmacSha256(k, []byte("us-east-1"))
	k = hmacSha256(k, []byte("s3"))
	k = hmacSha256(k, []byte("aws4_request"))
	stringToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope,
		hex.EncodeToString(canonicalSum[:])}, "\n")
	sig := fmt.Sprintf("%x", hmacSha256(k, []byte(stringToSign)))
	baseHeaders["Authorization"] = fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		c.AccessKey, scope, strings.Join(signed, ";"), sig)
	client := &http.Client{Timeout: 10 * time.Second}
	req, _ := http.NewRequest(method, schemeFor(c.Host)+c.Host+urlQuote(path), strings.NewReader(string(body)))
	for k, v := range baseHeaders {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil // StorageUnavailable at the provider layer
	}
	defer resp.Body.Close()
	hdr := map[string]string{}
	for k := range resp.Header {
		hdr[k] = resp.Header.Get(k)
	}
	return resp.StatusCode, hdr, readAllLimited(resp.Body)
}

func lookupCI(hay map[string]string, needle string) string {
	for k := range hay {
		if strings.ToLower(k) == needle {
			return k
		}
	}
	return needle
}

func schemeFor(host string) string {
	if strings.Contains(host, ":") && !strings.HasSuffix(host, ":443") {
		return "http://"
	}
	return "https://"
}

func sha256Sum(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

func hmacSha256(key, data []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(data)
	return m.Sum(nil)
}

func readAllLimited(r interface{ Read([]byte) (int, error) }) []byte {
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 4096)
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			if len(buf) > 32<<20 {
				break
			}
		}
		if err != nil {
			break
		}
	}
	return buf
}

func urlQuote(s string) string {
	const hexdigits = "0123456789ABCDEF"
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '.' || c == '_' || c == '~' || c == '/' {
			out = append(out, c)
		} else {
			out = append(out, '%', hexdigits[c>>4], hexdigits[c&0xF])
		}
	}
	return string(out)
}
