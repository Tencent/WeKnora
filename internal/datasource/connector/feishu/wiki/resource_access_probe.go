package wiki

import (
	"context"

	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/types"
)

// ProbeResourceAccess checks metadata with the source credential identity.
func (c *Connector) ProbeResourceAccess(
	ctx context.Context, config *types.DataSourceConfig, ids []string,
) (*types.DataSourceResourceAccessReport, error) {
	cfg, err := c.parseConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	return core.NewClient(cfg).ProbeResourceMetadata(ctx, "wiki", ids)
}
