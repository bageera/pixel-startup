package graphmodel

// Verbatim Go port of v1.8.x GraphStore (persistence/store.py:553-811, G30-A)
// and the graph view modules (graph/attention.py, graph/health.py,
// graph/scene.py — G30-B/C/D/E/F/G + G34-N). Scope isolation lives at the
// edge: a node never appears in another scope's listing, a child inherits
// its parent's scope, edges are idempotent. Registered in docs/GO-4.md.

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"app/internal/pixel/orgstore"
)

// KindParents is KIND_PARENTS: allowed parent kinds per child kind.
var KindParents = map[string]map[string]bool{
	"goal":       {"organization": true, "idea": true},
	"idea":       {"organization": true, "idea": true, "goal": true},
	"project":    {"idea": true, "goal": true},
	"milestone":  {"project": true},
	"task":       {"project": true, "milestone": true},
	"decision":   {"organization": true, "project": true, "goal": true},
	"commitment": {"organization": true, "project": true, "task": true, "idea": true},
	"contact":    {"organization": true},
	"capability": {"organization": true, "project": true},
	"outcome":    {"milestone": true, "task": true, "project": true, "commitment": true},
}

var nodeStatuses = map[string]bool{"active": true, "paused": true, "done": true, "archived": true}
var edgeKinds = map[string]bool{
	"depends_on": true, "related": true, "evidence": true, "soft_depends": true,
}
var ownerRoles = map[string]bool{
	"cho": true, "employee": true, "client": true, "vendor": true, "external": true,
}

func asStr(v any) string { s, _ := v.(string); return s }

func rand12() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// GraphStore is the v1 GraphStore.
type GraphStore struct{ db *orgstore.DB }

func New(db *orgstore.DB) *GraphStore { return &GraphStore{db: db} }

// Failures are ValueError → 422 detail (byte-pinned strings).
type Fail struct{ msg string }

func (e *Fail) Error() string { return e.msg }

func failf(format string, args ...any) *Fail { return &Fail{fmt.Sprintf(format, args...)} }

func IsFail(err error) bool {
	_, ok := err.(*Fail)
	return ok
}

func (s *GraphStore) ensureOrg() {
	row, _ := s.db.QueryOne("SELECT id FROM graph_nodes WHERE id = 'org'")
	if row == nil {
		ts := orgstore.Now()
		_, _ = s.db.Exec(
			"INSERT OR IGNORE INTO graph_nodes (id, kind, title, status, scope, created_at, updated_at)"+
				" VALUES ('org', 'organization', 'Pixel Startup', 'active', 'company', ?, ?)", ts, ts)
	}
}

func (s *GraphStore) get(nodeID string) map[string]any {
	row, err := s.db.QueryOne("SELECT * FROM graph_nodes WHERE id = ?", nodeID)
	if err != nil {
		return nil
	}
	return row
}

func (s *GraphStore) Get(nodeID string) map[string]any { return s.get(nodeID) }

// Create is GraphStore.create (store.py:584-659).
func (s *GraphStore) Create(payload map[string]any) (map[string]any, error) {
	s.ensureOrg()
	kind := asStr(payload["kind"])
	title := strings.TrimSpace(asStr(payload["title"]))
	if KindParents[kind] == nil {
		return nil, failf("unsupported node kind: %s", kind)
	}
	if title == "" {
		return nil, failf("title is required")
	}
	parentID := asStr(payload["parent_id"])
	if parentID == "" {
		parentID = "org"
	}
	scope := asStr(payload["scope"])
	if scope == "" {
		scope = "company"
	}
	if parentID == "org" && scope == "household" {
		parentID = "" // household is its own root; company org row stays single
	} else if scope != "company" {
		parent := s.get(parentID)
		if parent == nil || asStr(parent["scope"]) != scope {
			return nil, failf("cross-scope parenting refused (company/household isolation)")
		}
	}
	var parent map[string]any
	if parentID != "" {
		parent = s.get(parentID)
		if parent == nil {
			return nil, failf("parent %s not found", parentID)
		}
	}
	if parent != nil && !KindParents[kind][asStr(parent["kind"])] {
		return nil, failf("%s cannot live under %s", kind, asStr(parent["kind"]))
	}
	finalScope := scope
	if parent != nil {
		finalScope = asStr(parent["scope"])
	}
	nodeID := fmt.Sprintf("%s-%s", kind, rand12())
	ts := orgstore.Now()
	if err := s.db.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(
			"INSERT INTO graph_nodes (id, kind, title, status, parent_id, priority,"+
				" due_at, cadence, verified, scope, owner_role, detail, created_at, updated_at)"+
				" VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			nodeID, kind, title, "active", nilIfEmpty(parentID),
			ptr2(payload["priority"]), payload["due_at"], payload["cadence"],
			0, finalScope, payload["owner_role"], payload["detail"], ts, ts)
		return err
	}); err != nil {
		return nil, err
	}
	return s.get(nodeID), nil
}

