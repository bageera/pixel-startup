package reconcile

// Verbatim Go port of v1.8.x capabilities/schedules.py (G35-J/L2) and the
// context._verify_auth_refs helper it consumes (context.py:274-288). The J7
// contract: responsibilities are g35.schedule TaskStore rows; each due
// occurrence is ONE idempotent g35.occurrence row per (responsibility,
// period bucket); duplicate ticks never duplicate work; standing
// authorization is revalidated at every tick; no unbounded loops.

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"app/internal/pixel/orgstore"
)

// RequiredFields is schedules.py REQUIRED_FIELDS (18-35): the J7 contract,
// complete. Anything missing is REFUSED (no partially specified schedule).
var RequiredFields = []string{
	"name", "objective", "scope", "owner", "interval_minutes",
	"standing_authorization_ref", "permitted_sources", "permitted_operations",
	"freshness_policy", "inference_budget", "concurrency_allowed",
	"retry_limit", "missed_run_policy", "max_backlog", "notification_policy",
	"expected_evidence",
}

// intervalMinutes validates the interval per the GO-9 P1 mandate: missing,
// zero, negative, fractional and non-numeric values are an explicit refusal —
// never a panic (python would ZeroDivisionError on 0) and never a silently
// altered schedule.
func intervalMinutes(v any) (int, string) {
	if v == nil {
		return 0, "interval_minutes: required to be a positive integer"
	}
	switch t := v.(type) {
	case int:
		if t <= 0 {
			return 0, "interval_minutes: must be a positive integer"
		}
		return t, ""
	case int64:
		if t <= 0 {
			return 0, "interval_minutes: must be a positive integer"
		}
		return int(t), ""
	case float64:
		// JSON numbers decode as float64; 60.0 is legal, 60.5 is fractional
		if t <= 0 {
			return 0, "interval_minutes: must be a positive integer"
		}
		if t != math.Trunc(t) {
			return 0, "interval_minutes: fractional intervals are invalid"
		}
		return int(t), ""
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		if err != nil || n <= 0 {
			return 0, "interval_minutes: invalid numeric value"
		}
		return n, ""
	default:
		return 0, "interval_minutes: invalid type"
	}
}

// Bucket is _bucket (schedules.py:41-42).
func Bucket(ms int64, intervalMinutes int) int64 {
	return ms / int64(intervalMinutes*60_000)
}

// VerifyAuthRefs is context._verify_auth_refs: an authorization reference
// must resolve to a REAL recorded decision or existing task; forged or
// unresolvable refs are flagged false, never trusted.
func VerifyAuthRefs(db *orgstore.DB, refs []string) []map[string]any {
	out := make([]map[string]any, 0, len(refs))
	for _, ref := range refs {
		approved, _ := db.QueryOne(
			"SELECT approval_id FROM capability_approvals WHERE approval_id = ? AND status='approved'",
			ref)
		task, _ := orgstore.NewTaskStore(db).Get(ref)
		out = append(out, map[string]any{
			"ref": ref, "verified": approved != nil || task != nil})
	}
	return out
}

func nowMs() int64 { return time.Now().UnixMilli() }

