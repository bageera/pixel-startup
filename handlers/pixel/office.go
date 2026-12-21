package pixel

// GO-7 route family (docs/GO-7.md R3-R6): healthz/readyz/ping live in
// handlers.go (already parity-pinned); health/services + memory search land
// here. Provider errors normalize to 403/503 as in api/memory.py.

import (
	"os"
	"strconv"
	"strings"

	"app/internal/pixel/collect"
	"app/internal/pixel/negotiation"

	"app/internal/pixel/office"

	web "go.laravel.com/web"
)

func envOS(key string) string { return strings.TrimSpace(os.Getenv(key)) }

// GET /api/v1/health/services — per-service connectivity as recorded
// (registry truth + cheap probes only, never per-call network fan-out).
func HealthServices(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	db := co()
	reg := office.BootRegistry(db)
	probes := map[string]map[string]any{}
	// observed parity is v1 health.py:45-50: an entry rides every provider
	// whose handler HAS .probe() — chromadb/litellm-style health() rows stay
	// observed-null; unconfigured probe() handlers raise honestly → null.
	if envOS("EMAIL_IMAP_HOST") != "" ||
		(envOS("MAIL2_HOST") != "" && envOS("MAIL2_USER") != "" && envOS("SSH_KEY_PATH") != "") {
		// v1 inbox probe: real LOGIN/LOGOUT evidence when the env ladder is
		// provisioned (email_read.py:264-281); ssh-only answers {"online": false}.
		if p := (&collect.EmailInboxAdapter{}).Probe(); p != nil {
			probes["comms_email_read"] = p
		}
	}
	if envOS("MATTERMOST_URL") != "" && envOS("MATTERMOST_TOKEN") != "" {
		probes["mattermost"] = office.NegotiationMattermostProbe()() // real urllib parity
	}
	if lp := office.NewInfra("litellm"); lp != nil && lp.Configured() {
		if probe := lp.LivelinessProbe(); probe["online"] == true {
			probes["litellm"] = probe // v1: probe() raises on failure → observed null
		}
	}
	if ha := negotiation.NewHermesFromEnv(); ha != nil {
		probes["hermes_home"] = ha.Probe() // v1: observed = handler.probe() per call
	}
	if envOS("MINIO_ENDPOINT") != "" && envOS("MINIO_ACCESS_KEY") != "" &&
		envOS("MINIO_SECRET_KEY") != "" {
		probes["minio"] = office.NewMinioStorage(envOS("MINIO_BUCKET"),
			office.NewSigV4Client(envOS("MINIO_ENDPOINT"), envOS("MINIO_ACCESS_KEY"),
				envOS("MINIO_SECRET_KEY"))).Probe()
	}
	return web.JSON(reg.ServicesBody(probes))
}

// GET /api/v1/memory/search — scoped palace search (owner-authed).
func MemorySearch(r *web.Request) *web.Response {
	authMethod, ok := delegationAuth(r)
	if !ok {
		return unauth()
	}
	_ = authMethod
	provider := office.NewChromaMemory(envOS("CHROMA_URL"), envOS("CHROMA_API_TOKEN"),
		envOS("CHROMA_EMBED_URL"), envOS("CHROMA_EMBED_MODEL"))
	q := graphQueryParam(r, "q")
	scope := graphQueryParam(r, "scope")
	queries := []string{}
	for _, part := range strings.Split(q, ",") {
		if part = strings.TrimSpace(part); part != "" {
			queries = append(queries, part)
		}
	}
	target := orString(graphQueryParam(r, "collection"), envOS("CHROMA_MEMORY_COLLECTION"))
	k := intOf(graphQueryParam(r, "k"))
	if kRaw := graphQueryParam(r, "k"); k == 0 && kRaw != "" {
		if v, err := strconv.Atoi(kRaw); err == nil {
			k = v
		} else {
			return web.JSON(map[string]any{"error": "k must be an integer"}).WithStatus(422)
		}
	}
	if k == 0 {
		k = 5
	}
	if k < 1 || k > 25 {
		return web.JSON(map[string]any{"error": "k must be 1..25"}).WithStatus(422)
	}
	out, err := provider.Search(target, queries, scope, k)
	if err != nil {
		switch {
		case office.IsDenied(err):
			return web.JSON(map[string]any{"error": err.Error()}).WithStatus(403)
		default:
			return web.JSON(map[string]any{"error": err.Error()}).WithStatus(503)
		}
	}
	hits, _ := out["hits"].([]any)
	return web.JSON(map[string]any{"collection": target, "scope": scope, "hits": hits})
}
