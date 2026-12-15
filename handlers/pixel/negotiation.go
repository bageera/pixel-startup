package pixel

// GO-5 route family (docs/GO-5.md R7-R9): negotiation routes, provider
// lifecycle, discovery, and the G20-B static serving family (main.py:601-660).
// Auth: require_auth inside handlers per v1 Depends; negotiation ValueError
// → 400 with the envelope convention GO-0/GO-1 already established.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"app/internal/pixel/negotiation"
	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"

	web "go.laravel.com/web"
)

func negotiationAdapters() map[string]any { return negotiation.NegotiationAdapters() }

// GET /api/v1/federation/harness-manifests (require_auth) — probed live
func FederationHarnessManifests(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	manifests, _ := negotiation.ProbeManifests(negotiationAdapters())
	ids := make([]string, 0, len(manifests))
	for id := range manifests {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, manifests[id])
	}
	return web.JSON(map[string]any{"manifests": out})
}

// POST /api/v1/federation/negotiate (require_auth) — 400 ValueError; 503 when
// the negotiation service is absent (empty registry). Auth method maps to
// requested_by exactly like v1: "owner.session" | "workload.bearer".
func FederationNegotiate(r *web.Request) *web.Response {
	method, ok := delegationAuth(r)
	if !ok {
		return unauth()
	}
	db := orgDB()
	if db == nil {
		return httpEnvelope(503, "negotiation service unavailable")
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	if body == nil {
		body = map[string]any{}
	}
	negotiator := negotiation.MakeNegotiator(db, orgstore.NewAuditStore(db), negotiationAdapters())
	out, err := negotiator(body, requestedByFor(method))
	if err != nil {
		if negotiation.IsFail(err) {
			return httpEnvelope(400, err.Error())
		}
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(out)
}

// requestedByFor maps the auth method: session → owner.session; else bearer.
func requestedByFor(method string) string {
	if method == "session" {
		return "owner.session"
	}
	return "workload.bearer"
}

// GET /api/v1/providers (require_auth) — G34-D lifecycle view
func ProviderLifecycle(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	db := orgDB()
	if db == nil {
		return httpEnvelope(500, "internal error")
	}
	records, err := negotiation.NewLifecycleStore(db).Records()
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(map[string]any{"providers": records})
}

// POST /api/v1/org/discover (require_auth) — D4
func OrgDiscover(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	db := orgDB()
	if db == nil {
		return httpEnvelope(500, "internal error")
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	if body == nil {
		body = map[string]any{}
	}
	out := reconcile.DiscoverResources(db, negotiationAdapters(),
		orgstore.NewAuditStore(db),
		strings.TrimSpace(asString(body["task_id"])),
		strings.TrimSpace(asString(body["requested_by"])))
	return web.JSON(out)
}

// ---- G20-B static serving (main.py:601-660) ----

// _page_response: dist-first, then the repo-root fallback HTMLs, else 404.
// Candidates resolve absolute against the process cwd at request time
// (web.File pins the app base path otherwise).
func pageResponse(name string) *web.Response {
	dist, _ := filepath.Abs(filepath.Join("frontend", "dist", name))
	if fileExists(dist) {
		return web.File(dist)
	}
	root, _ := filepath.Abs(name)
	if fileExists(root) {
		return web.File(root)
	}
	return httpEnvelope(404, "not found")
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// GET /
func StaticIndex(_ *web.Request) *web.Response { return pageResponse("index.html") }

// GET /index.html
func StaticIndexByName(_ *web.Request) *web.Response { return pageResponse("index.html") }

// GET /dashboard.html
func StaticDashboard(_ *web.Request) *web.Response { return pageResponse("dashboard.html") }

// GET /assets/{rest} — traversal-guarded, office art then hashed bundles.
func StaticAssets(r *web.Request) *web.Response {
	rest := r.PathValue("rest")
	for _, part := range strings.Split(rest, "/") {
		if part == ".." {
			return httpEnvelope(404, "not found")
		}
	}
	for _, cand := range []string{filepath.Join("assets", rest), filepath.Join("frontend", "dist", "assets", rest)} {
		abs, _ := filepath.Abs(cand)
		if fileExists(abs) {
			return web.File(abs)
		}
	}
	return httpEnvelope(404, "not found")
}
