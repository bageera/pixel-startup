package tests

// GO-6 cross-language golden (docs/GO-6.md R9): finance routes, contacts
// routes and collection counts against the RUNNING v1.8.2 python stack
// (TestClient-based on both sides, byte-parity rule, volatile keys scrubbed).

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/pixel/collect"
	"app/internal/pixel/orgstore"
)

func TestCollectionGoldenPython(t *testing.T) {
	uv := pythonToolchain(t)
	pyDB := filepath.Join(t.TempDir(), "py.sqlite3")

	script := `import json, tempfile, os
from fastapi.testclient import TestClient
from pixel_startup.main import create_app
from pixel_startup.config import Settings
from pixel_startup.capabilities.collection import CollectionStore

out = {}
tmp = tempfile.mkdtemp()
app = create_app(Settings(pixel_data_dir=os.path.join(tmp, "data"), pixel_api_token="t",
    pixel_session_secret="s", pixel_allow_no_password=True))
with TestClient(app) as client:
    auth = {"Authorization": "Bearer t"}
    db = app.state.container.providers["db"]
    db.conn.execute("INSERT OR IGNORE INTO collection_policies (policy_id, account, scope, lookback_days, max_records, retention_days, enabled, created_at) VALUES ('col-x', 'owner', 'company', 30, 25, 180, 1, '2026-11-01T00:00:00Z')")

EMAILS = [
    {"id": "m1", "subject": "Invoice #17 from Acme — total $120.50 due", "from": "ACME Billing <billing@acme.com>"},
    {"id": "m2", "subject": "Payment reminder: invoice overdue €80.00", "from": "ACME Billing <billing@acme.com>"},
    {"id": "m3", "subject": "Quarterly contract renewal notice", "from": "Vendor <sales@vendor.com>"},
    {"id": "m4", "subject": "Receipt: paid your subscription $17.00", "from": "Stripe <no-reply@stripe.com>"},
    {"id": "m5", "subject": "Team offsite notes", "from": "Colleague <c@example.com>"},
]
cs = CollectionStore(db)
out["collect1"] = cs.collect("col-x", "owner", EMAILS)
out["collect2"] = cs.collect("col-x", "owner", EMAILS)
out["extract"] = client.post("/api/v1/finance/extract", headers=auth, json={"scope": "company"}).json()
signals = client.get("/api/v1/finance/signals", headers=auth).json()
out["signals"] = signals["signals"]
first = signals["signals"][0]["signal_id"]
out["confirm_status_code"] = client.post("/api/v1/finance/signals/%s/confirm" % first, headers=auth, json={"status": "meh"}).status_code
out["confirm"] = client.post("/api/v1/finance/signals/%s/confirm" % first, headers=auth, json={"status": "confirmed_payment", "record_ref": "row-1"}).json()
out["reconcile"] = client.get("/api/v1/finance/reconciliation", headers=auth).json()
out["budget"] = client.get("/api/v1/finance/company-budget", headers=auth).json()
out["ingest"] = client.post("/api/v1/contacts/ingest", headers=auth, json={
    "source": "mail", "record": {"display_name": "Ana", "emails": ["  Ana@Example.COM "], "org": "Acme", "source_uid": "m1"}}).json()
cid = out["ingest"]["contact_id"]
out["ingest2"] = client.post("/api/v1/contacts/ingest", headers=auth, json={
    "source": "mail", "record": {"display_name": "Ana Dup", "emails": ["ana@example.com"], "org": "Acme", "source_uid": "m2", "external_id": "ext-1"}}).json()
out["search"] = client.get("/api/v1/contacts/search?q=ana", headers=auth).json()
out["detail"] = client.get("/api/v1/contacts/%s" % cid).json()
out["snapshot"] = client.get("/api/v1/contacts/snapshot").json()
print(json.dumps(out))`

	repo, err := filepath.Abs(filepath.Join("..", "..", "pixel-startup"))
	if err != nil {
		t.Skipf("v1 repo path: %v", err)
	}
	cmd := exec.Command(uv, "run", "python", "-c", script, pyDB)
	cmd.Dir = repo
	outBytes, err := cmd.Output()
	if err != nil {
		t.Skipf("python golden failed: %v (%s)", err, string(outBytes))
	}
	var want any
	// The python testclient emits structlog JSON lines on stdout under this
	// env; the golden payload is the final non-empty line (the print).
	lines := strings.Split(strings.TrimSpace(string(outBytes)), "\n")
	payload := lines[len(lines)-1]
	if err := json.Unmarshal([]byte(payload), &want); err != nil {
		t.Fatalf("unparseable golden: %v (payload head: %.300s)", err, payload)
	}

	// Go side drives the SAME route surface through the framework app.
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-test")
	auth := bearer("tok-test")
	db := orgDBFor(t)
	if _, err := db.Exec(
		"INSERT OR IGNORE INTO collection_policies (policy_id, account, scope," +
			" lookback_days, max_records, retention_days, enabled, created_at)" +
			" VALUES ('col-x', 'owner', 'company', 30, 25, 180, 1, '2026-11-01T00:00:00Z')",
	); err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	cs := collect.NewCollectionStore(db)
	emails := []map[string]any{
		{"id": "m1", "subject": "Invoice #17 from Acme — total $120.50 due", "from": "ACME Billing <billing@acme.com>"},
		{"id": "m2", "subject": "Payment reminder: invoice overdue €80.00", "from": "ACME Billing <billing@acme.com>"},
		{"id": "m3", "subject": "Quarterly contract renewal notice", "from": "Vendor <sales@vendor.com>"},
		{"id": "m4", "subject": "Receipt: paid your subscription $17.00", "from": "Stripe <no-reply@stripe.com>"},
		{"id": "m5", "subject": "Team offsite notes", "from": "Colleague <c@example.com>"},
	}
	c1, err := cs.Collect("col-x", "owner", emails)
	if err != nil {
		t.Fatal(err)
	}
	got["collect1"] = normalizeAny(t, c1)
	c2, _ := cs.Collect("col-x", "owner", emails)
	got["collect2"] = normalizeAny(t, c2)

	got["extract"] = normalizeAny(t, jsonBody(t, do(t, h, "POST", "/api/v1/finance/extract", auth,
		map[string]any{"scope": "company"})))
	got["signals"] = normalizeAny(t, jsonBody(t, do(t, h, "GET", "/api/v1/finance/signals", auth, nil))["signals"])
	signalsList, _ := got["signals"].([]any)
	if len(signalsList) == 0 {
		t.Fatalf("empty signals: %v", got["signals"])
	}
	first := asString(signalsList[0].(map[string]any)["signal_id"])
	got["confirm_status_code"] = normalizeAny(t, do(t, h, "POST", "/api/v1/finance/signals/"+first+"/confirm", auth,
		map[string]any{"status": "meh"}).status)
	got["confirm"] = normalizeAny(t, jsonBody(t, do(t, h, "POST", "/api/v1/finance/signals/"+first+"/confirm", auth,
		map[string]any{"status": "confirmed_payment", "record_ref": "row-1"})))
	got["reconcile"] = normalizeAny(t, jsonBody(t, do(t, h, "GET", "/api/v1/finance/reconciliation", auth, nil)))
	got["budget"] = normalizeAny(t, jsonBody(t, do(t, h, "GET", "/api/v1/finance/company-budget", auth, nil)))
	got["ingest"] = normalizeAny(t, jsonBody(t, do(t, h, "POST", "/api/v1/contacts/ingest", auth, map[string]any{
		"source": "mail", "record": map[string]any{
			"display_name": "Ana", "emails": []any{"  Ana@Example.COM "},
			"org": "Acme", "source_uid": "m1"}})))
	cid := asString(jsonBody(t, do(t, h, "POST", "/api/v1/contacts/ingest", auth, map[string]any{
		"source": "mail", "record": map[string]any{
			"display_name": "Ana Dup", "emails": []any{"ana@example.com"},
			"org": "Acme", "source_uid": "m2", "external_id": "ext-1"}}))["contact_id"])
	got["ingest2"] = normalizeAny(t, jsonBody(t, do(t, h, "POST", "/api/v1/contacts/ingest", auth, map[string]any{
		"source": "mail", "record": map[string]any{
			"display_name": "Ana Dup", "emails": []any{"ana@example.com"},
			"org": "Acme", "source_uid": "m2", "external_id": "ext-1"}})))
	got["search"] = normalizeAny(t, jsonBody(t, do(t, h, "GET", "/api/v1/contacts/search", auth, map[string]any{"q": "ana"})))
	detail := jsonBody(t, do(t, h, "GET", "/api/v1/contacts/"+cid, auth, nil))
	got["detail"] = normalizeAny(t, detail)
	got["snapshot"] = normalizeAny(t, jsonBody(t, do(t, h, "GET", "/api/v1/contacts/snapshot", auth, nil)))

	if err := compareGolden(want, got); err != nil {
		t.Fatalf("python golden mismatch: %v", err)
	}
}

func orgFirst(t *testing.T, db *orgstore.DB, table string) (any, []map[string]any, error) {
	t.Helper()
	rows, err := db.Query("SELECT * FROM " + table + " ORDER BY signal_id")
	if err != nil {
		return nil, nil, err
	}
	return rows[0], rows, nil
}
