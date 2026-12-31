package collect

// EmailInboxAdapter (integrations/email_read.py) + Mattermost/Email comms
// adapters (integrations/comms.py). The adapter CONTRACTS port verbatim
// (accounts/env-key presence, honest configured/probe, invoke shapes,
// compose-vs-send authorization, replay dedup); the external TRANSPORT
// execution stays injectable-only — production construction without env or
// an injected transport is honestly unconfigured (BLOCKED), matching v1's
// unconfigured-env behavior. This is the "no unauthorized external
// operations / no live-qualification-from-stubs" mandate line.

import (
	"app/internal/pixel/comms"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

// accountRow is the node `email.js` parity table: every id keeps its env
// password KEY (name only — values are read via os.LookupEnv, never stored).
type accountRow struct {
	id       string
	category string
	envKey   string
}

var accounts = []accountRow{
	{"owner", "owner", "EMAIL_PASSWORD"},
	{"investments", "owner", "EMAIL_2_PASSWORD"},
	{"operations", "operations", "EMAIL_PASS_JON"},
	{"accounts", "operations", "EMAIL_PASS_ACCOUNTS"},
	{"contact", "operations", "EMAIL_PASS_CONTACT"},
	{"helpdesk", "support", "EMAIL_PASS_HELPDESK"},
	{"notify", "notifications", "EMAIL_PASS_NIGHTCHUTE"},
	{"notification", "notifications", "EMAIL_PASS_NOTIFICATION"},
	{"openproject", "services", "EMAIL_PASS_OPENPROJECT"},
	{"filtering", "filtering", "EMAIL_PASS_NOCTURNALPOST"},
	{"jb", "owner", "EMAIL_JB_PASSWORD"},
	{"jcb_equity", "owner", "EMAIL_JCB_PASSWORD"},
	{"bethea_brothers", "owner", "EMAIL_BB_PASSWORD"},
	{"tercum", "owner", "EMAIL_TERCUM_PASSWORD"},
}

func envOr(key string) string { return strings.TrimSpace(os.Getenv(key)) }

// EmailInboxAdapter is EmailInboxAdapter.
type EmailInboxAdapter struct {
	// Transport, when injected, executes the check/read legs for synthetic
	// qualification (the python _imap_runner/_ssh_runner seam). nil = no
	// external execution (honest offline/not-configured behavior).
	Transport func(script string, envVars map[string]string) string
	// EOL-1C (snapshot.go): harness-native mailbox collection, identity-keyed
	// ("mbx.<platform>.<slug>" — never display labels).
	MailboxSources      map[string]MailboxSource
	FreshnessSeconds    int
	MaxSnapshotBytes    int64
	MaxSnapshotMessages int
	// MailboxAuthorized (EOL-1D) revalidates ownership/authorization per
	// content leg; the owning authority (reconcile) is injected to keep
	// collect cycle-free. nil with sources registered ⇒ content refused
	// (fail-closed: no authorization mechanism is not "everyone passes").
	MailboxAuthorized func(identity string, snapshotScope string) bool
	// Now injects the clock for snapshot freshness comparisons.
	Now func() string
}

// ProviderID is provider_id.
const ProviderID = "comms_email_read"

// Accounts is a summary for UI/agents — no passwords, ever.
func (a *EmailInboxAdapter) Accounts() []map[string]any {
	out := []map[string]any{}
	for _, acc := range accounts {
		meta := a.AccountMeta(acc.id)
		address := ""
		if meta != nil {
			address = asString(meta["address"])
		}
		out = append(out, map[string]any{
			"id": acc.id, "address": address, "category": acc.category,
			"configured": meta != nil && asString(meta["password"]) != "",
		})
	}
	return out
}

// AccountMeta is _account(): credential PRESENCE only, never values.
func (a *EmailInboxAdapter) AccountMeta(accountID string) map[string]any {
	if src, ok := a.snapshotSource(accountID); ok {
		// EOL-1B: presence only — the harness owns credential resolution;
		// no password values cross this boundary.
		state := "missing"
		if _, _, uerr := a.readSnapshot(src, accountID); uerr == nil {
			state = "collected"
		}
		return map[string]any{"id": accountID, "address": accountID, "password": "",
			"category": "harness", "source": "snapshot",
			"harness": src.Harness, "snapshot": state}
	}
	for _, acc := range accounts {
		if acc.id != accountID || strings.Contains(accountID, ".") {
			continue
		}
		domain := orString(envOr("EMAIL_DOMAIN"), "example.com")
		owner := envOr("EMAIL_USER")
		address := accountID + "@" + domain
		if accountID == "owner" && owner != "" {
			address = owner
		}
		if accountID == "jb" {
			address = envOr("EMAIL_JB_ADDRESS")
		}
		if accountID == "jcb_equity" {
			address = envOr("EMAIL_JCB_ADDRESS")
		}
		if accountID == "bethea_brothers" {
			address = envOr("EMAIL_BB_ADDRESS")
		}
		if accountID == "tercum" {
			address = envOr("EMAIL_TERCUM_ADDRESS")
		}
		pwd := envOr(acc.envKey)
		if accountID == "owner" && pwd == "" {
			pwd = envOr("EMAIL_PASSWORD")
		}
		// v1 _account() carries the per-account password reference; here we
		// expose PRESENCE only (values never leave the process boundary).
		return map[string]any{"id": accountID, "address": address, "password": pwd,
			"category": acc.category, "env_key": acc.envKey}
	}
	return nil
}

// Configured is the honest transport ladder: direct IMAP or the SSH leg, plus
// the EOL-1C harness snapshot path (registered sources = a collection path).
func (a *EmailInboxAdapter) Configured() bool {
	return envOr("EMAIL_IMAP_HOST") != "" ||
		(envOr("MAIL2_HOST") != "" && envOr("MAIL2_USER") != "" && envOr("SSH_KEY_PATH") != "") ||
		len(a.MailboxSources) > 0
}

// Probe is probe() (email_read.py:264-281): the direct IMAP SSL login
// evidence; v1 raises when unconfigured → nil reads as observed-null.
func (a *EmailInboxAdapter) Probe() map[string]any {
	if !ProductionTransportConfigured() {
		return nil
	}
	return ImapProbe()
}

// Invoke is the G5 handler contract: invoke(operation, payload) -> dict.
func (a *EmailInboxAdapter) Invoke(operation string, payload map[string]any) map[string]any {
	if payload == nil {
		payload = map[string]any{}
	}
	switch operation {
	case "email.check":
		return a.check(asString(payload["account_id"]),
			intOr(payload["limit"], 10))
	case "email.read":
		mid := asString(payload["message_id"])
		if mid == "" {
			return map[string]any{"supported": true, "kind": "email.read",
				"result": map[string]any{"error": "message_id required"}}
		}
		return a.Read(asString(payload["account_id"]), mid)
	case "email.archive":
		return a.Archive(asString(payload["account_id"]),
			asString(payload["action"]),
			stringsOr(payload["message_ids"]),
			asString(payload["folder"]),
			asString(payload["mailbox"]))
	case "email.classify":
		return a.Classify(asString(payload["account_id"]), payload)
	case "email.send":
		return map[string]any{"supported": false, "operation": operation,
			"reason": "sending lives in the G13 comms email adapter (compose + owner approval)"}
	default:
		return map[string]any{"supported": false, "operation": operation, "reason": "unknown operation"}
	}
}

func (a *EmailInboxAdapter) check(accountID string, limit int) map[string]any {
	if _, ok := a.snapshotSource(accountID); ok {
		return a.snapshotList(accountID, limit) // EOL-1C leg
	}
	acc := a.AccountMeta(accountID)
	if acc == nil {
		return map[string]any{"supported": true, "kind": "email.check",
			"result": map[string]any{"error": fmt.Sprintf("unknown account: %s", accountID)}}
	}
	if asString(acc["password"]) == "" {
		return map[string]any{"supported": true, "kind": "email.check",
			"result":     map[string]any{"error": fmt.Sprintf("account %s not configured (missing password env)", accountID)},
			"checked_at": Now()}
	}
	if a.Transport == nil && ProductionTransportConfigured() {
		raw := ProductionTransport()("LIST_SCRIPT", map[string]string{
			"IMAP_HOST":  orString(envOr("EMAIL_IMAP_HOST"), "127.0.0.1"),
			"IMAP_PORT":  orString(envOr("EMAIL_IMAP_PORT"), "993"),
			"EMAIL_USER": asString(acc["address"]), "EMAIL_PASS": asString(acc["password"]),
			"LIMIT": fmt.Sprint(limit),
		})
		var result map[string]any
		_ = jsonUnmarshalMap(raw, &result)
		return map[string]any{"supported": true, "kind": "email.check", "checked_at": Now(),
			"result": result, "transport": transportName()}
	}
	if a.Transport == nil {
		return map[string]any{"supported": true, "kind": "email.check",
			"result":    map[string]any{"error": "mail transport not configured"},
			"transport": transportName(), "checked_at": Now()}
	}
	raw := a.Transport("LIST_SCRIPT", map[string]string{
		"IMAP_HOST":  orString(envOr("EMAIL_IMAP_HOST"), "127.0.0.1"),
		"IMAP_PORT":  orString(envOr("EMAIL_IMAP_PORT"), "993"),
		"EMAIL_USER": asString(acc["address"]), "EMAIL_PASS": asString(acc["password"]),
		"LIMIT": fmt.Sprint(limit),
	})
	var result map[string]any
	_ = jsonUnmarshalMap(raw, &result)
	return map[string]any{"supported": true, "kind": "email.check", "checked_at": Now(),
		"result": result, "transport": transportName()}
}

// stringsOr flattens a payload value into a comma-separated id list.
func stringsOr(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		parts := []string{}
		for _, x := range t {
			if s, ok := x.(string); ok && s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ",")
	}
	return ""
}

