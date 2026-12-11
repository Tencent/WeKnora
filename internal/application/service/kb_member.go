package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	// defaultKBMemberPageSize is used when the member list request does not
	// specify a page size (design §9.2).
	defaultKBMemberPageSize = 20
	// maxKBMemberPageSize caps one member list page.
	maxKBMemberPageSize = 100
)

var (
	// ErrKBMemberInvalidRole is returned for a role outside viewer/editor/admin.
	ErrKBMemberInvalidRole = errors.New("kb member: invalid role")
	// ErrKBMemberInvalidVisibility is returned for a visibility outside
	// tenant/members.
	ErrKBMemberInvalidVisibility = errors.New("kb member: invalid visibility")
	// ErrKBMemberCreatorProtected is returned when an operation targets the KB
	// creator's implicit membership row (design R4).
	ErrKBMemberCreatorProtected = errors.New("kb member: creator is protected")
	// ErrKBMemberNotInWorkspace is returned when the subject user has no active
	// membership in the KB's workspace (design R6).
	ErrKBMemberNotInWorkspace = errors.New("kb member: user is not an active workspace member")
	// ErrKBMemberTenantMismatch is returned when the KB and the member row carry
	// different tenants; a KB never moves between workspaces.
	ErrKBMemberTenantMismatch = errors.New("kb member: tenant mismatch")
	// ErrKBMemberSourceIsMembersOnly is returned when a clone source/target pair
	// violates the member snapshot rule (design §2.3, PR-B completes the policy).
	ErrKBMemberSourceIsMembersOnly = errors.New("kb member: source knowledge base is not members-only")
)

// KBMemberService is the production access.KBMemberLookup implementation and
// the skeleton of the member management service.
//
// PR-A wires it into the authorization chain only: no HTTP route reads or
// mutates kb_members yet. The management methods carry their input/tenant
// checks; the full authority matrix (design §6.2 R1–R8) is completed together
// with the member API in PR-B. Callers must not expose them before that.
type KBMemberService struct {
	repo         interfaces.KBMemberRepository
	kbRepo       interfaces.KnowledgeBaseRepository
	tenantMember interfaces.TenantMemberRepository
	userRepo     interfaces.UserRepository
}

// NewKBMemberService builds the KB ACL service.
func NewKBMemberService(
	repo interfaces.KBMemberRepository,
	kbRepo interfaces.KnowledgeBaseRepository,
	tenantMember interfaces.TenantMemberRepository,
	userRepo interfaces.UserRepository,
) *KBMemberService {
	return &KBMemberService{repo: repo, kbRepo: kbRepo, tenantMember: tenantMember, userRepo: userRepo}
}

// LoadKBACL returns the authoritative ACL projection of a knowledge base. It
// intentionally bypasses every request-local cache: the lookup is the source
// of truth that other layers cache (design §5.2).
func (s *KBMemberService) LoadKBACL(ctx context.Context, kbID string) (*types.KBAccessRecord, error) {
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, repository.ErrKnowledgeBaseNotFound) {
			// The access package maps this sentinel to "not readable" instead
			// of a transient error; callers fail closed either way.
			return nil, access.ErrNotFound
		}
		return nil, err
	}
	if kb == nil {
		return nil, access.ErrNotFound
	}
	return &types.KBAccessRecord{
		ID:         kb.ID,
		TenantID:   kb.TenantID,
		CreatorID:  kb.CreatorID,
		Visibility: kb.Visibility.Normalize(),
	}, nil
}

// MemberRole returns the caller's stored KB role, or "" when the user is not
// an active member. The returned role is NOT capped by the tenant role:
// content decisions must apply access.TenantCap, member management uses the
// stored role (design §5.4).
func (s *KBMemberService) MemberRole(ctx context.Context, kbID, userID string) (types.OrgMemberRole, error) {
	if kbID == "" || userID == "" {
		return "", nil
	}
	member, err := s.repo.Get(ctx, kbID, types.KBMemberSubjectTypeUser, userID)
	if err != nil || member == nil {
		return "", err
	}
	return member.Role, nil
}

// MemberKBIDs returns the members-only KB IDs the user actively belongs to in
// the tenant. The caller filters tenant-visible KBs out by visibility.
func (s *KBMemberService) MemberKBIDs(ctx context.Context, tenantID uint64, userID string) ([]string, error) {
	return s.repo.ListMemberKBIDs(ctx, tenantID, userID)
}

