package pixel

// GO-6 route family (docs/GO-6.md R2/R4/R6/R7): collection, finance, contacts
// (+ the S-02/S-03/S-04 deferred legacy proxies), email inbox routes and the
// HUD email compat shapes. Auth per v1 Depends: require_auth /
// office_write_auth; ValueError families map to 400/422 as in v1.

import (
	_ "embed"
	"encoding/json"
	"mime"
	"strings"
	"unicode"

	pixelauth "app/internal/pixel"
	"app/internal/pixel/collect"
	"app/internal/pixel/orgstore"
	"app/internal/pixel/reconcile"

	web "go.laravel.com/web"
)

func co() *orgstore.DB { return orgDB() }

// collectionInbox resolves the comms_email_read provider (nil = honest 503s
// downstream, exactly the v1 unregistered behavior). EOL-1C/1D: harness-
// native snapshot sources ride the adapter, and mailbox content revalidates
// the recorded ownership decision per leg — discovery never authorizes.
func collectionInbox() collect.EmailInbox {
	return &collect.EmailInboxAdapter{
		MailboxSources:    collect.HarnessMailSources(),
		MailboxAuthorized: officeMailboxAuthorized(co()),
	}
}

// officeMailboxAuthorized reconciles ownership: the recorded
// ownership.<identity> decision must exist AND match the snapshot's declared
// scope; an empty declared scope authorizes nothing.
func officeMailboxAuthorized(db *orgstore.DB) func(string, string) bool {
	return func(identity, snapshotScope string) bool {
		if snapshotScope == "" {
			return false
		}
		return reconcile.OwnershipCurrent(db, identity) == snapshotScope
	}
}

// ---- G34-G collection ----

// POST /api/v1/collection/policies (office_write_auth)
func CreateCollectionPolicy(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	if body == nil {
		body = map[string]any{}
	}
	policy, err := collect.ValidatePolicy(co(), body, collectionInbox())
	if err != nil {
		return httpEnvelope(400, err.Error())
	}
	if asString(policy["scope"]) == "household" {
		// memo §13: household collection is its own decision, never a checkbox
		if truthyJ(body["household_authorized"]) != true {
			return httpEnvelope(400, "household collection requires explicit household_authorized confirmation from the owner")
		}
	}
	created, err := collect.NewCollectionStore(co()).Create(policy)
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(created)
}

// GET /api/v1/collection/policies (require_auth)
func ListCollectionPolicies(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	policies, err := collect.NewCollectionStore(co()).List("")
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(map[string]any{"policies": policies})
}

// POST /api/v1/collection/run/{policy_id} (office_write_auth)
func RunCollection(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	store := collect.NewCollectionStore(co())
	policy, _ := store.Get(r.PathValue("policy_id"))
	if policy == nil {
		return httpEnvelope(404, "unknown policy")
	}
	if intOf(policy["enabled"]) == 0 {
		return httpEnvelope(400, "policy disabled")
	}
	inbox := collectionInbox()
	payload := inbox.Invoke("email.check", map[string]any{
		"account_id": policy["account"], "limit": intOf(policy["max_records"])})
	result := mapOf(payload["result"])
	if asString(result["error"]) != "" {
		return httpEnvelope(503, asString(result["error"]))
	}
	out, err := store.Collect(asString(policy["policy_id"]),
		asString(policy["account"]), toMapSlice(result["emails"]))
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(out)
}

// ---- G34-H/I finance ----

// POST /api/v1/finance/extract (office_write_auth)
func ExtractSignals(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	scope := "company"
	if body != nil {
		scope = orString(body["scope"], "company")
	}
	if scope != "company" && scope != "household" {
		return httpEnvelope(400, "scope must be company or household")
	}
	made, err := collect.RunCollectionFinancial(co(), scope)
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(made)
}

// GET /api/v1/finance/signals (require_auth)
func ListSignals(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	sigs, err := collect.NewFinanceStore(co()).All("company")
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(map[string]any{"signals": sigs})
}

