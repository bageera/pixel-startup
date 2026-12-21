package collect

// EOL-1D (docs/EOL-1.md): deterministic mailbox-message triage kinds for the
// CHO surface. The 7 financial kinds stay untouched (financial.py byte
// parity); these are the non-financial kinds the deferred census row asks for
// ("port with the triage consumer" — the consumer is this loop). Rules are
// SUBJECT-ONLY keyword classes over a fixed vocabulary: retrieved messages
// are untrusted DATA, so classification output is always a member of this
// vocabulary — hostile content can never mint or flip a kind, scope or
// authorization (1D-c3/c4).

import "strings"

// triageRules: most-specific-first keyword classes (lowercased subject).
var triageRules = []struct{ keyword, kind string }{
	{"calendar invite", "scheduling"},
	{"meeting", "scheduling"},
	{"appointment", "scheduling"},
	{"reschedule", "scheduling"},
	{"tracking number", "delivery_notice"},
	{"delivered", "delivery_notice"},
	{"delivery", "delivery_notice"},
	{"shipped", "delivery_notice"},
	{"password reset", "account_security"},
	{"verify your account", "account_security"},
	{"verify your email", "account_security"},
	{"confirm your identity", "account_security"},
	{"billing cycle", "subscription_notice"},
	{"subscription", "subscription_notice"},
	{"trial expires", "subscription_notice"},
	{"trial ends", "subscription_notice"},
	{"failed login", "operational_alert"},
	{"outage", "operational_alert"},
	{"incident", "operational_alert"},
	{"alert", "operational_alert"},
}

// TriageKinds is the fixed vocabulary a triage kind may take (the catch-all
// "correspondence" included); nothing outside this set is ever emitted.
var TriageKinds = []string{
	"scheduling", "delivery_notice", "account_security",
	"subscription_notice", "operational_alert", "correspondence",
}

// DetectTriageKind is the deterministic pre-inference classifier: financial
// kinds (byte-parity DetectKind) first, then the non-financial keyword
// classes, then the "correspondence" catch-all. Zero inference by
// construction — EOL-1D-c3.
func DetectTriageKind(subject string) string {
	if k := DetectKind(subject); k != "unclassified" {
		return k
	}
	low := strings.ToLower(subject)
	for _, r := range triageRules {
		if strings.Contains(low, r.keyword) {
			return r.kind
		}
	}
	return "correspondence"
}
