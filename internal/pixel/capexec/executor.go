// Package capexec is the verbatim Go port of v1.8.x capabilities/{registry,
// providers,executor,delegation,federation}.py (docs/GO-2.md R1-R15).
// Behavior, error strings, state names and audit ids are byte-pinned.
package capexec

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"app/internal/pixel/office"
	"app/internal/pixel/orgstore"
)

// ---- errors (registry.py CapabilityDenied; delegation.DelegationFailure) ----

type CapabilityDenied struct{ msg string }

func (e *CapabilityDenied) Error() string { return e.msg }
func Deny(format string, args ...any) *CapabilityDenied {
	return &CapabilityDenied{msg: fmt.Sprintf(format, args...)}
}

type DelegationFailure struct{ msg string }

func (e *DelegationFailure) Error() string { return e.msg }
func Failure(format string, args ...any) *DelegationFailure {
	return &DelegationFailure{msg: fmt.Sprintf(format, args...)}
}

// ---- registry.py: every executable capability is DECLARED (fail closed) ----

type Capability struct {
	CapabilityID       string
	Adapter            string
	Scopes             []string
	RequiresApproval   bool
	RequiresCredential bool
	CredentialProvider string
	Description        string
}

// CAPABILITIES verbatim (registry.py).
var Capabilities = map[string]*Capability{
	"synthetic.report": {CapabilityID: "synthetic.report", Adapter: "synthetic_report",
		Scopes: []string{"company", "shared"}, Description: "Synthetic read-only briefing/report operation (qualification)."},
	"synthetic.restricted.write": {CapabilityID: "synthetic.restricted.write", Adapter: "synthetic_restricted_write",
		Scopes: []string{"company"}, RequiresApproval: true,
		Description: "Synthetic side-effecting write gated behind an approval (qualification)."},
	"vault.credential.op": {CapabilityID: "vault.credential.op", Adapter: "synthetic_credential_use",
		Scopes: []string{"company"}, RequiresApproval: true, RequiresCredential: true,
		CredentialProvider: "synthetic",
		Description:        "Resolves a scoped credential and uses it inside the executor boundary; result is redacted before return (qualification)."},
	"delegate.hermes.task": {CapabilityID: "delegate.hermes.task", Adapter: "delegate_task",
		Scopes: []string{"company", "shared"}, Description: "G14 cross-harness delegation: persist task, dispatch via the target harness handler, record correlation; unconfigured harnesses cancel honestly (B1/B5), never fabricate."},
	"delegate.openclaw.task": {CapabilityID: "delegate.openclaw.task", Adapter: "delegate_task",
		Scopes: []string{"company", "shared"}, Description: "G36-2: openclaw dispatch through the gateway's OpenAI-compatible chat-completions surface (single-turn execution; offline cancels B1)."},
	"email.check": {CapabilityID: "email.check", Adapter: "email_check",
		Scopes: []string{"company", "shared"}, Description: "Read-only INBOX summary for one office account (GO-6 adapter)."},
	"email.read": {CapabilityID: "email.read", Adapter: "email_read",
		Scopes: []string{"company", "shared"}, Description: "Read-only single-message body fetch (GO-6 adapter)."},
	"email.archive": {CapabilityID: "email.archive", Adapter: "email_archive",
		Scopes:      []string{"company", "shared"},
		Description: "2.2.9 archive surface: mark-read/mark-unread/move/copy/delete explicit message ids on one office account (id-scoped writes only)."},
	"email.classify": {CapabilityID: "email.classify", Adapter: "email_classify",
		Scopes:      []string{"company", "shared"},
		Description: "2.2.9 read-only census: per-folder counts + rule-scored buckets that PROPOSE a sort; never writes."},
	"messaging.post": {CapabilityID: "messaging.post", Adapter: "comm_post",
		Scopes:      []string{"comms.post", "company"},
		Description: "G23 federation: pixel-owned outbound comms post (comm.post adapter; channel from payload)."},
}

// ---- providers.py: credentials resolved INSIDE the executor boundary only ----

type CredentialProvider interface {
	GetCredential(credentialRef string) (string, error)
}

type ProviderUnavailable struct{ msg string }

func (e *ProviderUnavailable) Error() string { return e.msg }

// SyntheticCredentialProvider (qualification; no real secrets ever).
type SyntheticCredentialProvider struct{ creds map[string]string }