// ListMembers returns one page of the KB member list, synthesising the creator
// as the first logical row (design §9.2).
//
// TODO(PR-B): authority and tenant_role disclosure follow design §6.2 R1 and
// Q1 — canManageMembers gates whether tenant_role is returned; the member API
// wires the permission matrix then.
func (s *KBMemberService) ListMembers(
	ctx context.Context, kbID string, query types.KBMemberListQuery,
) (*types.KBMemberPage, error) {
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return nil, err
	}
	page, pageSize := normalizeKBMemberPaging(query)

	caller := types.CallerFromContext(ctx)
	canManage := s.canManageMembers(ctx, caller, kb)
	callerRole, err := s.callerKBRole(ctx, caller, kb)
	if err != nil {
		return nil, err
	}

	result := &types.KBMemberPage{
		Page:     page,
		PageSize: pageSize,
		Caller: types.KBMemberCaller{
			MyKBRole:         callerRole,
			CanManageMembers: canManage,
		},
	}
	if canManage {
		result.Caller.TenantRole = caller.Role
	}

	hasCreator := kb.CreatorID != ""
	memberOffset, memberLimit := memberPageWindow(page, pageSize, hasCreator)
	members, err := s.repo.ListByKB(ctx, kbID, query.Search, memberOffset, memberLimit)
	if err != nil {
		return nil, err
	}
	total, err := s.repo.CountByKB(ctx, kbID, query.Search)
	if err != nil {
		return nil, err
	}

	// Batch-resolve display fields, creator included.
	userIDs := make([]string, 0, len(members)+1)
	if hasCreator {
		userIDs = append(userIDs, kb.CreatorID)
	}
	for _, member := range members {
		userIDs = append(userIDs, member.SubjectID)
	}
	users, err := s.userRepo.GetUsersByIDs(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	tenantRoles := map[string]types.TenantRole{}
	if canManage {
		for _, userID := range userIDs {
			member, memberErr := s.tenantMember.Get(ctx, userID, kb.TenantID)
			if memberErr != nil {
				return nil, memberErr
			}
			if member != nil {
				tenantRoles[userID] = member.Role
			}
		}
	}

	views := make([]*types.KBMemberView, 0, len(members)+1)
	if hasCreator && page == 1 {
		creatorView := &types.KBMemberView{
			UserID:     kb.CreatorID,
			Role:       types.OrgRoleAdmin,
			Source:     types.KBMemberViewSourceCreator,
			TenantRole: tenantRoles[kb.CreatorID],
		}
		applyKBUserFields(creatorView, users[kb.CreatorID])
		views = append(views, creatorView)
	}
	for _, member := range members {
		view := &types.KBMemberView{
			UserID:     member.SubjectID,
			Role:       member.Role,
			Source:     types.KBMemberViewSourceMember,
			TenantRole: tenantRoles[member.SubjectID],
			CreatedBy:  member.CreatedBy,
			CreatedAt:  member.CreatedAt,
		}
		applyKBUserFields(view, users[member.SubjectID])
		views = append(views, view)
	}
	if !canManage {
		for _, view := range views {
			view.TenantRole = ""
		}
	}
	result.Members = views
	result.Total = total
	if hasCreator {
		result.Total++
	}
	return result, nil
}

// memberPageWindow computes the repository offset/limit for a logical page.
// The creator occupies one row of page 1 only: page N>=2 starts after the
// creator row, i.e. offset = (N-1)*pageSize - 1 (design §9.2).
func memberPageWindow(page, pageSize int, hasCreator bool) (offset, limit int) {
	if page <= 1 {
		if !hasCreator {
			return 0, pageSize
		}
		if pageSize <= 1 {
			return 0, 0
		}
		return 0, pageSize - 1
	}
	if !hasCreator {
		return (page - 1) * pageSize, pageSize
	}
	offset = (page-1)*pageSize - 1
	if offset < 0 {
		offset = 0
	}
	return offset, pageSize
}

// AddMember grants a stored KB role to a workspace user.
//
// TODO(PR-B): full authority matrix (design §6.2 R1–R5, R8), 409 member_exists,
// 404 user_not_in_workspace mapping and audit action kb.member_added. The
// checks below are the invariants the data layer must never violate.
func (s *KBMemberService) AddMember(
	ctx context.Context, kbID string, req *types.AddKBMemberRequest,
) (*types.KBMember, error) {
	if req == nil {
		return nil, errors.New("kb member: nil request")
	}
	if !isKBMemberRole(req.Role) {
		return nil, ErrKBMemberInvalidRole
	}
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return nil, err
	}
	if kb == nil {
		return nil, repository.ErrKnowledgeBaseNotFound
	}
	userID := strings.TrimSpace(req.UserID)
	if userID == "" {
		return nil, errors.New("kb member: empty user id")
	}
	if kb.CreatorID != "" && userID == kb.CreatorID {
		return nil, ErrKBMemberCreatorProtected
	}
	tenantMember, err := s.tenantMember.Get(ctx, userID, kb.TenantID)
	if err != nil {
		return nil, err
	}
	if tenantMember == nil || tenantMember.Status != types.TenantMemberStatusActive {
		return nil, ErrKBMemberNotInWorkspace
	}
	member := &types.KBMember{
		TenantID:    kb.TenantID,
		KBID:        kb.ID,
		SubjectType: types.KBMemberSubjectTypeUser,
		SubjectID:   userID,
		Role:        req.Role,
		CreatedBy:   types.CallerFromContext(ctx).UserID,
	}
	if err := ensureMemberTenantConsistency(kb, member); err != nil {
		return nil, err
	}
	if err := s.repo.Create(ctx, member); err != nil {
		return nil, err
	}
	return member, nil
}