// ptr2 mirrors int(payload.get("priority") or 2): 0/None → 2.
func ptr2(v any) int64 {
	switch t := v.(type) {
	case int64:
		if t == 0 {
			return 2
		}
		return t
	case float64:
		if t == 0 {
			return 2
		}
		return int64(t)
	default:
		return 2
	}
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Patch is GraphStore.patch (store.py:661-745). Empty patch returns the
// current row (honest no-op).
func (s *GraphStore) Patch(nodeID string, patch map[string]any) (map[string]any, error) {
	s.ensureOrg()
	row := s.get(nodeID)
	if row == nil {
		return nil, failf("node %s not found", nodeID)
	}
	allowed := []string{"title", "status", "priority", "due_at", "cadence", "detail", "owner_role"}
	var sets []string
	var args []any
	present := func(field string) bool {
		_, ok := patch[field]
		return ok
	}
	for _, field := range allowed {
		if !present(field) {
			continue
		}
		value := patch[field]
		switch field {
		case "status":
			if !nodeStatuses[asStr(value)] {
				return nil, failf("unsupported status: %s", asStr(value))
			}
		case "priority":
			n := priorityValue(value)
			if n < 1 || n > 5 {
				return nil, failf("priority must be 1-5")
			}
			value = n
		case "title":
			if strings.TrimSpace(asStr(value)) == "" {
				return nil, failf("title cannot be empty")
			}
		case "owner_role":
			if value != nil && !ownerRoles[asStr(value)] {
				return nil, failf("unsupported owner_role: %s", asStr(value))
			}
		}
		sets = append(sets, field+" = ?")
		args = append(args, value)
	}
	if present("verified") {
		kind := asStr(row["kind"])
		if kind != "milestone" && kind != "task" && kind != "capability" {
			return nil, failf("verified applies to milestones, tasks and capabilities")
		}
		// python accepts 0/1/True/False; False is VALID (verification cleared)
		var verified bool
		switch v := patch["verified"].(type) {
		case bool:
			verified = v
		case float64:
			if v != 0 && v != 1 {
				return nil, failf("verified must be 0/1")
			}
			verified = v != 0
		case int64:
			if v != 0 && v != 1 {
				return nil, failf("verified must be 0/1")
			}
			verified = v != 0
		default:
			return nil, failf("verified must be 0/1")
		}
		if verified {
			sets = append(sets, "status = ?", "verified = ?")
			args = append(args, "done", 1)
		} else {
			if asStr(row["status"]) == "done" {
				sets = append(sets, "status = ?", "verified = ?")
				args = append(args, "active", 0)
			} else {
				sets = append(sets, "verified = ?")
				args = append(args, 0)
			}
		}
	}
	if asStr(patch["status"]) == "active" && asStr(row["status"]) == "paused" {
		// G31-E recovering: record the unpause date (drives recovering state)
		detail := nodeDetail(row)
		detail["resumed_at"] = orgstore.Now()[:10]
		sets = append(sets, "detail = ?")
		args = append(args, marshal(detail))
	}
	if len(sets) == 0 {
		return row, nil // nothing to change: return current, honest no-op
	}
	sets = append(sets, "updated_at = ?")
	args = append(args, orgstore.Now(), nodeID)
	if err := s.db.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(
			fmt.Sprintf("UPDATE graph_nodes SET %s WHERE id = ?", strings.Join(sets, ", ")),
			args...)
		return err
	}); err != nil {
		return nil, err
	}
	return s.get(nodeID), nil
}

func priorityValue(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case float64:
		return int64(t)
	case bool:
		if t {
			return 1
		}
		return 0
	default:
		return 0
	}
}

func toBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case int64:
		return t != 0
	case float64:
		return t != 0
	default:
		return false
	}
}

