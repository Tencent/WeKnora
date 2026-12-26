package service

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/Tencent/WeKnora/internal/types"
)

// searchScope is one stored step of a search scope: either a run of whole
// knowledge bases of one tenant, or a single target that carries restrictions.
type searchScope struct {
	TenantID         uint64              `json:"tenant_id,omitempty"`
	KnowledgeBaseIDs []string            `json:"knowledge_base_ids,omitempty"`
	Target           *types.SearchTarget `json:"target,omitempty"`
}

// storedInheritedConfig is the persisted form of inheritedAgentConfig. In
// memory the same knowledge base IDs appear in the search targets, in
// Config.KnowledgeBases and in WritableKBIDs. Stored that way, an agent over a
// few hundred knowledge bases exceeds the snapshot limit and can never start a
// child, so each ID is written once. The *FromScope flags are set only when a
// list equals the scope exactly; otherwise it is stored in full.
type storedInheritedConfig struct {
	*inheritedAgentConfigAlias
	// SearchTargets is only read, from snapshots written before SearchScopes.
	SearchTargets           types.SearchTargets `json:"search_targets,omitempty"`
	SearchScopes            []searchScope       `json:"search_scopes,omitempty"`
	KnowledgeBasesFromScope bool                `json:"knowledge_bases_from_scope,omitempty"`
	WritableKBIDsFromScope  bool                `json:"writable_kb_ids_from_scope,omitempty"`
}

type inheritedAgentConfigAlias inheritedAgentConfig

// MarshalJSON writes every knowledge base ID of the scope once.
func (c inheritedAgentConfig) MarshalJSON() ([]byte, error) {
	alias := inheritedAgentConfigAlias(c)
	stored := storedInheritedConfig{
		inheritedAgentConfigAlias: &alias,
		SearchScopes:              packSearchTargets(c.SearchTargets),
	}
	ids := searchTargetKBIDs(c.SearchTargets)
	if len(ids) > 0 && slices.Equal(ids, c.Config.KnowledgeBases) {
		stored.KnowledgeBasesFromScope, alias.Config.KnowledgeBases = true, nil
	}
	if len(ids) > 0 && slices.Equal(ids, c.WritableKBIDs) {
		stored.WritableKBIDsFromScope, alias.WritableKBIDs = true, nil
	}
	return json.Marshal(stored)
}

// UnmarshalJSON restores the full lists. Snapshots stored before SearchScopes
// existed carry search_targets and complete lists and are read unchanged.
func (c *inheritedAgentConfig) UnmarshalJSON(data []byte) error {
	stored := storedInheritedConfig{inheritedAgentConfigAlias: &inheritedAgentConfigAlias{}}
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	out := inheritedAgentConfig(*stored.inheritedAgentConfigAlias)
	out.SearchTargets = stored.SearchTargets
	if len(stored.SearchScopes) > 0 {
		targets, err := unpackSearchTargets(stored.SearchScopes)
		if err != nil {
			return err
		}
		out.SearchTargets = targets
	}
	ids := searchTargetKBIDs(out.SearchTargets)
	if stored.KnowledgeBasesFromScope {
		out.Config.KnowledgeBases = ids
	}
	if stored.WritableKBIDsFromScope {
		out.WritableKBIDs = slices.Clone(ids)
	}
	*c = out
	return nil
}

// isWholeKnowledgeBase reports whether t holds nothing beyond its knowledge
// base and tenant. Comparing the re-encoded target keeps this true for fields
// added to SearchTarget later: an unknown restriction is never dropped.
func isWholeKnowledgeBase(t *types.SearchTarget) bool {
	got, err := json.Marshal(t)
	if err != nil {
		return false
	}
	want, err := json.Marshal(wholeKnowledgeBase(t.TenantID, t.KnowledgeBaseID))
	return err == nil && string(got) == string(want)
}

func wholeKnowledgeBase(tenantID uint64, id string) *types.SearchTarget {
	return &types.SearchTarget{
		Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: id, TenantID: tenantID,
	}
}

// packSearchTargets keeps the order of the targets.
func packSearchTargets(targets types.SearchTargets) []searchScope {
	var scopes []searchScope
	for _, t := range targets {
		if t == nil || t.KnowledgeBaseID == "" || !isWholeKnowledgeBase(t) {
			scopes = append(scopes, searchScope{Target: t})
			continue
		}
		if n := len(scopes); n > 0 && scopes[n-1].Target == nil &&
			len(scopes[n-1].KnowledgeBaseIDs) > 0 && scopes[n-1].TenantID == t.TenantID {
			scopes[n-1].KnowledgeBaseIDs = append(scopes[n-1].KnowledgeBaseIDs, t.KnowledgeBaseID)
			continue
		}
		scopes = append(scopes, searchScope{TenantID: t.TenantID, KnowledgeBaseIDs: []string{t.KnowledgeBaseID}})
	}
	return scopes
}

func unpackSearchTargets(scopes []searchScope) (types.SearchTargets, error) {
	var targets types.SearchTargets
	for _, scope := range scopes {
		if scope.Target != nil {
			targets = append(targets, scope.Target)
			continue
		}
		if len(scope.KnowledgeBaseIDs) == 0 {
			return nil, errors.New("invalid inherited search scope")
		}
		for _, id := range scope.KnowledgeBaseIDs {
			targets = append(targets, wholeKnowledgeBase(scope.TenantID, id))
		}
	}
	return targets, nil
}

func searchTargetKBIDs(targets types.SearchTargets) []string {
	ids := make([]string, 0, len(targets))
	for _, t := range targets {
		if t != nil {
			ids = append(ids, t.KnowledgeBaseID)
		}
	}
	return ids
}
