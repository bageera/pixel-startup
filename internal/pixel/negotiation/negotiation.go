package negotiation

// Verbatim Go port of v1.8.x capabilities/negotiation.py (G34-C/D).
// route_projection rides context.py resolve_context (no route consumer among
// the 101) — deferred with that machinery per docs/GO-3.md scope precedent.
// The openclaw probe "state" quirk (probe_models never returns "state", so
// manifest availability reads False) is reproduced byte-faithfully.

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"app/internal/pixel/orgstore"
)

// ResultStates is RESULT_STATES (9-state answer).
var ResultStates = []string{
	"supported", "unsupported", "configuration_required", "authorization_required",
	"credential_reference_unavailable", "connectivity_blocked", "incompatible",
	"unknown", "ready_for_verification",
}

// LifecycleStates is LIFECYCLE_STATES (10 states).
var LifecycleStates = []string{
	"owner_reported", "discovered", "configuration_required", "authorization_required",
	"configured_unverified", "verification_pending", "verified", "degraded",
	"unavailable", "revoked",
}

// LifecycleTransitions is LIFECYCLE_TRANSITIONS.
var LifecycleTransitions = map[string]map[string]bool{
	"owner_reported":         {"discovered": true, "configuration_required": true, "unavailable": true, "revoked": true},
	"discovered":             {"configuration_required": true, "authorization_required": true, "unavailable": true, "revoked": true},
	"configuration_required": {"authorization_required": true, "configured_unverified": true, "verification_pending": true, "unavailable": true, "revoked": true},
	"authorization_required": {"verification_pending": true, "configured_unverified": true, "unavailable": true, "revoked": true},
	"configured_unverified":  {"verification_pending": true, "verified": true, "unavailable": true, "revoked": true},
	"verification_pending":   {"verified": true, "configuration_required": true, "unavailable": true, "revoked": true},
	"verified":               {"degraded": true, "configured_unverified": true, "unavailable": true, "revoked": true},
	"degraded":               {"verified": true, "unavailable": true, "revoked": true},
	"unavailable":            {"discovered": true, "configuration_required": true, "verification_pending": true, "verified": true, "revoked": true},
	"revoked":                {},
}

// transitionsOrder is the python dict INSERTION order — legal_path's
// backwards prior search takes the FIRST match in this order (a Go map
// iteration is random and can cycle; the golden caught exactly that).
var transitionsOrder = LifecycleStates

var credNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
var authoritySlugRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,23}$`)
var resourceNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

func Failf(format string, args ...any) *Fail { return &Fail{msg: fmt.Sprintf(format, args...)} }

type Fail struct{ msg string }

func (e *Fail) Error() string { return e.msg }

func IsFail(err error) bool {
	_, ok := err.(*Fail)
	return ok
}

func NowISO() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05") + "Z"
}

// LegalPath is legal_path: the backwards walk takes the FIRST prior in
// python's dict insertion order (transitionsOrder), never a random map hit.
func LegalPath(fromState, target string) ([]string, error) {
	if target == fromState {
		return []string{}, nil // python returns [] — JSON [], not null
	}
	edges := []string{target}
	cur := target
	for cur != fromState {
		prior := ""
		for _, s := range transitionsOrder {
			if LifecycleTransitions[s][cur] {
				prior = s
				break
			}
		}
		if prior == "" {
			return nil, Failf("no legal path to %s from %s (via %s)", target, fromState, cur)
		}
		edges = append(edges, prior)
		cur = prior
		if len(edges) > len(LifecycleStates)+1 {
			return nil, Failf("no legal path to %s from %s", target, fromState)
		}
	}
	// python edges.reverse(); return edges[1:]
	for i, j := 0, len(edges)-1; i < j; i, j = i+1, j-1 {
		edges[i], edges[j] = edges[j], edges[i]
	}
	return edges[1:], nil
}

// Owners is _OWNERS: one capability, one execution authority.
var Owners = map[string]string{
	"email.send":        "openclaw",
	"messaging.post":    "openclaw",
	"task.execute":      "openclaw",
	"messaging.history": "openclaw",
	"messaging.search":  "openclaw",
	"project.read":      "openclaw",
	"documents.read":    "openclaw",
	"accounting.read":   "openclaw",
	"knowledge.read":    "openclaw",
	// email.check / email.read: office-executed read path (owner session) — absent
}

// DeriveLifecycle is derive_lifecycle: single state from seven independent
// dimensions; the dimensions stay authoritative.
func DeriveLifecycle(dims map[string]any) string {
	if truthy(dims["revoked"]) {
		return "revoked"
	}
	if v, ok := dims["presence"]; ok {
		if b, isBool := v.(bool); isBool && !b {
			return "unavailable" // known-offline; absent key is 'unknown', not offline
		}
	}
	if _, ok := dims["presence"]; !ok {
		return "owner_reported"
	}
	if !truthy(dims["capability_support"]) {
		if truthy(dims["configuration"]) || truthy(dims["credential_availability"]) {
			return "discovered"
		}
		return "owner_reported"
	}
	if !truthy(dims["configuration"]) {
		return "configuration_required"
	}
	if !truthy(dims["credential_availability"]) {
		return "configuration_required"
	}
	if !truthy(dims["authorization"]) {
		return "authorization_required"
	}
	if !truthy(dims["verification_freshness"]) {
		if truthy(dims["verification_dispatched"]) {
			return "verification_pending"
		}
		return "configured_unverified"
	}
	if !truthy(dims["health"]) {
		return "degraded"
	}
	return "verified"
}

// ProviderLifecycleStore is the v1 store over migration-8 provider_records.
type ProviderLifecycleStore struct{ db *orgstore.DB }

func NewLifecycleStore(db *orgstore.DB) *ProviderLifecycleStore {
	return &ProviderLifecycleStore{db: db}
}

func (s *ProviderLifecycleStore) All() ([]map[string]any, error) {
	rows, err := s.db.Query(
		"SELECT provider_id, category, implementation, state, endpoint, scope," +
			" dimensions, verification, updated_at FROM provider_records ORDER BY provider_id")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		row["dimensions"] = parseJSONMap(row["dimensions"])
		row["verification"] = parseJSONMap(row["verification"])
	}
	return rows, nil
}

// AllProviderRecords is the python provider_records GET used by the route
// (all() with raw dict rows).
func (s *ProviderLifecycleStore) Records() ([]map[string]any, error) {
	rows, err := s.db.Query(
		"SELECT * FROM provider_records ORDER BY provider_id")
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		row["dimensions"] = parseJSONMap(row["dimensions"])
		row["verification"] = parseJSONMap(row["verification"])
	}
	return rows, nil
}

func (s *ProviderLifecycleStore) Get(providerID string) (map[string]any, error) {
	all, err := s.All()
	if err != nil {
		return nil, err
	}
	for _, row := range all {
		if asStrI(row["provider_id"]) == providerID {
			return row, nil
		}
	}
	return nil, nil
}

func (s *ProviderLifecycleStore) Create(providerID string, scope string, dims map[string]any) (string, error) {
	if dims == nil {
		dims = map[string]any{}
	}
	category := "provider_lifecycle"
	_, err := s.db.Exec(
		"INSERT OR IGNORE INTO provider_records (provider_id, category, implementation,"+
			" state, scope, dimensions, verification, updated_at) VALUES (?,?,?,?,?,?,?,?)",
		providerID, category, "python", "owner_reported", scope,
		MarshalSorted(dims), MarshalSorted(map[string]any{}), NowISO())
	return providerID, err
}

// Transition is a validated transition; evidence columns MERGE, never erase.
func (s *ProviderLifecycleStore) Transition(providerID, state string, dims, verification map[string]any) (string, error) {
	prev, err := s.Get(providerID)
	if err != nil {
		return "", err
	}
	if prev == nil {
		return "", Failf("unknown provider record: %s", providerID)
	}
	prevState := asStrI(prev["state"])
	if state != prevState && !LifecycleTransitions[prevState][state] {
		return "", Failf("illegal provider transition %s -> %s", prevState, state)
	}
	merged := cloneMapStr(prev["dimensions"])
	for k, v := range dims {
		merged[k] = v
	}
	verify := verification
	if verify == nil {
		// prev comes from Get/All (already parsed); carry the evidence dict
		// through — python: verification if verification is not None else
		// prev["verification"] (a dict, never re-parsed).
		verify = cloneMapStr(prev["verification"])
	}
	_, err = s.db.Exec(
		"UPDATE provider_records SET state=?, dimensions=?, verification=?, updated_at=? WHERE provider_id=?",
		state, MarshalSorted(merged), MarshalSorted(verify), NowISO(), providerID)
	return state, err
}

func MarshalSorted(v any) string {
	b, err := json.Marshal(sortKeyMap(v))
	if err != nil {
		return "{}"
	}
	return string(b)
}

// sortKeyMap recursively sorts map keys to mirror python json.dumps(sort_keys).
func sortKeyMap(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = sortKeyMap(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = sortKeyMap(val)
		}
		return out
	default:
		return v
	}
}

func cloneMapStr(raw any) map[string]any {
	out := map[string]any{}
	if m, ok := raw.(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case int64:
		return t != 0
	case float64:
		return t != 0
	default:
		return true
	}
}

// ---- resource facet (D2) ----

// ResourcesFacet is resources_facet: harness-reported existing-resource claims.
func ResourcesFacet(platforms []any, operations, scopeSuggestions, instances,
	capabilities, mailboxes, teams, authorities map[string]any) []any {
	entries := []any{}
	names := []string{}
	for _, raw := range platforms {
		if name := asStrI(raw); resourceNameRe.MatchString(name) {
			names = append(names, name)
		}
	}
	// python preserves the probe's platform order — only the per-entry
	// operations/caps/mailboxes/teams are sorted; do not re-sort names here.
	for _, name := range names {
		var authority any
		if claimed, ok := authorities[name].(string); ok && authoritySlugRe.MatchString(claimed) {
			authority = claimed
		}
		ops := append([]any{}, asList(operations[name])...)
		sortAny(ops)
		capSet := cloneMapAny(capabilities[name])
		capKeys := make([]string, 0, len(capSet))
		for k := range capSet {
			capKeys = append(capKeys, k)
		}
		sort.Strings(capKeys)
		sortedCaps := map[string]any{}
		for _, k := range capKeys {
			sortedCaps[k] = capSet[k]
		}
		mboxes := append([]any{}, asList(mailboxes[name])...)
		sortAny(mboxes)
		teamList := append([]any{}, asList(teams[name])...)
		sortAny(teamList)
		scope := "unclassified"
		if v, ok := scopeSuggestions[name].(string); ok {
			scope = v
		}
		entries = append(entries, map[string]any{
			"provider":             name,
			"configuration":        "present",
			"credential_status":    "unknown",
			"verification":         "unverified",
			"operations":           ops,
			"suggested_scope":      scope, // D8: proposal only
			"instance":             instances[name],
			"capabilities":         sortedCaps,
			"mailboxes":            mboxes,
			"teams":                teamList,
			"credential_authority": authority,
			"office_authorization": "required",
		})
	}
	return entries
}

// ---- D0 C-H3 revisions ----

func configRevision(fields [][2]any) string {
	pairs := make([]any, 0, len(fields))
	for _, f := range fields {
		pairs = append(pairs, []any{f[0], f[1]})
	}
	// python json.dumps(sorted(fields), separators=(",", ":"))
	h := sha1.Sum([]byte(marshalCompact(pairs)))
	return hex.EncodeToString(h[:])[:10]
}

func marshalCompact(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}

var secretWordRe = regexp.MustCompile(`(?i)pass\w*|secret|token|apikey|key$`)
var changemeRe = regexp.MustCompile(`(?i)^changeme\d*$`)
var labelRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,24}$`)