func marshal(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// AddEdge is add_edge (store.py:747-806): idempotent, cycle-guarded.
func (s *GraphStore) AddEdge(fromID, toID, kind string) (map[string]any, error) {
	s.ensureOrg()
	if !edgeKinds[kind] {
		return nil, failf("unsupported edge kind: %s", kind)
	}
	a, b := s.get(fromID), s.get(toID)
	if a == nil || b == nil {
		return nil, failf("edge endpoints not found")
	}
	if asStr(a["scope"]) != asStr(b["scope"]) {
		return nil, failf("cross-scope edges refused (company/household isolation)")
	}
	if fromID == toID {
		return nil, failf("self edges refused")
	}
	existing, _ := s.db.QueryOne(
		"SELECT * FROM graph_edges WHERE from_id = ? AND to_id = ? AND kind = ?",
		fromID, toID, kind)
	if existing != nil {
		return existing, nil // idempotent: a duplicate is the same record
	}
	if kind == "depends_on" {
		// cycle guard: following depends_on from `to` must never reach `from`
		seen := map[string]bool{}
		stack := []string{toID}
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if cur == fromID {
				return nil, failf("depends_on cycle refused")
			}
			if seen[cur] {
				continue
			}
			seen[cur] = true
			rows, _ := s.db.Query(
				"SELECT to_id FROM graph_edges WHERE from_id = ? AND kind = 'depends_on'", cur)
			for _, r := range rows {
				stack = append(stack, asStr(r["to_id"]))
			}
		}
	}
	edge := map[string]any{
		"id":         "edge-" + rand12(),
		"from_id":    fromID,
		"to_id":      toID,
		"kind":       kind,
		"created_at": orgstore.Now(),
	}
	if err := s.db.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(
			"INSERT INTO graph_edges (id, from_id, to_id, kind, created_at) VALUES (?,?,?,?,?)",
			edge["id"], fromID, toID, kind, edge["created_at"])
		return err
	}); err != nil {
		return nil, err
	}
	return edge, nil
}

// RemoveEdge returns false when the edge does not exist (→ 404).
func (s *GraphStore) RemoveEdge(edgeID string) (bool, error) {
	s.ensureOrg()
	row, err := s.db.QueryOne("SELECT id FROM graph_edges WHERE id = ?", edgeID)
	if err != nil {
		return false, err
	}
	if row == nil {
		return false, nil
	}
	if err := s.db.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM graph_edges WHERE id = ?", edgeID)
		return err
	}); err != nil {
		return false, err
	}
	return true, nil
}

// List is list(scope): nodes ordered (created_at, id), edges joined on the
// from-node's scope.
func (s *GraphStore) List(scope string) ([]map[string]any, []map[string]any, error) {
	s.ensureOrg()
	nodes, err := s.db.Query(
		"SELECT * FROM graph_nodes WHERE scope = ? ORDER BY created_at, id", scope)
	if err != nil {
		return nil, nil, err
	}
	edges, err := s.db.Query(
		"SELECT e.* FROM graph_edges e JOIN graph_nodes n ON n.id = e.from_id"+
			" WHERE n.scope = ? ORDER BY e.created_at, e.id", scope)
	if err != nil {
		return nil, nil, err
	}
	return nodes, edges, nil
}