// CreateResponsibility is create_responsibility (schedules.py:49-97).
func CreateResponsibility(db *orgstore.DB, spec map[string]any, nowMS int64) map[string]any {
	missing := []string{}
	for _, f := range RequiredFields {
		if spec[f] == nil {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		return map[string]any{"created": false,
			"reason": fmt.Sprintf("missing contract fields: %s", strings.Join(missing, ", "))}
	}
	scope := asStr(spec["scope"])
	if scope != "company" && scope != "household" {
		return map[string]any{"created": false, "reason": "scope must be company or household"}
	}
	auth := VerifyAuthRefs(db, []string{asStr(spec["standing_authorization_ref"])})
	if verified, _ := auth[0]["verified"].(bool); !verified {
		return map[string]any{"created": false,
			"reason": "standing authorization does not resolve (no task, no schedule)"}
	}
	interval, badInterval := intervalMinutes(spec["interval_minutes"])
	if badInterval != "" {
		return map[string]any{"created": false, "reason": badInterval}
	}
	name := asStr(spec["name"])
	objective := asStr(spec["objective"])
	sid := "sched." + orgstore.ShortHash(name+"|"+scope+"|"+objective, "")
	anchor := nowMS
	if anchor == 0 {
		anchor = nowMs()
	}
	timezone := "UTC"
	if spec["timezone"] != nil {
		timezone = asStr(spec["timezone"])
	}
	body := map[string]any{}
	for _, k := range RequiredFields {
		body[k] = spec[k]
	}
	body["timezone"] = timezone
	body["anchor_bucket"] = Bucket(anchor, interval)
	body["discovered_external"] = spec["discovered_external"] // J6: existing jobs recorded, never duplicated
	body["enabled"] = true
	body["expires_at"] = spec["expires_at"]
	body["revoked"] = false
	tasks := orgstore.NewTaskStore(db)
	if row, err := tasks.Get(sid); err == nil && row == nil {
		if _, err := tasks.Create(map[string]any{
			"task_id":           sid,
			"kind":              "g35.schedule",
			"objective":         fmt.Sprintf("%s: %s", name, truncate(objective, 80)),
			"operational_scope": scope,
			"requested_by":      "owner",
			"status":            "authorized",
			"correlation_id":    "recurring-responsibility",
			"payload":           map[string]any{"responsibility": body},
		}); err != nil {
			return map[string]any{"created": false, "reason": err.Error()}
		}
		return map[string]any{"created": true, "schedule_id": sid}
	}
	return map[string]any{"created": false, "reason": "already registered (stable identity)"}
}

func toInt(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case int:
		// go-native integers (test literals, computed ints) — the GO-9 P1
		// divide-by-zero: 60 arrived as int and decoded as 0
		return int64(t)
	case int32:
		return int64(t)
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

// SchedulesDB is _schedules (schedules.py:100-114).
func SchedulesDB(db *orgstore.DB) []map[string]any {
	out := []map[string]any{}
	rows, _ := db.Query("SELECT task_id, payload FROM tasks WHERE kind='g35.schedule'")
	for _, row := range rows {
		var block map[string]any
		if payload, ok := row["payload"].(string); ok {
			_ = json.Unmarshal([]byte(payload), &block)
		}
		if body, ok := block["responsibility"].(map[string]any); ok && body != nil {
			entry := map[string]any{"schedule_id": row["task_id"]}
			for k, v := range body {
				entry[k] = v
			}
			out = append(out, entry)
		}
	}
	return out
}

// LastOccurrence is _last_occurrence (schedules.py:117-129).
func LastOccurrence(db *orgstore.DB, sid string) map[string]any {
	row, _ := db.QueryOne(
		"SELECT task_id, payload, status FROM tasks WHERE kind='g35.occurrence'"+
			" AND json_extract(payload, '$.occurrence.schedule_id') = ?"+
			" ORDER BY json_extract(payload, '$.occurrence.bucket') DESC LIMIT 1",
		sid)
	if row == nil {
		return nil
	}
	payload := parseMap(row["payload"])
	occ, _ := payload["occurrence"].(map[string]any)
	if occ == nil {
		return nil
	}
	occ["task_id"] = row["task_id"]
	occ["status"] = row["status"]
	return occ
}

// Notify is notify (schedules.py:132-160): notification = a durable
// CHO-visible decision row kind g35.decision.
func Notify(db *orgstore.DB, responsibility map[string]any, event, detail string) string {
	name := asStr(responsibility["name"])
	nid := "notif." + orgstore.ShortHash(name+"|"+event+"|"+detail, "")
	audience := "unknown"
	if policy, ok := responsibility["notification_policy"].(map[string]any); ok {
		audience = asStr(policy["audience"])
	}
	tasks := orgstore.NewTaskStore(db)
	if row, err := tasks.Get(nid); err == nil && row == nil {
		if _, err := tasks.Create(map[string]any{
			"task_id":           nid,
			"kind":              "g35.decision",
			"objective":         fmt.Sprintf("[%s] %s: %s", audience, event, truncate(detail, 80)),
			"operational_scope": asStr(responsibility["scope"]),
			"requested_by":      "system.scheduler",
			"status":            "created",
			"correlation_id":    "recurring-responsibility",
			"payload":           map[string]any{"decision": map[string]any{"event": event, "detail": detail, "audience": audience}},
		}); err != nil {
			return nid
		}
	}
	return nid
}

func bucketISO(bucket int64, interval int) string {
	return time.UnixMilli(bucket*int64(interval)*60_000).UTC().Format("2006-01-02T15:04:05") + "+00:00"
}

// Tick is tick (schedules.py:163-263): one scheduler pass. For every
// enabled, authorized, on-schedule responsibility create EXACTLY ONE
// occurrence per due bucket (idempotent), apply the missed-run policy
// (latest bucket or bounded catch-up), never overlap executions unless the
// contract allows it. nowMS==0 uses the wall clock; the injected clock is
// how tests drive due buckets.
func Tick(db *orgstore.DB, nowMS int64) map[string]any {
	tasks := orgstore.NewTaskStore(db)
	created := []any{}
	skipped := []any{}
	notified := []any{}
	current := nowMS
	if current == 0 {
		current = nowMs()
	}
	for _, resp := range SchedulesDB(db) {
		sid := asStr(resp["schedule_id"])
		revoked, _ := resp["revoked"].(bool)
		enabled := true
		if v, present := resp["enabled"]; present {
			enabled = truthy(v) // python: not resp.get("enabled", True)
		}
		if revoked || !enabled {
			skipped = append(skipped, map[string]any{"schedule_id": sid, "reason": "revoked or disabled"})
			continue
		}
		if truthy(resp["expires_at"]) {
			exp, perr := parseISO(asStr(resp["expires_at"]))
			if perr != nil {
				skipped = append(skipped, map[string]any{"schedule_id": sid, "reason": "unparseable expiration"})
				continue
			}
			if nowMS != 0 && exp.UnixMilli() < nowMS {
				skipped = append(skipped, map[string]any{"schedule_id": sid, "reason": "expired"})
				continue
			}
		}
		auth := VerifyAuthRefs(db, []string{asStr(resp["standing_authorization_ref"])})
		if verified, _ := auth[0]["verified"].(bool); !verified {
			nid := Notify(db, resp, "standing_authorization_missing",
				fmt.Sprintf("%s cannot run; the recorded decision no longer resolves", sid))
			notified = append(notified, nid)
			skipped = append(skipped, map[string]any{"schedule_id": sid, "reason": "standing authorization missing"})
			continue
		}
		interval, badInterval := intervalMinutes(resp["interval_minutes"])
		if badInterval != "" {
			// a persisted corrupt interval is skipped with an honest reason,
			// never a scheduler-wide panic
			skipped = append(skipped, map[string]any{
				"schedule_id": sid, "reason": badInterval})
			continue
		}
		currentBucket := current / int64(interval*60_000)
		maxBacklog := toInt(resp["max_backlog"])
		if maxBacklog == 0 { // python: resp.get("max_backlog") or 1
			maxBacklog = 1
		}
		missed, ok := resp["missed_run_policy"].(string)
		if !ok {
			missed = "latest_only"
		}
		last := LastOccurrence(db, sid)
		lastBucket := toInt(resp["anchor_bucket"]) - 1
		var lastStatus string
		if last != nil {
			lastBucket = toInt(last["bucket"])
			lastStatus = asStr(last["status"])
		}
		start := lastBucket + 1
		if start < toInt(resp["anchor_bucket"]) {
			start = toInt(resp["anchor_bucket"])
		}
		dueBuckets := []int64{}
		for b := start; b <= currentBucket; b++ {
			dueBuckets = append(dueBuckets, b)
		}
		if len(dueBuckets) == 0 {
			continue
		}
		if missed == "latest_only" || missed == "skip" || missed == "skip_missed" {
			dueBuckets = dueBuckets[len(dueBuckets)-1:]
		} else { // bounded catch-up
			if len(dueBuckets) > int(maxBacklog) {
				dueBuckets = dueBuckets[len(dueBuckets)-int(maxBacklog):]
			}
		}
		inFlightStatus := map[string]bool{
			"created": true, "authorized": true, "dispatched": true,
			"running": true, "waiting": true,
		}
		active := last != nil && inFlightStatus[lastStatus]
		for _, bucket := range dueBuckets {
			oid := "occ." + orgstore.ShortHash(fmt.Sprintf("%s|%d", sid, bucket), "")
			if row, err := tasks.Get(oid); err == nil && row != nil {
				continue // duplicate scheduler tick: same bucket -> same row
			}
			if active && !toBool(resp["concurrency_allowed"]) && bucket == currentBucket {
				skipped = append(skipped, map[string]any{"schedule_id": sid,
					"reason": "previous occurrence still in flight (contract forbids overlap)"})
				continue
			}
			if _, err := tasks.Create(map[string]any{
				"task_id":           oid,
				"kind":              "g35.occurrence",
				"objective":         fmt.Sprintf("%s occurrence bucket %d", asStr(resp["name"]), bucket),
				"operational_scope": resp["scope"],
				"requested_by":      "system.scheduler",
				"status":            "created",
				"correlation_id":    fmt.Sprintf("recurring:%s", sid),
				"payload": map[string]any{"occurrence": map[string]any{
					"schedule_id":                     sid,
					"bucket":                          bucket,
					"bucket_iso":                      bucketISO(bucket, interval),
					"standing_authorization_ref":      resp["standing_authorization_ref"],
					"standing_authorization_verified": auth[0]["verified"],
					"permitted_sources":               resp["permitted_sources"],
					"permitted_operations":            resp["permitted_operations"],
					"freshness_policy":                resp["freshness_policy"],
					"inference_budget":                resp["inference_budget"],
					"retry_limit":                     resp["retry_limit"],
					"expected_evidence":               resp["expected_evidence"],
					"discovered_external":             resp["discovered_external"],
				}},
			}); err != nil {
				continue
			}
			created = append(created, oid)
			active = false // the just-created occurrence owns the lane
		}
	}
	return map[string]any{"occurrences": created, "skipped": skipped, "notifications": notified}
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

// parseISO mirrors datetime.fromisoformat(str(x).replace("Z", "+00:00")).
// ponytail: python also accepts naive stamps; v1 always stores offset-stamped
// values, so RFC3339 (+ fallback for missing seconds offset) is the ceiling.
func parseISO(s string) (time.Time, error) {
	s = strings.ReplaceAll(s, "Z", "+00:00")
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01-02T15:04:05", s); err == nil {
		return t, nil
	}
	return time.Parse("2006-01-02", s)
}

// SetEnabled is set_enabled (schedules.py:266-278).
func SetEnabled(db *orgstore.DB, scheduleID string, enabled bool) map[string]any {
	tasks := orgstore.NewTaskStore(db)
	row, err := tasks.Get(scheduleID)
	if err != nil || row == nil {
		return map[string]any{"ok": false, "reason": "unknown schedule"}
	}
	payload := parseMap(row["payload"])
	body, ok := payload["responsibility"].(map[string]any)
	if !ok {
		return map[string]any{"ok": false, "reason": "unknown schedule"}
	}
	body["revoked"] = !enabled
	body["enabled"] = enabled
	_, _ = tasks.Attach(scheduleID, payload, "")
	return map[string]any{"ok": true, "schedule_id": scheduleID, "revoked": body["revoked"]}
}

// ScheduledView is scheduled_view (schedules.py:281-308): L2 scheduled-work
// visibility rows (upcoming/next/last/current).
func ScheduledView(db *orgstore.DB) []map[string]any {
	out := []map[string]any{}
	inFlight := map[string]bool{
		"created": true, "authorized": true, "dispatched": true, "running": true, "waiting": true,
	}
	for _, resp := range SchedulesDB(db) {
		last := LastOccurrence(db, asStr(resp["schedule_id"]))
		current := ""
		if last != nil && inFlight[asStr(last["status"])] {
			current = asStr(last["task_id"])
		}
		revoked := false
		if v, ok := resp["revoked"].(bool); ok {
			revoked = v
		}
		var lastBucket any
		var lastStatus any = "never-run"
		if last != nil {
			lastBucket = last["bucket"]
			lastStatus = last["status"]
		}
		out = append(out, map[string]any{
			"schedule_id":                resp["schedule_id"],
			"name":                       resp["name"],
			"objective":                  resp["objective"],
			"scope":                      resp["scope"],
			"interval_minutes":           resp["interval_minutes"],
			"standing_authorization_ref": resp["standing_authorization_ref"],
			"last_occurrence_bucket":     lastBucket,
			"last_occurrence_status":     lastStatus,
			"currently_executing":        nilIfEmpty(current),
			"inference_budget":           resp["inference_budget"],
			"revoked":                    revoked,
			"discovered_external":        resp["discovered_external"],
		})
	}
	return out
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
