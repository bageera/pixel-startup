package graphmodel

// Verbatim Go port of v1.8.x graph/health.py (G30-B deterministic health
// projection) and graph/scene.py (G31-F/G scene manifest + G34-N live
// operational overlays). Registered in docs/GO-4.md. Pure functions over
// stored rows plus an injected `today` — no LLM anywhere.

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"
)

// STATES is health.STATES (verbatim order).
var States = []string{
	"seed", "growing", "stable", "thriving", "needs-attention", "withering",
	"blocked", "waiting-external", "dormant", "recovering", "completed",
	"archived", "unknown",
}

// worst is _WORST: aggregate severity, used to bubble child states up.
var worst = map[string]int{
	"withering": 5, "blocked": 5, "needs-attention": 4, "growing": 3,
	"stable": 3, "thriving": 2, "recovering": 2, "seed": 1,
	"waiting-external": 1, "dormant": 1, "unknown": 1, "completed": 0, "archived": 0,
}

// SceneModes is scene.MODES.
var SceneModes = map[string]bool{"curious": true, "focused": true, "driven": true}

const (
	stationCap   = 10
	decisionCap  = 5
	attentionCap = 10
)

// marshal lives in graphmodel.go (shared by both files in this package).

// parseCadence is parse_cadence: '1/wk' → 1.0; anything else invalid.
func parseCadence(text any) (float64, bool) {
	s := asStr(text)
	idx := strings.Index(s, "/wk")
	if idx < 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s[:idx]), 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func resumedAt(node map[string]any) (time.Time, bool) {
	det := nodeDetail(node)
	if raw, ok := det["resumed_at"]; ok && raw != nil {
		return parseDay(raw)
	}
	return time.Time{}, false
}

func round2(x float64) float64 {
	// python round(x, 2) = round-half-to-even
	return math.RoundToEven(x*100) / 100
}

func pct0(x float64) string {
	return fmt.Sprintf("%.0f%%", x*100)
}

func healthEntry(state string, progress float64, explanation string) map[string]any {
	return map[string]any{"state": state, "progress": progress, "explanation": explanation}
}

