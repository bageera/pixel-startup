package collect

// Verbatim Go port of v1.8.x G34-G/H/I + G36: authorized evidence collection
// (collection.py), deterministic financial signal extraction (financial.py),
// contact substrate (contacts.py), and the comms/email adapter contracts
// (integrations/email_read.py + comms.py). Zero model inference; external
// transport EXECUTION stays injectable-only (synthetic qualification;
// production construction without env is honestly unconfigured/BLOCKED).

import (
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"app/internal/pixel/orgstore"
)

// Now is db._now (isoformat with Z).
func Now() string { return orgstore.Now() }

func Failf(f string, a ...any) error { return errors.New(fmt.Sprintf(f, a...)) }

type failError struct{ msg string }

func (e *failError) Error() string { return e.msg }

func newFail(f string, a ...any) error { return &failError{msg: fmt.Sprintf(f, a...)} }

func AsFail(err error) bool {
	_, ok := err.(*failError)
	return ok
}

// ---- G34-G: collection ----

// ValidatePolicy is validate_policy (collection.py:33-65); inbox is the
// comms_email_read contract, nil never aborts (v1 tolerates None until the
// credential gate).
func ValidatePolicy(db *orgstore.DB, payload map[string]any, inbox EmailInbox) (map[string]any, error) {
	account := strings.TrimSpace(asString(payload["account"]))
	scope := strings.TrimSpace(orString(payload["scope"], "company"))
	if scope != "company" && scope != "household" {
		return nil, newFail("scope must be company or household")
	}
	if account == "" {
		return nil, newFail("account is required")
	}
	var meta map[string]any
	if inbox != nil {
		meta = inbox.AccountMeta(account)
	}
	if meta == nil && inbox != nil {
		return nil, newFail("unknown account %q", account)
	}
	// "configured" = credential reference present + transport; presence only.
	// EOL-1C/1D additive branch: harness-native mailboxes qualify by
	// validated snapshot evidence + recorded mailbox authorization (never
	// env keys); the legacy gate below stays byte-identical.
	if inbox == nil || !inbox.Configured() || asString(meta["password"]) == "" {
		if ok, herr := HarnessPolicyCheck(inbox, account, scope); !ok || herr != nil {
			if herr != nil {
				return nil, herr
			}
			return nil, newFail("account credentials not present; verify before collection")
		}
	}
	maxRecords := intOr(payload["max_records"], 25)
	if maxRecords < 1 || maxRecords > 50 {
		return nil, newFail("max_records must be 1..50 (bounded collection)")
	}
	lookback := intOr(payload["lookback_days"], 30)
	if lookback < 1 || lookback > 90 {
		return nil, newFail("lookback_days must be 1..90")
	}
	retention := intOr(payload["retention_days"], 180)
	if retention < 1 || retention > 365 {
		return nil, newFail("retention_days must be 1..365")
	}
	enabled := 1
	if b, ok := payload["enabled"].(bool); ok && !b {
		enabled = 0
	}
	return map[string]any{
		"account": account, "scope": scope, "max_records": maxRecords,
		"lookback_days": lookback, "retention_days": retention, "enabled": enabled,
	}, nil
}

// EmailInbox is the comms_email_read provider contract (R7): the office-side
// adapter is resolved from the app container; nil = honest offline.
type EmailInbox interface {
	Accounts() []map[string]any
	Configured() bool
	Invoke(operation string, payload map[string]any) map[string]any
	// AccountMeta is v1 _account(): env-key presence only, never values.
	AccountMeta(accountID string) map[string]any
}

// CollectionStore is CollectionStore (collection.py:68-147).
type CollectionStore struct{ db *orgstore.DB }

func NewCollectionStore(db *orgstore.DB) *CollectionStore { return &CollectionStore{db: db} }

func (s *CollectionStore) List(scope string) ([]map[string]any, error) {
	sql := "SELECT * FROM collection_policies"
	if scope != "" {
		sql += " WHERE scope = ?" // scope is a fixed enum value, not user data
		return s.db.Query(sql+" ORDER BY created_at", scope)
	}
	return s.db.Query(sql + " ORDER BY created_at")
}

