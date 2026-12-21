package collect

// EOL-1C (docs/EOL-1.md): harness-native mailbox collection over the EXISTING
// transport seam. Snapshot paths and transport-specific behavior live inside
// this adapter; no caller above sees a hermes-specific branch (invariant 0.1).
// The harness owns credential resolution and native execution (EOL-1B): the
// transport receives no passwords and the snapshot document carries none.
//
// Snapshot file contract (one file per mailbox identity, written by the
// harness under its own home):
//   {"identity":"mbx.<platform>.<slug>", "harness":"hermes",
//    "collected_at":"<iso>", "mailbox_scope":"company"|"household",
//    "state":"collected", "messages":[{"id","subject","from","thread_id",
//    "collected_at","body"?}]}
// Messages are untrusted DATA (EOL-1D): rendered heads/bodies only, never
// policy or task-wiring inputs.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"app/internal/pixel/negotiation"
)

// MailboxSource is one harness-backed mailbox collection source.
type MailboxSource struct {
	Harness string // provenance label (who owns execution + credentials)
	Home    string // snapshot root (the harness's own home)
}

// snapshotDoc is the parsed snapshot file.
type snapshotDoc struct {
	Identity     string           `json:"identity"`
	Harness      string           `json:"harness"`
	CollectedAt  string           `json:"collected_at"`
	MailboxScope string           `json:"mailbox_scope"`
	State        string           `json:"state"`
	Messages     []map[string]any `json:"messages"`
}

const (
	// DefaultSnapshotFreshSeconds is the freshness window; a snapshot older
	// than this is honest STALE evidence, never a verified-empty mailbox.
	DefaultSnapshotFreshSeconds = 900
	// DefaultSnapshotMaxBytes bounds the file (bounded collection contract).
	DefaultSnapshotMaxBytes = 2 << 20
	// DefaultSnapshotMaxMessages bounds the message count per snapshot.
	DefaultSnapshotMaxMessages = 200
)

var snapshotIdentityRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,120}$`)

func clipStr(s string, n int) string { return clip(s, n) }

// snapshotPath resolves the snapshot file for an identity. The identity is
// charset-validated first — path traversal never reaches this join.
func snapshotPath(home, identity string) string {
	return filepath.Join(home, "runtime", "mail", identity+".json")
}

// snapshotSource resolves the harness source for an identity (nil = legacy
// env-account path).
func (a *EmailInboxAdapter) snapshotSource(identity string) (MailboxSource, bool) {
	if a == nil || a.MailboxSources == nil || identity == "" {
		return MailboxSource{}, false
	}
	src, ok := a.MailboxSources[identity]
	if !ok || !snapshotIdentityRe.MatchString(identity) {
		return MailboxSource{}, false
	}
	return src, true
}

// readSnapshot validates identity, provenance, freshness, scope and size.
// It returns doc + "fresh"|"stale"; state labels the collected_at verdict and
// error only means "unusable" (missing/mismatched/oversized/unparseable).
func (a *EmailInboxAdapter) readSnapshot(src MailboxSource, identity string) (*snapshotDoc, string, error) {
	freshSeconds := a.FreshnessSeconds
	if freshSeconds <= 0 {
		freshSeconds = DefaultSnapshotFreshSeconds
	}
	maxBytes := a.MaxSnapshotBytes
	if maxBytes <= 0 {
		maxBytes = DefaultSnapshotMaxBytes
	}
	maxMessages := a.MaxSnapshotMessages
	if maxMessages <= 0 {
		maxMessages = DefaultSnapshotMaxMessages
	}
	now := a.snapshotNow()
	path := snapshotPath(src.Home, identity)
	st, err := os.Stat(path)
	if err != nil {
		return nil, "missing", nil // not-yet-collected: honest absence, not an error
	}
	if st.Size() > maxBytes {
		return nil, "missing", newFail("snapshot exceeds %d bytes", maxBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, "missing", newFail("snapshot unreadable: %v", err)
	}
	var doc snapshotDoc
	if json.Unmarshal(raw, &doc) != nil {
		return nil, "missing", newFail("snapshot is not a valid document")
	}
	if doc.Identity != identity {
		return nil, "missing", newFail("snapshot identity mismatch: %s", doc.Identity)
	}
	if doc.Harness != src.Harness {
		return nil, "missing", newFail("snapshot provenance mismatch: %s", doc.Harness)
	}
	if doc.State != "collected" {
		return nil, "missing", newFail("snapshot state not collected: %s", doc.State)
	}
	if doc.MailboxScope != "" && doc.MailboxScope != "company" && doc.MailboxScope != "household" {
		return nil, "missing", newFail("snapshot scope invalid: %s", doc.MailboxScope)
	}
	if doc.CollectedAt == "" {
		return nil, "missing", newFail("snapshot carries no freshness stamp")
	}
	if len(doc.Messages) > maxMessages {
		return nil, "missing", newFail("snapshot exceeds %d messages", maxMessages)
	}
	if collected, perr := parseISOTime(doc.CollectedAt); perr != nil {
		return nil, "missing", newFail("snapshot freshness stamp unparseable")
	} else if now, nerr := parseISOTime(now); nerr == nil &&
		int64(now.Sub(collected).Seconds()) > int64(freshSeconds) {
		return &doc, "stale", nil
	}
	return &doc, "fresh", nil
}

// parseISOTime: ISO stamps (offset-stamped, v1 contract); tolerant fallbacks.
func parseISOTime(s string) (time.Time, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), "Z", "+00:00")
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse("2006-01-02T15:04:05", s); err == nil {
		return t, nil
	}
	return time.Parse("2006-01-02", s)
}

// HarnessPolicyCheck is the policy-readiness judgment for a harness-native
// mailbox (EOL-1C/1D): validated snapshot evidence + recorded mailbox
// authorization for the POLICY scope. Authority labels alone establish
// nothing (EOL-1B). Returns false (not a harness mailbox) so the legacy
// credential gates stay byte-identical.
func HarnessPolicyCheck(inbox EmailInbox, account, scope string) (bool, error) {
	h, ok := inbox.(*EmailInboxAdapter)
	if !ok {
		return false, nil
	}
	src, known := h.snapshotSource(account)
	if !known {
		return false, nil
	}
	doc, _, uerr := h.readSnapshot(src, account)
	if uerr != nil {
		return false, uerr
	}
	if doc == nil {
		return false, newFail("no snapshot reported by the harness yet")
	}
	if doc.MailboxScope != "" && doc.MailboxScope != scope {
		return false, newFail(
			"mailbox snapshot is %s-scoped; %s policy refused (scope is never auto-activated)",
			doc.MailboxScope, scope)
	}
	if h.MailboxAuthorized == nil {
		return false, newFail("no mailbox authorization mechanism registered")
	}
	if !h.MailboxAuthorized(account, doc.MailboxScope) {
		return false, newFail("mailbox not authorized for %s collection", scope)
	}
	return true, nil
}

func (a *EmailInboxAdapter) snapshotNow() string {
	if a.Now != nil {
		return a.Now()
	}
	return Now()
}

// snapshotList renders the check leg from the snapshot document.
func (a *EmailInboxAdapter) snapshotList(identity string, lim int) map[string]any {
	src, _ := a.snapshotSource(identity)
	doc, state, uerr := a.readSnapshot(src, identity)
	// absence first: no snapshot means no content exists to protect — the
	// honest state is "not_collected" (nothing is fabricated)
	nowTs := a.snapshotNow()
	if doc == nil && state == "missing" && uerr == nil {
		result := map[string]any{"state": "not_collected", "messages": []map[string]any{}}
		return map[string]any{"supported": true, "kind": "email.check",
			"result": result, "checked_at": nowTs, "transport": "snapshot"}
	}
	checked := map[string]any{"checked_at": nowTs, "transport": "snapshot"}
	result := map[string]any{}
	if uerr != nil {
		result["error"] = uerr.Error()
		return map[string]any{"supported": true, "kind": "email.check",
			"result": result, "checked_at": checked["checked_at"], "transport": checked["transport"]}
	}
	// 1D: mailbox-level authorization revalidates before ANY snapshot content
	// (heads included) leaves the adapter.
	if a.MailboxAuthorized != nil {
		scope := ""
		if doc != nil {
			scope = doc.MailboxScope
		}
		if !a.MailboxAuthorized(identity, scope) {
			result["error"] = "mailbox not authorized for content retrieval"
			return map[string]any{"supported": true, "kind": "email.check",
				"result": result, "checked_at": checked["checked_at"], "transport": checked["transport"]}
		}
	} else {
		result["error"] = "no mailbox authorization mechanism registered"
		return map[string]any{"supported": true, "kind": "email.check",
			"result": result, "checked_at": checked["checked_at"], "transport": checked["transport"]}
	}
	// render bounded message heads (sorted by id for determinism)
	heads := []map[string]any{}
	for _, m := range doc.Messages {
		id := asString(m["id"])
		if id == "" {
			continue
		}
		heads = append(heads, map[string]any{
			"id": id, "subject": clip(asString(m["subject"]), 160),
			"from":         clip(asString(m["from"]), 120),
			"thread_id":    clip(asString(m["thread_id"]), 80),
			"collected_at": clip(asString(m["collected_at"]), 40),
		})
	}
	sortHeadIDs(heads)
	result["state"] = "collected"
	result["snapshot_state"] = state
	if state == "stale" {
		result["error"] = fmt.Sprintf("snapshot stale (collected_at %s); refresh before content retrieval", doc.CollectedAt)
	}
	result["stale"] = state == "stale"
	result["collected_at"] = doc.CollectedAt
	result["mailbox_scope"] = doc.MailboxScope
	result["verified_empty"] = state == "fresh" && len(heads) == 0
	if lim > 0 && len(heads) > lim {
		heads = heads[:lim]
	}
	result["emails"] = heads
	result["count"] = len(heads)
	return map[string]any{"supported": true, "kind": "email.check",
		"result": result, "checked_at": checked["checked_at"], "transport": checked["transport"]}
}

func sortHeadIDs(heads []map[string]any) {
	for i := 1; i < len(heads); i++ {
		for j := i; j > 0 && asString(heads[j]["id"]) < asString(heads[j-1]["id"]); j-- {
			heads[j], heads[j-1] = heads[j-1], heads[j]
		}
	}
}

// snapshotRead is the harness-native content leg: one message body by id,
// fresh + mailbox-authorized only; never marks anything seen.
func (a *EmailInboxAdapter) snapshotRead(identity, messageID string) map[string]any {
	src, _ := a.snapshotSource(identity)
	now := a.snapshotNow()
	respond := func(result map[string]any) map[string]any {
		return map[string]any{"supported": true, "kind": "email.read",
			"result": result, "checked_at": now, "transport": "snapshot"}
	}
	doc, state, uerr := a.readSnapshot(src, identity)
	if uerr != nil {
		return respond(map[string]any{"error": uerr.Error()})
	}
	if doc == nil {
		return respond(map[string]any{"error": "no snapshot reported by the harness yet"})
	}
	if a.MailboxAuthorized == nil || !a.MailboxAuthorized(identity, doc.MailboxScope) {
		return respond(map[string]any{"error": "mailbox not authorized for content retrieval"})
	}
	if state == "stale" {
		return respond(map[string]any{"error": fmt.Sprintf("snapshot stale (collected_at %s); refresh before content retrieval", doc.CollectedAt)})
	}
	for _, m := range doc.Messages {
		if asString(m["id"]) == messageID {
			return respond(map[string]any{
				"message": map[string]any{
					"id":           asString(m["id"]),
					"subject":      clip(asString(m["subject"]), 200),
					"from":         clip(asString(m["from"]), 160),
					"thread_id":    clip(asString(m["thread_id"]), 80),
					"collected_at": clip(asString(m["collected_at"]), 40),
					"body":         clip(asString(m["body"]), 100<<10),
				}, "mailbox_scope": doc.MailboxScope, "state": "collected"})
		}
	}
	return respond(map[string]any{"error": "message not in snapshot"})
}

// HarnessMailSources builds the snapshot source map from any live harness
// probe carrying the platform_* vocabulary (1A facets). Future harnesses
// qualify by probe shape — no hermes-specific branch above this constructor.
func HarnessMailSources() map[string]MailboxSource {
	sources := map[string]MailboxSource{}
	for name, ad := range negotiation.NegotiationAdapters() {
		var probe map[string]any
		switch a := ad.(type) {
		case negotiation.HermesAdapter:
			probe = a.Probe()
		default:
			continue
		}
		home := asString(probe["home"])
		if home == "" {
			continue
		}
		for _, raw := range negotiation.MailboxIdentities(name, probe) {
			row, _ := raw.(map[string]any)
			if row == nil {
				continue
			}
			identity := asString(row["identity"])
			if identity == "" {
				continue
			}
			sources[identity] = MailboxSource{
				Harness: asString(row["harness"]), Home: home}
		}
	}
	return sources
}