// NonsecretRevision is _nonsecret_revision: an acceptable change indicator is
// a short LABEL; credential-shaped words drop (D3 boundary).
func NonsecretRevision(reported any) any {
	s, ok := reported.(string)
	if ok && labelRe.MatchString(s) && !secretWordRe.MatchString(s) && !changemeRe.MatchString(s) {
		return s
	}
	return nil
}

func harnessConfigRevision(manifest map[string]any) string {
	if reported := NonsecretRevision(manifest["config_revision"]); reported != nil {
		return reported.(string)
	}
	fields := [][2]any{}
	for _, raw := range asList(manifest["required_configuration"]) {
		c, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		key := asStrI(c["key"])
		if key == "" {
			continue
		}
		present := false
		if v, ok := c["present"].(bool); ok {
			present = v
		}
		fields = append(fields, [2]any{key, present})
	}
	return configRevision(fields)
}

// ProviderRevision is _provider_revision: catalog-required key presence +
// matched credential patterns + harness indicators. Values never enter.
func ProviderRevision(requirement map[string]any, presentEnv map[string]bool,
	harnessManifests map[string]map[string]any) string {
	provider := asStrI(requirement["provider"])
	fields := [][2]any{}
	if entry := Entry(provider); entry != nil {
		for _, raw := range asList(entry["required_config"]) {
			if f, ok := raw.(map[string]any); ok {
				if key := asStrI(f["key"]); key != "" {
					fields = append(fields, [2]any{key, presentEnv[key]})
				}
			}
		}
		for _, raw := range asList(entry["credential_refs"]) {
			ref, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			pattern := asStrI(ref["pattern"])
			if pattern == "" {
				continue
			}
			rx, err := regexp.Compile(pattern)
			if err != nil {
				continue
			}
			for key := range presentEnv {
				if rx.MatchString(key) {
					fields = append(fields, [2]any{key, true})
				}
			}
		}
	}
	names := make([]string, 0, len(harnessManifests))
	for name := range harnessManifests {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fields = append(fields, [2]any{
			fmt.Sprintf("harness:%s:%s", name, harnessConfigRevision(harnessManifests[name])), true})
	}
	// python sorted(fields) before hashing — pairs sort by (key, presence)
	sort.Slice(fields, func(i, j int) bool {
		a, b := fields[i], fields[j]
		ak, bk := fmt.Sprint(a[0]), fmt.Sprint(b[0])
		if ak != bk {
			return ak < bk
		}
		return fmt.Sprint(a[1]) < fmt.Sprint(b[1])
	})
	return configRevision(fields)
}