func (s *CollectionStore) Get(policyID string) (map[string]any, error) {
	return s.db.QueryOne("SELECT * FROM collection_policies WHERE policy_id = ?", policyID)
}

func tokenHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *CollectionStore) Create(policy map[string]any) (map[string]any, error) {
	pid := "col-" + tokenHex(6)
	ts := Now()
	if _, err := s.db.Exec(
		"INSERT INTO collection_policies (policy_id, account, scope, lookback_days,"+
			" max_records, retention_days, enabled, created_at) VALUES (?,?,?,?,?,?,?,?)",
		pid, policy["account"], policy["scope"], policy["lookback_days"],
		policy["max_records"], policy["retention_days"], intOr(policy["enabled"], 1), ts,
	); err != nil {
		return nil, err
	}
	return s.Get(pid)
}

func (s *CollectionStore) RecordIDs(account string) (map[string]bool, error) {
	rows, err := s.db.Query("SELECT message_id FROM collection_records WHERE account = ?", account)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, r := range rows {
		known[asString(r["message_id"])] = true
	}
	return known, nil
}

// Collect persists metadata for observed messages (dedup via PK).
func (s *CollectionStore) Collect(policyID, account string, messages []map[string]any) (map[string]any, error) {
	known, err := s.RecordIDs(account)
	if err != nil {
		return nil, err
	}
	ts := Now()
	newCount := 0
	for _, msg := range messages {
		mid := asString(msg["id"])
		if mid == "" || known[mid] {
			continue
		}
		known[mid] = true
		if _, err := s.db.Exec(
			"INSERT OR IGNORE INTO collection_records (policy_id, account, message_id,"+
				" subject, from_addr, collected_at) VALUES (?,?,?,?,?,?)",
			policyID, account, mid, clip(asString(msg["subject"]), 160),
			clip(asString(msg["from"]), 120), ts,
		); err != nil {
			return nil, err
		}
		newCount++
	}
	if _, err := s.db.Exec(
		"UPDATE collection_policies SET last_run_at = ? WHERE policy_id = ?", ts, policyID,
	); err != nil {
		return nil, err
	}
	return map[string]any{
		"observed":     int64(len(messages)),
		"new":          newCount,
		"duplicates":   int64(len(messages) - newCount),
		"collected_at": ts,
	}, nil
}

// ---- G34-H/I: financial ----

var kindRules = []struct{ rx, kind string }{
	{`\b(invoice|inv-\d+)\b`, "invoice_received"},
	{`\b(remind(er)?|overdue)\b`, "payment_reminder"},
	{`\b(receipt|paid)\b`, "purchase_receipt"},
	{`\b(refund)\b`, "refund"},
	{`\b(renew(al)?|contract renewal)\b`, "renewal_notice"},
	{`\b(quote|estimate)\b`, "quote_estimate"},
	{`\b(claim)\b`, "insurance_claim"},
}

var compiledKind = map[string]*regexp.Regexp{}

func init() {
	for _, r := range kindRules {
		compiledKind[r.kind] = regexp.MustCompile(r.rx)
	}
}

var usdRe = regexp.MustCompile(`\$\s?([0-9][\d,]*(?:\.[0-9]{2})?)`)
var eurRe = regexp.MustCompile(`€\s?([0-9][\d,]*(?:\.[0-9]{2})?)`)

// DetectAmount: one currency+amount => (cents, currency); 0 or >1 => nil.
func DetectAmount(subject string) (int64, string) {
	type hit struct {
		cur string
		n   int64
	}
	hits := []hit{}
	for _, pair := range []struct {
		cur string
		rx  *regexp.Regexp
	}{{"USD", usdRe}, {"EUR", eurRe}} {
		for _, m := range pair.rx.FindAllStringSubmatch(subject, -1) {
			raw := strings.ReplaceAll(m[1], ",", "")
			f, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				continue
			}
			// python int(round(x)) is half-even; Go's stdlib does exactly that.
			hits = append(hits, hit{pair.cur, int64(math.RoundToEven(f * 100))})
		}
	}
	if len(hits) == 1 {
		return hits[0].n, hits[0].cur
	}
	return -1, ""
}