// ProjectHealth is project_health (G30-B): whole-graph projection →
// {"nodes": {id: {state, progress, explanation}}}.
func ProjectHealth(nodes, edges []map[string]any, today time.Time) map[string]any {
	doneIDs := map[string]bool{}
	titles := map[string]string{}
	for _, n := range nodes {
		if asStr(n["status"]) == "done" || toBool(n["verified"]) {
			doneIDs[asStr(n["id"])] = true
		}
		titles[asStr(n["id"])] = asStr(n["title"])
	}
	blockers := map[string][]string{}
	for _, e := range edges {
		if asStr(e["kind"]) == "depends_on" && !doneIDs[asStr(e["to_id"])] {
			blockers[asStr(e["from_id"])] = append(blockers[asStr(e["from_id"])], orTitle(titles, asStr(e["to_id"])))
		}
	}
	children := map[string][]map[string]any{}
	for _, n := range nodes {
		kids := children[asStr(n["parent_id"])]
		children[asStr(n["parent_id"])] = append(kids, n)
	}
	healths := map[string]map[string]any{}

	evidence := func(n map[string]any, kids []map[string]any) map[string]any {
		// Blocked / overdue / cadence / ownership checks and leaf signals.
		if deps, ok := blockers[asStr(n["id"])]; ok && len(deps) > 0 {
			return healthEntry("blocked", 0.0, fmt.Sprintf(
				"Blocked by: %s — cannot progress until it is done or verified.",
				strings.Join(deps, ", ")))
		}
		kind := asStr(n["kind"])
		if len(kids) > 0 || (kind != "task" && kind != "milestone") {
			return nil // containers flow into child aggregation (or seed branch)
		}
		due, dueOK := parseDay(n["due_at"])
		overdue := dueOK && due.Before(dayStart(today))
		if toBool(n["verified"]) {
			if asStr(n["status"]) == "done" {
				return healthEntry("completed", 1.0,
					"Completed and verified — completed work never rots.")
			}
			return healthEntry("thriving", 1.0,
				"Verified milestone: proven progress, not an inference.")
		}
		if asStr(n["status"]) == "done" {
			return healthEntry("completed", 1.0, "Completed work never rots.")
		}
		_, cadOK := parseCadence(n["cadence"])
		if overdue {
			return healthEntry("withering", 0.0, fmt.Sprintf(
				"Overdue: actionable work with due %s — deteriorating until done, verified or paused.",
				asStr(n["due_at"])))
		}
		if cadOK {
			return healthEntry("needs-attention", 0.0, fmt.Sprintf(
				"Behind cadence: %s expected; none registered yet.", asStr(n["cadence"])))
		}
		if _, ok := n["due_at"]; ok && n["due_at"] != nil {
			return healthEntry("growing", 0.0, fmt.Sprintf("In progress, due %s.", asStr(n["due_at"])))
		}
		if resumed, ok := resumedAt(n); ok {
			if int(dayStart(today).Sub(dayStart(resumed)).Hours()/24) <= 14 {
				return healthEntry("recovering", 0.0, fmt.Sprintf(
					"Recovering: resumed %s — back in active work.", resumed.Format("2006-01-02")))
			}
		}
		owner := asStr(n["owner_role"])
		if owner == "client" || owner == "vendor" || owner == "external" {
			return healthEntry("waiting-external", 0.0, fmt.Sprintf(
				"Waiting externally (%s) — silence is not a failure.", owner))
		}
		if owner == "cho" || owner == "employee" {
			return healthEntry("growing", 0.0, "In progress (no deadline agreed — decays nothing).")
		}
		return healthEntry("unknown", 0.0,
			"Unknown: no deadline, cadence or ownership data — nothing is invented.")
	}

	var visit func(n map[string]any) map[string]any
	compute := func(n map[string]any) map[string]any {
		if asStr(n["status"]) == "archived" {
			return healthEntry("archived", 0.0,
				"Archived: parked by owner decision; health pressure excluded.")
		}
		if asStr(n["status"]) == "paused" {
			return healthEntry("dormant", 0.0, "Dormant: paused — not deteriorating by design.")
		}
		kids := sortedByID(children[asStr(n["id"])])
		if pre := evidence(n, kids); pre != nil {
			return pre
		}
		if len(kids) == 0 {
			kind := asStr(n["kind"])
			if kind == "idea" {
				return healthEntry("seed", 0.0,
					"Seed: schedule-free — never rots; grows when work attaches.")
			}
			if kind == "goal" {
				return healthEntry("seed", 0.0, "Goal without projects yet.")
			}
			return healthEntry("growing", 0.0,
				"Planned: attach milestones or tasks to make progress countable.")
		}
		subs := make([]map[string]any, 0, len(kids))
		for _, k := range kids {
			subs = append(subs, visit(k))
		}
		nDone := 0
		for _, s := range subs {
			if s["state"] == "completed" {
				nDone++
			}
		}
		act := []map[string]any{}
		for i, s := range subs {
			st := asStr(kids[i]["status"])
			if st != "archived" && st != "paused" {
				act = append(act, s)
			}
		}
		progressSum := 0.0
		for _, s := range act {
			st := asStr(s["state"])
			if st == "completed" || st == "thriving" {
				progressSum++
			}
		}
		progress := round2(progressSum / float64(maxInt(len(act), 1)))
		allDone := true
		for _, s := range subs {
			if s["state"] != "completed" {
				allDone = false
				break
			}
		}
		if allDone {
			return healthEntry("completed", 1.0, fmt.Sprintf(
				"Completed: all %d children done or verified. Never rots.", len(subs)))
		}
		var best map[string]any
		for _, s := range act {
			if best == nil || worst[asStr(s["state"])] > worst[asStr(best["state"])] {
				best = s
			}
		}
		if best == nil {
			return healthEntry("dormant", 0.0,
				"All children paused or archived — dormant, not deteriorating.")
		}
		if worst[asStr(best["state"])] >= worst["needs-attention"] {
			return healthEntry(asStr(best["state"]), progress,
				fmt.Sprintf("From child work: %s", asStr(best["explanation"])))
		}
		_, cadOK := parseCadence(n["cadence"])
		weeks := 0
		if created, ok := parseDay(n["created_at"]); ok {
			weeks = int(dayStart(today).Sub(dayStart(created)).Hours()/24) / 7
			if weeks < 0 {
				weeks = 0
			}
		}
		if cadOK && weeks >= 1 && progress < 0.75 {
			return healthEntry("needs-attention", progress, fmt.Sprintf(
				"Behind cadence: %s expected verified flow; verified share %s.",
				asStr(n["cadence"]), pct0(progress)))
		}
		thriving := asStr(best["state"]) == "thriving" && progress >= 0.5
		if thriving {
			cadenceNote := ""
			if cadOK {
				cadenceNote = fmt.Sprintf(" meets the %s cadence", asStr(n["cadence"]))
			}
			return healthEntry("thriving", progress, fmt.Sprintf(
				"Thriving: verified progress %s%s.", pct0(progress), cadenceNote))
		}
		pressed := worst[asStr(best["state"])] >= worst["needs-attention"] ||
			(cadOK && weeks >= 1 && progress < 0.75)
		if progress >= 0.5 && !pressed {
			return healthEntry("stable", progress, fmt.Sprintf(
				"Stable: verified progress %s, no pressure.", pct0(progress)))
		}
		extra := ""
		if len(kids) > len(act) {
			extra = fmt.Sprintf(", %d paused", len(kids)-len(act))
		}
		return healthEntry("growing", progress, fmt.Sprintf(
			"%d/%d completed%s; latest: %s", nDone, len(subs), extra, asStr(best["explanation"])))
	}
	visit = func(n map[string]any) map[string]any {
		if got, ok := healths[asStr(n["id"])]; ok {
			return got
		}
		healths[asStr(n["id"])] = healthEntry("growing", 0.0, "…") // in-progress memo
		out := compute(n)
		healths[asStr(n["id"])] = out
		return out
	}
	for _, n := range sortedByID(nodes) {
		visit(n)
	}
	out := map[string]any{}
	for id, h := range healths {
		out[id] = h
	}
	return map[string]any{"nodes": out}
}

