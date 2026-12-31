package office

// Boot registry + provider_records sync (main.py:60-92, 259-448,
// store.py:414-442) + the health/services body (api/health.py:30-46).

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"app/internal/pixel/negotiation"
	"app/internal/pixel/orgstore"
)

func asString(v any) string { s, _ := v.(string); return s }

func orString(v any, def string) string {
	if s := asString(v); s != "" {
		return s
	}
	return def
}

func asAnyList(v any) []any {
	l, _ := v.([]any)
	return l
}

func jsonUnmarshal(s string, out any) error { return json.Unmarshal([]byte(s), out) }

func jsonRender(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// arrayRender renders a JSON array preserving element order (embedding vectors).
func arrayRender(vs []any) string {
	parts := make([]string, 0, len(vs))
	for _, v := range vs {
		parts = append(parts, jsonRender(v))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func mustMap(raw string) map[string]any {
	var out map[string]any
	_ = jsonUnmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

// ProviderCategory mirrors the v1 enum values (serialized in records).
const (
	CatOperationalPersistence = "operational_persistence"
	CatCommsInternal          = "comms_internal"
	CatAgentHarness           = "agent_harness"
	CatCommsExternal          = "comms_external"
	CatMemoryRetrieval        = "memory_retrieval"
	CatObjectStorage          = "object_storage"
	CatMonitoring             = "monitoring"
	CatAutomation             = "automation"
	CatActivityReporting      = "activity_reporting"
)

// Provider registration shape; states derive evidence-gated like v1.
type Provider struct {
	ID             string
	Category       string
	Implementation string
	Endpoint       *string
	Capabilities   []string
	Priority       int
	Configured     bool
	Probe          func() map[string]any
}

// State: "active" only for the deployed row; "qualified" on probe-online
// evidence; otherwise the honest "candidate".
func (p Provider) state() string {
	if p.Implementation == "go" || p.ID == "pixel_office_js" {
		return "active"
	}
	if p.Configured && p.Probe != nil {
		if probe := p.Probe(); probe != nil && probe["online"] == true {
			return "qualified"
		}
		return "candidate"
	}
	if p.Configured && p.ID == "pixel_office_go" {
		return "qualified" // the store itself: no network probe to fail
	}
	return "candidate"
}

// Registry is the boot-time provider list (v1 container.registry).
type Registry struct{ rows []Provider }

// BootRegistry assembles the full v1 row set.
func BootRegistry(db *orgstore.DB) *Registry {
	jsEndpoint := "http://127.0.0.1:" + envOr("PORT", "8000")
	openclawEndpoint := envOr("OPENCLAW_GATEWAY_URL",
		"http://127.0.0.1:18789") // openclaw.py:51 default; rstrip parity
	openclawEndpoint = strings.TrimRight(openclawEndpoint, "/")
	hermesAdapter := negotiation.NewHermesFromEnv()
	var hermesEndpoint string
	var hermesProbe func() map[string]any
	if hermesAdapter != nil {
		hermesEndpoint = hermesAdapter.Home
		hermesProbe = hermesAdapter.Probe
	} else {
		// v1 endpoint is ALWAYS the home str (str(adapter.home)); no home
		// reachable here → default path, honest offline probe.
		base := os.Getenv("HERMES_HOME")
		if base == "" {
			if hd, err := os.UserHomeDir(); err == nil {
				base = hd
			}
		}
		hermesEndpoint = filepath.Join(base, ".hermes")
		hermesProbe = func() map[string]any { return map[string]any{"online": false} }
	}
	mattermost := NegotiationMattermostProbe()
	rows := []Provider{
		{ID: "pixel_office_js", Category: CatOperationalPersistence,
			Implementation: "javascript", Endpoint: &jsEndpoint,
			Capabilities: []string{"agents.config.read", "rooms.read", "actions.append"},
			Priority:     100, Configured: true},
		{ID: "pixel_office_go", Category: CatOperationalPersistence,
			Implementation: "go", Endpoint: &jsEndpoint,
			Capabilities: []string{"store.read", "store.write"},
			Priority:     10, Configured: true, Probe: func() map[string]any {
				return map[string]any{"online": db != nil}
			}},
		{ID: "chromadb", Category: CatMemoryRetrieval, Implementation: "external",
			Capabilities: []string{"memory.search", "collections.list"},
			Priority:     10, Configured: os.Getenv("CHROMA_URL") != "",
			Probe: func() map[string]any {
				return NewChromaMemory(os.Getenv("CHROMA_URL"), os.Getenv("CHROMA_API_TOKEN"),
					os.Getenv("CHROMA_EMBED_URL"), os.Getenv("CHROMA_EMBED_MODEL")).Health()
			}},
		{ID: "minio", Category: CatObjectStorage, Implementation: "external",
			Capabilities: []string{"object.put", "object.get", "object.list", "object.stat"},
			Priority:     10, Configured: os.Getenv("MINIO_ENDPOINT") != "" &&
				os.Getenv("MINIO_ACCESS_KEY") != "" && os.Getenv("MINIO_SECRET_KEY") != "",
			Probe: func() map[string]any {
				client := NewSigV4Client(os.Getenv("MINIO_ENDPOINT"),
					os.Getenv("MINIO_ACCESS_KEY"), os.Getenv("MINIO_SECRET_KEY"))
				return NewMinioStorage(envOr("MINIO_BUCKET", "pixel-artifacts"), client).Probe()
			}},
		{ID: "mattermost", Category: CatCommsInternal, Implementation: "external",
			Capabilities: []string{"comm.post", "comm.notify"}, Priority: 10,
			Configured: os.Getenv("MATTERMOST_URL") != "" && os.Getenv("MATTERMOST_TOKEN") != "",
			Probe:      mattermost},
		{ID: "email", Category: CatCommsExternal, Implementation: "external",
			// v1 comms.py:118-128: endpoint None, no configured transport in
			// production (B3 stays unwired) — honest candidate forever.
			Capabilities: []string{"email.compose", "email.send"}, Priority: 10},
		{ID: "openclaw_gateway", Category: CatAgentHarness,
			// implementation "python" is the v1 row's byte DATA (state()
			// stays candidate; comms_email_read precedent) — not a language
			// claim. Endpoint non-nil ⇒ configured, like v1 (openclaw.py:51
			// defaults); NO boot probe: v1 emits observed null and never
			// qualifies this row (live rows BLOCKED on host, G7).
			Implementation: "python",
			Endpoint:       &openclawEndpoint,
			Capabilities: []string{"gateway.health", "agent.discovery",
				"task.submit", "task.result"},
			Priority: 10, Configured: true},
		{ID: "hermes_home", Category: CatAgentHarness,
			// v1 _register_hermes (main.py:486): endpoint = str(home) —
			// ALWAYS set ⇒ configured true; state promoted to qualified ONLY
			// on probe evidence (gateway running / live sessions), same gate
			// the negotiation manifests already ride (shared adapter).
			Implementation: "python",
			Endpoint:       &hermesEndpoint,
			Capabilities: []string{"gateway.health", "session.status",
				"profile.discovery"},
			Priority: 10, Configured: true, Probe: hermesProbe},
		{ID: "comms_email_read", Category: CatCommsExternal, Implementation: "python",
			Capabilities: []string{"email.check", "email.read", "email.archive", "email.classify"}, Priority: 10,
			Configured: envOr("EMAIL_IMAP_HOST", "") != "",
			Probe: func() map[string]any {
				return AdapterProbe()
			}},
	}
	for _, p := range InfraProviders() {
		cat := CatActivityReporting
		if p.ProviderID == "openclaw_gateway" {
		} else if p.ProviderID == "grafana" || p.ProviderID == "litellm" || p.ProviderID == "calendar" {
			cat = CatMonitoring
		} else if p.ProviderID == "rundeck" || p.ProviderID == "github" {
			cat = CatAutomation
		} else if p.ProviderID == "paperless" || p.ProviderID == "nextcloud" {
			cat = CatOperationalPersistence
		}
		// All infra providers carry a Probe() method — wire it for boot-time
		// evidence-gated promotion (candidate -> qualified on online:true).
		// LiteLLM additionally has LivelinessProbe for /health/liveliness.
		var probe func() map[string]any
		if p.ProviderID == "litellm" {
			probe = p.LivelinessProbe
		} else {
			probe = p.Probe
		}
		rows = append(rows, Provider{ID: p.ProviderID, Category: cat,
			Implementation: "external", Capabilities: p.Capabilities,
			Priority: 10, Configured: p.Configured(),
			Probe: probe})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return &Registry{rows: rows}
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func AdapterProbe() map[string]any {
	host := os.Getenv("EMAIL_IMAP_HOST")
	if host == "" {
		return map[string]any{"online": false, "error": "EMAIL_IMAP_HOST not configured"}
	}
	port := envOr("EMAIL_IMAP_PORT", "993")
	addr := net.JoinHostPort(host, port)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return map[string]any{"online": false, "error": err.Error()}
	}
	_ = conn.Close()
	return map[string]any{"online": true}
}

// SyncProviderRecords is sync_provider_records (upsert-only).
func (r *Registry) SyncProviderRecords(db *orgstore.DB) (int, error) {
	upserted := 0
	for _, row := range r.rows {
		state := row.state()
		endpoint := any(nil)
		if row.Endpoint != nil {
			endpoint = *row.Endpoint
		}
		if _, err := db.Exec(
			"INSERT OR REPLACE INTO provider_records (provider_id, category,"+
				" implementation, state, endpoint, capabilities, priority, updated_at)"+
				" VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			row.ID, row.Category, row.Implementation, state, endpoint,
			MarshalJSON(row.Capabilities), row.Priority,
			orgstore.Now(),
		); err != nil {
			return upserted, err
		}
		upserted++
	}
	return upserted, nil
}

func MarshalJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// ServicesBody is health_services (api/health.py:30-46): sorted, probe-bearing.
func (r *Registry) ServicesBody(probes map[string]map[string]any) map[string]any {
	services := []any{}
	for _, row := range r.rows {
		state := row.state()
		observed := any(nil)
		if probes[row.ID] != nil {
			observed = probes[row.ID]
		}
		connected := state == "qualified" || state == "active"
		services = append(services, map[string]any{
			"id": row.ID, "category": row.Category, "state": state,
			"configured": row.Endpoint != nil || row.Configured,
			"connected":  connected, "observed": observed,
		})
	}
	return map[string]any{"services": services}
}

// NegotiationMattermostProbe returns the GO-6 mattermost probe shape.
func NegotiationMattermostProbe() func() map[string]any {
	return func() map[string]any {
		if os.Getenv("MATTERMOST_URL") == "" || os.Getenv("MATTERMOST_TOKEN") == "" {
			return map[string]any{"online": false, "error": "not configured"}
		}
		// live probe requires the config URL; presence only here is dishonest,
		// so perform the real request (same seam as v1's probe()).
		url := strings.TrimRight(os.Getenv("MATTERMOST_URL"), "/")
		client := &http.Client{Timeout: 5 * time.Second}
		req, _ := http.NewRequest("GET", url+"/api/v4/users/me", nil)
		req.Header.Set("Authorization", "Bearer "+os.Getenv("MATTERMOST_TOKEN"))
		resp, err := client.Do(req)
		if err != nil {
			return map[string]any{"online": false}
		}
		defer resp.Body.Close()
		return map[string]any{"online": resp.StatusCode == 200}
	}
}