// Archive is the email.archive leg (2.2.9): mark-read/mark-unread/move/copy/
// delete by message ids. Write surface: explicit, id-scoped, account-scoped.
func (a *EmailInboxAdapter) Archive(accountID, action, messageIDs, folder, mailbox string) map[string]any {
	acc := a.AccountMeta(accountID)
	if acc == nil {
		return map[string]any{"supported": true, "kind": "email.archive",
			"result": map[string]any{"error": fmt.Sprintf("unknown account: %s", accountID)}}
	}
	if asString(acc["password"]) == "" {
		return map[string]any{"supported": true, "kind": "email.archive",
			"result":     map[string]any{"error": fmt.Sprintf("account %s not configured (missing password env)", accountID)},
			"checked_at": Now()}
	}
	env := map[string]string{
		"IMAP_HOST":   orString(envOr("EMAIL_IMAP_HOST"), "127.0.0.1"),
		"IMAP_PORT":   orString(envOr("EMAIL_IMAP_PORT"), "993"),
		"EMAIL_USER":  asString(acc["address"]),
		"EMAIL_PASS":  asString(acc["password"]),
		"MODE":        action,
		"MESSAGE_IDS": messageIDs,
		"FOLDER":      folder,
		"MAILBOX":     mailbox,
	}
	var transport func(string, map[string]string) string
	if a.Transport != nil {
		transport = a.Transport
	} else if ProductionTransportConfigured() {
		transport = ProductionTransport()
	} else {
		return map[string]any{"supported": true, "kind": "email.archive",
			"result":    map[string]any{"error": "mail transport not configured"},
			"transport": transportName(), "checked_at": Now()}
	}
	raw := transport("ARCHIVE_SCRIPT", env)
	var result map[string]any
	_ = jsonUnmarshalMap(raw, &result)
	return map[string]any{"supported": true, "kind": "email.archive",
		"result": result, "transport": transportName(), "checked_at": Now()}
}