func NewSyntheticCredentialProvider() *SyntheticCredentialProvider {
	return &SyntheticCredentialProvider{creds: map[string]string{}}
}
func (p *SyntheticCredentialProvider) Seed(ref, value string) { p.creds[ref] = value }
func (p *SyntheticCredentialProvider) Revoke(ref string)      { delete(p.creds, ref) }
func (p *SyntheticCredentialProvider) GetCredential(ref string) (string, error) {
	v, ok := p.creds[ref]
	if !ok {
		return "", &ProviderUnavailable{msg: fmt.Sprintf("credential unavailable: %s", ref)}
	}
	return v, nil
}

// BlockedVaultwardenProvider honestly can never fabricate a value.
type BlockedVaultwardenProvider struct{}

func (p *BlockedVaultwardenProvider) GetCredential(string) (string, error) {
	return "", &ProviderUnavailable{msg: "vaultwarden live integration BLOCKED: no credentials/connectivity (G10 ledger verdict); no fallback is permitted"}
}

// DEFAULT_ADAPTERS verbatim (executor.py) — never echoes the credential value.
func SyntheticAdapters() map[string]Adapter {
	return map[string]Adapter{
		"synthetic_report": func(payload map[string]any, employeeID, credential string) map[string]any {
			topic := "status"
			if v, ok := payload["topic"]; ok {
				topic = asStr(v)
			}
			return map[string]any{"report": map[string]any{"topic": topic, "generated_by": employeeID}}
		},
		"synthetic_restricted_write": func(payload map[string]any, _, _ string) map[string]any {
			artifact := "synthetic"
			if v, ok := payload["artifact"]; ok {
				artifact = asStr(v)
			}
			return map[string]any{"written": true, "artifact": artifact}
		},
		"synthetic_credential_use": func(_ map[string]any, _, credential string) map[string]any {
			return map[string]any{
				"result":          "operation executed inside the executor boundary",
				"credential_used": credential != "",
			}
		},
	}
}

func asStr(v any) string { s, _ := v.(string); return s }

// ---- capability decision helpers (executor.py E3/E4/E9) ----

func GrantCapabilityApproval(db *orgstore.DB, capability, scope, requestedBy string) (string, error) {
	// E4: a recorded-and-valid approved decision is REUSED.
	row, err := db.QueryOne(
		"SELECT approval_id FROM capability_approvals WHERE capability = ? AND scope = ? AND status = 'approved' LIMIT 1",
		capability, scope)
	if err != nil {
		return "", err
	}
	if row != nil {
		return asStr(row["approval_id"]), nil
	}
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	approvalID := fmt.Sprintf("approv.%s.%s.%s", capability, scope, hex.EncodeToString(raw))
	_, err = db.Exec(
		"INSERT INTO capability_approvals (approval_id, capability, scope, requested_by, status, decided_by, created_at) VALUES (?, ?, ?, ?, 'approved', ?, ?)",
		approvalID, capability, scope, requestedBy, requestedBy, orgstore.Now())
	return approvalID, err
}

func RevokeCapabilityApproval(db *orgstore.DB, capability, scope string) (int64, error) {
	n, err := db.Exec(
		"UPDATE capability_approvals SET status = 'revoked' WHERE capability = ? AND scope = ? AND status = 'approved'",
		capability, scope)
	return n, err
}

func CapabilityDecisionRef(db *orgstore.DB, capability, scope string) (string, error) {
	row, err := db.QueryOne(
		"SELECT approval_id FROM capability_approvals WHERE capability = ? AND scope = ? AND status = 'approved' LIMIT 1",
		capability, scope)
	if err != nil || row == nil {
		return "", err
	}
	return asStr(row["approval_id"]), nil
}

// F2 scope lifecycle: household activation is a standing revocable CHO decision.
func HouseholdActive(db *orgstore.DB) bool {
	ref, _ := CapabilityDecisionRef(db, "scope.activation", "household")
	return ref != ""
}

func ActivateHousehold(db *orgstore.DB, requestedBy string) (string, error) {
	return GrantCapabilityApproval(db, "scope.activation", "household", requestedBy)
}

// ---- provider registry (main.py wiring shape: id -> handler) ----

type Handler interface {
	Invoke(op string, body map[string]any) map[string]any
}

type Provider struct {
	ID       string
	Category string
	Handler  Handler
}

type Registry struct{ providers map[string]*Provider }

