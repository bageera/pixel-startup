package pixel

// GO-2 route family (docs/GO-2md R12-R13): api/capabilities.py ports. Auth
// follows the v1 wiring: require_auth on every route; a session proves the
// OWNER workload in-process (pre_authenticated_workload), a bearer
// re-verifies through the executor's workload token map. Denials map to the
// generic 403 envelope — nothing sensitive is echoed.

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	web "go.laravel.com/web"

	pixelauth "app/internal/pixel"
	"app/internal/pixel/capexec"
	"app/internal/pixel/collect"
	"app/internal/pixel/orgstore"
)

// Runtime is the process-wide capability runtime, keyed by the org path
// (tests re-key via PIXEL_DATA_DIR + ResetRuntime like orgstore.Default).
type Runtime struct {
	Synthetic *capexec.SyntheticCredentialProvider
	Registry  *capexec.Registry
	Executor  *capexec.Executor
	Flow      *capexec.PlanFlow
	Retrieve  func(taskID string) (map[string]any, error)
	Ingest    func(event map[string]any, requestedBy string) (map[string]any, error)
}

var (
	rtMu   sync.Mutex
	rt     *Runtime
	rtPath string
)

func DefaultRuntime() (*Runtime, error) {
	rtMu.Lock()
	defer rtMu.Unlock()
	path := orgstore.OrgPath()
	if rt != nil && rtPath == path {
		return rt, nil
	}
	db, err := orgstore.Default()
	if err != nil {
		return nil, err
	}
	rt = nil
	rtPath = path
	registry := capexec.HonestBootRegistry()
	synthetic := capexec.NewSyntheticCredentialProvider()
	audit := orgstore.NewAuditStore(db)
	exec := &capexec.Executor{
		DB: db, Audit: audit, Employees: orgstore.NewEmployeeStore(db),
		Credentials: map[string]capexec.CredentialProvider{
			"synthetic": synthetic, "vaultwarden": &capexec.BlockedVaultwardenProvider{},
		},
		Adapters: capexec.SyntheticAdapters(),
	}
	exec.Adapters["delegate_task"] = capexec.MakeDelegationAdapter(db, registry, audit)
	if url := strings.TrimRight(os.Getenv("MATTERMOST_URL"), "/"); url != "" && strings.TrimSpace(os.Getenv("MATTERMOST_TOKEN")) != "" {
		var mmChannels []string
		for _, ch := range strings.Split(os.Getenv("MATTERMOST_CHANNELS"), ",") {
			if c := strings.TrimSpace(ch); c != "" {
				mmChannels = append(mmChannels, c)
			}
		}
		mm := collect.NewMattermostAdapter(url, os.Getenv("MATTERMOST_TOKEN"), mmChannels, nil, os.Getenv("MATTERMOST_TEAM"))
		exec.Adapters["comm_post"] = func(payload map[string]any, employeeID, credential string) map[string]any {
			ch, _ := payload["channel"].(string)
			tx, _ := payload["text"].(string)
			co, _ := payload["correlation_id"].(string)
			resp, err := mm.Invoke("comm.post", map[string]any{"channel": ch, "text": tx, "correlation_id": co})
			if err != nil {
				return map[string]any{"delivered": false, "error": err.Error()}
			}
			return resp
		}
	}
	// 2.2.10 email_compose: approval-gated external email (compose + send).
	// Engine: EmailAdapter (compose, owner-approval policy, replay dedup).
	// Transport: net/smtp STARTTLS from EMAIL_* env when present; nil client
	// = honest BLOCKED sends (compose still returns pending_approval drafts).
	emailHost := collect.DefaultSMTPHost
	if v := strings.TrimSpace(os.Getenv("SMTP_HOST")); v != "" {
		emailHost = v
	}
	emailAdapter := collect.NewEmailAdapter(collect.SMTPSendClient(emailHost, os.Getenv("EMAIL_USER"), os.Getenv("EMAIL_PASSWORD")))
	exec.Adapters["email_compose"] = func(payload map[string]any, employeeID, credential string) map[string]any {
		op, _ := payload["operation"].(string)
		if op == "" {
			op = "email.compose"
		}
		out, err := emailAdapter.Invoke(op, payload)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		return out
	}
	settings := pixelauth.LoadSettings()
	// v1: workload_tokens={settings.pixel_api_token or "": "workload.automation"}
	exec.WorkloadTokens = map[string]string{settings.APIToken: "workload.automation"}
	rt = &Runtime{
		Synthetic: synthetic,
		Registry:  registry,
		Executor:  exec,
		Flow:      capexec.MakePlanFlow(db, registry, audit),
		Retrieve:  capexec.MakeResultRetriever(db, registry, audit),
		Ingest:    capexec.MakeFederationIngest(db, registry, audit),
	}
	return rt, nil
}

