package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

type KBMemberShareRepository interface {
	ListOutgoing(ctx context.Context, tenantID uint64, creatorID string, now time.Time) ([]types.OutgoingKnowledgeBaseShare, error)
	List(ctx context.Context, kbID, creatorID string, now time.Time) (*types.KBMemberShareList, error)
	Issue(ctx context.Context, creatorID, recipientEmail string, member *types.KBMemberShare, now time.Time) error
	UpdateDefaultPermission(ctx context.Context, kbID, creatorID string, permission types.OrgMemberRole) error
	UpdatePermission(ctx context.Context, kbID, creatorID, memberID string, permission types.OrgMemberRole, now time.Time) (*types.KBMemberShare, error)
	Revoke(ctx context.Context, kbID, creatorID, memberID string, now time.Time) (int64, error)
	Preview(ctx context.Context, tokenHash, userID string, now time.Time) (*types.KBMemberInvitationView, error)
	Accept(ctx context.Context, tokenHash, userID string, now time.Time) (*types.KBMemberInvitationView, error)
}

// KBMemberSharePolicyRepository is separate from invitation management and
// legacy organization repositories, so their callers need not implement it.
type KBMemberSharePolicyRepository interface {
	CheckMemberKB(ctx context.Context, kbID, userID string) (permission types.OrgMemberRole, scoped bool, err error)
	ListAcceptedMemberShares(ctx context.Context, userID string) ([]types.KBMemberShare, error)
}

type KBMemberShareService interface {
	ListOutgoing(ctx context.Context) ([]types.OutgoingKnowledgeBaseShare, error)
	List(ctx context.Context, kbID string) (*types.KBMemberShareList, error)
	Issue(ctx context.Context, kbID string, request types.KBMemberInviteRequest) (*types.KBMemberInviteResult, error)
	UpdateDefaultPermission(ctx context.Context, kbID string, permission types.OrgMemberRole) error
	UpdatePermission(ctx context.Context, kbID, memberID string, permission types.OrgMemberRole) (*types.KBMemberView, error)
	Revoke(ctx context.Context, kbID, memberID string) (int64, error)
	Preview(ctx context.Context, token string) (*types.KBMemberInvitationView, error)
	Accept(ctx context.Context, token string) (*types.KBMemberInvitationView, error)
}
