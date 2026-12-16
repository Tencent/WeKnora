package access

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// TestKBMembersKillSwitchRestoresTenantVisibility locks design §12.3: with
// WEKNORA_TENANT_KB_ACL_MEMBERS_ENFORCEMENT=false the ACL layer must behave
// exactly like the pre-ACL code (same workspace reads as Admin), without
// destroying kb_members rows, and flipping it back must restore isolation.
func TestKBMembersKillSwitchRestoresTenantVisibility(t *testing.T) {
	t.Cleanup(func() { SetKBMembersEnforcement(true) })

	kb := &types.KnowledgeBase{
		ID:         "kb-members",
		TenantID:   7,
		CreatorID:  "creator",
		Visibility: types.KBVisibilityMembers,
		ACLLoaded:  true,
	}
	lookup := &fakeKBMemberLookup{
		acls: map[string]*types.KBAccessRecord{
			kb.ID: {ID: kb.ID, TenantID: kb.TenantID, CreatorID: kb.CreatorID, Visibility: types.KBVisibilityMembers},
		},
	}
	caller := types.Caller{TenantID: 7, UserID: "outsider", Role: types.TenantRoleViewer}
	ctx := types.WithCaller(context.Background(), caller)
	request := KBRequest{Caller: caller}

	// Enabled: a same-workspace non-member is 404 (D9).
	grant, err := ResolveKB(ctx, request, kb, types.OrgRoleViewer, nil, nil, lookup)
	require.ErrorIs(t, err, ErrNotFound)
	require.Nil(t, grant)

	// Disabled: fall back to the legacy same-workspace Admin behaviour.
	SetKBMembersEnforcement(false)
	grant, err = ResolveKB(ctx, request, kb, types.OrgRoleViewer, nil, nil, lookup)
	require.NoError(t, err)
	require.Equal(t, types.OrgRoleAdmin, grant.Permission)

	membersOnly, err := MembersOnlyKB(ctx, lookup, kb.ID)
	require.NoError(t, err)
	require.False(t, membersOnly)
	kept, err := FilterMembersOnlyKBs(ctx, lookup, []string{kb.ID})
	require.NoError(t, err)
	require.Equal(t, []string{kb.ID}, kept)

	// Re-enabled: the row is still there and isolation returns.
	SetKBMembersEnforcement(true)
	grant, err = ResolveKB(ctx, request, kb, types.OrgRoleViewer, nil, nil, lookup)
	require.ErrorIs(t, err, ErrNotFound)
	require.Nil(t, grant)
}