// sortedPairs mirrors python sorted(fields) for the (key, presence) tuples:
// bool False sorts before True.
// ---- adapters + manifests ----

// OpenClawAdapter is the probe surface the manifest builder needs.
type OpenClawAdapter interface{ ProbeModels() map[string]any }

// HermesAdapter is the probe surface the manifest builder needs.
type HermesAdapter interface{ Probe() map[string]any }

// OpenclawManifest is openclaw_manifest (probed fresh each call).
func OpenclawManifest(adapter OpenClawAdapter) map[string]any {
	probe := adapter.ProbeModels()
	online := asStrI(probe["state"]) == "running" // v1 quirk: probe has no "state" key
	envBool := func(key string) bool { return os.Getenv(key) != "" }
	manifest := map[string]any{
		"harness": "openclaw",
		"supported_capabilities": []any{map[string]any{
			"operation":      "task.execute",
			"native_surface": "POST /v1/chat/completions (OpenAI-compatible, single-turn)",
			"executed":       online,
		}},
		"supported_providers":  []any{},
		"native_operations":    []any{"task.execute"},
		"current_availability": online,
		"required_permissions": []any{"inference.budget"},
		"required_configuration": []any{
			map[string]any{"key": "OPENCLAW_GATEWAY_URL", "present": envBool("OPENCLAW_GATEWAY_URL")},
			map[string]any{"key": "OPENCLAW_GATEWAY_TOKEN", "present": envBool("OPENCLAW_GATEWAY_TOKEN")},
		},
		"verification_support": "gateway health probe + single-turn echo",
		"discovery_status":     "not_reported",
		"resources":            []any{},
		// EOL-1A: additive facet; no mailbox vocabulary on this probe yet —
		// honest emptiness until a gateway reports the platform_* vocabulary.
		"mailboxes": []any{},
		"evidence_and_freshness": map[string]any{
			"probe":     map[string]any{"state": probe["state"], "error": probe["error"]},
			"freshness": "probed at negotiation time",
		},
	}
	if revision := NonsecretRevision(probe["config_revision"]); revision != nil {
		manifest["config_revision"] = revision
	}
	return manifest
}

