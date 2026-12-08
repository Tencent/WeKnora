package access

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// MemberReferenceCheck reuses live decisions for repeated citations in one
// history page. It returns nil when the deployment has no member policy.
func MemberReferenceCheck(
	ctx context.Context, shares KBShareLookup,
	loadDocument func(context.Context, string) (*types.Knowledge, error),
) func(*types.SearchResult) bool {
	if kbMemberLookup(ctx, shares) == nil {
		return nil
	}
	caller := types.CallerFromContext(ctx)
	byBase := make(map[string]bool)
	byDocument := make(map[string]string)
	canReadBase := func(kbID string) bool {
		if kbID == "" {
			return true
		}
		allowed, known := byBase[kbID]
		if !known {
			role, scoped, err := CheckMemberKB(ctx, shares, kbID, caller)
			allowed = err == nil && (!scoped || role.HasPermission(types.OrgRoleViewer))
			byBase[kbID] = allowed
		}
		return allowed
	}
	return func(ref *types.SearchResult) bool {
		if ref == nil {
			return false
		}
		if strings.EqualFold(ref.ChunkType, "web_search") || strings.EqualFold(ref.KnowledgeSource, "web_search") {
			return true
		}
		if !canReadBase(ref.KnowledgeBaseID) {
			return false
		}
		if ref.KnowledgeID == "" || loadDocument == nil || ref.ChunkType == string(types.ChunkTypeWikiPage) {
			return true
		}
		// Resolve both old citations without a KB ID and documents whose
		// current library differs from the one captured in their citation.
		currentBase, known := byDocument[ref.KnowledgeID]
		if !known {
			doc, err := loadDocument(ctx, ref.KnowledgeID)
			if err == nil && doc != nil {
				currentBase = doc.KnowledgeBaseID
			}
			byDocument[ref.KnowledgeID] = currentBase
		}
		return currentBase != "" && canReadBase(currentBase)
	}
}

// HasRestrictedMemberReferences reports whether replaying this turn would
// expose evidence from a library outside the current reader's membership.
func HasRestrictedMemberReferences(refs types.References, allowed func(*types.SearchResult) bool) bool {
	if allowed == nil {
		return false
	}
	for _, ref := range refs {
		if ref != nil && !allowed(ref) {
			return true
		}
	}
	return false
}
