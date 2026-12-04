package interfaces

import (
	"context"
	"time"
)

// WikiStrictTableReviewManager keeps review resolution optional for legacy Wiki services.
type WikiStrictTableReviewManager interface {
	ResumeStrictTableReview(context.Context, string, time.Time, string) error
}