// POST /api/v1/finance/signals/{signal_id}/confirm (office_write_auth)
func ConfirmSignal(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	store := collect.NewFinanceStore(co())
	row, _ := store.Get(r.PathValue("signal_id"))
	if row == nil {
		return httpEnvelope(404, "unknown signal")
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	if body == nil {
		body = map[string]any{}
	}
	out, err := store.Confirm(asString(row["signal_id"]),
		orString(body["status"], ""), orString(body["record_ref"], ""))
	if err != nil {
		return httpEnvelope(400, err.Error())
	}
	return web.JSON(out)
}

// GET /api/v1/finance/reconciliation (require_auth)
func Reconciliation(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	store := collect.NewFinanceStore(co())
	sigs, err := store.All("company")
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	byState := map[string][]any{}
	for _, s := range sigs {
		v := asString(s["verification"])
		byState[v] = append(byState[v], s["signal_id"])
	}
	conflicts, err := store.Conflicts("company")
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(map[string]any{
		"evidence_states":       byState,
		"conflicts":             conflicts,
		"authoritative_sources": "none configured on this host (no Odoo/Paperless records)",
		"notes":                 "email-derived signals are never posted accounting transactions; confirmations require the CHO's explicit confirm",
	})
}

// GET /api/v1/finance/company-budget (require_auth)
func CompanyBudget(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	store := collect.NewFinanceStore(co())
	sigs, err := store.All("company")
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	obligations, recurring, paid := []string{}, []string{}, []string{}
	for _, s := range sigs {
		amount := toAmount(s["amount_cents"])
		if amount < 0 {
			continue
		}
		kind := asString(s["kind"])
		switch {
		case kind == "renewal_notice" || kind == "insurance_claim" || kind == "utility_bill":
			recurring = append(recurring, asString(s["signal_id"]))
		case asString(s["verification"]) == "confirmed_payment":
			paid = append(paid, asString(s["signal_id"]))
		case kind == "invoice_received":
			obligations = append(obligations, asString(s["signal_id"]))
		}
	}
	sum := func(ids []string) (int64, map[string]int64) {
		out := map[string]int64{}
		for _, id := range ids {
			row, _ := store.Get(id)
			if row == nil {
				continue
			}
			cur := jsonStr(row["currency"])
			if cur == "" {
				continue
			}
			out[cur] += toAmount(row["amount_cents"])
		}
		return int64(len(ids)), out
	}
	obN, obCur := sum(obligations)
	rcN, rcCur := sum(recurring)
	pdN, pdCur := sum(paid)
	unpriced := []any{}
	sigsAll, _ := store.All("company")
	for _, s := range sigsAll {
		if toAmount(s["amount_cents"]) < 0 {
			unpriced = append(unpriced, s["signal_id"])
		}
	}
	return web.JSON(map[string]any{
		"obligations":        map[string]any{"count": obN, "currency_totals_cents": obCur, "verification": "mostly unverified email-reported amounts"},
		"recurring":          map[string]any{"count": rcN, "currency_totals_cents": rcCur},
		"confirmed_payments": map[string]any{"count": pdN, "currency_totals_cents": pdCur},
		"receivables":        map[string]any{"count": 0, "note": "no expected-revenue signals collected"},
		"cash":               "unknown",
		"runway":             "not calculated (no verified cash information)",
		"coverage": map[string]any{
			"sources":                       "email collection (demo provider) only",
			"missing_authoritative_sources": []any{"Odoo accounting", "Paperless documents"},
			"unpriced_signals":              int64(len(unpriced)),
			"unpriced_ids":                  unpriced,
			"completeness":                  "mailbox-derived expenses are NOT a complete company budget",
		},
	})
}

func toAmount(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case float64:
		return int64(t)
	default:
		return -1
	}
}

func jsonStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func truthyJ(v any) any { return v }

// ---- G36 contacts + deferred proxies ----

// GET /api/contacts/search + /api/orgs/search (403; S-04)
func ContactsSearchDisabled(_ *web.Request) *web.Response {
	return web.JSON(map[string]any{"error": "disabled pending secure rewrite (security finding S-04)"}).WithStatus(403)
}

const harnessDeferred = "contacts data rides the agent harness; not connected from the office" +
	" process (available only through the harness connection)"

// GET /api/contacts/{contact_id} (503 deferred)
func ContactDetailDeferred(_ *web.Request) *web.Response {
	return web.JSON(map[string]any{"error": harnessDeferred}).WithStatus(503)
}

