package gitlab

import (
	"context"

	"github.com/Tencent/WeKnora/internal/infrastructure/gitlabauth"
	"github.com/Tencent/WeKnora/internal/types"
)

// ReadTarget identifies the exact project, ref, path and stored source hash.
type ReadTarget = gitlabauth.ReadTarget

// VerifyReadAccess requires positive live GitLab authorization for every target.
func VerifyReadAccess(ctx context.Context, config *types.DataSourceConfig, targets []ReadTarget) error {
	return gitlabauth.VerifyReadAccess(ctx, config, targets)
}