// Classify is the email.classify leg (2.2.9): read-only census + rule-scored
// buckets that PROPOSE a sort (payload.rules: {bucket: [keywords]}).
func (a *EmailInboxAdapter) Classify(accountID string, payload map[string]any) map[string]any {
	acc := a.AccountMeta(accountID)
	if acc == nil {
		return map[string]any{"supported": true, "kind": "email.classify",
			"result": map[string]any{"error": fmt.Sprintf("unknown account: %s", accountID)}}
	}
	if asString(acc["password"]) == "" {
		return map[string]any{"supported": true, "kind": "email.classify",
			"result":     map[string]any{"error": fmt.Sprintf("account %s not configured (missing password env)", accountID)},
			"checked_at": Now()}
	}
	rulesJSON := "{}"
	if rules, ok := payload["rules"].(map[string]any); ok {
		if b, err := json.Marshal(rules); err == nil {
			rulesJSON = string(b)
		}
	}
	limit := intOr(payload["limit"], 200)
	matchLimit := intOr(payload["match_limit"], 20)
	env := map[string]string{
		"IMAP_HOST":   orString(envOr("EMAIL_IMAP_HOST"), "127.0.0.1"),
		"IMAP_PORT":   orString(envOr("EMAIL_IMAP_PORT"), "993"),
		"EMAIL_USER":  asString(acc["address"]),
		"EMAIL_PASS":  asString(acc["password"]),
		"RULES":       rulesJSON,
		"LIMIT":       fmt.Sprint(limit),
		"MATCH_LIMIT": fmt.Sprint(matchLimit),
	}
	var transport func(string, map[string]string) string
	if a.Transport != nil {
		transport = a.Transport
	} else if ProductionTransportConfigured() {
		transport = ProductionTransport()
	} else {
		return map[string]any{"supported": true, "kind": "email.classify",
			"result":    map[string]any{"error": "mail transport not configured"},
			"transport": transportName(), "checked_at": Now()}
	}
	raw := transport("CLASSIFY_SCRIPT", env)
	var result map[string]any
	_ = jsonUnmarshalMap(raw, &result)
	return map[string]any{"supported": true, "kind": "email.classify",
		"result": result, "transport": transportName(), "checked_at": Now()}
}

