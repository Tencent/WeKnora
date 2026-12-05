package handler

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/handler/dto"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

const (
	builtinMetadataSyncTimeout = 60 * time.Second
	// builtinMetadataSyncRetry is the minimum gap between two background
	// syncs of one (tenant, service); it also keeps a sync in flight unique.
	builtinMetadataSyncRetry = 2 * time.Minute
)

// builtinMetadataSync loads the tool directory of builtin MCP services in the
// background. Builtin rows come from config/builtin_mcp.yaml and never pass
// through the create dialog, which is where user-created services get their
// first sync, so without this every workspace lists them as "not synced"
// until an admin refreshes by hand. Only non-OAuth rows are synced: their
// directory is shared by the workspace, while an OAuth directory belongs to
// one user and needs that user's authorization.
type builtinMetadataSync struct {
	refresh func(ctx context.Context, tenant uint64, id string) (*types.MCPMetadata, error)
	started sync.Map // "tenant/id" -> time.Time of the last start
}

// start kicks off one background refresh per enabled, non-OAuth builtin row
// in resp that has no directory for tenant yet. It never blocks the caller.
// The admin requirement of the refresh endpoint is skipped on purpose: the
// operator configured the row, and the sync only reads the upstream tool list.
func (s *builtinMetadataSync) start(
	ctx context.Context,
	tenant uint64,
	services []*types.MCPService,
	resp []*dto.MCPServiceResponse,
) {
	if s == nil || s.refresh == nil || tenant == 0 || len(resp) != len(services) {
		return
	}
	for i, service := range services {
		if service == nil || resp[i] == nil || resp[i].Catalog != nil ||
			!service.IsBuiltin || !service.Enabled || service.AuthConfig.IsOAuth() {
			continue
		}
		key := fmt.Sprintf("%d/%s", tenant, service.ID)
		now := time.Now()
		if prev, loaded := s.started.LoadOrStore(key, now); loaded {
			if now.Sub(prev.(time.Time)) < builtinMetadataSyncRetry || !s.started.CompareAndSwap(key, prev, now) {
				continue
			}
		}
		go s.run(context.WithoutCancel(ctx), tenant, service.ID)
	}
}

func (s *builtinMetadataSync) run(ctx context.Context, tenant uint64, id string) {
	ctx, cancel := context.WithTimeout(ctx, builtinMetadataSyncTimeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf(ctx, "[builtin-mcp] background tool sync panicked: service_id=%s panic=%v",
				secutils.SanitizeForLog(id), r)
		}
	}()
	if _, err := s.refresh(ctx, tenant, id); err != nil {
		logger.Warnf(ctx, "[builtin-mcp] background tool sync failed: tenant_id=%d service_id=%s err=%v",
			tenant, secutils.SanitizeForLog(id), err)
		return
	}
	logger.Infof(ctx, "[builtin-mcp] background tool sync done: tenant_id=%d service_id=%s",
		tenant, secutils.SanitizeForLog(id))
}
