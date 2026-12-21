package negotiation

// MakeNegotiator is make_negotiator (negotiation.py:808-921): probe manifests
// fresh, negotiate, persist federation_negotiations, walk the lifecycle.
// Also the boot-time adapter registry (hermes filesystem probe + openclaw
// gateway HTTP probe) for manifests/harness-indicator/discovery.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"app/internal/pixel/orgstore"
)

// NoApprovalRequired is _NO_APPROVAL_REQUIRED.
var NoApprovalRequired = map[string]bool{"email.check": true, "email.read": true}

// Negotiator is the persisted negotiation run: (result, err) where err is a
// ValueError family (400) per the v1 route.
type Negotiator func(body map[string]any, requestedBy string) (map[string]any, error)

// MakeNegotiator returns the run closure (container.providers["negotiate"]).
func MakeNegotiator(db *orgstore.DB, audit *orgstore.AuditStore, harnessAdapters map[string]any) Negotiator {
	store := NewLifecycleStore(db)

	approvalsFor := func(capability, scope string) bool {
		if NoApprovalRequired[capability] {
			return true
		}
		row, _ := db.QueryOne(
			"SELECT 1 AS one FROM capability_approvals WHERE capability=? AND scope=?"+
				" AND status='approved' LIMIT 1", capability, scope)
		return row != nil
	}
	run := func(body map[string]any, requestedBy string) (map[string]any, error) {
		requirement, err := RequirementManifest(body)
		if err != nil {
			return nil, err
		}
		harnesses := map[string]map[string]any{}
		if a, ok := harnessAdapters["openclaw"].(OpenClawAdapter); ok && a != nil {
			harnesses["openclaw"] = OpenclawManifest(a)
		}
		if a, ok := harnessAdapters["hermes"].(HermesAdapter); ok && a != nil {
			harnesses["hermes"] = HermesManifest(a)
		}
		presentEnv := PresentEnvNames()
		result := Negotiate(requirement, harnesses, presentEnv, approvalsFor)
		if _, err := db.Exec(
			"INSERT OR REPLACE INTO federation_negotiations (negotiation_id, capability,"+
				" provider, harness, requirement, result, requested_by, created_at)"+
				" VALUES (?,?,?,?,?,?,?,?)",
			asStrI(requirement["negotiation_id"]),
			asStrI(requirement["required_capability"]),
			asStrI(requirement["provider"]),
			asStrI(result["result"]),
			MarshalSorted(requirement),
			MarshalSorted(result),
			requestedBy,
			NowISO(),
		); err != nil {
			return nil, err
		}
		// 9-state result -> lifecycle transition (walk the legal graph path).
		providerID := fmt.Sprintf("g34.%s", orStr(requirement["provider"], asStrI(requirement["required_capability"])))
		state := ResultStateMap[asStrI(result["result"])]
		if _, err := store.Create(providerID, asStrI(requirement["scope"]), nil); err != nil {
			return nil, err
		}
		prev, err := store.Get(providerID)
		if err != nil || prev == nil {
			return nil, fmt.Errorf("provider row missing after create")
		}
		// D0 C-H3: nonsecret revision evidence; a changed revision invalidates
		// existing verification without regenerating bootstrap tasks.
		revision := ProviderRevision(requirement, presentEnv, harnesses)
		// prev comes from All(), which already parsed dimensions/verification —
		// parseJSONMap here would double-parse the map to {} (the golden caught
		// the stale walk silently skipping).
		prevDims := cloneMapAny(prev["dimensions"])
		prevVer := cloneMapAny(prev["verification"])
		oldRev := prevVer["config_revision"]
		anyAvailable := false
		for _, h := range harnesses {
			if truthy(h["current_availability"]) {
				anyAvailable = true
			}
		}
		dims := map[string]any{
			"capability_support":      asStrI(result["result"]) != "unknown",
			"configuration":           asStrI(result["result"]) != "configuration_required" && asStrI(result["result"]) != "credential_reference_unavailable",
			"credential_availability": asStrI(result["result"]) != "credential_reference_unavailable",
			"authorization":           asStrI(result["result"]) != "authorization_required",
			"presence":                anyAvailable,
			"checked_at":              NowISO(),
		}
		var verificationPatch map[string]any
		if s, ok := oldRev.(string); ok && s != "" && s != revision && truthy(prevDims["verification_freshness"]) {
			dims["verification_freshness"] = false // evidence now stale
			merged := cloneMapAny(prevVer)
			merged["config_revision"] = revision
			merged["stale_reason"] = fmt.Sprintf("nonsecret configuration revision changed %s -> %s", s, revision)
			events := append([]any{}, asList(prevVer["stale_events"])...)
			events = append(events, map[string]any{"from": s, "to": revision, "at": NowISO()})
			merged["stale_events"] = events
			verificationPatch = merged
		}
		cur := asStrI(prev["state"])
		allowed := func(target string) bool {
			if target == cur {
				return true
			}
			return LifecycleTransitions[cur][target]
		}
		walked := []string{}
		if verificationPatch != nil && cur == "verified" {
			if allowed("configured_unverified") {
				walked = []string{"configured_unverified"}
			}
		}
		if len(walked) == 0 {
			target := state
			if allowed(target) {
				walked = []string{target}
			} else if path, perr := LegalPath(cur, target); perr == nil {
				walked = path
			}
		}
		if len(walked) > 0 {
			for _, step := range walked {
				d, v := step == lastOf(walked), step == lastOf(walked)
				var dimsPatch, verPatch map[string]any
				if d {
					dimsPatch = dims
				}
				if v {
					verPatch = verificationPatch
				}
				if _, err := store.Transition(providerID, step, dimsPatch, verPatch); err != nil {
					return nil, err
				}
			}
		} else {
			// same-state repeat (or no legal move): persist dims + staleness
			// patch now — evidence merge, never erase
			if _, err := store.Transition(providerID, cur, dims, verificationPatch); err != nil {
				return nil, err
			}
		}
		_ = audit.Append(map[string]any{
			"event_id": fmt.Sprintf("negot.%s", tokenHex(6)),
			"actor":    "negotiation",
			"action":   "federation.negotiate",
			"outcome":  asStrI(result["result"]),
			"detail": MarshalSorted(map[string]any{
				"negotiation_id": requirement["negotiation_id"],
				"result":         result["result"],
			}),
		})
		out := cloneMapAny(result)
		out["negotiation_id"] = requirement["negotiation_id"]
		return out, nil
	}
	return run
}