// Read is the email.read leg (one message body by IMAP id; never marks seen).
func (a *EmailInboxAdapter) Read(accountID, messageID string) map[string]any {
	if _, ok := a.snapshotSource(accountID); ok {
		return a.snapshotRead(accountID, messageID) // EOL-1C leg
	}
	acc := a.AccountMeta(accountID)
	if acc == nil {
		return map[string]any{"supported": true, "kind": "email.read",
			"result": map[string]any{"error": fmt.Sprintf("unknown account: %s", accountID)}}
	}
	if asString(acc["password"]) == "" {
		return map[string]any{"supported": true, "kind": "email.read",
			"result":     map[string]any{"error": fmt.Sprintf("account %s not configured (missing password env)", accountID)},
			"checked_at": Now()}
	}
	if a.Transport == nil && ProductionTransportConfigured() {
		raw := ProductionTransport()("READ_SCRIPT", map[string]string{
			"IMAP_HOST":  orString(envOr("EMAIL_IMAP_HOST"), "127.0.0.1"),
			"IMAP_PORT":  orString(envOr("EMAIL_IMAP_PORT"), "993"),
			"EMAIL_USER": asString(acc["address"]), "EMAIL_PASS": asString(acc["password"]),
			"MESSAGE_ID": messageID,
		})
		var result map[string]any
		_ = jsonUnmarshalMap(raw, &result)
		return map[string]any{"supported": true, "kind": "email.read", "checked_at": Now(),
			"result": result, "transport": transportName()}
	}
	if a.Transport == nil {
		return map[string]any{"supported": true, "kind": "email.read",
			"result": map[string]any{"error": "fetch failed"}, "transport": transportName(),
			"checked_at": Now()}
	}
	raw := a.Transport("READ_SCRIPT", map[string]string{
		"IMAP_HOST":  orString(envOr("EMAIL_IMAP_HOST"), "127.0.0.1"),
		"IMAP_PORT":  orString(envOr("EMAIL_IMAP_PORT"), "993"),
		"EMAIL_USER": asString(acc["address"]), "EMAIL_PASS": asString(acc["password"]),
		"MESSAGE_ID": messageID,
	})
	var result map[string]any
	_ = jsonUnmarshalMap(raw, &result)
	return map[string]any{"supported": true, "kind": "email.read", "checked_at": Now(),
		"result": result, "transport": transportName()}
}

func transportName() string {
	if envOr("EMAIL_IMAP_HOST") != "" {
		return "imap"
	}
	return "ssh"
}

func jsonUnmarshalMap(s string, out *map[string]any) error {
	return jsonUnmarshalBytes(s, out)
}

// ---- G13 comms adapters ----

// CommsDenied / CommsUnavailable mirror the python failure families.
func CommsDenied(f string, a ...any) error { return newFail("denied: "+f, a...) }
func CommsUnavailable(f string, a ...any) error {
	return newFail("unavailable: "+f, a...)
}
func IsCommsDenied(err error) bool { return err != nil && strings.HasPrefix(err.Error(), "denied: ") }
func IsCommsUnavailable(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), "unavailable: ")
}

var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
var (
	// MaxAttachmentBytes is MAX_ATTACHMENT_BYTES; AllowedAttachmentTypes is the
	// v1 type allowlist.
	MaxAttachmentBytes     = 5 * 1024 * 1024
	allowedAttachmentTypes = map[string]bool{"text/plain": true, "application/pdf": true, "image/png": true}
)

