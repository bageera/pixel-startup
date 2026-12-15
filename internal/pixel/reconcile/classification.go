package reconcile

// GO-9 R2 (docs/GO-9.md): v1 classification.py byte-port. Deterministic,
// message-content-free classification from explicit evidence only: CHO-curated
// mailbox lists → recorded ownership → "ambiguous". Idempotent TaskStore rows
// (kind g35.classification). Classification NEVER creates authorization.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"app/internal/pixel/capexec"
	"app/internal/pixel/collect"
	"app/internal/pixel/orgstore"
)

// Classifications is CLASSIFICATIONS (classification.py:22).
var Classifications = []string{"company", "household", "ambiguous", "irrelevant", "restricted"}

func policyVersion(policy map[string]any) string {
	sum := sha256.Sum256([]byte(collect.Marshal(policy)))
	return hex.EncodeToString(sum[:])[:10]
}

func rowID(mailboxResource, messageID, version string) string {
	return orgstore.ShortHash(fmt.Sprintf("%s|%s|%s", mailboxResource, messageID, version), "cls.")
}

// ClassificationID is classification_id (classification.py:38).
func ClassificationID(mailboxResource, messageID string, policy map[string]any) string {
	return rowID(mailboxResource, messageID, policyVersion(policy))
}

// Classify is classify (classification.py:42-114): derive-or-reuse one row.
func Classify(db *orgstore.DB, mailboxResource, messageID string, policy map[string]any,
	audit *orgstore.AuditStore) map[string]any {
	if policy == nil {
		policy = map[string]any{}
	}
	version := policyVersion(policy)
	cid := rowID(mailboxResource, messageID, version)
	tasks := orgstore.NewTaskStore(db)
	if existing, _ := tasks.Get(cid); existing != nil {
		var block map[string]any
		_ = json.Unmarshal([]byte(asStr(existing["payload"])), &block)
		result := map[string]any{}
		if dims, ok := block["classification"].(map[string]any); ok {
			for k, v := range dims {
				result[k] = v
			}
		}
		result["reused"] = true
		result["classification_id"] = cid
		result["policy_version"] = version
		return result
	}
	forbidden := stringSet(policy, "restricted_mailboxes")
	ignored := stringSet(policy, "irrelevant_mailboxes")
	var result, basis string
	switch {
	case forbidden[mailboxResource]:
		result, basis = "restricted", "curated policy: restricted list"
	case ignored[mailboxResource]:
		result, basis = "irrelevant", "curated policy: irrelevant list"
	default:
		owner := OwnershipCurrent(db, mailboxResource)
		if owner == "company" || owner == "household" {
			result, basis = owner, "recorded mailbox ownership"
		} else {
			result, basis = "ambiguous", "no ownership decision; CHO decision required"
		}
	}
	dims := map[string]any{
		"classification": map[string]any{
			"mailbox": mailboxResource, "message_id": messageID,
			"result": result, "basis": basis, "policy_version": version,
		},
	}
	if _, err := tasks.Create(map[string]any{
		"task_id":           cid,
		"kind":              "g35.classification",
		"objective":         fmt.Sprintf("classify %s for %s", messageID, mailboxResource),
		"operational_scope": "shared",
		"requested_by":      "system.classification",
		"status":            "created",
		"correlation_id":    "classification",
		"payload":           dims,
	}); err != nil {
		return nil
	}
	if audit != nil {
		capexec.TaskAudit(audit, cid, collect.Marshal(map[string]any{
			"mailbox": mailboxResource, "message_id": messageID, "result": result,
		}), "info")
	}
	return map[string]any{
		"classification_id": cid, "result": result, "basis": basis,
		"policy_version": version, "reused": false,
	}
}

// Correction is correction (classification.py:119-153): durable CHO
// correction on an existing row; unknown targets/values refused.
func Correction(db *orgstore.DB, mailboxResource, messageID, correctedResult string,
	policy map[string]any, audit *orgstore.AuditStore) map[string]any {
	if !contains(Classifications, correctedResult) {
		return map[string]any{"corrected": false, "reason": "unknown classification"}
	}
	if policy == nil {
		policy = map[string]any{}
	}
	version := policyVersion(policy)
	cid := rowID(mailboxResource, messageID, version)
	tasks := orgstore.NewTaskStore(db)
	row, _ := tasks.Get(cid)
	if row == nil {
		return map[string]any{"corrected": false, "reason": "no classification row to correct"}
	}
	var payload map[string]any
	_ = json.Unmarshal([]byte(asStr(row["payload"])), &payload)
	cls, _ := payload["classification"].(map[string]any)
	if cls == nil {
		return map[string]any{"corrected": false, "reason": "no classification row to correct"}
	}
	cls["proposed_result"] = cls["result"]
	cls["result"] = correctedResult
	cls["corrected_by"] = "owner"
	_, _ = tasks.Attach(cid, payload, "")
	if audit != nil {
		capexec.TaskAudit(audit, fmt.Sprintf("%s.correction", cid),
			collect.Marshal(map[string]any{"classification_id": cid, "result": correctedResult}), "info")
	}
	return map[string]any{"corrected": true, "classification_id": cid, "result": correctedResult}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func stringSet(policy map[string]any, key string) map[string]bool {
	out := map[string]bool{}
	if list, ok := policy[key].([]any); ok {
		for _, item := range list {
			if s, ok := item.(string); ok {
				out[s] = true
			}
		}
	}
	return out
}
