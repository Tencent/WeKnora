package native

import (
	"context"
	"math"

	"github.com/Tencent/WeKnora/internal/documentacl/principal"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// RecordNativeCreator records a verified web caller in the transaction that
// creates knowledge. Machine and unauthenticated background creation do not
// invent a human creator. The caller must already have native create access.
func RecordNativeCreator(ctx context.Context, tx *gorm.DB, document *types.Knowledge) error {
	if ctx == nil || tx == nil || document == nil || document.TenantID == 0 || document.TenantID > math.MaxInt32 ||
		document.ID == "" {
		return store.ErrInvalid
	}
	if store.IsNativeSQLite(tx) {
		return nil
	}
	p, ok := types.PrincipalFromContext(ctx)
	if !ok || p.Type != types.PrincipalWebUser || types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb {
		return nil
	}
	caller := types.CallerFromContext(ctx)
	if caller.UserID == "" || caller.UserID != p.ID {
		return principal.ErrUnsupportedCaller
	}
	if _, hasScope := types.TenantAPIKeyScopeFromContext(ctx); hasScope {
		return principal.ErrUnsupportedCaller
	}
	return store.RecordCreator(ctx, tx, int64(document.TenantID), document.ID, p.ID)
}