func lastOf(s []string) string { return s[len(s)-1] }

func orStr(v any, def string) string {
	if s := asStrI(v); s != "" {
		return s
	}
	return def
}

// ---- boot adapters (hermes filesystem probe + openclaw gateway probe) ----

// NegotiationAdapters builds the real harness probe registry for GO-5:
// openclaw = gateway HTTP probe; hermes = HERMES_HOME filesystem probe. Empty
// entries mean the adapter is absent (manifests render offline/unknown honestly).
func NegotiationAdapters() map[string]any {
	adapters := map[string]any{}
	if gc := newOpenClawFromEnv(); gc != nil {
		adapters["openclaw"] = gc
	}
	if hh := newHermesFromEnv(); hh != nil {
		adapters["hermes"] = hh
	}
	return adapters
}

// OpenClawGatewayAdapter is openclaw.py (G7): probe via the documented
// OpenAI-compatible models surface; connectivity failures are honest.
// ponytail: no transport injection hook — golden tests use fake adapters via
// the interface, real probes get timeouts; add httptest plumbing if a
// gateway-contract test ever needs it.
type OpenClawGatewayAdapter struct {
	GatewayURL string
	Token      string
	TimeoutMs  int
}

func newOpenClawFromEnv() *OpenClawGatewayAdapter {
	url := os.Getenv("OPENCLAW_GATEWAY_URL")
	if url == "" {
		// python defaults to http://127.0.0.1:18789
		url = "http://127.0.0.1:18789"
	}
	return &OpenClawGatewayAdapter{GatewayURL: strings.TrimRight(url, "/"),
		Token: os.Getenv("OPENCLAW_GATEWAY_TOKEN"), TimeoutMs: 2500}
}