func sortedByID(nodes []map[string]any) []map[string]any {
	out := append([]map[string]any{}, nodes...)
	sort.Slice(out, func(i, j int) bool { return asStr(out[i]["id"]) < asStr(out[j]["id"]) })
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ---- graph/scene.py (G31-F/G + G34-N) ----

// grid is _grid: deterministic placement from md5(seed), bumping rows while
// the cell is taken, in sorted-component order.
func grid(seed string, layer int, taken map[[2]int]bool) (int, int) {
	sum := md5.Sum([]byte(seed))
	h := new(big.Int).SetBytes(sum[:])
	mod12 := big.NewInt(12)
	mod4 := big.NewInt(4)
	shifted := new(big.Int).Rsh(h, 6)
	x := int(new(big.Int).Mod(h, mod12).Int64())*52 + 12
	y := layer*96 + int(new(big.Int).Mod(shifted, mod4).Int64())*22
	for taken[[2]int{x, y}] {
		y += 40
	}
	taken[[2]int{x, y}] = true
	return x, y
}

func md5hex16(seed string) string {
	sum := md5.Sum([]byte(seed))
	return hex.EncodeToString(sum[:])[:16]
}

// SceneManifest is scene_manifest (G31-F/G): versioned scene manifest with
// deterministic layout and bounded components.
func SceneManifest(nodes, edges []map[string]any, mood, scope string, today time.Time,
	theme string, operations map[string]any) map[string]any {
	health := ProjectHealth(nodes, edges, today)["nodes"].(map[string]any)
	impact := DependencyImpact(nodes, edges, today)
	components := []any{}
	byNode := map[string]map[string]any{}
	for _, n := range nodes {
		byNode[asStr(n["id"])] = n
	}
	taken := map[[2]int]bool{}
	healthOf := func(id string) string {
		if h, ok := health[id].(map[string]any); ok && h != nil {
			return asStr(h["state"])
		}
		return "unknown"
	}
	// organization root: always present
	var org map[string]any
	for _, n := range nodes {
		if asStr(n["kind"]) == "organization" {
			org = n
			break
		}
	}
	if org != nil {
		x, y := grid(asStr(org["id"]), 0, taken)
		components = append(components, map[string]any{
			"type": "org", "ref": org["id"], "zone": "organization",
			"label": org["title"], "x": x, "y": y, "health": healthOf(asStr(org["id"])),
		})
	}
	// project workstations, bounded. Priority (5 most important) then id.
	projects := []map[string]any{}
	for _, n := range nodes {
		if asStr(n["kind"]) == "project" && asStr(n["status"]) != "archived" {
			projects = append(projects, n)
		}
	}
	sort.Slice(projects, func(i, j int) bool {
		pi, pj := priorityNum(projects[i]), priorityNum(projects[j])
		if pi != pj {
			return pi > pj
		}
		return asStr(projects[i]["id"]) < asStr(projects[j]["id"])
	})
	blockersByRef := map[string][]map[string]any{}
	for _, b := range impact["blockers"].([]any) {
		bm := b.(map[string]any)
		for _, ref := range bm["direct_ids"].([]string) {
			blockersByRef[ref] = append(blockersByRef[ref], bm)
		}
	}
	for _, p := range projects[:minInt(len(projects), stationCap)] {
		x, y := grid(asStr(p["id"]), 1, taken)
		act := Attention(p, today)
		dependencies := []string{}
		for _, b := range blockersByRef[asStr(p["id"])] {
			dependencies = append(dependencies, asStr(b["title"]))
		}
		sort.Strings(dependencies)
		outcomes := 0
		for _, e := range edges {
			if asStr(e["kind"]) == "evidence" && asStr(e["from_id"]) == asStr(p["id"]) {
				outcomes++
			}
		}
		for _, k := range nodes {
			if asStr(k["parent_id"]) == asStr(p["id"]) &&
				(asStr(k["status"]) == "done" || toBool(k["verified"])) {
				outcomes++
			}
		}
		blockedBy := any(nil)
		if len(dependencies) > 0 {
			blockedBy = dependencies
		}
		components = append(components, map[string]any{
			"type": "station", "ref": p["id"], "zone": "projects",
			"label": p["title"], "x": x, "y": y, "health": healthOf(asStr(p["id"])),
			"attention": asStr(act["state"]), "blocked_by": blockedBy, "outcomes": outcomes,
		})
	}
	if rest := len(projects) - minInt(len(projects), stationCap); rest > 0 {
		x, y := grid(scope+"-projects-summary", 1, taken)
		components = append(components, map[string]any{
			"type": "summary", "id": "summary-projects-" + scope, "bucket": "projects",
			"zone": "projects", "label": fmt.Sprintf("%d more projects", rest),
			"count": rest, "x": x, "y": y,
		})
	}
	// ideation: curious shows the seeds, focused/driven summarize
	ideas := []map[string]any{}
	for _, n := range nodes {
		if asStr(n["kind"]) == "idea" && asStr(n["status"]) == "active" {
			ideas = append(ideas, n)
		}
	}
	ideas = sortedByID(ideas)
	if mood == "curious" {
		for _, i := range ideas[:minInt(len(ideas), stationCap)] {
			x, y := grid(asStr(i["id"]), 2, taken)
			components = append(components, map[string]any{
				"type": "seed", "ref": i["id"], "zone": "ideation",
				"label": i["title"], "x": x, "y": y, "health": healthOf(asStr(i["id"])),
			})
		}
		if len(ideas) > stationCap {
			x, y := grid(scope+"-ideas-summary", 2, taken)
			components = append(components, map[string]any{
				"type": "summary", "id": "summary-ideas-" + scope, "bucket": "ideas",
				"zone": "ideation", "label": fmt.Sprintf("%d more ideas", len(ideas)-stationCap),
				"count": len(ideas) - stationCap, "x": x, "y": y,
			})
		}
	} else if len(ideas) > 0 {
		x, y := grid(scope+"-ideas-summary", 2, taken)
		components = append(components, map[string]any{
			"type": "summary", "id": "summary-ideas-" + scope, "bucket": "ideas",
			"zone": "ideation", "label": fmt.Sprintf(
				"%d ideas (curious reveals them)", len(ideas)),
			"count": len(ideas), "x": x, "y": y,
		})
	}
	// decisions + shared-impact: the bottleneck station the driven CHO needs
	if mood == "driven" {
		blockers, _ := impact["blockers"].([]any)
		for _, b := range blockers[:minInt(len(blockers), decisionCap)] {
			bm := b.(map[string]any)
			ref := asStr(bm["decision"])
			n := byNode[ref]
			if n == nil {
				continue
			}
			x, y := grid(ref, 3, taken)
			components = append(components, map[string]any{
				"type": "decision", "ref": ref, "zone": "decisions",
				"label": n["title"], "x": x, "y": y, "health": healthOf(ref),
				"directly_blocked":    bm["directly_blocked"],
				"downstream_affected": len(bm["downstream_affected"].([]string)),
			})
		}
		risks, _ := impact["risks"].([]any)
		if len(risks) > 0 {
			x, y := grid(scope+"-risks", 3, taken)
			components = append(components, map[string]any{
				"type": "summary", "id": "summary-risks-" + scope, "bucket": "risks",
				"zone": "decisions", "label": fmt.Sprintf("%d scheduling risks", len(risks)),
				"count": len(risks), "x": x, "y": y,
			})
		}
	}
	// attention components: what literally needs the CHO today (bounded)
	attentionN := 0
	for _, n := range sortedByID(nodes) {
		if attentionN >= attentionCap {
			break
		}
		act := Attention(n, today)
		if !toBool(act["requires_action"]) {
			continue
		}
		attentionN++
		x, y := grid(asStr(n["id"]), 4, taken)
		label := asStr(n["title"])
		if label == "" {
			label = asStr(n["id"])
		}
		components = append(components, map[string]any{
			"type": "attention", "ref": n["id"], "zone": "attention",
			"label": label, "x": x, "y": y, "attention": act["state"], "overdue": act["overdue"],
		})
	}
	// capabilities: verified only. Unverified = suggestion, never availability.
	caps := []map[string]any{}
	for _, n := range nodes {
		if asStr(n["kind"]) == "capability" {
			caps = append(caps, n)
		}
	}
	caps = sortedByID(caps)
	for _, n := range caps[:minInt(len(caps), stationCap)] {
		x, y := grid(asStr(n["id"]), 5, taken)
		availability := "suggestion"
		if asStr(n["status"]) == "archived" {
			availability = "unavailable"
		} else if toBool(n["verified"]) {
			availability = "verified"
		}
		components = append(components, map[string]any{
			"type": "capability", "ref": n["id"], "zone": "capability",
			"label": n["title"], "x": x, "y": y, "availability": availability,
		})
	}
	if len(caps) > stationCap {
		x, y := grid(scope+"-caps-summary", 5, taken)
		components = append(components, map[string]any{
			"type": "summary", "id": "summary-capabilities-" + scope, "bucket": "capabilities",
			"zone": "capability", "label": fmt.Sprintf("%d more capabilities", len(caps)-stationCap),
			"count": len(caps) - stationCap, "x": x, "y": y,
		})
	}
	maxUpdated := ""
	for _, n := range nodes {
		if asStr(n["updated_at"]) > maxUpdated {
			maxUpdated = asStr(n["updated_at"])
		}
	}
	// G34-N: real operational overlays — bounded additive chips carrying LIVE
	// office truth; positions stay seed-derived so the layout never regenerates.
	opsFP := "-"
	if operations != nil {
		board, _ := operations["budget_board"].(map[string]any)
		unverified := toInt64(board["unverified"])
		confirmed := toInt64(board["confirmed"])
		x, y := grid(scope+"-budget-board", 6, taken)
		components = append(components, map[string]any{
			"type": "summary", "id": "budget-board-" + scope, "bucket": "budget",
			"zone": "budget", "label": fmt.Sprintf(
				"Budget board: %d unverified obligations, %d confirmed", unverified, confirmed),
			"count": unverified + confirmed, "x": x, "y": y,
		})
		if indicator := asStr(operations["harness_indicator"]); indicator != "" {
			x, y := grid(scope+"-harness-indicator", 6, taken)
			components = append(components, map[string]any{
				"type": "harness", "id": "harness-indicator-" + scope,
				"zone": "capability", "label": indicator, "x": x, "y": y,
			})
		}
		blockers := toInt64(operations["decision_blockers"])
		if blockers != 0 {
			x, y := grid(scope+"-decision-blockers", 6, taken)
			components = append(components, map[string]any{
				"type": "summary", "id": "decision-blockers-" + scope, "bucket": "decisions",
				"zone": "decisions", "label": fmt.Sprintf(
					"%d decisions waiting on the CHO", blockers),
				"count": blockers, "x": x, "y": y,
			})
		}
		opsFP = fmt.Sprintf("%d|%d|%s|%d", unverified, confirmed,
			asStr(operations["harness_indicator"]), blockers)
	}
	revision := md5hex16(fmt.Sprintf("%s|%s|%d|%d|%s|%s",
		scope, mood, len(nodes), len(edges), maxUpdated, opsFP))
	typeSet := map[string]bool{}
	types := []string{}
	for _, c := range components {
		t := asStr(c.(map[string]any)["type"])
		if !typeSet[t] {
			typeSet[t] = true
			types = append(types, t)
		}
	}
	sort.Strings(types)
	freshness := any(nil)
	if maxUpdated != "" {
		freshness = maxUpdated
	}
	return map[string]any{
		"schema_version": 1, "scope": scope, "theme": theme, "layout_seed": 42,
		"scene_revision": revision, "policy": mood, "data_freshness": freshness,
		"types": types, "components": components,
	}
}

func priorityNum(n map[string]any) int64 {
	switch t := n["priority"].(type) {
	case int64:
		return t
	case float64:
		return int64(t)
	default:
		return 2 // python int(n.get("priority") or 2) — nil → 2 (0 → 2)
	}
}