// HermesManifest is hermes_manifest.
func HermesManifest(adapter HermesAdapter) map[string]any {
	probe := adapter.Probe()
	online := truthy(probe["online"])
	manifest := map[string]any{
		"harness": "hermes",
		"supported_capabilities": []any{
			map[string]any{
				"operation":      "presence.probe",
				"native_surface": "gateway health + session census",
				"executed":       online,
			},
			map[string]any{
				"operation":      "task.execute",
				"native_surface": nil,
				"executed":       false,
				"note":           "hermes answers task.submit: unsupported (documented B-blocker).",
			},
		},
		"supported_providers":    []any{},
		"native_operations":      []any{"presence.probe", "health.summary"},
		"current_availability":   online,
		"required_permissions":   []any{},
		"required_configuration": []any{},
		"verification_support":   "health probe only",
		"evidence_and_freshness": map[string]any{
			"probe":     map[string]any{"online": probe["online"], "checked_at": probe["checked_at"]},
			"freshness": "probed at negotiation time",
		},
	}
	gateway := cloneMapAny(probe["gateway"])
	discovered := asStrI(gateway["state"]) == "running"
	if discovered {
		manifest["discovery_status"] = "complete"
		manifest["resources"] = ResourcesFacet(
			asList(probe["platforms"]),
			cloneMapAny(probe["platform_operations"]),
			cloneMapAny(probe["platform_scope_suggestions"]),
			cloneMapAny(probe["platform_instances"]),
			cloneMapAny(probe["platform_capabilities"]),
			cloneMapAny(probe["platform_mailboxes"]),
			cloneMapAny(probe["platform_teams"]),
			cloneMapAny(probe["platform_credential_authorities"]),
		)
	} else {
		manifest["discovery_status"] = "unavailable"
		manifest["resources"] = []any{}
	}
	// EOL-1A (docs/EOL-1.md): additive per-mailbox identity facet — consumes
	// nothing golden'd (Negotiate/DiscoverResources read resources entries).
	manifest["mailboxes"] = MailboxIdentities("hermes", probe)
	if revision := NonsecretRevision(probe["config_revision"]); revision != nil {
		manifest["config_revision"] = revision
	}
	return manifest
}

// ProbeManifests is probe_manifests: live probes; failure is an honest fact.
func ProbeManifests(adapters map[string]any) (map[string]map[string]any, map[string]string) {
	manifests := map[string]map[string]any{}
	errors := map[string]string{}
	for _, name := range []string{"openclaw", "hermes"} {
		adapter, ok := adapters[name]
		if !ok || adapter == nil {
			continue
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					errName := panicName(r)
					errors[name] = errName
					manifests[name] = map[string]any{
						"harness":              name,
						"current_availability": false,
						"probe_error":          errName,
					}
				}
			}()
			switch a := adapter.(type) {
			case OpenClawAdapter:
				manifests[name] = OpenclawManifest(a)
			case HermesAdapter:
				manifests[name] = HermesManifest(a)
			default:
				panic("no probe surface")
			}
		}()
	}
	return manifests, errors
}

func panicName(r any) string {
	switch t := r.(type) {
	case error:
		return typeName(t)
	case string:
		return t
	default:
		return "exception"
	}
}

