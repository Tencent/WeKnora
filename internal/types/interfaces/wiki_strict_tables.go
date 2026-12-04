package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// WikiStrictTableReviewManager keeps review resolution optional for legacy Wiki services.
type WikiStrictTableReviewManager interface {
	ResumeStrictTableReview(context.Context, string, time.Time, string) error
}

// WikiStrictTableReviewReader adds bounded management-only metadata without widening page reads.
type WikiStrictTableReviewReader interface {
	ReadStrictTableReview(context.Context, string, time.Time, string, string) (*types.WikiStrictReviewView, error)
}