func NewRegistry() *Registry             { return &Registry{providers: map[string]*Provider{}} }
func (r *Registry) Register(p *Provider) { r.providers[p.ID] = p }
func (r *Registry) Get(id string) (*Provider, bool) {
	p, ok := r.providers[id]
	return p, ok
}
func (r *Registry) InvokeProvider(id, op string, body map[string]any) (map[string]any, error) {
	p, ok := r.providers[id]
	if !ok || p.Handler == nil {
		return nil, fmt.Errorf("provider not registered: %s", id)
	}
	return p.Handler.Invoke(op, body), nil
}

// Boot-time honest harness registry: hermes reports task.submit unsupported
// (B5); openclaw rides the REAL GO-8 R4 adapter when the gateway URL is
// configured (token optional per openclaw.py:53 — B1 stays at the
// bootstrap/delegation layer where URL+TOKEN gate the live dispatch leg);
// absent URL keeps the byte-stable offline refusal. Fake handlers in tests
// replace these wholesale.
func HonestBootRegistry() *Registry {
	r := NewRegistry()
	r.Register(&Provider{ID: "hermes_home", Category: "agent_harness", Handler: unsupportedHandler{"hermes does not support task.submit"}})
	if gw := strings.TrimRight(os.Getenv("OPENCLAW_GATEWAY_URL"), "/"); gw != "" {
		r.Register(&Provider{ID: "openclaw_gateway", Category: "agent_harness",
			Handler: office.NewOpenClawExecution(gw, os.Getenv("OPENCLAW_GATEWAY_TOKEN"),
				"", office.OpenClawLiveTransport())})
	} else {
		r.Register(&Provider{ID: "openclaw_gateway", Category: "agent_harness", Handler: unsupportedHandler{"gateway offline (OPENCLAW_GATEWAY_URL unset)"}})
	}
	return r
}

type unsupportedHandler struct{ reason string }

func (u unsupportedHandler) Invoke(string, map[string]any) map[string]any {
	return map[string]any{"supported": false, "reason": u.reason}
}

// ---- executor.py: the G10 pipeline (9 steps, fail closed, audited) ----

var activeLifecycles = map[string]bool{"available": true, "working": true, "waiting": true, "on_demand": true}

var secretKeys = map[string]bool{"credential": true, "password": true, "secret": true, "token": true, "value": true, "api_key": true}

type Adapter func(payload map[string]any, employeeID, credential string) map[string]any

type Executor struct {
	DB             *orgstore.DB
	Audit          *orgstore.AuditStore
	Employees      *orgstore.EmployeeStore
	Credentials    map[string]CredentialProvider
	Adapters       map[string]Adapter
	WorkloadTokens map[string]string // token -> workload id (no default)
}

// authenticate (step 1): no default identity; constant-time compare.
func (x *Executor) Authenticate(workloadToken string) (string, error) {
	for token, workload := range x.WorkloadTokens {
		if workloadToken == "" || token == "" {
			continue
		}
		if subtleEqual(workloadToken, token) {
			return workload, nil
		}
	}
	return "", Deny("workload authentication failed")
}

func subtleEqual(a, b string) bool { return hmac.Equal([]byte(a), []byte(b)) }

// resolveIdentity (step 2): proof from the VERIFIED binding, never a claim.
func (x *Executor) ResolveIdentity(bindingID string) (string, map[string]any, error) {
	row, err := x.DB.QueryOne(
		"SELECT * FROM runtime_bindings WHERE binding_id = ? AND active = 1", bindingID)
	if err != nil {
		return "", nil, err
	}
	if row == nil {
		return "", nil, Deny("runtime binding not found or revoked")
	}
	employeeID := asStr(row["employee_id"])
	employee, err := x.Employees.Get(employeeID)
	if err != nil {
		return "", nil, err
	}
	verified, _ := employee["verified_binding"].(map[string]any)
	if employee == nil || verified == nil || asStr(verified["binding_id"]) != bindingID {
		return "", nil, Deny("binding is not verified for any employee")
	}
	if !activeLifecycles[asStr(employee["lifecycle"])] {
		return "", nil, Deny("employee is not in an actionable lifecycle state")
	}
	return employeeID, employee, nil
}

