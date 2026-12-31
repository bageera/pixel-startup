package tests

// GO-6 battery (docs/GO-6.md): collection, finance, contacts, email inbox +
// HUD shapes, deferred proxies. Route-level pins exercise the HTTP contract;
// the golden shells the RUNNING v1.8.2 python over identical synthetic inbox
// payloads (byte-parity rule, parsed JSON, volatile keys scrubbed).

import (
	"path/filepath"
	"strings"
	"testing"

	"app/internal/pixel/collect"
	"app/internal/pixel/orgstore"
)

func fmtAny(v any) string { return marshalAny(v) }

func toMapSlice(v any) []map[string]any {
	out := []map[string]any{}
	for _, raw := range asListAnyT(v) {
		if m, ok := raw.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func toInt64T(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case float64:
		return int64(t)
	default:
		return 0
	}
}

func asListAnyT(v any) []any {
	l, _ := v.([]any)
	return l
}

// TestParityBatteryFrameworkCollectionRoutes — the G34-G collection surface.
func TestParityBatteryFrameworkCollectionRoutes(t *testing.T) {
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")
	t.Setenv("PIXEL_ALLOW_NO_PASSWORD", "false")
	auth := bearer("tok-test")

	for _, ep := range []struct {
		m, p string
	}{
		{"GET", "/api/v1/collection/policies"},
		{"POST", "/api/v1/collection/policies"},
		{"POST", "/api/v1/collection/run/col-ghost"},
	} {
		if got := do(t, h, ep.m, ep.p, nil, nil); got.status != 401 {
			t.Fatalf("%s %s unauth: %d", ep.m, ep.p, got.status)
		}
	}
	// v1 validate_policy byte strings
	for _, body := range []map[string]any{
		{"account": "owner", "scope": "team"},
		{"scope": "company"},
		{"account": "nope"},
		{"account": "owner", "max_records": 51},
		{"account": "owner", "lookback_days": 91},
		{"account": "owner", "retention_days": 366},
	} {
		got := do(t, h, "POST", "/api/v1/collection/policies", auth, body)
		if got.status != 400 {
			t.Fatalf("expected 400 for %v: %d %s", body, got.status, got.body)
		}
	}
	// unknown account is refused by the credential gate (adapter present, no env)
	got := do(t, h, "POST", "/api/v1/collection/policies", auth, map[string]any{
		"account": "ghost"})
	if got.status != 400 || !strings.Contains(got.body, "unknown account \\\"ghost\\\"") &&
		!strings.Contains(got.body, "unknown account") {
		t.Fatalf("unknown account: %d %s", got.status, got.body)
	}
	// bounded policy creation succeeds once the transport ladder is configured
	t.Setenv("EMAIL_IMAP_HOST", "imap.example")
	t.Setenv("EMAIL_PASSWORD", "sentinel")
	got = do(t, h, "POST", "/api/v1/collection/policies", auth, map[string]any{
		"account": "owner", "scope": "company"})
	if got.status != 200 {
		t.Fatalf("policy create: %d %s", got.status, got.body)
	}
	var pid string
	if id := jsonBody(t, got)["policy_id"]; id != nil {
		pid = asString(id)
	}
	if !strings.HasPrefix(pid, "col-") {
		t.Fatalf("policy id shape: %v", jsonBody(t, got))
	}
	// household needs the explicit owner confirmation (memo §13)
	got = do(t, h, "POST", "/api/v1/collection/policies", auth, map[string]any{
		"account": "owner", "scope": "household"})
	if got.status != 400 || !strings.Contains(got.body, "household_authorized") {
		t.Fatalf("household gate: %d %s", got.status, got.body)
	}
	got = do(t, h, "POST", "/api/v1/collection/policies", auth, map[string]any{
		"account": "owner", "scope": "household", "household_authorized": true})
	if got.status != 200 {
		t.Fatalf("household explicit: %d %s", got.status, got.body)
	}
	// run unknown / list
	got = do(t, h, "POST", "/api/v1/collection/run/col-ghost", auth, nil)
	if got.status != 404 || !strings.Contains(got.body, "unknown policy") {
		t.Fatalf("run unknown: %d %s", got.status, got.body)
	}
	got = do(t, h, "GET", "/api/v1/collection/policies", auth, nil)
	if got.status != 200 || jsonBody(t, got)["policies"] == nil {
		t.Fatalf("list: %d %s", got.status, got.body)
	}
	if len(jsonBody(t, got)["policies"].([]any)) != 2 {
		t.Fatalf("list policies: %v+", jsonBody(t, got)["policies"])
	}
	// run the real policy: R10 — the configured transport ladder ATTEMPTS the
	// dial in production (v1's direct leg does the same and 500s uncaught;
	// registered deviation R10-c4 renders the honest 503 with the error text)
	got = do(t, h, "POST", "/api/v1/collection/run/"+pid, auth, nil)
	if got.status != 503 || !strings.Contains(got.body, "lookup imap.example") {
		t.Fatalf("run honest offline: %d %s", got.status, got.body)
	}
}

// TestParityBatteryFrameworkFinanceContactsRoutes — finance + contacts.
func TestParityBatteryFrameworkFinanceContactsRoutes(t *testing.T) {
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")
	auth := bearer("tok-test")

	// finance routes 401
	for _, ep := range [][2]string{
		{"GET", "/api/v1/finance/signals"}, {"POST", "/api/v1/finance/extract"},
		{"GET", "/api/v1/finance/reconciliation"}, {"GET", "/api/v1/finance/company-budget"},
		{"POST", "/api/v1/finance/signals/sig-x/confirm"},
	} {
		if got := do(t, h, ep[0], ep[1], nil, nil); got.status != 401 {
			t.Fatalf("%s %s: %d", ep[0], ep[1], got.status)
		}
	}
	// extract over seeded collection records: deterministic signals
	db := orgDBFor(t)
	if _, err := db.Exec(
		"INSERT OR IGNORE INTO collection_policies (policy_id, account, scope," +
			" lookback_days, max_records, retention_days, enabled, created_at)" +
			" VALUES ('col-seed', 'owner', 'company', 30, 25, 180, 1, '2026-11-01T00:00:00Z')",
	); err != nil {
		t.Fatal(err)
	}
	seed := func(id, subject, from string) {
		_, err := db.Exec(
			"INSERT OR IGNORE INTO collection_records (policy_id, account, message_id,"+
				" subject, from_addr, collected_at) VALUES (?,?,?,?,?,?)",
			"col-seed", "owner", id, subject, from, "2026-11-01T00:00:00Z")
		if err != nil {
			t.Fatal(err)
		}
	}
	seed("m1", "Invoice #17 from Acme — total $120.50 due", "ACME Billing <billing@acme.com>")
	seed("m2", "Payment reminder: invoice overdue €80.00", "ACME Billing <billing@acme.com>")
	seed("m3", "Quarterly contract renewal notice", "Vendor <sales@vendor.com>")
	seed("m4", "Receipt: paid your subscription $17.00", "Stripe <no-reply@stripe.com>")
	seed("m5", "Team offsite notes", "Colleague <c@example.com>")
	got := do(t, h, "POST", "/api/v1/finance/extract", auth, map[string]any{"scope": "company"})
	if got.status != 200 {
		t.Fatalf("extract: %d %s", got.status, got.body)
	}
	made := jsonBody(t, got)
	if asString(fmtAny(made["created"])) != "4" || asString(fmtAny(made["merged"])) != "0" ||
		asString(fmtAny(made["skipped"])) != "1" {
		t.Fatalf("extract counts: %v (want created4 merged0 skipped1; m5 unclassified+no amount skips)", made)
	}
	got = do(t, h, "GET", "/api/v1/finance/signals", auth, nil)
	signals := jsonBody(t, got)["signals"].([]any)
	if len(signals) != 4 {
		t.Fatalf("signals rows: %d", len(signals))
	}
	// confirm contract
	got = do(t, h, "POST", "/api/v1/finance/signals/sig-ghost/confirm", auth,
		map[string]any{"status": "confirmed_obligation"})
	if got.status != 404 || !strings.Contains(got.body, "unknown signal") {
		t.Fatalf("confirm unknown: %d", got.status)
	}
	first := signals[0].(map[string]any)["signal_id"].(string)
	got = do(t, h, "POST", "/api/v1/finance/signals/"+first+"/confirm", auth,
		map[string]any{"status": "meh"})
	if got.status != 400 || !strings.Contains(got.body, "confirmed_obligation or confirmed_payment") {
		t.Fatalf("confirm status: %d %s", got.status, got.body)
	}
	got = do(t, h, "POST", "/api/v1/finance/signals/"+first+"/confirm", auth,
		map[string]any{"status": "confirmed_payment", "record_ref": "row-1"})
	if got.status != 200 || asString(jsonBody(t, got)["verification"]) != "confirmed_payment" {
		t.Fatalf("confirm: %d %s", got.status, got.body)
	}
	// reconciliation shape
	// dedup stability: re-running extract merges nothing, creates nothing
	got = do(t, h, "POST", "/api/v1/finance/extract", auth, map[string]any{"scope": "company"})
	made2 := jsonBody(t, got)
	if asString(fmtAny(made2["created"])) != "0" || asString(fmtAny(made2["merged"])) != "4" ||
		asString(fmtAny(made2["skipped"])) != "1" {
		t.Fatalf("re-extract stability: %v (want 0/4/1 — no new rows, no ref dup)", made2)
	}
	n, _ := db.Query("SELECT COUNT(*) AS n FROM financial_signals")
	if toInt64T(n[0]["n"]) != 4 {
		t.Fatalf("signal rows after re-extract: %v", n)
	}
	// rounding boundary: 0.3+0.15 = 0.449999…9 rounds to 0.45 (half-even)
	rn, _ := db.Query(
		"SELECT confidence FROM financial_signals WHERE kind = 'renewal_notice'")
	if asString(fmtAny(rn[0]["confidence"])) != "0.45" {
		t.Fatalf("rounding boundary: %v", rn)
	}
	got = do(t, h, "GET", "/api/v1/finance/reconciliation", auth, nil)
	rec := jsonBody(t, got)
	if rec["evidence_states"] != nil && rec["conflicts"] == nil {
		t.Fatalf("reconciliation: %v", rec)
	}
	if !strings.Contains(got.body, "none configured on this host") {
		t.Fatalf("reconciliation sources: %s", got.body)
	}
	// company-budget shape
	got = do(t, h, "GET", "/api/v1/finance/company-budget", auth, nil)
	budget := jsonBody(t, got)
	if budget["obligations"] == nil || budget["receivables"] == nil ||
		asString(budget["cash"]) != "unknown" {
		t.Fatalf("budget: %v", budget)
	}

	// contacts
	got = do(t, h, "GET", "/api/v1/contacts/snapshot", nil, nil)
	snap := jsonBody(t, got)
	if asString(fmtAny(snap["total"])) != "0" || snap["pending_sources"] == nil {
		t.Fatalf("snapshot empty: %v", snap)
	}
	// 422 on unknown source; ingest + dedup + merge
	got = do(t, h, "POST", "/api/v1/contacts/ingest", auth, map[string]any{
		"source": "carrier-pigeon", "record": map[string]any{"emails": []any{"a@b.co"}}})
	if got.status != 422 || !strings.Contains(got.body, "planned sources") {
		t.Fatalf("ingest unknown source: %d %s", got.status, got.body)
	}
	got = do(t, h, "POST", "/api/v1/contacts/ingest", auth, map[string]any{
		"source": "mail", "record": map[string]any{
			"display_name": "Ana", "emails": []any{"  Ana@Example.COM "},
			"org": "Acme", "source_uid": "m1"}})
	if got.status != 200 || jsonBody(t, got)["merged"] != false {
		t.Fatalf("ingest: %d %s", got.status, got.body)
	}
	cid := asString(jsonBody(t, got)["contact_id"])
	if !strings.HasPrefix(cid, "c") {
		t.Fatalf("contact id shape: %s", cid)
	}
	got = do(t, h, "POST", "/api/v1/contacts/ingest", auth, map[string]any{
		"source": "mail", "record": map[string]any{
			"display_name": "Ana Dup", "emails": []any{"ana@example.com"},
			"org": "Acme", "source_uid": "m2", "external_id": "ext-1"}})
	if got.status != 200 || jsonBody(t, got)["merged"] != true {
		t.Fatalf("merge: %d %s", got.status, got.body)
	}
	got = do(t, h, "POST", "/api/v1/contacts/ingest", auth, map[string]any{
		"source": "mail", "record": map[string]any{"display_name": "No Identity"}})
	if got.status != 422 || !strings.Contains(got.body, "display_name+org identity") {
		t.Fatalf("identity gate: %d %s", got.status, got.body)
	}
	got = do(t, h, "GET", "/api/v1/contacts/search", nil, &map[string]string{"q": "ana"})
	results := jsonBody(t, got)["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("search: %d", len(results))
	}
	r0 := results[0].(map[string]any)
	if len(r0["source_refs"].([]any)) != 2 {
		t.Fatalf("merged refs: %v", r0["source_refs"])
	}
	if asString(r0["display_name"]) != "Ana Dup" || asString(r0["external_id"]) != "ext-1" {
		t.Fatalf("merge fields: %v", r0)
	}
	got = do(t, h, "GET", "/api/v1/contacts/"+cid, nil, nil)
	if got.status != 200 || asString(jsonBody(t, got)["contact_id"]) != cid {
		t.Fatalf("detail: %d %s", got.status, got.body)
	}
	got = do(t, h, "GET", "/api/v1/contacts/c-ghost", nil, nil)
	if got.status != 404 || !strings.Contains(got.body, "contact not found") {
		t.Fatalf("detail 404: %d", got.status)
	}
	// deferred legacy proxies keep their exact codes + findings
	checks := []struct {
		m, p string
		code int
		msg  string
	}{
		{"GET", "/api/contacts/search", 403, "S-04"},
		{"GET", "/api/orgs/search", 403, "S-04"},
		{"GET", "/api/contacts/c-1", 503, "harness"},
		{"GET", "/api/sync/status", 503, "harness"},
		{"POST", "/api/email/send", 403, "S-03"},
		{"GET", "/api/vault/item/i-1", 403, "S-02"},
	}
	for _, c := range checks {
		got = do(t, h, c.m, c.p, nil, nil)
		if got.status != c.code || !strings.Contains(got.body, c.msg) {
			t.Fatalf("%s %s: %d %s", c.m, c.p, got.status, got.body)
		}
	}
}

// TestParityBatteryFrameworkEmailRoutes — email inbox + HUD shapes.
func TestParityBatteryFrameworkEmailRoutes(t *testing.T) {
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")
	auth := bearer("tok-test")

	for _, ep := range [][2]string{
		{"GET", "/api/v1/email/accounts"}, {"GET", "/api/email/accounts"},
	} {
		if got := do(t, h, ep[0], ep[1], nil, nil); got.status != 401 {
			t.Fatalf("%s: %d", ep[1], got.status)
		}
	}
	got := do(t, h, "GET", "/api/v1/email/accounts", auth, nil)
	accounts := jsonBody(t, got)["accounts"].([]any)
	if len(accounts) != 14 {
		t.Fatalf("full 2.2.x account census: %d", len(accounts))
	}
	first := accounts[0].(map[string]any)
	if asString(first["id"]) != "owner" || asString(first["category"]) != "owner" {
		t.Fatalf("account row: %v", first)
	}
	// HUD presentation shape
	got = do(t, h, "GET", "/api/email/accounts", auth, nil)
	hud := jsonBody(t, got)
	if hud["categories"] == nil {
		t.Fatalf("hud categories: %v", hud)
	}
	hudAcc := hud["accounts"].([]any)[0].(map[string]any)
	if asString(hudAcc["icon"]) != "👤" || asString(hudAcc["color"]) != "#dc2626" {
		t.Fatalf("hud icons/colors: %v", hudAcc)
	}
	if asString(hudAcc["name"]) != "Owner" {
		t.Fatalf("display name: %v", hudAcc["name"])
	}
	// honest unread map
	got = do(t, h, "GET", "/api/email/unread/all", auth, nil)
	if len(got.body) < 2 {
		t.Fatalf("unread: %s", got.body)
	}
	// missing password env → honest v1 error text
	got = do(t, h, "GET", "/api/v1/email/check", auth, nil)
	if got.status != 503 || !strings.Contains(got.body, "not configured (missing password env)") {
		t.Fatalf("check honest error: %d %s", got.status, got.body)
	}
	got = do(t, h, "GET", "/api/v1/email/check?account=ghost", auth, nil)
	if got.status != 503 || !strings.Contains(got.body, "unknown account: ghost") {
		t.Fatalf("check unknown: %d %s", got.status, got.body)
	}
	t.Setenv("EMAIL_PASSWORD", "sentinel")
	got = do(t, h, "GET", "/api/v1/email/check", auth, nil)
	if got.status != 503 || !strings.Contains(got.body, "mail transport not configured") {
		t.Fatalf("check unregistered transport: %d %s", got.status, got.body)
	}
	got = do(t, h, "GET", "/api/email/inbox", auth, nil)
	if !strings.Contains(got.body, "mail transport not configured") {
		t.Fatalf("hud inbox honest: %s", got.body)
	}
	// write route needs office auth; HUD message route too
	got = do(t, h, "GET", "/api/v1/email/message?account=owner&message_id=m1", nil, nil)
	if got.status != 401 {
		t.Fatalf("v1 message auth: %d", got.status)
	}
	got = do(t, h, "GET", "/api/email/m1", auth, nil)
	// v1: the HUD message route returns 200 with {"error": ...} on adapter
	// errors (presentation envelope), 503 only on the unregistered inbox.
	if got.status != 200 || !strings.Contains(got.body, "fetch failed") {
		t.Fatalf("hud message shape: %d %s", got.status, got.body)
	}
}

// TestCollectionSyntheticTransport — injectable transport drives check/read
// and the collection run records metadata only.
func TestCollectionSyntheticTransport(t *testing.T) {
	db, err := orgstore.Open(filepath.Join(t.TempDir(), "ct.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PIXEL_DATA_DIR", "")
	t.Setenv("EMAIL_IMAP_HOST", "imap.example")
	t.Setenv("EMAIL_PASSWORD", "sentinel")
	inbox := &collect.EmailInboxAdapter{Transport: func(script string, envVars map[string]string) (result string) {
		return `{"emails": [{"id": "1", "from": "Acme <b@acme.com>", "subject": "Invoice inv-9 total $10.00", "date": "now", "seen": false}], "folder": "INBOX", "count": 1, "account": "owner@example.com"}`
	}}
	payload := inbox.Invoke("email.check", map[string]any{"account_id": "owner", "limit": 10})
	result := payload["result"].(map[string]any)
	if asString(fmtAny(result["count"])) != "1" {
		t.Fatalf("synthetic check: %v", payload)
	}
	// collection run through the store with the same adapter contract
	store := collect.NewCollectionStore(db)
	created, err := store.Create(map[string]any{
		"account": "owner", "scope": "company", "max_records": 10,
		"lookback_days": 30, "retention_days": 180, "enabled": 1})
	if err != nil {
		t.Fatal(err)
	}
	out, err := store.Collect(asString(created["policy_id"]), "owner", toMapSlice(result["emails"]))
	if err != nil {
		t.Fatal(err)
	}
	if asString(fmtAny(out["new"])) != "1" {
		t.Fatalf("collect: %v", out)
	}
	out2, _ := store.Collect(asString(created["policy_id"]), "owner", toMapSlice(result["emails"]))
	if asString(fmtAny(out2["new"])) != "0" || asString(fmtAny(out2["duplicates"])) != "1" {
		t.Fatalf("re-run dedup: %v", out2)
	}
	// financial extraction over the same collected record (metadata only)
	made, err := collect.RunCollectionFinancial(db, "company")
	if err != nil {
		t.Fatal(err)
	}
	if made["created"] != 1 || made["skipped"] != 0 {
		t.Fatalf("financial run: %v", made)
	}
}
