package gitlab

import (
	"context"

	"github.com/Tencent/WeKnora/internal/infrastructure/gitlabauth"
	"github.com/Tencent/WeKnora/internal/types"
)

type ReadTarget = gitlabauth.ReadTarget

func VerifyReadAccess(ctx context.Context, config *types.DataSourceConfig, targets []ReadTarget) error {
	return gitlabauth.VerifyReadAccess(ctx, config, targets)
}