// roundFloat mirrors python round(f, digits) (half-even).
func roundFloat(f float64, digits int) float64 {
	p := math.Pow10(digits)
	return math.RoundToEven(f*p) / p
}

// DetectKind is detect_kind (most specific first).
func DetectKind(subject string) string {
	low := strings.ToLower(subject)
	for _, r := range kindRules {
		if compiledKind[r.kind].MatchString(low) {
			return r.kind
		}
	}
	return "unclassified"
}

// ExtractOne is extract_one: one record -> signal shape (or nil).
func ExtractOne(record map[string]any, scope string) map[string]any {
	subject := asString(record["subject"])
	kind := DetectKind(subject)
	amount, currency := int64(-1), ""
	if kind != "unclassified" {
		amount, currency = DetectAmount(subject)
	}
	if kind == "unclassified" && amount < 0 {
		return nil // no financial content at all
	}
	fromAddr := asString(record["from_addr"])
	counterparty := ""
	if fromAddr != "" {
		parts := strings.Split(fromAddr, "<")
		counterparty = strings.Trim(parts[len(parts)-1], "> ")
	}
	confidence := roundFloat(0.3+0.45*b2f(amount >= 0)+0.15*b2f(kind != "unclassified"), 2)
	basis := "reported"
	if kind == "quote_estimate" {
		basis = "estimated"
	}
	dedup := fmt.Sprintf("%s|%s|%s|%s|%s", scope, kind, counterparty,
		amountIntJSON(amount), currencyJSONStr(currency))
	h := sha1.Sum([]byte(dedup))
	sigID := "sig-" + hex.EncodeToString(h[:])[:10]
	return map[string]any{
		"signal_id": sigID,
		"scope":     scope,
		"kind":      kind,
		"source_refs": []any{map[string]any{
			"account":    record["account"],
			"message_id": record["message_id"],
			"subject":    clip(subject, 120),
		}},
		"counterparty":  counterparty,
		"amount_cents":  amountJSON(amount),
		"currency":      currencyJSON(currency),
		"relevant_date": nil, "due_date": nil, "recurrence": nil, "category": nil,
		"confidence": confidence, "amount_basis": basis, "dedup_key": dedup,
	}
}

