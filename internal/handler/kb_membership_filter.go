package handler

import (
	"context"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
)

// kbMembershipFilter drops members-only knowledge bases from a handler-built
// result set or scope list. The batch/search agent branches authorize by the
// shared agent's KB scope only, and an `all` scope legitimately covers the
// agent's whole workspace — including a KB that was switched to members after
// sharing (or before the §7.3 creation guard existed). The authorization
// layers reject such a KB, but these branches read straight from the tenant
// store, so the handler closes them explicitly (review P1-3): otherwise a
// foreign tenant holding an `all` shared agent could read documents of a
// members-only KB by known ID.
//
// A nil lookup means the process was assembled without the ACL dependency
// (unit tests only: the production container refuses to start without it). The
// filter then keeps its pre-ACL behaviour instead of dropping everything.
type kbMembershipFilter struct {
	members access.KBMemberLookup
	cache   map[string]bool
}

func newKBMembershipFilter(members access.KBMemberLookup) *kbMembershipFilter {
	return &kbMembershipFilter{members: members}
}

// membersOnly reports whether kbID is a members-only KB. Lookup failures are
// returned so each caller can fail closed; a cached answer keeps a batch of
// documents from one KB at a single ACL query.
func (f *kbMembershipFilter) membersOnly(ctx context.Context, kbID string) (bool, error) {
	if f == nil || f.members == nil || kbID == "" {
		return false, nil
	}
	if cached, ok := f.cache[kbID]; ok {
		return cached, nil
	}
	restricted, err := access.MembersOnlyKB(ctx, f.members, kbID)
	if err != nil {
		return false, err
	}
	if f.cache == nil {
		f.cache = make(map[string]bool)
	}
	f.cache[kbID] = restricted
	return restricted, nil
}

// filterKnowledge returns knowledges without rows from members-only KBs.
func (f *kbMembershipFilter) filterKnowledge(
	ctx context.Context, knowledges []*types.Knowledge,
) ([]*types.Knowledge, error) {
	if f == nil || f.members == nil {
		return knowledges, nil
	}
	filtered := make([]*types.Knowledge, 0, len(knowledges))
	for _, knowledge := range knowledges {
		if knowledge == nil {
			continue
		}
		restricted, err := f.membersOnly(ctx, knowledge.KnowledgeBaseID)
		if err != nil {
			return nil, err
		}
		if restricted {
			continue
		}
		filtered = append(filtered, knowledge)
	}
	return filtered, nil
}

// filterKBIDs returns the ids that are not members-only KBs. Callers that turn
// the ids into search scopes must fail closed on error: an unknown visibility
// must never become a search target.
func (f *kbMembershipFilter) filterKBIDs(
	ctx context.Context, kbIDs []string,
) ([]string, error) {
	if f == nil || f.members == nil {
		return kbIDs, nil
	}
	filtered := make([]string, 0, len(kbIDs))
	for _, kbID := range kbIDs {
		if kbID == "" {
			continue
		}
		restricted, err := f.membersOnly(ctx, kbID)
		if err != nil {
			return nil, err
		}
		if restricted {
			continue
		}
		filtered = append(filtered, kbID)
	}
	return filtered, nil
}
