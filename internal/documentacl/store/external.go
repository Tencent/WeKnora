package store

import (
	"strings"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
)

type externalBinding struct {
	TenantID                                                                      int64
	KnowledgeID, KnowledgeBaseID, SourceID, ExternalDocumentID, IdentityNamespace string
}

func cleanExternal(s string) bool { return s != "" && strings.TrimSpace(s) == s }

// validateExternalState rejects broken source bindings before permission
// evaluation, including mismatched namespaces in persisted grants.
func validateExternalState(kb string, p policyRow, grants []grantRow, binding *externalBinding) error {
	if p.Mode != policy.External {
		return nil
	}
	if binding == nil || binding.TenantID != p.TenantID || binding.KnowledgeID != p.KnowledgeID ||
		binding.KnowledgeBaseID != kb || binding.SourceID != p.SourceID ||
		!cleanExternal(
			binding.SourceID,
		) || !cleanExternal(binding.ExternalDocumentID) || !cleanExternal(binding.IdentityNamespace) {
		return ErrPolicyInconsistent
	}
	for _, g := range grants {
		if (g.SubjectType != policy.ExternalUser && g.SubjectType != policy.ExternalGroup &&
			g.SubjectType != policy.ExternalOrg) ||
			g.IdentityNamespace != binding.IdentityNamespace ||
			!cleanExternal(g.SubjectID) {
			return ErrPolicyInconsistent
		}
	}
	return nil
}
