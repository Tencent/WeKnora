package service

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

type resourceAccessProber interface {
	ProbeResourceAccess(
		context.Context, *types.DataSourceConfig, []string,
	) (*types.DataSourceResourceAccessReport, error)
}

// ProbeDataSourceResourceAccess never saves status, configuration or checkpoints.
func (s *DataSourceService) ProbeDataSourceResourceAccess(
	ctx context.Context, id string, ids []string,
) (*types.DataSourceResourceAccessReport, error) {
	if len(ids) < 1 || len(ids) > 20 {
		return nil, errors.New("invalid_resource_probe_selection")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ds, err := s.GetDataSource(ctx, id)
	if err != nil {
		return nil, err
	}
	if err = checkFeishuSourceOwner(ctx, ds); err != nil {
		return nil, err
	}
	connector, err := s.connectorRegistry.Get(ds.Type)
	if err != nil {
		return nil, err
	}
	probe, ok := connector.(resourceAccessProber)
	if !ok {
		return nil, errors.New("resource_probe_not_supported")
	}
	config, err := ds.ParseConfig()
	if err != nil || config == nil {
		return nil, errors.New("invalid_resource_probe_config")
	}
	ctx, err = s.bindFeishuSource(ctx, ds)
	if err != nil {
		return nil, err
	}
	return probe.ProbeResourceAccess(ctx, config, append([]string(nil), ids...))
}
