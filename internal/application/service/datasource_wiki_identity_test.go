package service

import (
	"context"
	"io"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type wikiIdentityReaderStub struct {
	interfaces.DataSourceRepository
	calls      int
	tenant     uint64
	kb, source string
	err        error
}

func (r *wikiIdentityReaderStub) ListWikiIdentityHistory(_ context.Context, tenant uint64, kb, source string) ([]types.WikiPublishedIdentity, error) {
	r.calls++
	r.tenant, r.kb, r.source = tenant, kb, source
	return []types.WikiPublishedIdentity{{ExternalID: "published", ResourceID: "root", ObjType: "docx", ObjToken: "object"}}, r.err
}

func TestDataSourceWikiIdentityHistoryScopeAndReferenceIsolation(t *testing.T) {
	r := &wikiIdentityReaderStub{}
	svc := &DataSourceService{dsRepo: r}
	ds := &types.DataSource{ID: "source", TenantID: 7, KnowledgeBaseID: "owned-kb", Type: "feishu"}
	ctx, err := svc.withWikiIdentityHistory(context.Background(), ds, &types.DataSourceConfig{})
	require.NoError(t, err)
	require.Equal(t, uint64(7), r.tenant)
	require.Equal(t, "owned-kb", r.kb)
	require.Equal(t, "source", r.source)
	require.Equal(t, "published", core.WikiIdentityHistory(ctx)[0].ExternalID)
	r.err = io.ErrUnexpectedEOF
	_, err = svc.withWikiIdentityHistory(context.Background(), ds, &types.DataSourceConfig{})
	require.ErrorIs(t, err, io.ErrUnexpectedEOF, "query failure must stop before fetching/publishing")
	r.calls = 0
	ref := types.FeishuSourceReference{Version: 1, OwnerUserID: "owner", Kind: string(types.FeishuUserOAuth), ConnectionID: "connection", AppID: "app", IdentityVersion: "version"}
	cfg := &types.DataSourceConfig{Settings: map[string]interface{}{"credential_reference": ref, "links": []string{"https://test.feishu.cn/docx/document"}}}
	_, err = svc.withWikiIdentityHistory(context.Background(), ds, cfg)
	require.NoError(t, err)
	require.Zero(t, r.calls, "personal reference links retain their own identity semantics")
	ds.Type = "feishu_drive"
	_, err = svc.withWikiIdentityHistory(context.Background(), ds, &types.DataSourceConfig{})
	require.NoError(t, err)
	require.Zero(t, r.calls)
}