var _ = fmt.Sprintf // retained import parity; fmt used in notifyPlan

func httpEnvelope(status int, message string) *web.Response {
	return web.JSON(pixelauth.ErrorEnvelope(status, message)).WithStatus(status)
}

// DelegationAuth returns "" (denied) or the v1 require_auth method.
func delegationAuth(r *web.Request) (string, bool) {
	return pixelauth.LoadSettings().RequireAuth(r.BearerToken(), r.CookieValue(pixelauth.CookieName))
}

// GET /api/v1/delegate/{task_id}/plan (G23-3a)
func DelegationPlan(r *web.Request) *web.Response {
	method, ok := delegationAuth(r)
	if !ok {
		return unauth()
	}
	_ = method
	rt, err := DefaultRuntime()
	if err != nil || rt.Flow == nil {
		return httpEnvelope(503, "delegation service unavailable")
	}
	info, err := rt.Flow.PlanFor(r.PathValue("task_id"))
	if err != nil {
		if isDelegationFailure(err) {
			return httpEnvelope(404, "task not found")
		}
		return httpEnvelope(500, "internal error")
	}
	out := map[string]any{}
	for k, v := range info {
		out[k] = v
	}
	// Mattermost is the NOTIFICATION surface when registered (GO-6 adapter);
	// the approvals-row record stays the only authorization.
	notified := map[string]any{"notified": false, "reason": "mattermost not configured"}
	if p, ok := rt.Registry.Get("mattermost"); ok && p.Handler != nil {
		notified = notifyPlan(p, out)
	}
	out["mattermost"] = notified
	return web.JSON(out)
}

func notifyPlan(p *capexec.Provider, info map[string]any) map[string]any {
	defer func() { _ = recover() }()
	resp := p.Handler.Invoke("comm.post", map[string]any{
		"channel":        "",
		"text":           fmt.Sprintf("Plan review requested: %v — approve in the office.", info["task_id"]),
		"correlation_id": fmt.Sprintf("plan.%v", info["task_id"]),
	})
	_ = resp
	return map[string]any{"notified": true}
}

