package chatpipeline

import "github.com/Tencent/WeKnora/internal/types"

// KnowledgeScope captures the document-level retrieval scope derived from the
// current turn's search targets.
//
// Each target either grants access to an entire knowledge base or enumerates
// specific document IDs in scope. Tag constraints below document granularity
// (such as FAQ chunk-level TagIDs) and empty resolved document scopes keep the
// scope restricted without whitelisting documents.
type KnowledgeScope struct {
	fullKBs     map[string]struct{}
	allowedDocs map[string]struct{}
	hasTargets  bool
}

// DeriveKnowledgeScope aggregates per-target constraints from the current
// turn's search targets. When targets is nil or empty, the returned scope is
// unrestricted so legacy callers without targets keep existing behavior.
func DeriveKnowledgeScope(targets types.SearchTargets) *KnowledgeScope {
	if len(targets) == 0 {
		return &KnowledgeScope{}
	}
	scope := &KnowledgeScope{
		fullKBs:     make(map[string]struct{}),
		allowedDocs: make(map[string]struct{}),
		hasTargets:  true,
	}
	for _, t := range targets {
		if t == nil || t.KnowledgeBaseID == "" {
			continue
		}
		if t.Type == types.SearchTargetTypeKnowledgeBase {
			if len(t.TagIDs) == 0 {
				scope.fullKBs[t.KnowledgeBaseID] = struct{}{}
			}
			continue
		}
		// Chunk-level TagIDs (e.g. FAQ KB narrowed to explicit documents plus
		// tags) cannot be verified at document granularity, and empty document
		// scopes whitelist nothing. Both remain restricted via hasTargets.
		if len(t.TagIDs) > 0 {
			continue
		}
		for _, id := range t.KnowledgeIDs {
			if id != "" {
				scope.allowedDocs[id] = struct{}{}
			}
		}
	}
	return scope
}

// Restricted reports whether this scope carries target-derived constraints.
func (s *KnowledgeScope) Restricted() bool {
	return s != nil && s.hasTargets
}

// Allows reports whether a reference or listing entry belonging to kbID and
// knowledgeID is permitted within the active scope.
func (s *KnowledgeScope) Allows(kbID, knowledgeID string) bool {
	if !s.Restricted() {
		return true
	}
	if kbID != "" {
		if _, ok := s.fullKBs[kbID]; ok {
			return true
		}
	}
	if knowledgeID != "" {
		if _, ok := s.allowedDocs[knowledgeID]; ok {
			return true
		}
	}
	return false
}
