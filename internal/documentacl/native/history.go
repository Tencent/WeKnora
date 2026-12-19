package native

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// HistorySourcesRequired skips provenance requirements only for the
// verified native SQLite deployment, where document ACLs are unavailable.
func HistorySourcesRequired(checker ContentChecker) bool {
	access, ok := checker.(*ContentAccess)
	if !ok || access == nil {
		return true
	}
	backend, ok := access.acl.(interface{ IsNativeSQLite() bool })
	return !ok || !backend.IsNativeSQLite()
}

// HistoryDocumentsAllowed authorizes a complete private source record against
// current document access. An explicit empty source set is a valid record.
func HistoryDocumentsAllowed(ctx context.Context, proof *types.MessageDocumentProvenance, checker ContentChecker) bool {
	if !HistorySourcesRequired(checker) {
		return true
	}
	if proof == nil || proof.Version != types.MessageDocumentSourceVersion || proof.Sources == nil {
		return false
	}
	return DocumentSourcesAllowed(ctx, proof.Sources, checker)
}

// DocumentSourcesAllowed rechecks document inputs already identified by the caller.
func DocumentSourcesAllowed(ctx context.Context, sources []types.ToolDocumentSource, checker ContentChecker) bool {
	for _, source := range sources {
		if checker == nil || source.KnowledgeBaseID == "" || source.KnowledgeID == "" {
			return false
		}
		allowed, err := checker.Check(ctx, source.KnowledgeBaseID, source.KnowledgeID)
		if err != nil || !allowed {
			return false
		}
	}
	return true
}