func nodeDetail(node map[string]any) map[string]any {
	out := map[string]any{}
	if raw, ok := node["detail"].(string); ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

// ---- graph/attention.py (G31-C/D) ----

// KindRoles is KIND_ROLES: default roles by kind.
var KindRoles = map[string]string{"decision": "cho", "commitment": ""}

// Resolved is RESOLVED.
var Resolved = map[string]bool{"done": true, "archived": true, "paused": true}

func parseDay(text any) (time.Time, bool) {
	s := ""
	switch t := text.(type) {
	case string:
		s = t
	case nil:
		return time.Time{}, false
	default:
		s = fmt.Sprintf("%v", t)
	}
	if len(s) < 10 {
		return time.Time{}, false
	}
	day, err := time.Parse("2006-01-02", s[:10])
	if err != nil {
		return time.Time{}, false
	}
	return day, true
}

// Attention is attention(node, today) (G31-C): action states
// actionable | waiting | blocked | dormant | resolved | unknown.
func Attention(node map[string]any, today time.Time) map[string]any {
	owner := node["owner_role"]
	kind := asStr(node["kind"])
	if owner == nil {
		if def, ok := KindRoles[kind]; ok && def != "" {
			owner = def
		} else if kind == "task" || kind == "milestone" || kind == "project" {
			owner = "employee"
		}
	}
	ownerS := asStr(owner)
	status := asStr(node["status"])
	if status == "done" {
		return map[string]any{"owner": owner, "state": "resolved",
			"requires_action": false, "overdue": false,
			"explanation": "Resolved: completed work."}
	}
	if status == "archived" {
		return map[string]any{"owner": owner, "state": "resolved",
			"requires_action": false, "overdue": false,
			"explanation": "Resolved: archived by the CHO."}
	}
	if status == "paused" {
		return map[string]any{"owner": owner, "state": "dormant",
			"requires_action": false, "overdue": false,
			"explanation": "Dormant: intentionally paused — elapsed time does not count."}
	}
	det := nodeDetail(node)
	due, dueOK := parseDay(node["due_at"])
	overdue := dueOK && due.Before(dayStart(today))
	actorKinds := map[string]bool{
		"decision": true, "commitment": true, "task": true, "milestone": true,
		"project": true, "goal": true, "idea": true,
	}
	if actorKinds[kind] {
		if ownerS == "cho" || ownerS == "employee" {
			if overdue {
				return map[string]any{"owner": owner, "state": "actionable",
					"requires_action": true, "overdue": true,
					"explanation": fmt.Sprintf("Overdue actionable commitment (%s): due %s — %s response expected.",
						ownerS, asStr(node["due_at"]), strings.ToUpper(ownerS))}
			}
			if dueOK {
				return map[string]any{"owner": owner, "state": "actionable",
					"requires_action": true, "overdue": false,
					"explanation": fmt.Sprintf("Actionable (%s): due %s.", ownerS, asStr(node["due_at"]))}
			}
			return map[string]any{"owner": owner, "state": "unknown",
				"requires_action": false, "overdue": false,
				"explanation": "No deadline agreed — no elapsed-time judgement is inferred."}
		}
		if ownerS == "client" || ownerS == "vendor" || ownerS == "external" {
			followup, _ := det["followup"].(map[string]any)
			// python: `days = followup.get("days")` — 0-day values fall through
			if followup != nil && truthyAny(followup["days"]) {
				days := int(toInt64(followup["days"]))
				base, baseOK := parseDay(node["updated_at"])
				var daysLeft int
				have := false
				if baseOK {
					if k, _ := followup["kind"].(string); k == "business_days" {
						daysLeft = businessDaysBetween(dayStart(base), dayStart(today))
						have = true
					} else {
						daysLeft = int(dayStart(today).Sub(dayStart(base)).Hours() / 24)
						have = true
					}
				}
				if have && daysLeft >= days {
					return map[string]any{"owner": owner, "state": "actionable",
						"requires_action": true, "overdue": false,
						"explanation": fmt.Sprintf("Follow-up policy (%s, %s=%d) reached — follow-up opportunity.",
							ownerS, asStr(followup["kind"]), days)}
				}
			}
			return map[string]any{"owner": owner, "state": "waiting",
				"requires_action": false, "overdue": false,
				"explanation": fmt.Sprintf("Waiting externally (%s): silence alone is not a failure.", ownerS)}
		}
	}
	return map[string]any{"owner": owner, "state": "unknown",
		"requires_action": false, "overdue": false,
		"explanation": "Unknown: no ownership or commitment data — nothing is invented."}
}

func truthyAny(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case string:
		return t != "" && t != "0"
	case int64:
		return t != 0
	case float64:
		return t != 0
	default:
		return true
	}
}

func toInt64(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case int:
		return int64(t)
	case float64:
		return int64(t)
	default:
		return 0
	}
}