func typeName(v any) string {
	return strings.ReplaceAll(fmt.Sprintf("%T", v), "*", "")
}

// ---- requirement + negotiate ----

// RequirementManifest is requirement_manifest (validated shape).
func RequirementManifest(body map[string]any) (map[string]any, error) {
	capability := strings.TrimSpace(asStrI(body["required_capability"]))
	if capability == "" {
		return nil, Failf("required_capability is mandatory")
	}
	negotiationID := strings.TrimSpace(asStrI(body["negotiation_id"]))
	if negotiationID == "" {
		negotiationID = fmt.Sprintf("negot.%s.%s", strings.ReplaceAll(capability, ".", "-"), tokenHex(4))
	}
	idRe := regexp.MustCompile(`^[a-zA-Z0-9._-]{3,80}$`)
	if !idRe.MatchString(negotiationID) {
		return nil, Failf("negotiation_id must be [a-zA-Z0-9._-] (3..80)")
	}
	provider := strings.TrimSpace(asStrI(body["provider"]))
	scope := "company"
	if v := asStrI(body["scope"]); v == "company" || v == "household" {
		scope = v
	}
	refs := asList(body["authorized_credential_refs"])
	for _, ref := range refs {
		r, ok := ref.(string)
		if !ok || !credNameRe.MatchString(r) {
			return nil, Failf("credential references must be ENV KEY NAMES only (no values)")
		}
	}
	clip := func(v any, n int) string {
		s := asStrI(v)
		if len(s) > n {
			return s[:n]
		}
		return s
	}
	availableConfigs := []any{}
	for _, raw := range asList(body["available_config_refs"]) {
		if s, ok := raw.(string); ok {
			availableConfigs = append(availableConfigs, s)
		}
	}
	credList := []any{}
	for _, ref := range refs {
		credList = append(credList, ref.(string))
	}
	or := func(v any, def string) string {
		s := asStrI(v)
		if s == "" {
			return def
		}
		return s
	}
	return map[string]any{
		"negotiation_id":             negotiationID,
		"organization":               clip(or(body["organization"], "pixel startup"), 120),
		"scope":                      scope,
		"business_objective":         clip(body["business_objective"], 200),
		"required_capability":        capability,
		"provider":                   provider,
		"available_config_refs":      availableConfigs,
		"authorized_credential_refs": credList,
		"policy":                     clip(or(body["policy"], "read-only by default"), 200),
		"resource_budget":            or(body["resource_budget"], "no inference"),
		"expected_evidence":          clip(body["expected_evidence"], 200),
		"approval_reference":         clip(body["approval_reference"], 120),
	}, nil
}

func tokenHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Negotiate is negotiate: pure over current facts.
func Negotiate(requirement map[string]any, harnesses map[string]map[string]any,
	presentEnv map[string]bool, approvals func(capability, scope string) bool) map[string]any {
	capability := asStrI(requirement["required_capability"])
	provider := asStrI(requirement["provider"])
	var conflicts []any
	setConflicts := func(s []any) { conflicts = s }
	_ = setConflicts
	cat := Entry(provider)
	if provider != "" && cat == nil {
		return result("unknown", requirement,
			[]any{"provider not in catalog; unknown stays unknown"}, conflicts)
	}
	owner := Owners[capability]
	missing := []string{}
	if provider != "" {
		missing = MissingConfig(provider, presentEnv)
	}
	if owner != "" {
		manifest := harnesses[owner]
		if manifest == nil {
			return result("unknown", requirement,
				[]any{fmt.Sprintf("harness '%s' not registered", owner)}, conflicts)
		}
		if !truthy(manifest["current_availability"]) {
			diag := []any{fmt.Sprintf("harness '%s' probe offline; no invented availability", owner)}
			if len(missing) > 0 {
				diag = append(diag, fmt.Sprintf("missing required config: %s", strings.Join(missing, ", ")))
			} else {
				diag = append(diag, "gateway credentials absent")
			}
			return result("connectivity_blocked", requirement, diag, conflicts)
		}
		ops := map[string]bool{}
		for _, c := range asList(manifest["supported_capabilities"]) {
			if cm, ok := c.(map[string]any); ok {
				ops[asStrI(cm["operation"])] = true
			}
		}
		if !ops[capability] {
			return result("unsupported", requirement,
				[]any{fmt.Sprintf("harness '%s' does not list required operation '%s'", owner, capability)}, conflicts)
		}
	}
	if cat != nil && owner == "" && !truthy(cat["office_supported"]) {
		return result("unsupported", requirement,
			[]any{"office-executed capability needs an office adapter; provider has none"}, conflicts)
	}
	if len(missing) > 0 {
		return result("configuration_required", requirement,
			[]any{fmt.Sprintf("missing required config: %s", strings.Join(missing, ", "))}, conflicts)
	}
	if provider != "" && cat != nil {
		allowed := CredentialKeyNames(provider)
		refs := asList(requirement["authorized_credential_refs"])
		badPattern := []string{}
		if len(allowed) > 0 {
			for _, raw := range refs {
				ref := raw.(string)
				matched := false
				for _, p := range allowed {
					if strings.HasPrefix(ref, p) {
						matched = true
						break
					}
				}
				if !matched {
					badPattern = append(badPattern, ref)
				}
			}
		}
		if len(allowed) > 0 && len(badPattern) > 0 {
			take := badPattern
			if len(take) > 4 {
				take = take[:4]
			}
			return result("credential_reference_unavailable", requirement,
				[]any{fmt.Sprintf("credential refs outside provider contract: %s", strings.Join(take, ", "))}, conflicts)
		}
		unprovisioned := []string{}
		for _, raw := range refs {
			ref := raw.(string)
			if !presentEnv[ref] {
				unprovisioned = append(unprovisioned, ref)
			}
		}
		if len(allowed) > 0 && len(refs) == 0 {
			names := strings.Join(allowed, ", ")
			return result("credential_reference_unavailable", requirement,
				[]any{fmt.Sprintf("no authorized credential reference matching %s*", names)}, conflicts)
		}
		if len(unprovisioned) > 0 {
			take := unprovisioned
			if len(take) > 4 {
				take = take[:4]
			}
			return result("credential_reference_unavailable", requirement,
				[]any{fmt.Sprintf("credential refs not provisioned: %s", strings.Join(take, ", "))}, conflicts)
		}
	}
	if !approvals(capability, asStrI(requirement["scope"])) {
		return result("authorization_required", requirement,
			[]any{"no approved capability grant for this scope"}, conflicts)
	}
	return result("ready_for_verification", requirement, nil, conflicts)
}

func result(state string, requirement map[string]any, diagnostics []any, conflicts []any) map[string]any {
	if diagnostics == nil {
		diagnostics = []any{}
	}
	if conflicts == nil {
		conflicts = []any{}
	}
	return map[string]any{
		"result":               state,
		"missing_requirements": diagnostics,
		"catalog_conflicts":    conflicts,
		"requirement":          requirement,
		"note":                 "repeat-safe: same facts -> same result",
	}
}

// ResultStateMap is _RESULT_STATE (result -> lifecycle state).
var ResultStateMap = map[string]string{
	"ready_for_verification":           "configured_unverified",
	"configuration_required":           "configuration_required",
	"credential_reference_unavailable": "configuration_required",
	"authorization_required":           "authorization_required",
	"connectivity_blocked":             "unavailable",
	"unsupported":                      "discovered",
	"unknown":                          "discovered",
	"supported":                        "discovered",
	"incompatible":                     "discovered",
}

// PresentEnvNames is {key for key in os.environ if _CRED_NAME.match(key)}.
func PresentEnvNames() map[string]bool {
	env := map[string]bool{}
	for _, kv := range os.Environ() {
		key := kv
		if i := strings.Index(kv, "="); i >= 0 {
			key = kv[:i]
		}
		if credNameRe.MatchString(key) {
			env[key] = true
		}
	}
	return env
}
