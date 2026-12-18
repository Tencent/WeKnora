package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type listingDocs struct{ interfaces.KnowledgeService }

func (listingDocs) ListKnowledgeByKnowledgeBaseID(_ context.Context, kb string) ([]*types.Knowledge, error) {
	return []*types.Knowledge{
		{ID: kb + "-a", EnableStatus: "enabled", Title: "visible-" + kb},
		{ID: kb + "-b", EnableStatus: "enabled", FileName: "filename-" + kb, Description: "description-" + kb},
	}, nil
}

func TestDocumentMetadataFallback(t *testing.T) {
	for _, tc := range []struct {
		name string
		ids  []string
		want string
	}{
		{"all", []string{"ok-a", "ok-b"}, "- visible-ok\n- filename-ok: description-ok\n"},
		{"partial", []string{"ok-a"}, "- visible-ok\n"},
		{"none", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := sessionService{knowledgeService: listingDocs{}, documentScope: func(_ context.Context, kb string) ([]string, error) {
				if kb == "broken" {
					return []string{"broken-a"}, errors.New("scope failed")
				}
				return tc.ids, nil
			}}
			chat := &types.ChatManage{}
			chat.KnowledgeBaseIDs = []string{"broken", "ok"}
			got := svc.buildKBDocumentListing(t.Context(), chat)
			require.Equal(t, tc.want, got)
		})
	}
}

type metadataBases struct {
	interfaces.KnowledgeBaseRepository
}

func (metadataBases) ListKnowledgeBasesByTenantID(context.Context, uint64) ([]*types.KnowledgeBase, error) {
	return []*types.KnowledgeBase{
		{ID: "ok", Type: types.KnowledgeBaseTypeDocument, TenantID: 1},
		{ID: "broken", Type: types.KnowledgeBaseTypeDocument, TenantID: 1},
	}, nil
}

type metadataCounts struct{ interfaces.KnowledgeRepository }

func (metadataCounts) CountReadableKnowledgeByKnowledgeBaseID(_ context.Context, _ uint64, id string) (int64, error) {
	if id == "broken" {
		return 99, errors.New("internal permission failure")
	}
	return 1, nil
}

func (metadataCounts) CountKnowledgeByStatus(context.Context, uint64, string, []string) (int64, error) {
	return 0, nil
}

func TestDocumentMetadataCountFailure(t *testing.T) {
	svc := knowledgeBaseService{repo: metadataBases{}, kgRepo: metadataCounts{}}
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
	list, err := svc.ListKnowledgeBases(ctx)
	require.ErrorIs(t, err, ErrDocumentCount)
	require.Nil(t, list)
	list, err = svc.ListKnowledgeBasesByTenantID(ctx, 1)
	require.ErrorIs(t, err, ErrDocumentCount)
	require.Nil(t, list)
	kb := &types.KnowledgeBase{ID: "ok", Type: types.KnowledgeBaseTypeDocument, TenantID: 1, KnowledgeCount: 99}
	require.NoError(t, svc.FillKnowledgeBaseCounts(ctx, kb))
	require.EqualValues(t, 1, kb.KnowledgeCount)
	kb.ID = "broken"
	require.ErrorIs(t, svc.FillKnowledgeBaseCounts(ctx, kb), ErrDocumentCount)
}