// POST /api/v1/delegate/{task_id}/review (G23-3a owner decision)
func DelegationReview(r *web.Request) *web.Response {
	method, ok := delegationAuth(r)
	if !ok {
		return unauth()
	}
	_ = method
	rt, err := DefaultRuntime()
	if err != nil || rt.Flow == nil {
		return httpEnvelope(503, "delegation service unavailable")
	}
	var body struct {
		Decision string `json:"decision"`
	}
	_ = r.JSONInto(&body)
	decidedBy := "owner.session"
	out, err := rt.Flow.Review(r.PathValue("task_id"), body.Decision, decidedBy)
	if err != nil {
		if isDelegationFailure(err) {
			if strings.Contains(err.Error(), "unknown task") {
				return httpEnvelope(404, err.Error())
			}
			return httpEnvelope(409, err.Error())
		}
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(out)
}

// GET /api/v1/delegate/{task_id}/result
func DelegationResult(r *web.Request) *web.Response {
	method, ok := delegationAuth(r)
	if !ok {
		return unauth()
	}
	_ = method
	rt, err := DefaultRuntime()
	if err != nil || rt.Retrieve == nil {
		return httpEnvelope(503, "delegation service unavailable")
	}
	out, err := rt.Retrieve(r.PathValue("task_id"))
	if err != nil {
		if isDelegationFailure(err) {
			return httpEnvelope(404, "task not found")
		}
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(out)
}

// POST /api/v1/federation/events (G23 ingest; idempotent by event id)
func FederationEvents(r *web.Request) *web.Response {
	method, ok := delegationAuth(r)
	if !ok {
		return unauth()
	}
	_ = method
	rt, err := DefaultRuntime()
	if err != nil || rt.Ingest == nil {
		return httpEnvelope(503, "delegation service unavailable")
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	out, err := rt.Ingest(body, "chief.human")
	if err != nil {
		if isDelegationFailure(err) {
			return httpEnvelope(400, err.Error())
		}
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(out)
}

// GET /api/v1/federation/manifest
func FederationManifest(r *web.Request) *web.Response {
	if _, ok := delegationAuth(r); !ok {
		return unauth()
	}
	return web.JSON(map[string]any{"manifest": capexec.Manifest})
}

// POST /api/v1/capabilities/execute (G10 HTTP surface)
func ExecuteCapability(r *web.Request) *web.Response {
	method, ok := delegationAuth(r)
	if !ok {
		return unauth()
	}
	rt, err := DefaultRuntime()
	if err != nil || rt.Executor == nil {
		return httpEnvelope(503, "delegation service unavailable")
	}
	var body map[string]any
	_ = r.JSONInto(&body)
	if body == nil {
		body = map[string]any{}
	}
	payload, _ := body["payload"].(map[string]any)
	if payload == nil {
		payload = map[string]any{}
	}
	// G34-C contract 4: values never cross this boundary — ENV KEY NAMES only.
	envelope := map[string]any{}
	if body["provider_ref"] != nil || body["expected_evidence"] != nil {
		envelope["provider_ref"] = truncate(asString(body["provider_ref"]), 120)
		envelope["expected_evidence"] = truncate(asString(body["expected_evidence"]), 200)
	}
	if refs, present := body["credential_refs"]; present && refs != nil {
		list, listOK := refs.([]any)
		if !listOK || len(list) > 8 {
			return httpEnvelope(400, "credential_refs must be <=8 ENV KEY NAMES")
		}
		clean := make([]any, 0, len(list))
		for _, r0 := range list {
			s, _ := r0.(string)
			if !envKeyRe.MatchString(s) {
				return httpEnvelope(400, "credential_refs must be <=8 ENV KEY NAMES")
			}
			clean = append(clean, s)
		}
		envelope["credential_refs"] = clean
	}
	if raw, present := body["expiration"]; present && raw != nil {
		s := asString(raw)
		expiry, perr := time.Parse(time.RFC3339, strings.ReplaceAll(s, "Z", "+00:00"))
		if perr != nil {
			return httpEnvelope(400, "expiration must be ISO-8601")
		}
		if expiry.Before(time.Now()) {
			return httpEnvelope(400, "execution envelope already expired")
		}
		envelope["expiration"] = s
	}
	if len(envelope) > 0 {
		merged := map[string]any{}
		for k, v := range payload {
			merged[k] = v
		}
		merged["envelope"] = envelope
		payload = merged
	}
	requestBody := map[string]any{
		"binding_id":  body["binding_id"],
		"capability":  body["capability"],
		"request_key": body["request_key"],
		"payload":     payload,
		"scope":       body["scope"],
		"employee_id": body["employee_id"],
	}
	if method == "session" { // the owner session was proven in-process
		requestBody["pre_authenticated_workload"] = "workload.owner"
	} else {
		header := r.Header.Get("Authorization")
		requestBody["workload_token"] = strings.TrimPrefix(header, "Bearer ")
	}
	out, err := rt.Executor.Execute(requestBody)
	if err != nil {
		if denied, isDenied := err.(*capexec.CapabilityDenied); isDenied {
			_ = denied
			// generic 403 — nothing sensitive is echoed
			return httpEnvelope(403, "capability execution denied")
		}
		if isDelegationFailure(err) {
			// refusal at the delegation boundary is client-side: honest 400
			return httpEnvelope(400, err.Error())
		}
		return httpEnvelope(500, "internal error")
	}
	return web.JSON(out)
}

var envKeyRe = regexp.MustCompile("^[A-Z][A-Z0-9_]{0,63}$")

func isDelegationFailure(err error) bool {
	_, ok := err.(*capexec.DelegationFailure)
	return ok
}

func truncate(s string, n int) string {
	if s == "" {
		return ""
	}
	if len(s) > n {
		return s[:n]
	}
	return s
}
