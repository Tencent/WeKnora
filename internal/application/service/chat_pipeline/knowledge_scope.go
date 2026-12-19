package chatpipeline

import (
	"github.com/Tencent/WeKnora/internal/types"
)

// KnowledgeScope is the document-level retrieval scope derived from the
// current turn's search targets. A target either covers a whole knowledge
// base, or enumerates the documents that are in scope — explicitly selected
// documents, or the tag-resolved document list that request entry already
// computed for document knowledge bases. Tag constraints that live below
// document granularity keep the scope restricted but whitelist nothing:
// a FAQ base's chunk-level TagIDs — on the whole base or on a Knowledge
// target carrying explicit documents — cannot be verified for a history
// reference or a listing entry, and a declared tag scope that resolved to
// no documents (an empty Knowledge target with ScopeTagIDs) leaves nothing
// in scope at all.
type KnowledgeScope struct {
	fullKBs     map[string]struct{}
	allowedDocs map[string]struct{}
	hasTargets  bool
}

// DeriveKnowledgeScope aggregates the per-knowledge-base constraints of the
// given search targets. A nil or empty target list carries no scope
// information, so the returned scope allows everything and callers keep
// their legacy behavior.
func DeriveKnowledgeScope(targets types.SearchTargets) *KnowledgeScope {
	if len(targets) == 0 {
		return &KnowledgeScope{}
	}
	s := &KnowledgeScope{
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
				s.fullKBs[t.KnowledgeBaseID] = struct{}{}
			}
			continue
		}
		// A Knowledge target with chunk-level TagIDs (a FAQ base narrowed to
		// explicit documents plus a tag scope) must not whitelist its
		// enumerated documents: whether a chunk of those documents carries
		// the tag cannot be verified at document granularity. A Knowledge
		// target with no KnowledgeIDs (a declared tag scope that resolved to
		// no documents) adds nothing here either; both keep the turn
		// restricted through hasTargets while allowing nothing.
		if len(t.TagIDs) > 0 {
			continue
		}
		for _, id := range t.KnowledgeIDs {
			if id != "" {
				s.allowedDocs[id] = struct{}{}
			}
		}
	}
	return s
}

// Restricted reports whether the scope carries any target-derived constraint.
// An unrestricted scope means no search targets existed, so callers fall
// back to their pre-scope behavior.
func (s *KnowledgeScope) Restricted() bool {
	return s != nil && s.hasTargets
}

// Allows reports whether a chunk belonging to knowledgeBaseID/knowledgeID is
// inside the scope. A chunk that cannot be attributed to any in-scope
// knowledge base or document is out of scope.
func (s *KnowledgeScope) Allows(knowledgeBaseID, knowledgeID string) bool {
	if !s.Restricted() {
		return true
	}
	if knowledgeBaseID != "" {
		if _, ok := s.fullKBs[knowledgeBaseID]; ok {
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
