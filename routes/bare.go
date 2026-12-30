package routes

// Bare registers the GO-0 parity slice: verbatim v1.8.x paths, no URL
// prefix, no web/API middleware (framework sessions and Inertia are
// deliberately out of the slice — see census §1 auth model and the GO-0
// ledger; §13 corrections #2/#3 of the v2.0 review).

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	pixelapi "app/handlers/pixel"
)

func Bare(route *routing.Router, _ *config.Config) {
	route.Get("/healthz", pixelapi.Healthz)
	route.Get("/readyz", pixelapi.Readyz)
	route.Get("/api/v1/version", pixelapi.Version)
	route.Get("/api/v1/ping", pixelapi.Ping)
	route.Get("/api/v1/auth/check", pixelapi.AuthCheck)
	route.Post("/api/v1/auth/logout", pixelapi.AuthLogout)
	route.Post("/api/auth/login", pixelapi.AuthLogin)
	route.Get("/favicon.ico", pixelapi.NotFound) // node parity: explicit 404 envelope (main.py:629)
	// GO-1 route family (docs/GO-1.md R15-R19) — depends only on the
	// registered persistence families (employees/bindings/tasks/approvals/
	// audit/settings + later-gate tables read via migration-port schema).
	route.Get("/api/v1/org/readiness", pixelapi.OrgReadiness)
	route.Post("/api/v1/org/bootstrap", pixelapi.OrgBootstrap)
	route.Get("/api/v1/office/state", pixelapi.OfficeState)
	route.Get("/api/v1/tasks/reconcile-candidates", pixelapi.ReconcileCandidates)
	route.Post("/api/v1/office/onboard", pixelapi.Onboard)
	// GO-2 route family (docs/GO-2.md R12-R13): delegation + executor + federation
	route.Get("/api/v1/delegate/{task_id}/plan", pixelapi.DelegationPlan)
	route.Post("/api/v1/delegate/{task_id}/review", pixelapi.DelegationReview)
	route.Get("/api/v1/delegate/{task_id}/result", pixelapi.DelegationResult)
	route.Post("/api/v1/federation/events", pixelapi.FederationEvents)
	route.Get("/api/v1/federation/manifest", pixelapi.FederationManifest)
	route.Post("/api/v1/capabilities/execute", pixelapi.ExecuteCapability)
	// GO-3 route family (docs/GO-3.md R1-R3): reconcile engine
	route.Get("/api/v1/org/queue", pixelapi.OrgQueue)
	route.Get("/api/v1/org/work-life", pixelapi.OrgWorkLife)
	route.Post("/api/v1/tasks/{task_id}/reconcile", pixelapi.TaskReconcile)
	// GO-4 route family (docs/GO-4.md R6): graph + scene
	route.Get("/api/v1/graph", pixelapi.GraphSnapshot)
	route.Get("/api/v1/graph/impact", pixelapi.GraphImpact)
	route.Get("/api/v1/scene", pixelapi.Scene)
	route.Post("/api/v1/graph/nodes", pixelapi.CreateGraphNode)
	route.Patch("/api/v1/graph/nodes/{node_id}", pixelapi.PatchGraphNode)
	route.Post("/api/v1/graph/edges", pixelapi.CreateGraphEdge)
	route.Delete("/api/v1/graph/edges/{edge_id}", pixelapi.DeleteGraphEdge)
	// GO-5 route family (docs/GO-5.md R7-R9): negotiation + discovery + statics
	route.Get("/api/v1/federation/harness-manifests", pixelapi.FederationHarnessManifests)
	route.Post("/api/v1/federation/negotiate", pixelapi.FederationNegotiate)
	route.Get("/api/v1/providers", pixelapi.ProviderLifecycle)
	route.Post("/api/v1/org/discover", pixelapi.OrgDiscover)
	route.Get("/", pixelapi.StaticIndex)
	route.Get("/index.html", pixelapi.StaticIndexByName)
	route.Get("/dashboard.html", pixelapi.StaticDashboard)
	route.Get("/assets/{rest}", pixelapi.StaticAssets)
	// GO-6 route family (docs/GO-6.md): collection + finance + contacts +
	// deferred proxies + email inbox + HUD shapes
	route.Post("/api/v1/collection/policies", pixelapi.CreateCollectionPolicy)
	route.Get("/api/v1/collection/policies", pixelapi.ListCollectionPolicies)
	route.Post("/api/v1/collection/run/{policy_id}", pixelapi.RunCollection)
	route.Post("/api/v1/finance/extract", pixelapi.ExtractSignals)
	route.Get("/api/v1/finance/signals", pixelapi.ListSignals)
	route.Post("/api/v1/finance/signals/{signal_id}/confirm", pixelapi.ConfirmSignal)
	route.Get("/api/v1/finance/reconciliation", pixelapi.Reconciliation)
	route.Get("/api/v1/finance/company-budget", pixelapi.CompanyBudget)
	route.Get("/api/contacts/search", pixelapi.ContactsSearchDisabled)
	route.Get("/api/orgs/search", pixelapi.ContactsSearchDisabled)
	route.Get("/api/contacts/{contact_id}", pixelapi.ContactDetailDeferred)
	route.Get("/api/sync/status", pixelapi.SyncStatusDeferred)
	route.Post("/api/email/send", pixelapi.EmailSendDisabled)
	route.Get("/api/vault/item/{item_id}", pixelapi.VaultItemDisabled)
	route.Get("/api/v1/contacts/snapshot", pixelapi.ContactsSnapshot)
	route.Get("/api/v1/contacts/search", pixelapi.ContactsSearch)
	route.Get("/api/v1/contacts/{contact_id}", pixelapi.ContactsDetail)
	route.Post("/api/v1/contacts/ingest", pixelapi.ContactsIngest)
	route.Get("/api/v1/email/accounts", pixelapi.EmailAccounts)
	route.Get("/api/v1/email/check", pixelapi.EmailCheck)
	route.Get("/api/v1/email/message", pixelapi.EmailMessage)
	route.Get("/api/email/accounts", pixelapi.HUDEmailAccounts)
	route.Get("/api/email/unread/all", pixelapi.HUDEmailUnreadAll)
	route.Get("/api/email/inbox", pixelapi.HUDEmailInbox)
	route.Get("/api/email/{message_id}", pixelapi.HUDEmailMessage)
	// GO-7 route family (docs/GO-7.md): health/services + memory palace
	route.Get("/api/v1/health/services", pixelapi.HealthServices)
	route.Get("/api/v1/memory/search", pixelapi.MemorySearch)
	// GO-8 route family (docs/GO-8.md R6): the office focus surface
	route.Get("/api/v1/org/focus", pixelapi.OrgFocus)
	route.Post("/api/v1/org/focus/{item_id}/accept", pixelapi.OrgFocusAccept)
	// EOL-1F route family (docs/EOL-1.md): CHO triage of mail proposals
	route.Get("/api/v1/mail/proposals", pixelapi.MailProposals)
	route.Post("/api/v1/mail/proposals/{task_id}/decision", pixelapi.MailProposalDecision)
	// GO-AI route family: LiteLLM/OpenClaw gateway status + chat
	route.Get("/api/ai/status", pixelapi.AIStatus)
	route.Post("/api/ai/chat", pixelapi.AIChat)
}
