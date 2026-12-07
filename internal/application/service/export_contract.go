package service

import (
	"bytes"
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/requirementimpact"
	"github.com/Tencent/WeKnora/internal/types"
)

// resolveExportContract fetches the project's export-tool declaration for this
// sync run. A connector that does not host a contract (every connector except
// GitLab today) or a data source without settings.export_contract falls back to
// the contract embedded in the binary, so behaviour never depends on the
// remote file being reachable.
//
// A fetch failure is logged and degrades to the embedded contract: a GitLab
// outage must not stop configuration-table sync. The returned revision is empty
// in that case so a transient failure is not mistaken for "contract removed".
func (s *DataSourceService) resolveExportContract(
	ctx context.Context, sc datasource.StreamingConnector, config *types.DataSourceConfig,
) (*requirementimpact.ExportContract, string) {
	embedded, embeddedErr := requirementimpact.DefaultExportContract()

	source, ok := sc.(datasource.ContractSource)
	if !ok {
		if embeddedErr != nil {
			logger.Warnf(ctx, "embedded export contract unavailable: %v", embeddedErr)
			return nil, ""
		}
		return &embedded, ""
	}

	content, revision, err := source.FetchContract(ctx, config)
	if err != nil {
		if errors.Is(err, datasource.ErrInvalidConfig) {
			// No export_contract configured: this data source does not use one.
			return nil, ""
		}
		logger.Warnf(ctx, "failed to fetch export contract, using embedded copy: %v", err)
		if embeddedErr != nil {
			return nil, ""
		}
		return &embedded, ""
	}
	if len(content) == 0 {
		// Not configured (connector returned nothing without an error).
		return nil, ""
	}
	contract, err := requirementimpact.ParseExportContract(bytes.NewReader(content))
	if err != nil {
		logger.Warnf(ctx, "export contract from source is invalid, using embedded copy: %v", err)
		if embeddedErr != nil {
			return nil, ""
		}
		return &embedded, ""
	}
	return &contract, revision
}
