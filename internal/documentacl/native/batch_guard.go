package native

import (
	"context"
	"net/http"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type batchCheckerKey struct{}

// BatchContext binds the server-provided checker for a batch endpoint. The
// handler retains responsibility for its native resource and operation checks.
func (g *DocumentGuard) BatchContext() gin.HandlerFunc {
	return func(c *gin.Context) {
		if g == nil || g.check == nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
			return
		}
		ctx := context.WithValue(c.Request.Context(), batchCheckerKey{}, g.check)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// FilterBatch excludes inaccessible documents and rejects the entire response
// on an unavailable checker, invalid resource, or authorization error.
func FilterBatch(ctx context.Context, documents []*types.Knowledge) ([]*types.Knowledge, error) {
	if ctx == nil {
		return nil, ErrRetrievalUnavailable
	}
	checker, ok := ctx.Value(batchCheckerKey{}).(ContentChecker)
	if !ok || checker == nil {
		return nil, ErrRetrievalUnavailable
	}
	filtered := make([]*types.Knowledge, 0, len(documents))
	for _, doc := range documents {
		if doc == nil || doc.ID == "" || doc.KnowledgeBaseID == "" || doc.TenantID == 0 || doc.DeletedAt.Valid {
			return nil, ErrRetrievalUnavailable
		}
		allowed, err := checker.Check(ctx, doc.KnowledgeBaseID, doc.ID)
		if err != nil {
			return nil, err
		}
		if allowed {
			filtered = append(filtered, doc)
		}
	}
	return filtered, nil
}

// CheckBatchIDs authorizes every selected document before a batch operation.
// It returns no partial approval when a document is denied or a check fails.
func CheckBatchIDs(ctx context.Context, kb string, ids []string) (bool, error) {
	if ctx == nil || kb == "" || len(ids) == 0 {
		return false, ErrRetrievalUnavailable
	}
	checker, ok := ctx.Value(batchCheckerKey{}).(ContentChecker)
	if !ok || checker == nil {
		return false, ErrRetrievalUnavailable
	}
	for _, id := range ids {
		if id == "" {
			return false, ErrRetrievalUnavailable
		}
		allowed, err := checker.Check(ctx, kb, id)
		if err != nil || !allowed {
			return false, err
		}
	}
	return true, nil
}

// CheckBatchTransferIDs additionally rejects protected documents, even if
// the caller may read them. This is the V1 copy, move and bulk-export rule.
func CheckBatchTransferIDs(ctx context.Context, kb string, ids []string) (bool, error) {
	if ctx == nil || kb == "" || len(ids) == 0 {
		return false, ErrRetrievalUnavailable
	}
	checker, ok := ctx.Value(batchCheckerKey{}).(interface {
		CheckTransfer(context.Context, string, string) (bool, error)
	})
	if !ok || checker == nil {
		return false, ErrRetrievalUnavailable
	}
	for _, id := range ids {
		if id == "" {
			return false, ErrRetrievalUnavailable
		}
		allowed, err := checker.CheckTransfer(ctx, kb, id)
		if err != nil || !allowed {
			return false, err
		}
	}
	return true, nil
}

// CheckKnowledgeBaseTransfer checks the request's ACL guard before transferring a whole knowledge base.
func CheckKnowledgeBaseTransfer(ctx context.Context, kb string) (bool, error) {
	if ctx == nil || kb == "" {
		return false, ErrRetrievalUnavailable
	}
	checker, ok := ctx.Value(batchCheckerKey{}).(interface {
		CheckKnowledgeBaseTransfer(context.Context, string) (bool, error)
	})
	if !ok || checker == nil {
		return false, ErrRetrievalUnavailable
	}
	return checker.CheckKnowledgeBaseTransfer(ctx, kb)
}

// CheckFolderTransfer checks the request's ACL guard before moving or copying a folder.
func CheckFolderTransfer(ctx context.Context, kb, folder string) (bool, error) {
	if ctx == nil || kb == "" || folder == "" {
		return false, ErrRetrievalUnavailable
	}
	checker, ok := ctx.Value(batchCheckerKey{}).(interface {
		CheckFolderTransfer(context.Context, string, string) (bool, error)
	})
	if !ok || checker == nil {
		return false, ErrRetrievalUnavailable
	}
	return checker.CheckFolderTransfer(ctx, kb, folder)
}