// UpdateMemberRole changes a member's stored KB role.
//
// TODO(PR-B): authority matrix + role caps (design §6.2 R2/R3), same-role PUT
// returns 200 without audit, 404 member_not_found, audit
// kb.member_role_changed.
func (s *KBMemberService) UpdateMemberRole(
	ctx context.Context, kbID, userID string, req *types.UpdateKBMemberRoleRequest,
) error {
	if req == nil || !isKBMemberRole(req.Role) {
		return ErrKBMemberInvalidRole
	}
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return err
	}
	if kb == nil {
		return repository.ErrKnowledgeBaseNotFound
	}
	if kb.CreatorID != "" && userID == kb.CreatorID {
		return ErrKBMemberCreatorProtected
	}
	member, err := s.repo.Get(ctx, kbID, types.KBMemberSubjectTypeUser, userID)
	if err != nil {
		return err
	}
	if member == nil {
		return repository.ErrKBMemberNotFound
	}
	return s.repo.UpdateRole(ctx, member.ID, req.Role)
}

// RemoveMember revokes an explicit membership.
//
// TODO(PR-B): authority matrix + audit kb.member_removed; 404
// member_not_found. The creator has no row and is rejected explicitly (R4).
func (s *KBMemberService) RemoveMember(ctx context.Context, kbID, userID string) error {
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return err
	}
	if kb == nil {
		return repository.ErrKnowledgeBaseNotFound
	}
	if kb.CreatorID != "" && userID == kb.CreatorID {
		return ErrKBMemberCreatorProtected
	}
	member, err := s.repo.Get(ctx, kbID, types.KBMemberSubjectTypeUser, userID)
	if err != nil {
		return err
	}
	if member == nil {
		return repository.ErrKBMemberNotFound
	}
	return s.repo.SoftDelete(ctx, member.ID)
}

// CloneMembers snapshots the active members of a members-only KB onto the KB a
// copy produced (design §2.3). The target tenant is read from its authoritative
// row; a KB never moves between tenants.
//
// TODO(PR-B): the copy worker calls this from CopyKnowledgeBase; the caller
// authority check (creator or workspace Admin, and "copy to an existing target
// KB" rules) lands with the copy/move policy. This method only enforces the
// data invariants and idempotency for worker retries.
func (s *KBMemberService) CloneMembers(
	ctx context.Context, sourceKBID, targetKBID string, actor types.Caller,
) error {
	if sourceKBID == "" || targetKBID == "" {
		return errors.New("kb member: empty clone source/target")
	}
	if sourceKBID == targetKBID {
		return errors.New("kb member: clone source and target must differ")
	}
	source, err := s.kbRepo.GetKnowledgeBaseByID(ctx, sourceKBID)
	if err != nil {
		return err
	}
	if source == nil {
		return repository.ErrKnowledgeBaseNotFound
	}
	if source.Visibility.Normalize() != types.KBVisibilityMembers {
		return ErrKBMemberSourceIsMembersOnly
	}
	target, err := s.kbRepo.GetKnowledgeBaseByID(ctx, targetKBID)
	if err != nil {
		return err
	}
	if target == nil {
		return repository.ErrKnowledgeBaseNotFound
	}
	if target.TenantID != source.TenantID {
		return ErrKBMemberTenantMismatch
	}
	_, err = s.repo.CloneMembers(ctx, source.ID, target.ID, target.TenantID, actor.UserID)
	return err
}

// SetVisibility is the data-layer visibility switch used by PR-B's
// PUT /visibility service. It validates the target value and persists it on
// the authoritative row.
//
// TODO(PR-B): shared-surface probe + 409 conflicts (design §7.2), creator
// backfill, creator/tenant-Admin authority, audit kb.visibility_changed.
// PR-A exposes no route, so this method is intentionally not wired anywhere.
func (s *KBMemberService) SetVisibility(ctx context.Context, kbID string, visibility types.KBVisibility) error {
	if !visibility.IsValid() {
		return ErrKBMemberInvalidVisibility
	}
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return err
	}
	if kb == nil {
		return repository.ErrKnowledgeBaseNotFound
	}
	kb.Visibility = visibility
	return s.kbRepo.UpdateKnowledgeBase(ctx, kb)
}