// authorize (steps 3+4): declared capability, grants, scope, approval.
func (x *Executor) Authorize(employee map[string]any, capabilityID, scope string) (*Capability, error) {
	cap := Capabilities[capabilityID]
	if cap == nil {
		return nil, Deny("unknown capability")
	}
	granted, _ := employee["authorization_context"].([]any)
	authorized := false
	for _, g := range granted {
		if asStr(g) == capabilityID {
			authorized = true
		}
	}
	if !authorized {
		return nil, Deny("capability not authorized for this employee")
	}
	validScope := false
	for _, s := range cap.Scopes {
		if s == scope {
			validScope = true
		}
	}
	if !validScope {
		return nil, Deny("scope is not valid for this capability")
	}
	if scope != asStr(employee["operational_scope"]) && asStr(employee["operational_scope"]) != "shared" {
		return nil, Deny("scope is outside the employee's operational scope")
	}
	if cap.RequiresApproval {
		row, err := x.DB.QueryOne(
			"SELECT approval_id FROM capability_approvals WHERE capability = ? AND scope = ? AND status = 'approved'",
			capabilityID, scope)
		if err != nil {
			return nil, err
		}
		if row == nil {
			return nil, Deny("approval required and not granted")
		}
	}
	return cap, nil
}

// resolveCredential (step 5): declared provider only, never a fallback.
func (x *Executor) ResolveCredential(cap *Capability, payload map[string]any, scope string) (string, error) {
	if !cap.RequiresCredential {
		return "", nil
	}
	provider, ok := x.Credentials[cap.CredentialProvider]
	if !ok {
		return "", Deny("credential provider not provisioned (fail closed)")
	}
	ref := asStr(payload["credential_ref"])
	if strings.TrimSpace(ref) == "" {
		return "", Deny("missing scoped credential reference")
	}
	if !strings.HasPrefix(ref, scope+".") {
		return "", Deny("credential reference is outside the approved scope")
	}
	value, err := provider.GetCredential(ref)
	if err != nil {
		return "", Deny("credential provider failed; operation refused (%s)", err.Error())
	}
	return value, nil
}

// redact (step 7): secret keys replaced, known secret values scrubbed.
func (x *Executor) Redact(node any, secrets []string) (any, int) {
	redactions := 0
	switch v := node.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, value := range v {
			if secretKeys[strings.ToLower(key)] {
				out[key] = "[REDACTED]"
				redactions++
				continue
			}
			child, n := x.Redact(value, secrets)
			redactions += n
			out[key] = child
		}
		return out, redactions
	case []any:
		items := make([]any, 0, len(v))
		for _, item := range v {
			child, n := x.Redact(item, secrets)
			redactions += n
			items = append(items, child)
		}
		return items, redactions
	case string:
		for _, secret := range secrets {
			if secret != "" && strings.Contains(v, secret) {
				v = strings.ReplaceAll(v, secret, "[REDACTED]")
				redactions++
			}
		}
		return v, redactions
	}
	return node, redactions
}