func (a *OpenClawGatewayAdapter) ProbeModels() map[string]any {
	client := &http.Client{Timeout: time.Duration(a.TimeoutMs) * time.Millisecond}
	req, err := http.NewRequest(http.MethodGet, a.GatewayURL+"/v1/models", nil)
	if err != nil {
		return map[string]any{"online": false, "auth": "n/a", "models": []any{}, "error": typeName(err)}
	}
	if a.Token != "" {
		req.Header.Set("Authorization", "Bearer "+a.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return map[string]any{"online": false, "auth": "n/a", "models": []any{}, "error": typeName(err)}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	status := resp.StatusCode
	if status == 401 {
		return map[string]any{"online": true, "auth": "rejected", "models": []any{}}
	}
	if status != 200 {
		return map[string]any{"online": true, "auth": "n/a", "models": []any{},
			"error": fmt.Sprintf("HTTP %d", status)}
	}
	models := []any{}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return map[string]any{"online": true, "auth": "ok", "models": []any{}, "error": "non-JSON body"}
	}
	for _, raw := range asList(parsed["data"]) {
		if m, ok := raw.(map[string]any); ok {
			if id, ok := m["id"].(string); ok {
				models = append(models, id)
			}
		}
	}
	return map[string]any{"online": true, "auth": "ok", "models": models}
}

// HermesHomeAdapter is hermes.py (G8): the filesystem Hermes maintains.
type HermesHomeAdapter struct{ Home string }

func newHermesFromEnv() *HermesHomeAdapter {
	home := os.Getenv("HERMES_HOME")
	if home == "" {
		if _, err := os.Stat(expandHome(".hermes")); err != nil {
			// no home reachable from this process: absent adapter
			return nil
		}
		home = expandHome(".hermes")
	}
	return &HermesHomeAdapter{Home: home}
}

// NewHermesFromEnv is the shared-constructor seam for the office boot
// registry row (R8, docs/GO-8.md) — same adapter the negotiation manifests
// probe; nil means no home is reachable (honest offline row).
func NewHermesFromEnv() *HermesHomeAdapter { return newHermesFromEnv() }

// alive(): v1 hermes.py:41-52 — Docker-VM pid liveness is noise, so
// PIXEL_HERMES_LIVENESS=file trusts the lease/gateway files as evidence.
func (h *HermesHomeAdapter) alive(pid any) bool {
	if os.Getenv("PIXEL_HERMES_LIVENESS") == "file" {
		return true
	}
	return pidAlive(pid)
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~") || !filepath.IsAbs(p) {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p)
	}
	return p
}

