package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// OrdinarySinkRepository provides durable source-sink admission; ordinary sync fails closed without it.
type OrdinarySinkRepository interface {
	PrepareOrdinarySink(context.Context, *types.OrdinarySinkReceipt) (*types.OrdinarySinkReceipt, error)
	ListOrdinarySinks(context.Context, int64, int) ([]*types.TaskPendingOp, error)
	CheckOrdinarySink(context.Context, *types.OrdinarySinkReceipt) error
	OrdinarySinkPrior(context.Context, *types.OrdinarySinkReceipt) (*types.Knowledge, error)
	PromoteOrdinarySink(context.Context, *types.OrdinarySinkReceipt) error
	OrdinaryDeletionTarget(context.Context, *types.DataSource, string) (*types.Knowledge, error)
	CompleteOrdinaryDeletion(context.Context, *types.DataSource, string, string) error
}