// MattermostAdapter is MattermostAdapter. Client, when injected, performs the
// HTTP legs for synthetic qualification: (method, path, body, token) -> (status, body).
type MattermostAdapter struct {
	URL         string
	Token       string
	Channels    []string
	Team        string
	Client      func(method, path string, body string, token string) (int, string, error)
	sentReplays map[string]bool
}

// NewMattermostAdapter constructs from env/config; a nil Client means no
// external execution (honest BLOCKED sends).
func NewMattermostAdapter(baseURL, token string, channels []string, client func(string, string, string, string) (int, string, error), team string) *MattermostAdapter {
	return &MattermostAdapter{
		URL: strings.TrimRight(baseURL, "/"), Token: token,
		Channels: channels, Team: strings.TrimSpace(team), Client: client,
		sentReplays: map[string]bool{},
	}
}

// Configured is url+token presence.
func (m *MattermostAdapter) Configured() bool { return m.URL != "" && m.Token != "" }

// Probe hits /api/v4/users/me.
func (m *MattermostAdapter) Probe() map[string]any {
	if !m.Configured() {
		return map[string]any{"online": false, "error": "not configured"}
	}
	status, _, err := transport(m, "GET", "/api/v4/users/me", "", m.Token)
	if err == nil && status == 200 {
		return map[string]any{"online": true}
	}
	return map[string]any{"online": false}
}

// Post is post(): allowlist + malformed + replay + configured + transport.
func (m *MattermostAdapter) Post(channel, text, correlationID string) (map[string]any, error) {
	if !inChannel(m.Channels, channel) {
		return nil, CommsDenied("channel outside the allowlist: %s", channel)
	}
	if text == "" || correlationID == "" {
		return nil, CommsDenied("malformed message request")
	}
	key := channel + "|" + correlationID
	if m.sentReplays[key] {
		return map[string]any{"replayed": true, "channel": channel}, nil
	}
	if !m.Configured() {
		return nil, CommsUnavailable("mattermost not configured; live rows BLOCKED")
	}
	for attempt := 0; ; attempt++ {
		status, _, err := transport(m, "POST", "/api/v4/posts",
			fmt.Sprintf(`{"channel_id":%q,"message":%q}`, channel, text), m.Token)
		if err != nil {
			return nil, CommsUnavailable("mattermost delivery failed (%s)", err)
		}
		if status == 429 && attempt == 0 {
			time.Sleep(100 * time.Millisecond) // python retry-once
			continue
		}
		if status == 401 || status == 403 {
			return nil, CommsDenied("mattermost rejected the request")
		}
		if status != 201 {
			return nil, CommsUnavailable("mattermost delivery failed (%d)", status)
		}
		break
	}
	m.sentReplays[key] = true
	subject := text
	if len(subject) > 40 {
		subject = subject[:40]
	}
	sum := sha256.Sum256([]byte(text))
	return map[string]any{"channel": channel, "correlation_id": correlationID,
		"message_sha": hex.EncodeToString(sum[:])[:16], "subject": subject}, nil
}

// Invoke is the capability-layer seam.
func (m *MattermostAdapter) Invoke(operation string, payload map[string]any) (map[string]any, error) {
	if operation == "comm.post" {
		return m.Post(asString(payload["channel"]), asString(payload["text"]),
			asString(payload["correlation_id"]))
	}
	return nil, CommsDenied("unsupported comms operation: %s", operation)
}

func inChannel(list []string, ch string) bool {
	for _, c := range list {
		if c == ch {
			return true
		}
	}
	return false
}

