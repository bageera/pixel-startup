package pixel

// GO-4 route family (docs/GO-4.md R6-R7): graph/scene ports (api/graph.py).
// Read = require_auth, mutate = office_write_auth — per v1 Depends wiring.

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	pixelauth "app/internal/pixel"
	"app/internal/pixel/graphmodel"
	"app/internal/pixel/orgstore"

	web "go.laravel.com/web"
)

func todayLocal() time.Time {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

// graphView reads the office startup view preference (office.startup.mood):
// curious | focused | driven, defaulting to focused.
func graphView() string {
	row, _ := orgDB().QueryOne("SELECT value FROM app_settings WHERE key = 'startup'")
	startup := map[string]any{}
	if s := asString(row["value"]); s != "" {
		_ = json.Unmarshal([]byte(s), &startup)
	}
	mood := strings.ToLower(asString(startup["mood"]))
	if graphmodel.SceneModes[mood] {
		return mood
	}
	return "focused"
}

func graphStore() *graphmodel.GraphStore {
	return graphmodel.New(orgDB())
}

// _etag: state summary, not payload (G32 network contract).
func graphETag(nodes []map[string]any, scope, policy string) string {
	maxUpdated := ""
	for _, n := range nodes {
		if asString(n["updated_at"]) > maxUpdated {
			maxUpdated = asString(n["updated_at"])
		}
	}
	seed := fmt.Sprintf("%s|%s|%d|%s", scope, policy, len(nodes), maxUpdated)
	sum := md5.Sum([]byte(seed))
	return `W/"` + hex.EncodeToString(sum[:])[:16] + `"`
}

func scopeValid(scope string) bool { return scope == "company" || scope == "household" }

func graphQueryParam(r *web.Request, key string) string {
	if r.URL == nil {
		return ""
	}
	return r.URL.Query().Get(key)
}

// GET /api/v1/graph (require_auth) — snapshot with ETag/304
func GraphSnapshot(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	scope := graphQueryParam(r, "scope")
	if scope == "" {
		scope = "company"
	}
	if !scopeValid(scope) {
		return httpEnvelope(422, "scope must be company or household")
	}
	db := orgDB()
	if db == nil {
		return httpEnvelope(500, "internal error")
	}
	store := graphmodel.New(db)
	nodes, edges, err := store.List(scope)
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	policy := graphView()
	etag := graphETag(nodes, scope, policy)
	if val := r.Header.Get("If-None-Match"); val != "" && strings.Contains(val, etag) {
		return web.NoContent().WithStatus(http.StatusNotModified).WithHeader("ETag", etag)
	}
	healthAny := graphmodel.ProjectHealth(nodes, edges, todayLocal())["nodes"].(map[string]any)
	items := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		item := n
		item["views"] = healthAny[asString(n["id"])]
		item["attention"] = graphmodel.Attention(n, todayLocal())
		items = append(items, item)
	}
	return web.JSON(map[string]any{
		"scope":  scope,
		"policy": policy,
		"states": graphmodel.States,
		"nodes":  items,
		"edges":  edges,
	}).WithHeader("ETag", etag)
}

// GET /api/v1/graph/impact (require_auth)
func GraphImpact(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	scope := graphQueryParam(r, "scope")
	if scope == "" {
		scope = "company"
	}
	db := orgDB()
	if db == nil {
		return httpEnvelope(500, "internal error")
	}
	nodes, edges, err := graphmodel.New(db).List(scope)
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(graphmodel.DependencyImpact(nodes, edges, todayLocal()))
}