func (h *HermesHomeAdapter) readJSON(rel string) map[string]any {
	b, err := os.ReadFile(filepath.Join(h.Home, rel))
	if err != nil {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

func pidAlive(pid any) bool {
	n := toInt(pid)
	if n <= 0 {
		return false
	}
	if err := syscall.Kill(int(n), 0); err != nil {
		return err == syscall.EPERM // foreign process we cannot signal = alive
	}
	return true
}

func (h *HermesHomeAdapter) Probe() map[string]any {
	sessions := h.readJSON(filepath.Join("runtime", "active_sessions.json"))
	gatewayFile := h.readJSON("gateway_state.json")
	liveSessions := []any{}
	entries := asList(sessions["entries"])
	for _, raw := range entries {
		e, ok := raw.(map[string]any)
		if !ok || !h.alive(e["pid"]) {
			continue
		}
		liveSessions = append(liveSessions, map[string]any{
			"session_id": e["session_id"], "surface": e["surface"],
			"pid": e["pid"], "started_at": e["started_at"],
		})
	}
	gatewayRunning := gatewayFile != nil &&
		asStrI(gatewayFile["gateway_state"]) == "running" &&
		h.alive(gatewayFile["pid"])
	platforms := []string{}
	ops := map[string]any{}
	scopes := map[string]any{}
	instances := map[string]any{}
	caps := map[string]any{}
	mailboxes := map[string]any{}
	// EOL-1A: raw display labels, ADDITIVE to the slug-filtered list above
	// (which stays byte-identical for v1 parity).
	mailboxLabels := map[string]any{}
	teams := map[string]any{}
	authorities := map[string]any{}
	plats, _ := gatewayFile["platforms"].(map[string]any)
	for name, raw := range plats {
		p, ok := raw.(map[string]any)
		if !ok || asStrI(p["state"]) != "connected" {
			continue
		}
		platforms = append(platforms, name)
		validOps := []any{}
		for _, op := range asList(p["operations"]) {
			if s, ok := op.(string); ok && opNameRe.MatchString(s) {
				validOps = append(validOps, s)
			}
		}
		ops[name] = validOps
		if s, ok := p["suggested_scope"].(string); ok &&
			(s == "company" || s == "household" || s == "unclassified") {
			scopes[name] = s
		}
		if s, ok := p["instance"].(string); ok && instanceRe.MatchString(s) {
			instances[name] = s
		}
		if c, ok := p["capabilities"].(map[string]any); ok {
			valid := map[string]any{}
			for k, v := range c {
				if s, ok := v.(string); ok && capNameRe.MatchString(k) && capState(s) {
					valid[k] = s
				}
			}
			caps[name] = valid
		}
		mboxes := []any{}
		labels := []any{}
		for _, m := range asList(p["mailboxes"]) {
			if s, ok := m.(string); ok && slugRe.MatchString(s) {
				mboxes = append(mboxes, s)
			}
			// EOL-1A: display labels keep the raw report (bounded,
			// control-char scrubbed); identity derivation is the facet's
			// concern, never the probe's.
			if s, ok := m.(string); ok {
				trimmed := strings.TrimSpace(s)
				if trimmed == "" || len(trimmed) > 254 {
					continue
				}
				control := false
				for _, c := range trimmed {
					if c < 0x20 || c == 0x7f {
						control = true
						break
					}
				}
				if !control {
					labels = append(labels, trimmed)
				}
			}
		}
		sort.Slice(mboxes, func(i, j int) bool { return fmt.Sprint(mboxes[i]) < fmt.Sprint(mboxes[j]) })
		mailboxes[name] = mboxes
		sort.Slice(labels, func(i, j int) bool { return fmt.Sprint(labels[i]) < fmt.Sprint(labels[j]) })
		mailboxLabels[name] = labels
		teamList := []any{}
		for _, t := range asList(p["teams"]) {
			if s, ok := t.(string); ok && slugRe.MatchString(s) {
				teamList = append(teamList, s)
			}
		}
		sort.Slice(teamList, func(i, j int) bool { return fmt.Sprint(teamList[i]) < fmt.Sprint(teamList[j]) })
		teams[name] = teamList
		if s, ok := p["credential_authority"].(string); ok && authoritySlugRe.MatchString(s) {
			authorities[name] = s
		}
	}
	sort.Strings(platforms)
	platformAny := make([]any, 0, len(platforms))
	for _, p := range platforms {
		platformAny = append(platformAny, p)
	}
	state := "offline"
	pid := any(nil)
	activeAgents := any(0)
	if gatewayFile != nil {
		pid = gatewayFile["pid"]
		activeAgents = gatewayFile["active_agents"]
	}
	if gatewayRunning {
		state = "running"
	}
	return map[string]any{
		"home":   h.Home,
		"online": gatewayRunning || len(liveSessions) > 0,
		"gateway": map[string]any{
			"state": state, "pid": pid, "active_agents": activeAgents,
		},
		"platforms":                       platformAny,
		"platform_operations":             ops,
		"platform_scope_suggestions":      scopes,
		"platform_instances":              instances,
		"platform_capabilities":           caps,
		"platform_mailboxes":              mailboxes,
		"platform_mailbox_labels":         mailboxLabels, // EOL-1A additive
		"platform_teams":                  teams,
		"platform_credential_authorities": authorities,
		"sessions":                        liveSessions,
		"profiles":                        h.profiles(),
	}
}

func (h *HermesHomeAdapter) profiles() []any {
	names := []any{"default"}
	dir := filepath.Join(h.Home, "profiles")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return names // unreadable/absent stays honest, never fatal
	}
	dirs := []string{}
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		names = append(names, d)
	}
	return names
}

var opNameRe = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,63}$`)
var instanceRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var slugRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var capNameRe = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,63}$`)

func capState(s string) bool {
	return s == "available" || s == "missing" || s == "unknown" || s == "unverified"
}

func toInt(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case float64:
		return int64(t)
	case int:
		return int64(t)
	default:
		return 0
	}
}