// currencyJSON renders the DB column: empty string is NULL.
func currencyJSON(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func amountJSON(v int64) any {
	if v < 0 {
		return nil
	}
	return v
}

func amountIntJSON(v int64) string {
	if v < 0 {
		return "None"
	}
	return fmt.Sprint(v)
}

// currencyJSONStr renders the python str() of the dedup field (None or value).
func currencyJSONStr(v string) string {
	if v == "" {
		return "None"
	}
	return v
}

// FinanceStore is FinanceStore (financial.py:109-212).
type FinanceStore struct{ db *orgstore.DB }

func NewFinanceStore(db *orgstore.DB) *FinanceStore { return &FinanceStore{db: db} }

// Ingest insert-or-merge one signal; source_refs merge, never erase.
func (s *FinanceStore) Ingest(record map[string]any, scope string) (string, error) {
	sig := ExtractOne(record, scope)
	if sig == nil {
		return "skipped", nil
	}
	row, _ := s.db.QueryOne(
		"SELECT source_refs FROM financial_signals WHERE signal_id = ?",
		asString(sig["signal_id"]))
	ts := Now()
	if row == nil {
		if _, err := s.db.Exec(
			"INSERT INTO financial_signals (signal_id, scope, kind, source_refs,"+
				" counterparty, amount_cents, currency, confidence, amount_basis,"+
				" dedup_key, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)",
			sig["signal_id"], scope, sig["kind"], Marshal(sig["source_refs"]),
			sig["counterparty"], amountJSON(amountOf(sig)), sig["currency"],
			sig["confidence"], sig["amount_basis"], sig["dedup_key"], ts, ts,
		); err != nil {
			return "", err
		}
		return "created", nil
	}
	var refs []any
	if err := jsonUnmarshalSlice(asString(row["source_refs"]), &refs); err != nil {
		refs = []any{}
	}
	first := sig["source_refs"].([]any)[0]
	if !containsAny(refs, first) {
		refs = append(refs, first)
		if _, err := s.db.Exec(
			"UPDATE financial_signals SET source_refs = ?, updated_at = ? WHERE signal_id = ?",
			Marshal(refs), ts, sig["signal_id"],
		); err != nil {
			return "", err
		}
	}
	return "merged", nil
}

func amountOf(sig map[string]any) int64 {
	if v, ok := sig["amount_cents"].(int64); ok {
		return v
	}
	return -1
}

func RunCollectionFinancial(db *orgstore.DB, scope string) (map[string]int64, error) {
	rows, err := db.Query(
		"SELECT * FROM collection_records WHERE account IN"+
			" (SELECT account FROM collection_policies WHERE scope = ?)"+
			" ORDER BY collected_at", scope)
	if err != nil {
		return nil, err
	}
	made := map[string]int64{"created": 0, "merged": 0, "skipped": 0}
	fs := NewFinanceStore(db)
	for _, r := range rows {
		out, err := fs.Ingest(r, scope)
		if err != nil {
			return nil, err
		}
		made[out]++
	}
	return made, nil
}

func (s *FinanceStore) Get(signalID string) (map[string]any, error) {
	return s.db.QueryOne("SELECT * FROM financial_signals WHERE signal_id = ?", signalID)
}

func (s *FinanceStore) All(scope string) ([]map[string]any, error) {
	return s.db.Query(
		"SELECT * FROM financial_signals WHERE scope = ? ORDER BY created_at", scope)
}

// Confirm is store.confirm (ValueError → 400 family).
func (s *FinanceStore) Confirm(signalID, status, recordRef string) (map[string]any, error) {
	if status != "confirmed_obligation" && status != "confirmed_payment" {
		return nil, newFail("status must be confirmed_obligation or confirmed_payment")
	}
	if _, err := s.db.Exec(
		"UPDATE financial_signals SET verification = ?, record_ref = ?, updated_at = ?"+
			" WHERE signal_id = ?",
		status, clip(recordRef, 120), Now(), signalID,
	); err != nil {
		return nil, err
	}
	return s.Get(signalID)
}

// Conflicts: same counterparty+currency+kind, different amounts.
func (s *FinanceStore) Conflicts(scope string) ([]map[string]any, error) {
	sigs, err := s.All(scope)
	if err != nil {
		return nil, err
	}
	groups := map[string][]map[string]any{}
	var order []string
	for _, sig := range sigs {
		amount := amountOf(map[string]any{"amount_cents": sig["amount_cents"]})
		if amount < 0 {
			continue
		}
		key := fmt.Sprintf("%s|%s|%s", sig["counterparty"], sig["currency"], sig["kind"])
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], sig)
	}
	out := []map[string]any{}
	for _, key := range order {
		sigs := groups[key]
		distinct := map[int64]bool{}
		ids := []any{}
		amounts := []int64{}
		for _, s0 := range sigs {
			a := amountOf(map[string]any{"amount_cents": s0["amount_cents"]})
			if !distinct[a] {
				distinct[a] = true
				amounts = append(amounts, a)
			}
			ids = append(ids, s0["signal_id"])
		}
		if len(amounts) > 1 {
			ascSort(amounts)
			parts := strings.Split(key, "|")
			out = append(out, map[string]any{
				"counterparty": parts[0], "currency": jsonOrNull(parts[1]),
				"amounts": amounts, "signal_ids": ids,
			})
		}
	}
	return out, nil
}

func ascSort(a []int64) {
	for i := 0; i < len(a); i++ {
		for j := i + 1; j < len(a); j++ {
			if a[j] < a[i] {
				a[i], a[j] = a[j], a[i]
			}
		}
	}
}

// ---- G36: contacts ----

// PlannedSources is PLANNED_SOURCES.
var PlannedSources = []string{"mail", "nextcloud", "odoo", "paperless", "caldav"}

func inPlanned(src string) bool {
	for _, s := range PlannedSources {
		if s == src {
			return true
		}
	}
	return false
}