// Execute is the pipeline (executor.py:210-275): replay/idempotency + audit.
func (x *Executor) Execute(request map[string]any) (map[string]any, error) {
	capabilityID := asStr(request["capability"])
	if strings.TrimSpace(capabilityID) == "" {
		return nil, Deny("malformed request: capability required")
	}
	requestKey := asStr(request["request_key"])
	if strings.TrimSpace(requestKey) == "" {
		return nil, Deny("malformed request: request_key required")
	}
	bindingID := asStr(request["binding_id"])
	if strings.TrimSpace(bindingID) == "" {
		return nil, Deny("malformed request: binding_id required")
	}
	payload, _ := request["payload"].(map[string]any)
	if payload == nil {
		payload = map[string]any{}
	}

	// require_auth already proved the owner session; the bearer re-verifies.
	workload := asStr(request["pre_authenticated_workload"])
	if workload == "" {
		w, err := x.Authenticate(asStr(request["workload_token"]))
		if err != nil {
			return nil, err
		}
		workload = w
	}
	employeeID, employee, err := x.ResolveIdentity(bindingID)
	if err != nil {
		return nil, err
	}
	if claimed := asStr(request["employee_id"]); claimed != "" && claimed != employeeID {
		return nil, Deny("identity mismatch between claim and binding proof")
	}
	scope := asStr(request["scope"])
	if scope == "" {
		scope = asStr(employee["operational_scope"])
	}
	cap, err := x.Authorize(employee, capabilityID, scope)
	if err != nil {
		return nil, err
	}

	// replay / idempotency (executions.request_key UNIQUE)
	prior, err := x.DB.QueryOne("SELECT status, result FROM executions WHERE request_key = ?", requestKey)
	if err != nil {
		return nil, err
	}
	if prior != nil {
		if asStr(prior["status"]) == "completed" {
			var recorded map[string]any
			_ = json.Unmarshal([]byte(asStr(prior["result"])), &recorded)
			out := map[string]any{"replayed": true}
			for k, v := range recorded {
				out[k] = v
			}
			return out, nil
		}
		if asStr(prior["status"]) != "blocked" {
			// refused replay (no race); blocked stays retryable (G35-A R1)
			return nil, Deny("request_key %s is %s; refused", requestKey, asStr(prior["status"]))
		}
	}
	if _, err := x.DB.Exec(
		"INSERT INTO executions (request_key, employee_id, capability, scope, status, result, workload, created_at, updated_at) VALUES (?, ?, ?, ?, 'running', '{}', ?, ?, ?) ON CONFLICT(request_key) DO UPDATE SET status='running', updated_at=excluded.updated_at",
		requestKey, employeeID, capabilityID, scope, workload, orgstore.Now(), orgstore.Now()); err != nil {
		return nil, err
	}

	result, redactions, execErr := func() (map[string]any, int, error) {
		credential, err := x.ResolveCredential(cap, payload, scope)
		if err != nil {
			return nil, 0, err
		}
		adapter, ok := x.Adapters[cap.Adapter]
		if !ok {
			return nil, 0, Deny("adapter not provisioned (fail closed)")
		}
		raw := adapter(payload, employeeID, credential)
		var secretSet []string
		if credential != "" {
			secretSet = []string{credential}
		}
		redacted, n := x.Redact(raw, secretSet)
		out, _ := redacted.(map[string]any)
		if out == nil {
			out = map[string]any{}
		}
		return out, n, nil
	}()

	if execErr == nil {
		final := map[string]any{}
		for k, v := range result {
			final[k] = v
		}
		final["execution_id"] = requestKey
		// G35-A R1/R5: honest refusal lands 'blocked' (retryable), else completed
		status := "completed"
		if b, _ := result["dispatched"].(bool); b == false && result["dispatched"] != nil {
			status = "blocked"
		}
		if err := x.finish(requestKey, status, final); err != nil {
			return nil, err
		}
		x.audit(employeeID, capabilityID, scope, workload, "allow", requestKey, redactions)
		return final, nil
	}
	if denied, ok := execErr.(*CapabilityDenied); ok {
		_ = x.finish(requestKey, "denied", map[string]any{})
		x.audit(employeeID, capabilityID, scope, workload, "deny", requestKey, 0)
		return nil, denied
	}
	if fail, ok := execErr.(*DelegationFailure); ok {
		// caller error, not a server fault: record error, honest 400 upstream
		_ = x.finish(requestKey, "failed", map[string]any{})
		x.audit(employeeID, capabilityID, scope, workload, "error", requestKey, 0)
		return nil, fail
	}
	_ = x.finish(requestKey, "failed", map[string]any{})
	x.audit(employeeID, capabilityID, scope, workload, "error", requestKey, 0)
	return nil, Deny("execution failed; nothing returned")
}

// finish mirrors _finish: rowcount guard raises StorageError
// ("execution record missing").
func (x *Executor) finish(requestKey, status string, result map[string]any) error {
	blob, _ := json.Marshal(result)
	return x.DB.Tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(
			"UPDATE executions SET status = ?, result = ?, updated_at = ? WHERE request_key = ?",
			status, string(blob), orgstore.Now(), requestKey)
		if err != nil {
			return err
		}
		if affected, _ := res.RowsAffected(); affected != 1 {
			return orgstore.NewStorageError("execution record missing")
		}
		return nil
	})
}

func (x *Executor) audit(employeeID, capabilityID, scope, workload, outcome, requestKey string, redactions int) {
	_ = x.Audit.Append(map[string]any{
		"event_id": fmt.Sprintf("audit.cap.%s.%s", requestKey, outcome),
		"actor":    employeeID,
		"action":   fmt.Sprintf("capability.%s.%s", capabilityID, outcome),
		"outcome":  outcome,
		"detail":   map[string]any{"scope": scope, "workload": workload, "redactions": redactions},
	})
}

var _ = sha256.Sum256