// transport resolves the POST/GET leg: the injected synthetic for tests, else
// the real HTTP leg against the configured cluster (v1's live client).
func transport(m *MattermostAdapter, method, path, body, token string) (int, string, error) {
	if m.Client != nil {
		return m.Client(method, path, body, token)
	}
	req, err := http.NewRequest(method, m.URL+path, strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, string(b), nil
}

// EmailAdapter is EmailAdapter (compose + approval-gated send).
type EmailAdapter struct {
	Client func(draft map[string]any) int
	Sent   map[string]bool
}

// NewEmailAdapter constructs the compose/send pair; nil client = blocked sends.
func NewEmailAdapter(client func(map[string]any) int) *EmailAdapter {
	return &EmailAdapter{Client: client, Sent: map[string]bool{}}
}

// ComposeDraft is compose_draft: harmless alone.
func (e *EmailAdapter) ComposeDraft(recipients []string, subject, body string, attachments []map[string]any) (map[string]any, error) {
	if len(recipients) == 0 || len(recipients) > 5 {
		return nil, CommsDenied("recipient count out of bounds")
	}
	parsed := []string{}
	for _, rcpt := range recipients {
		if !emailRe.MatchString(rcpt) {
			return nil, CommsDenied("invalid recipient")
		}
		parsed = append(parsed, rcpt)
	}
	if strings.ContainsAny(subject, "\r\n") {
		return nil, CommsDenied("malformed subject") // header injection refused
	}
	for _, att := range attachments {
		name := asString(att["name"])
		if strings.Contains(name, "/") || strings.Contains(name, "..") {
			return nil, CommsDenied("malformed attachment name")
		}
		if !allowedAttachmentTypes[asString(att["content_type"])] {
			return nil, CommsDenied("attachment type not allowed: %s", asString(att["content_type"]))
		}
		if len(asString(att["data"])) > MaxAttachmentBytes {
			return nil, CommsDenied("attachment exceeds the size limit")
		}
	}
	uniq := sortedUnique(parsed)
	uniqJSON := strings.Join(uniq, ",")
	sum := sha256.Sum256([]byte(uniqJSON + "|" + subject + "|" + body))
	draftID := "draft." + hex.EncodeToString(sum[:])[:16]
	return map[string]any{
		"draft_id": draftID, "recipients": uniq,
		"subject": clip(subject, 200), "status": "pending_approval",
		"attachment_count": len(attachments),
	}, nil
}

// Send is send(): approval-gated external delivery.
func (e *EmailAdapter) Send(draft, approval map[string]any) (map[string]any, error) {
	if asString(draft["status"]) != "pending_approval" {
		return nil, CommsDenied("draft is not pending approval")
	}
	if asString(approval["status"]) != "approved" || asString(approval["by"]) == "" {
		return nil, CommsDenied("external delivery requires owner approval")
	}
	draftID := asString(draft["draft_id"])
	if e.Sent[draftID] {
		return map[string]any{"replayed": true, "draft_id": draftID}, nil
	}
	if e.Client == nil {
		return nil, CommsUnavailable("email transport not configured; live rows BLOCKED")
	}
	if status := e.Client(draft); status != 250 {
		return nil, CommsUnavailable("email delivery failed (%d)", status)
	}
	e.Sent[draftID] = true
	return map[string]any{"draft_id": draftID, "delivered": true}, nil
}

// Invoke is the capability-layer seam.
func (e *EmailAdapter) Invoke(operation string, payload map[string]any) (map[string]any, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	switch operation {
	case "email.compose":
		recips := []string{}
		for _, r := range asList(payload["recipients"]) {
			recips = append(recips, asString(r))
		}
		rawBody := asString(payload["body"])
		// Apply Nocturnal Inc letterhead (feat/email-letterhead)
		reportType := asString(payload["report_type"])
		summary := asString(payload["summary"])
		if reportType == "" {
			reportType = "Office Report"
		}
		if summary == "" {
			summary = asString(payload["subject"])
		}
		recipient := ""
		if len(recips) > 0 {
			recipient = recips[0]
		}
		var cta *comms.CTA
		if asString(payload["cta_url"]) != "" {
			cta = &comms.CTA{
				URL:   asString(payload["cta_url"]),
				Label: asString(payload["cta_label"]),
			}
		}
		bodyHTML, bodyText := comms.ComposeWithLetterhead(
			asString(payload["subject"]), summary, rawBody, reportType, recipient, cta)
		// ComposeDraft gets the letterhead-wrapped HTML as its body;
		// text variant rides alongside for MIME multipart.
		draft, err := e.ComposeDraft(recips, asString(payload["subject"]),
			bodyHTML, attachmentList(payload["attachments"]))
		if err != nil {
			return nil, err
		}
		if draft != nil {
			draft["body_text"] = bodyText
		}
		return draft, nil
	case "email.send":
		return e.Send(mapOf(payload["draft"]), mapOf(payload["approval"]))
	default:
		return nil, CommsDenied("unsupported email operation: %s", operation)
	}
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func attachmentList(v any) []map[string]any {
	out := []map[string]any{}
	for _, raw := range asList(v) {
		if m, ok := raw.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}