// ContactStore is ContactStore (contacts.py:63-230).
type ContactStore struct{ db *orgstore.DB }

func NewContactStore(db *orgstore.DB) *ContactStore { return &ContactStore{db: db} }

// ShortHash is db.short_hash: '<prefix><sha256[:12]>'.
func ShortHash(payload, prefix string) string {
	h := sha256.Sum256([]byte(payload))
	return prefix + hex.EncodeToString(h[:])[:12]
}

func jsonList(record map[string]any, key string) []string {
	raw := record[key]
	list := []string{}
	switch t := raw.(type) {
	case string:
		if s := strings.TrimSpace(t); s != "" {
			list = append(list, s)
		}
	case []any:
		for _, e := range t {
			if s := strings.TrimSpace(asString(e)); s != "" {
				list = append(list, s)
			}
		}
	}
	return list
}

func norm(v any) string { return strings.ToLower(strings.TrimSpace(asString(v))) }

func (s *ContactStore) Ingest(sourceKind string, record map[string]any, scope string) (map[string]any, error) {
	if !inPlanned(sourceKind) {
		return nil, newFail("unknown contact source %q; planned sources: %s",
			sourceKind, strings.Join(PlannedSources, ", "))
	}
	if record == nil {
		return nil, newFail("record must be an object")
	}
	var emails []string
	for _, e := range jsonList(record, "emails") {
		if strings.Contains(norm(e), "@") {
			emails = append(emails, norm(e))
		}
	}
	emails = sortedUnique(emails)
	displayName := strings.TrimSpace(asString(record["display_name"]))
	org := norm(record["org"])
	primary := ""
	if len(emails) > 0 {
		primary = emails[0]
	}
	if primary == "" && !(displayName != "" && org != "") {
		return nil, newFail("contact record needs an email or a display_name+org identity")
	}
	identity := primary
	if identity == "" {
		identity = norm(displayName) + "|" + org
	}
	dedupKey := ShortHash(fmt.Sprintf("contact|%s|%s", scope, identity), "c")
	uid := norm(record["source_uid"])
	// colon always present: source filters LIKE '%kind:%'
	ref := sourceKind + ":" + uid
	now := orgstore.Now()
	row, _ := s.db.QueryOne(
		"SELECT contact_id, display_name, org, emails, urls, phones, groups,"+
			" tags, source_refs, external_id, confidence FROM contacts WHERE dedup_key = ?",
		dedupKey)
	if row == nil {
		if _, err := s.db.Exec(
			"INSERT INTO contacts (contact_id, scope, origin, emails, org,"+
				" display_name, urls, phones, groups, tags, source_refs,"+
				" external_id, confidence, dedup_key, created_at, updated_at)"+
				" VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			dedupKey, scope, sourceKind, mergeJSON("[]", emails), org, displayName,
			mergeJSON("[]", jsonList(record, "urls")),
			mergeJSON("[]", jsonList(record, "phones")),
			mergeJSON("[]", jsonList(record, "groups")),
			mergeJSON("[]", jsonList(record, "tags")),
			mergeJSON("[]", []string{ref}),
			extID(record), floatOr(record["confidence"], 0), dedupKey, now, now,
		); err != nil {
			return nil, err
		}
		return map[string]any{"contact_id": dedupKey, "merged": false}, nil
	}
	mergedName := displayName
	if mergedName == "" {
		mergedName = asString(row["display_name"])
	}
	mergedOrg := org
	if mergedOrg == "" {
		mergedOrg = asString(row["org"])
	}
	conf0 := floatOr(row["confidence"], 0)
	conf1 := floatOr(record["confidence"], 0)
	if conf1 < conf0 {
		conf1 = conf0
	}
	newExternal := asString(record["external_id"])
	mergedExternal := newExternal
	if mergedExternal == "" {
		mergedExternal = asString(row["external_id"])
	}
	if _, err := s.db.Exec(
		"UPDATE contacts SET display_name = ?, org = ?, emails = ?, urls = ?,"+
			" phones = ?, groups = ?, tags = ?, source_refs = ?, external_id = ?,"+
			" confidence = ?, updated_at = ? WHERE contact_id = ?",
		mergedName, mergedOrg,
		mergeJSON(asString(row["emails"]), emails),
		mergeJSON(asString(row["urls"]), jsonList(record, "urls")),
		mergeJSON(asString(row["phones"]), jsonList(record, "phones")),
		mergeJSON(asString(row["groups"]), jsonList(record, "groups")),
		mergeJSON(asString(row["tags"]), jsonList(record, "tags")),
		mergeJSON(asString(row["source_refs"]), []string{ref}),
		extOrNull(mergedExternal), conf1, now, asString(row["contact_id"]),
	); err != nil {
		return nil, err
	}
	return map[string]any{"contact_id": row["contact_id"], "merged": true}, nil
}

