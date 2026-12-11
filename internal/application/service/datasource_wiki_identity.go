package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
)

func (s *DataSourceService) withWikiIdentityHistory(ctx context.Context, ds *types.DataSource, cfg *types.DataSourceConfig) (context.Context, error) {
	if ds.Type != types.ConnectorTypeFeishu && ds.Type != types.ConnectorTypeLark {
		return ctx, nil
	}
	if _, reference, err := core.ReferenceLinks(cfg); reference || err != nil {
		return ctx, err
	}
	reader, ok := s.dsRepo.(interface {
		ListWikiIdentityHistory(context.Context, uint64, string, string) ([]types.WikiPublishedIdentity, error)
	})
	if !ok {
		return ctx, nil
	}
	history, err := reader.ListWikiIdentityHistory(ctx, ds.TenantID, ds.KnowledgeBaseID, ds.ID)
	if err != nil {
		return ctx, err
	}
	return core.WithWikiIdentityHistory(ctx, history), nil
}
