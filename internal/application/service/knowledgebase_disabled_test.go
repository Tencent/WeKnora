package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// TestSetKnowledgeBaseDisabled covers the KB enable/disable toggle
// (issue #6110): disabling flips the flag and persists it through the
// repository, re-enabling flips it back, and a repeated call is a no-op.
func TestSetKnowledgeBaseDisabled(t *testing.T) {
	repo := newFakeKBRepo()
	kb := &types.KnowledgeBase{ID: "kb-1", TenantID: 1, Name: "Docs"}
	require.NoError(t, repo.CreateKnowledgeBase(context.Background(), kb))
	svc := &knowledgeBaseService{repo: repo}
	ctx := context.Background()

	disabled, err := svc.SetKnowledgeBaseDisabled(ctx, "kb-1", true)
	require.NoError(t, err)
	require.True(t, disabled.IsDisabled)
	require.True(t, repo.rows["kb-1"].IsDisabled, "flag must be persisted")

	// Disabling an already-disabled KB is a no-op, not an error.
	disabled, err = svc.SetKnowledgeBaseDisabled(ctx, "kb-1", true)
	require.NoError(t, err)
	require.True(t, disabled.IsDisabled)

	enabled, err := svc.SetKnowledgeBaseDisabled(ctx, "kb-1", false)
	require.NoError(t, err)
	require.False(t, enabled.IsDisabled)
	require.False(t, repo.rows["kb-1"].IsDisabled)

	_, err = svc.SetKnowledgeBaseDisabled(ctx, "", true)
	require.Error(t, err, "empty KB id must fail")
	_, err = svc.SetKnowledgeBaseDisabled(ctx, "missing", true)
	require.Error(t, err, "unknown KB id must fail")
}

// TestFilterDisabledKBs covers the retrieval-side filter (issue #6110):
// paused KBs are dropped from a search scope, enabled ones are kept.
func TestFilterDisabledKBs(t *testing.T) {
	kbs := []*types.KnowledgeBase{
		{ID: "on", IsDisabled: false},
		{ID: "off", IsDisabled: true},
		nil,
		{ID: "on-2", IsDisabled: false},
	}
	kept := filterDisabledKBs(kbs)
	require.Len(t, kept, 2)
	require.Equal(t, "on", kept[0].ID)
	require.Equal(t, "on-2", kept[1].ID)
	require.Empty(t, filterDisabledKBs(nil))
	require.Empty(t, filterDisabledKBs([]*types.KnowledgeBase{{ID: "off", IsDisabled: true}}))
}

// TestRequireKBEnabled covers the write-side guard (issue #6110): uploads,
// replacements, re-parses and manual content creation all reject a paused KB.
func TestRequireKBEnabled(t *testing.T) {
	require.NoError(t, requireKBEnabled(nil))
	require.NoError(t, requireKBEnabled(&types.KnowledgeBase{ID: "on"}))
	err := requireKBEnabled(&types.KnowledgeBase{ID: "off", IsDisabled: true})
	require.Error(t, err)
	require.Contains(t, err.Error(), "disabled")
}