// GET /api/sync/status (503 deferred)
func SyncStatusDeferred(_ *web.Request) *web.Response {
	return web.JSON(map[string]any{"error": harnessDeferred}).WithStatus(503)
}

// POST /api/email/send (403; S-03)
func EmailSendDisabled(_ *web.Request) *web.Response {
	return web.JSON(map[string]any{"error": "disabled pending authorized delivery flow (security finding S-03)"}).WithStatus(403)
}

// GET /api/vault/item/{item_id} (403; S-02)
func VaultItemDisabled(_ *web.Request) *web.Response {
	return web.JSON(map[string]any{"error": "raw credential retrieval disabled (security finding S-02)"}).WithStatus(403)
}

// GET /api/v1/contacts/snapshot
func ContactsSnapshot(r *web.Request) *web.Response {
	snap, err := collect.NewContactStore(co()).Snapshot("")
	if err != nil {
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(snap)
}

// GET /api/v1/contacts/search
func ContactsSearch(r *web.Request) *web.Response {
	results, err := collect.NewContactStore(co()).Search(
		graphQueryParam(r, "q"), orString(graphQueryParam(r, "scope"), "company"), graphQueryParam(r, "source"))
	if err != nil {
		return web.JSON(map[string]any{"error": err.Error()}).WithStatus(422)
	}
	return web.JSON(map[string]any{"results": results})
}

// GET /api/v1/contacts/{contact_id}
func ContactsDetail(r *web.Request) *web.Response {
	row, _ := co().QueryOne("SELECT * FROM contacts WHERE contact_id = ?", r.PathValue("contact_id"))
	if row == nil {
		return web.JSON(map[string]any{"error": "contact not found"}).WithStatus(404)
	}
	decodeContact(row)
	return web.JSON(row)
}

// POST /api/v1/contacts/ingest (office_write_auth)
func ContactsIngest(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	var body map[string]any
	if err := r.JSONInto(&body); err != nil || body == nil {
		return web.JSON(map[string]any{"error": "body must be an object"}).WithStatus(422)
	}
	record, _ := mapOf(body["record"]), false
	if record == nil {
		record = map[string]any{}
	}
	out, err := collect.NewContactStore(co()).Ingest(
		orString(body["source"], orString(body["source_kind"], "")),
		record, orString(body["scope"], "company"))
	if err != nil {
		return web.JSON(map[string]any{"error": err.Error()}).WithStatus(422)
	}
	return web.JSON(out)
}

// ---- email inbox routes (R7) ----

func inboxAdapter() *collect.EmailInboxAdapter { return &collect.EmailInboxAdapter{} }

func unregistered() *web.Response {
	return httpEnvelope(503, "email reader not registered")
}

// GET /api/v1/email/accounts (require_auth)
func EmailAccounts(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	return web.JSON(map[string]any{"accounts": inboxAdapter().Accounts()})
}

// GET /api/v1/email/check (require_auth)
func EmailCheck(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	limit := clampInt(intOf(graphQueryParam(r, "limit")), 1, 50, 10)
	payload := inboxAdapter().Invoke("email.check", map[string]any{
		"account_id": orString(graphQueryParam(r, "account"), "owner"), "limit": limit})
	if asString(mapOf(payload["result"])["error"]) != "" {
		return web.JSON(payload).WithStatus(503)
	}
	return web.JSON(payload)
}

// GET /api/v1/email/message (office_write_auth)
func EmailMessage(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	payload := inboxAdapter().Invoke("email.read", map[string]any{
		"account_id": graphQueryParam(r, "account"), "message_id": graphQueryParam(r, "message_id")})
	if asString(mapOf(payload["result"])["error"]) != "" {
		return web.JSON(payload).WithStatus(503)
	}
	return web.JSON(payload)
}

// ---- HUD (legacy-shape) compat surface ----

var uiIcons = map[string]string{
	"owner": "👤", "investments": "💼", "operations": "⚙️", "accounts": "🧾",
	"contact": "📮", "helpdesk": "🛠️", "notify": "🔔", "notification": "🔔",
	"openproject": "📋", "filtering": "🛡️",
}
var uiColors = map[string]string{
	"owner": "#dc2626", "operations": "#2563eb", "support": "#059669",
	"notifications": "#7c3aed", "services": "#b45309", "filtering": "#0891b2",
}
var uiCategories = []any{"all", "owner", "operations", "support", "notifications", "services", "filtering"}

func clampInt(v, lo, hi, def int) int {
	if v == 0 {
		v = def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func decodeName(accountID string) string {
	s := strings.ReplaceAll(accountID, "_", " ")
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// GET /api/email/accounts (require_auth)
func HUDEmailAccounts(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	accounts := []map[string]any{}
	for _, a := range inboxAdapter().Accounts() {
		id := asString(a["id"])
		category := orString(a["category"], "other")
		accounts = append(accounts, map[string]any{
			"id": id, "email": asString(a["address"]),
			"name": decodeName(id), "category": category,
			"icon":       orString(uiIcons[id], "📧"),
			"color":      orString(uiColors[category], "#2563eb"),
			"configured": a["configured"],
		})
	}
	return web.JSON(map[string]any{"accounts": accounts, "categories": uiCategories})
}

// GET /api/email/unread/all (require_auth) — honest empty map (v1 note).
func HUDEmailUnreadAll(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	return web.JSON(map[string]any{})
}

// GET /api/email/inbox (require_auth)
func HUDEmailInbox(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	limit := clampInt(intOf(graphQueryParam(r, "limit")), 1, 50, 20)
	payload := inboxAdapter().Invoke("email.check", map[string]any{
		"account_id": orString(graphQueryParam(r, "account"), "owner"), "limit": limit})
	result := mapOf(payload["result"])
	if asString(result["error"]) != "" {
		return web.JSON(map[string]any{"error": result["error"]})
	}
	return web.JSON(map[string]any{"emails": result["emails"]})
}

// GET /api/email/{message_id} (office_write_auth)
func HUDEmailMessage(r *web.Request) *web.Response {
	if _, ok := pixelauth.LoadSettings().OfficeWriteAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName)); !ok {
		return unauth()
	}
	payload := inboxAdapter().Invoke("email.read", map[string]any{
		"account_id": orString(graphQueryParam(r, "account"), "owner"),
		"message_id": r.PathValue("message_id")})
	result := mapOf(payload["result"])
	if asString(result["error"]) != "" {
		return web.JSON(map[string]any{"error": result["error"]})
	}
	decodeHeader := func(v string) string {
		out, err := decodeMimeHeader(v)
		if err != nil || out == "" {
			return v // presentation-only: keep raw on failure
		}
		return out
	}
	return web.JSON(map[string]any{
		"id":      r.PathValue("message_id"),
		"subject": decodeHeader(asString(result["subject"])),
		"from":    decodeHeader(asString(result["from"])),
		"to":      "", "date": result["date"], "body": result["body"],
	})
}

// decodeMimeHeader is python email.header.decode_header for the shapes the
// HUD renders (encoded-words; raw on any failure).
func decodeMimeHeader(v string) (string, error) {
	if !strings.Contains(v, "=?") {
		return v, nil
	}
	dec := new(mime.WordDecoder)
	return dec.DecodeHeader(v)
}

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func intOf(v any) int {
	switch t := v.(type) {
	case int64:
		return int(t)
	case float64:
		return int(t)
	case int:
		return t
	default:
		return 0
	}
}

func orString(v any, def string) string {
	if s := asString(v); s != "" {
		return s
	}
	return def
}

func toMapSlice(v any) []map[string]any {
	out := []map[string]any{}
	for _, raw := range asListAny(v) {
		if m, ok := raw.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func asListAny(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	// Go-native legs ([]map[string]any) pass through typed routes; the
	// []any-only switch silently ate them (observed 0 at 200).
	if m, ok := v.([]map[string]any); ok {
		out := make([]any, len(m))
		for i, row := range m {
			out[i] = row
		}
		return out
	}
	return nil
}

func decodeContact(row map[string]any) {
	for _, field := range []string{"emails", "urls", "phones", "groups", "tags", "source_refs"} {
		// orgstore auto-decodes JSON-looking columns ([]any) — skip those;
		// raw driver bytes ([]byte/json.RawMessage) need a direct parse.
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
