package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// InvitationCandidateRepository lists registered accounts that a workspace
// Owner may invite. Implemented by the user repository; it reuses the
// ListUsers keyword semantics and the persisted OA enterprise profile.
type InvitationCandidateRepository interface {
	ListInvitationCandidates(
		ctx context.Context, q types.InvitationCandidateQuery,
	) ([]types.InvitationCandidateRow, int64, error)
}

// InvitationCandidateService is the Owner-facing candidate directory used by
// the member picker (GET /tenants/:id/invitation-candidates).
type InvitationCandidateService interface {
	// List returns one page of invitable accounts plus the total match
	// count. Page is 1-based; pageSize is clamped by the implementation.
	List(
		ctx context.Context, tenantID uint64, keyword string, page, pageSize int,
	) ([]types.InvitationCandidate, int64, error)
}
