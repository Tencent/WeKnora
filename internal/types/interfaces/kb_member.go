// Package interfaces defines the contract between the KB ACL data layer and
// its consumers (repositories, services, middleware).
package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// KBMemberRepository persists explicit memberships of members-only knowledge
// bases (kb_members), and reads the authoritative ACL projection of a KB.
//
// All methods operate on active rows only (deleted_at IS NULL) unless the
// docstring says otherwise. Soft deletion is handled by GORM through the
// DeletedAt field on types.KBMember.
type KBMemberRepository interface {
	// Create inserts a new active membership row. The service must fill
	// tenant_id from the KB row; the partial unique index rejects a second
	// active row for the same (kb, subject).
	Create(ctx context.Context, member *types.KBMember) error

	// Get returns the active membership for (kbID, subjectType, subjectID),
	// or (nil, nil) when no such row exists.
	Get(ctx context.Context, kbID, subjectType, subjectID string) (*types.KBMember, error)

	// GetByID returns the active membership with the given primary key.
	GetByID(ctx context.Context, id uint64) (*types.KBMember, error)

	// ListByKB returns one page of active memberships ordered by
	// created_at ASC, id ASC. A non-empty search matches the member's email or
	// username case-insensitively. offset/limit are applied by the caller.
	ListByKB(ctx context.Context, kbID string, search string, offset, limit int) ([]*types.KBMember, error)

	// CountByKB counts active memberships under the same search filter.
	CountByKB(ctx context.Context, kbID string, search string) (int64, error)

	// ListActiveByKB returns every active membership of one KB ordered by
	// created_at ASC, id ASC. Used to snapshot members when a KB is copied.
	ListActiveByKB(ctx context.Context, kbID string) ([]*types.KBMember, error)

	// UpdateRole changes the stored role of an active membership. Returns
	// repository.ErrKBMemberNotFound when no active row matches.
	UpdateRole(ctx context.Context, id uint64, role types.OrgMemberRole) error

	// SoftDelete soft-deletes an active membership, keeping the row for
	// audit. Returns repository.ErrKBMemberNotFound when no active row
	// matches.
	SoftDelete(ctx context.Context, id uint64) error

	// ListMemberKBIDs returns the IDs of every members-only KB the user
	// actively belongs to in the given tenant. One index lookup, no join.
	ListMemberKBIDs(ctx context.Context, tenantID uint64, userID string) ([]string, error)

	// CloneMembers snapshots every active membership of sourceKBID onto
	// targetKBID inside targetKBID's tenant. It is idempotent: subjects that
	// already have an active row on the target KB are skipped, so a retried
	// copy task cannot duplicate members. Returns the number of inserted rows.
	CloneMembers(
		ctx context.Context, sourceKBID, targetKBID string, tenantID uint64, createdBy string,
	) (int, error)
}

// KBMemberSnapshotter snapshots the active member list of one members-only
// knowledge base onto another resource. It is the narrow copy-path dependency
// (design §2.3): the copy worker must not depend on the whole member
// management service.
type KBMemberSnapshotter interface {
	// CloneMembersCount copies every active membership of sourceKBID onto
	// targetKBID inside targetKBID's tenant and returns the number of newly
	// inserted rows. It is idempotent per subject, so a retried copy reports 0
	// for rows a previous attempt already wrote.
	CloneMembersCount(
		ctx context.Context, sourceKBID, targetKBID string, actor types.Caller,
	) (int, error)
}

// KBMemberService is the production KBMemberLookup implementation plus the
// member management operations used by the (not yet exposed) member API.
type KBMemberService interface {
	// LoadKBACL returns the authoritative ACL projection of a knowledge base.
	// Implementations must not cache across requests.
	LoadKBACL(ctx context.Context, kbID string) (*types.KBAccessRecord, error)
	// MemberRole returns the stored KB role of one user, or "" when the user
	// is not an active member of the KB.
	MemberRole(ctx context.Context, kbID, userID string) (types.OrgMemberRole, error)
	// MemberKBIDs returns the IDs of every members-only KB the user actively
	// belongs to in the tenant.
	MemberKBIDs(ctx context.Context, tenantID uint64, userID string) ([]string, error)

	// ListMembers returns one page of the KB member list. The creator is
	// synthesised as the first logical row (design §9.2).
	ListMembers(ctx context.Context, kbID string, query types.KBMemberListQuery) (*types.KBMemberPage, error)
	// AddMember grants a stored KB role to a workspace user and returns the
	// created row projected as the API view (design R1–R8).
	AddMember(ctx context.Context, kbID string, req *types.AddKBMemberRequest) (*types.KBMemberView, error)
	// UpdateMemberRole changes a member's stored KB role. The same-role case is
	// idempotent (200 without an audit entry, design R8).
	UpdateMemberRole(
		ctx context.Context, kbID, userID string, req *types.UpdateKBMemberRoleRequest,
	) (*types.KBMemberView, error)
	// RemoveMember revokes an explicit membership.
	RemoveMember(ctx context.Context, kbID, userID string) error
	// SetVisibility switches the KB visibility (design §7.2/§9.4). A
	// tenant→members switch runs the sharing-surface probe first and fails with
	// a *KBVisibilityConflictError when any surface still references the KB.
	// The returned warnings are non-blocking (`all`-scope shared agents).
	SetVisibility(
		ctx context.Context, kbID string, visibility types.KBVisibility,
	) (*types.KnowledgeBase, []types.KBVisibilityWarning, error)
	// CloneMembers snapshots the active members of one KB onto another
	// (copy of a members-only KB, design §2.3).
	CloneMembers(ctx context.Context, sourceKBID, targetKBID string, actor types.Caller) error
}