// EnsureMembersTenantConsistency verifies that every active member row of the
// KB carries the KB's own tenant_id (design §4.2 invariant). It is exported for
// the write-path assertions and tests that lock the invariant.
func (s *KBMemberService) EnsureMembersTenantConsistency(ctx context.Context, kbID string) error {
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return err
	}
	if kb == nil {
		return repository.ErrKnowledgeBaseNotFound
	}
	members, err := s.repo.ListActiveByKB(ctx, kbID)
	if err != nil {
		return err
	}
	for _, member := range members {
		if member.KBID != kb.ID || member.TenantID != kb.TenantID {
			return fmt.Errorf(
				"%w: member %d kb=%q tenant=%d, kb tenant=%d",
				ErrKBMemberTenantMismatch, member.ID, member.KBID, member.TenantID, kb.TenantID,
			)
		}
	}
	return nil
}

// ensureMemberTenantConsistency asserts that a member row belongs to the KB's
// tenant before it is persisted. tenant_id is always server-filled from the
// authoritative KB row.
func ensureMemberTenantConsistency(kb *types.KnowledgeBase, member *types.KBMember) error {
	if kb == nil || member == nil {
		return errors.New("kb member: nil knowledge base or member")
	}
	if member.KBID != kb.ID || member.TenantID != kb.TenantID {
		return fmt.Errorf(
			"%w: member kb=%q tenant=%d, kb tenant=%d",
			ErrKBMemberTenantMismatch, member.KBID, member.TenantID, kb.TenantID,
		)
	}
	return nil
}

// canManageMembers reports the basic member-management authority (design R1):
// workspace Owner/Admin; or the KB creator with Contributor+; or a stored KB
// admin with Contributor+. The full matrix (grantor caps, subject caps) is
// enforced by PR-B's member API.
func (s *KBMemberService) canManageMembers(ctx context.Context, caller types.Caller, kb *types.KnowledgeBase) bool {
	if kb == nil {
		return false
	}
	caller = caller.Normalize()
	if caller.Role.HasPermission(types.TenantRoleAdmin) {
		return true
	}
	if !caller.Role.HasPermission(types.TenantRoleContributor) {
		return false
	}
	if caller.UserID != "" && kb.CreatorID == caller.UserID {
		return true
	}
	if kb.Visibility.Normalize() != types.KBVisibilityMembers || caller.UserID == "" {
		return false
	}
	stored, err := s.repo.Get(ctx, kb.ID, types.KBMemberSubjectTypeUser, caller.UserID)
	return err == nil && stored != nil && stored.Role == types.OrgRoleAdmin
}

// callerKBRole returns the caller's stored KB role as exposed by my_kb_role
// (design Q7): creator/tenant Admin report admin; tenant-visibility KBs report
// "" for everyone else; members-only KBs report the stored role.
func (s *KBMemberService) callerKBRole(
	ctx context.Context, caller types.Caller, kb *types.KnowledgeBase,
) (types.OrgMemberRole, error) {
	if kb == nil {
		return "", nil
	}
	caller = caller.Normalize()
	if caller.Role.HasPermission(types.TenantRoleAdmin) {
		return types.OrgRoleAdmin, nil
	}
	if caller.UserID != "" && kb.CreatorID == caller.UserID {
		return types.OrgRoleAdmin, nil
	}
	if kb.Visibility.Normalize() != types.KBVisibilityMembers || caller.UserID == "" {
		return "", nil
	}
	member, err := s.repo.Get(ctx, kb.ID, types.KBMemberSubjectTypeUser, caller.UserID)
	if err != nil || member == nil {
		return "", err
	}
	return member.Role, nil
}

// normalizeKBMemberPaging clamps the requested page and page size.
func normalizeKBMemberPaging(query types.KBMemberListQuery) (page, pageSize int) {
	page = query.Page
	if page <= 0 {
		page = 1
	}
	pageSize = query.PageSize
	if pageSize <= 0 {
		pageSize = defaultKBMemberPageSize
	}
	if pageSize > maxKBMemberPageSize {
		pageSize = maxKBMemberPageSize
	}
	return page, pageSize
}

// applyKBUserFields copies the display fields of a resolved user onto a view.
func applyKBUserFields(view *types.KBMemberView, user *types.User) {
	if view == nil || user == nil {
		return
	}
	view.Username = user.Username
	view.Email = user.Email
	view.Avatar = user.Avatar
}

// isKBMemberRole reports whether role may be stored in kb_members.role.
func isKBMemberRole(role types.OrgMemberRole) bool {
	return role.IsValid()
}