// GET /api/v1/scene (require_auth) — G31-F/G + G34-N
func Scene(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	scope := graphQueryParam(r, "scope")
	if scope == "" {
		scope = "company"
	}
	theme := graphQueryParam(r, "theme")
	if theme == "" {
		theme = "office"
	}
	if !scopeValid(scope) {
		return httpEnvelope(422, "scope must be company or household")
	}
	db := orgDB()
	if db == nil {
		return httpEnvelope(500, "internal error")
	}
	store := graphmodel.New(db)
	nodes, edges, err := store.List(scope)
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	manifest, etag := sceneManifest(db, nodes, edges, scope, theme)
	if val := r.Header.Get("If-None-Match"); val != "" && strings.Contains(val, etag) {
		return web.NoContent().WithStatus(http.StatusNotModified).WithHeader("ETag", etag)
	}
	return web.JSON(manifest).WithHeader("ETag", etag)
}

// sceneManifest builds the G34-N live-truth operations map and renders.
// The empty harness registry is the honest GO-4 state: OpenClaw offline,
// Hermes unknown (real adapters arrive GO-5/GO-8).
func sceneManifest(db *orgstore.DB, nodes, edges []map[string]any, scope, theme string) (map[string]any, string) {
	unverified, confirmed := 0, 0
	decisionBlockers := 0
	if sigs, err := db.Query(
		"SELECT kind, verification FROM financial_signals WHERE scope = ?", scope); err == nil {
		for _, s := range sigs {
			if asString(s["kind"]) == "invoice_received" && s["amount_cents"] != nil {
				unverified++
			}
			if strings.HasPrefix(asString(s["verification"]), "confirmed") {
				confirmed++
			}
		}
	}
	if row, err := db.QueryOne(
		"SELECT COUNT(*) AS n FROM approvals WHERE status = 'pending'"); err == nil && row != nil {
		switch n := row["n"].(type) {
		case int64:
			decisionBlockers = int(n)
		case float64:
			decisionBlockers = int(n)
		}
	}
	operations := map[string]any{
		"budget_board":      map[string]any{"unverified": unverified, "confirmed": confirmed},
		"harness_indicator": "Harness station: OpenClaw gateway offline, Hermes unknown",
		"decision_blockers": decisionBlockers,
	}
	manifest := graphmodel.SceneManifest(nodes, edges, graphView(), scope, todayLocal(),
		theme, operations)
	sum := md5.Sum([]byte(asString(manifest["scene_revision"])))
	etag := `W/"sc-` + hex.EncodeToString(sum[:])[:12] + `"`
	return manifest, etag
}

// POST /api/v1/graph/nodes (office_write_auth) — 201; ValueError → 422 detail
func CreateGraphNode(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	if body == nil {
		body = map[string]any{}
	}
	node, err := graphStore().Create(body)
	if err != nil {
		return graphValue422(err)
	}
	return web.Created(node)
}

// PATCH /api/v1/graph/nodes/{node_id} (office_write_auth)
func PatchGraphNode(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	if body == nil {
		body = map[string]any{}
	}
	node, err := graphStore().Patch(r.PathValue("node_id"), body)
	if err != nil {
		return graphValue422(err)
	}
	return web.JSON(node)
}

// POST /api/v1/graph/edges (office_write_auth) — 201; ValueError → 422
func CreateGraphEdge(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	if body == nil {
		body = map[string]any{}
	}
	edge, err := graphStore().AddEdge(
		asString(body["from_id"]), asString(body["to_id"]), asString(body["kind"]))
	if err != nil {
		return graphValue422(err)
	}
	return web.Created(edge)
}

// DELETE /api/v1/graph/edges/{edge_id} (office_write_auth) — 404 when missing
func DeleteGraphEdge(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	removed, err := graphStore().RemoveEdge(r.PathValue("edge_id"))
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	if !removed {
		return httpEnvelope(404, "edge not found")
	}
	return web.JSON(map[string]any{"removed": r.PathValue("edge_id")})
}

// graphValue422 maps the ValueError family to the 422 detail envelope; the
// storage layer is a server fault (500), like v1's unhandled exceptions.
func graphValue422(err error) *web.Response {
	if graphmodel.IsFail(err) {
		return httpEnvelope(422, err.Error())
	}
	return httpEnvelope(500, "internal error")
}