func extID(record map[string]any) any {
	if v := asString(record["external_id"]); v != "" {
		return v
	}
	return nil
}

func extOrNull(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func sortedUnique(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sortStrings(out)
	return out
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// mergeJSON is _merge_json_field: first-seen order, malformed degrades to [].
func mergeJSON(currentJSON string, additions []string) string {
	var current []any
	_ = jsonUnmarshalSlice(currentJSON, &current)
	merged := []string{}
	for _, v := range current {
		merged = append(merged, asString(v))
	}
	for _, item := range additions {
		item = strings.TrimSpace(item)
		if item != "" && !containsString(merged, item) {
			merged = append(merged, item)
		}
	}
	parts := make([]string, 0, len(merged))
	for _, m := range merged {
		parts = append(parts, `"`+strQuote(m)+`"`)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func containsAny(list []any, want any) bool {
	for _, s := range list {
		if asString(s) == asString(want) {
			return true
		}
	}
	return false
}

// Search is ContactStore.search — LIKE over name/org/emails, deterministic.
func (s *ContactStore) Search(query, scope, source string) ([]map[string]any, error) {
	sql := "SELECT * FROM contacts WHERE scope = ?"
	args := []any{scope}
	if source != "" {
		if !inPlanned(source) {
			return nil, newFail("unknown contact source %q; planned sources: %s",
				source, strings.Join(PlannedSources, ", "))
		}
		sql += " AND source_refs LIKE ?"
		args = append(args, "%"+source+":[%")
	}
	q := norm(query)
	if q != "" {
		like := "%" + q + "%"
		sql += " AND (LOWER(display_name) LIKE ? OR LOWER(org) LIKE ? OR LOWER(emails) LIKE ?)"
		args = append(args, like, like, like)
	}
	sql += " ORDER BY display_name COLLATE NOCASE, updated_at DESC LIMIT 100"
	rows, err := s.db.Query(sql, args...)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		decodeJSONLists(r)
	}
	return rows, nil
}

func decodeJSONLists(row map[string]any) {
	for _, field := range []string{"emails", "urls", "phones", "groups", "tags", "source_refs"} {
		// orgstore auto-decodes JSON-looking columns ([]any); driver bytes
		// ([]byte) and plain strings both parse directly below.
		if _, isList := row[field].([]any); isList {
			continue
		}
		var out []any
		switch v := row[field].(type) {
		case []byte:
			if json.Unmarshal(v, &out) != nil {
				out = []any{}
			}
		default:
			if json.Unmarshal([]byte(asString(row[field])), &out) != nil {
				out = []any{}
			}
		}
		row[field] = out
	}
}

// jsonOrNull renders "" as null for currency columns.
func jsonOrNull(v string) any {
	if v == "" || v == "None" {
		return nil
	}
	return v
}

// Snapshot is ContactStore.snapshot: honest per-source coverage.
func (s *ContactStore) Snapshot(scope string) (map[string]any, error) {
	sql := "SELECT origin, source_refs, COUNT(*) AS n FROM contacts"
	args := []any{}
	var totalArgs []any
	if scope != "" {
		sql += " WHERE scope = ?"
		args = append(args, scope)
		totalArgs = append([]any{}, args...)
	}
	sql += " GROUP BY origin"
	rows, err := s.db.Query(sql, args...)
	if err != nil {
		return nil, err
	}
	connected := map[string]int{}
	for _, r := range rows {
		var refs []any
		switch refsVal := r["source_refs"].(type) {
		case []any: // orgstore auto-decodes JSON-looking columns
			refs = refsVal
		default:
			_ = jsonUnmarshalSlice(asString(r["source_refs"]), &refs)
		}
		for _, ref := range refs {
			src := asString(ref)
			if i := strings.Index(src, ":"); i >= 0 {
				src = src[:i]
			}
			connected[src]++
		}
	}
	bySource := map[string]int{}
	var pending []any
	for _, src := range PlannedSources {
		bySource[src] = connected[src]
		if connected[src] == 0 {
			pending = append(pending, src)
		}
	}
	totalRows, err := s.db.Query(
		"SELECT COUNT(*) AS n FROM contacts"+whereScope(scope), totalArgs...)
	if err != nil {
		return nil, err
	}
	total := int64(0)
	if len(totalRows) > 0 {
		total = toInt64(totalRows[0]["n"])
	}
	note := "covered sources listed per-kind; pending sources have zero rows"
	if total == 0 {
		note = "no contact source is connected yet; planned sources wait for" +
			" harness designation (mail/nextcloud/odoo/paperless/caldav)"
	}
	return map[string]any{
		"total": total, "by_source": bySource,
		"pending_sources": pending, "note": note,
	}, nil
}

func whereScope(scope string) string {
	if scope == "" {
		return ""
	}
	return " WHERE scope = ?"
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func asString(v any) string { s, _ := v.(string); return s }

func orString(v any, def string) string {
	if s := asString(v); s != "" {
		return s
	}
	return def
}

func intOr(v any, def int) int {
	switch t := v.(type) {
	case int64:
		return int(t)
	case float64:
		return int(t)
	case int:
		return t
	default:
		return def
	}
}

func floatOr(v any, def float64) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int64:
		return float64(t)
	case int:
		return float64(t)
	default:
		return def
	}
}

func toInt64(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case float64:
		return int64(t)
	default:
		return 0
	}
}

// Marshal renders python json.dumps(v) byte-exactly for STORED columns
// (default separators, ensure_ascii, sorted maps — insertion order of the
// v1 payload construction is alphabetical for every field this package
// stores; deviation vs v1 dict order is a GO-8 database-comparison item).
func Marshal(v any) string { return marshalPy(v) }

func marshalPy(v any) string {
	switch t := v.(type) {
	case string:
		return `"` + strQuote(t) + `"`
	case nil:
		return "null"
	case bool:
		if t {
			return "true"
		}
		return "false"
	case int64:
		return fmt.Sprint(t)
	case int:
		return fmt.Sprint(t)
	case float64:
		return fmt.Sprint(t)
	case []any:
		parts := make([]string, 0, len(t))
		for _, e := range t {
			parts = append(parts, marshalPy(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sortStrings(keys)
		pairs := make([]string, 0, len(keys))
		for _, k := range keys {
			pairs = append(pairs, `"`+strQuote(k)+`": `+marshalPy(t[k]))
		}
		return "{" + strings.Join(pairs, ", ") + "}"
	default:
		return "null"
	}
}

// strQuote escapes exactly like python json.dumps(ensure_ascii=True).
func strQuote(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString("\\n")
		case '\r':
			b.WriteString("\\r")
		case '\t':
			b.WriteString("\\t")
		case '\b':
			b.WriteString("\\b")
		case '\f':
			b.WriteString("\\f")
		default:
			if r < 0x20 || r > 0x7e {
				if r > 0xffff {
					q := r - 0x10000
					hi := 0xd800 + (q >> 10)
					lo := 0xdc00 + (q & 0x3ff)
					fmt.Fprintf(&b, "\\u%04x\\u%04x", hi, lo)
				} else {
					fmt.Fprintf(&b, "\\u%04x", r)
				}
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func jsonUnmarshalSlice(s string, out *[]any) error {
	return json.Unmarshal([]byte(s), out)
}

func jsonUnmarshalBytes(s string, out *map[string]any) error {
	return json.Unmarshal([]byte(s), out)
}
