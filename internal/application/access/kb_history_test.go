package access

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type historyMemberPolicy func(string) (types.OrgMemberRole, bool)

func (p historyMemberPolicy) CheckMemberKB(_ context.Context, id string, _ types.Caller) (types.OrgMemberRole, bool, error) {
	role, scoped := p(id)
	return role, scoped, nil
}

func TestMemberHistoryRechecksMovedAndLegacyReference(t *testing.T) {
	membership := types.OrgRoleViewer
	ctx := WithKBMemberPolicyLookup(callerContext(), historyMemberPolicy(func(id string) (types.OrgMemberRole, bool) {
		if id == "private" {
			return membership, true
		}
		return "", false
	}))
	getDocument := func(_ context.Context, id string) (*types.Knowledge, error) {
		require.Equal(t, "document", id)
		return &types.Knowledge{ID: id, KnowledgeBaseID: "private"}, nil
	}
	old := &types.SearchResult{KnowledgeID: "document", KnowledgeBaseID: "old"}
	legacy := &types.SearchResult{KnowledgeID: "document"}
	check := MemberReferenceCheck(ctx, nil, getDocument)
	require.True(t, check(old))
	require.True(t, check(legacy))
	membership = ""
	check = MemberReferenceCheck(ctx, nil, getDocument)
	require.False(t, check(old))
	require.False(t, check(legacy))
	require.True(t, check(&types.SearchResult{KnowledgeID: "web", ChunkType: "web_search"}))
}