func dayStart(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

func businessDaysBetween(a, b time.Time) int {
	days, cur := 0, a
	for cur.Before(b) {
		cur = cur.AddDate(0, 0, 1)
		if cur.Weekday() >= time.Monday && cur.Weekday() <= time.Friday {
			days++
		}
	}
	return days
}

// DependencyImpact is dependency_impact (G31-D): DISTINCT blocked / affected
// / risks; shared blockers surface once with impact counts. Cycle-safe.
func DependencyImpact(nodes, edges []map[string]any, today time.Time) map[string]any {
	doneIDs := map[string]bool{}
	supersededIDs := map[string]bool{}
	for _, n := range nodes {
		if asStr(n["status"]) == "done" || toBool(n["verified"]) {
			doneIDs[asStr(n["id"])] = true
		}
		if _, ok := nodeDetail(n)["superseded_by"]; ok {
			supersededIDs[asStr(n["id"])] = true
		}
	}
	resolved := map[string]bool{}
	for id := range doneIDs {
		resolved[id] = true
	}
	for id := range supersededIDs {
		resolved[id] = true
	}
	titles := map[string]string{}
	parents := map[string]string{}
	for _, n := range nodes {
		titles[asStr(n["id"])] = asStr(n["title"])
		if p := asStr(n["parent_id"]); p != "" {
			parents[asStr(n["id"])] = p
		}
	}
	direct := map[string][]map[string]any{}
	risks := []any{}
	for _, e := range edges {
		if asStr(e["kind"]) == "soft_depends" && !resolved[asStr(e["to_id"])] {
			risks = append(risks, map[string]any{
				"from": orTitle(titles, asStr(e["from_id"])),
				"on":   orTitle(titles, asStr(e["to_id"])),
			})
			continue
		}
		if asStr(e["kind"]) != "depends_on" || resolved[asStr(e["to_id"])] {
			continue
		}
		direct[asStr(e["to_id"])] = append(direct[asStr(e["to_id"])], e)
	}
	blockedBy := map[string]bool{}
	for _, deps := range direct {
		for _, e := range deps {
			blockedBy[asStr(e["from_id"])] = true
		}
	}
	byTarget := map[string][]string{}
	for _, e := range edges {
		if asStr(e["kind"]) == "depends_on" && !resolved[asStr(e["to_id"])] {
			byTarget[asStr(e["to_id"])] = append(byTarget[asStr(e["to_id"])], asStr(e["from_id"]))
		}
	}
	summaries := []any{}
	blockerKeys := make([]string, 0, len(direct))
	for blocker := range direct {
		blockerKeys = append(blockerKeys, blocker)
	}
	sort.Strings(blockerKeys)
	resolvedBlockers := map[string]bool{}
	for _, blocker := range blockerKeys {
		deps := direct[blocker]
		directIDs := []string{}
		for _, e := range deps {
			directIDs = append(directIDs, asStr(e["from_id"]))
		}
		affectedSet := map[string]bool{}
		for _, nid := range directIDs {
			// ancestors(parent chain)
			cur := nid
			seen := map[string]bool{}
			for {
				parent, ok := parents[cur]
				cur = parent
				if !ok {
					break
				}
				if cur == "" || seen[cur] || affectedSet[cur] {
					break
				}
				seen[cur] = true
				affectedSet[cur] = true
			}
		}
		// chained: nodes depending on any directly blocked node
		affected := []string{}
		for k := range affectedSet {
			affected = append(affected, k)
		}
		frontier := append([]string{}, directIDs...)
		seen := map[string]bool{}
		for len(frontier) > 0 {
			cur := frontier[len(frontier)-1]
			frontier = frontier[:len(frontier)-1]
			if seen[cur] {
				continue
			}
			seen[cur] = true
			for _, nxt := range byTarget[cur] {
				direct := false
				for _, d := range directIDs {
					if d == nxt {
						direct = true
						break
					}
				}
				if !direct && !affectedSet[nxt] {
					affectedSet[nxt] = true
					affected = append(affected, nxt)
					frontier = append(frontier, nxt)
				}
			}
		}
		sort.Strings(affected)
		directSet := map[string]bool{}
		for _, d := range directIDs {
			directSet[d] = true
		}
		downstream := []string{}
		for _, a := range affected {
			if !directSet[a] {
				downstream = append(downstream, a)
			}
		}
		sort.Strings(directIDs)
		summaries = append(summaries, map[string]any{
			"decision":            blocker,
			"title":               orTitle(titles, blocker),
			"directly_blocked":    len(directIDs),
			"direct_ids":          directIDs,
			"downstream_affected": downstream,
			"shared":              len(directIDs) > 1,
		})
		resolvedBlockers[blocker] = true
	}
	unblocked := []string{}
	for id := range blockedBy {
		if !resolvedBlockers[id] {
			unblocked = append(unblocked, id)
		}
	}
	sort.Strings(unblocked)
	return map[string]any{"blockers": summaries, "risks": risks, "unblocked": unblocked}
}

func orTitle(titles map[string]string, id string) string {
	if t, ok := titles[id]; ok {
		return t
	}
	return id
}
