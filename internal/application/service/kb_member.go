package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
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

	// ErrKBMemberNoAuthority is returned when the caller may read the KB (the
	// route guard already passed) but may not manage its members (design R1):
	// tenant Owner/Admin, the creator with Contributor+, or a members-state KB
	// admin member with Contributor+.
	ErrKBMemberNoAuthority = errors.New("kb member: caller cannot manage members")
	// ErrKBMemberRoleExceedsGrantor is returned when the requested role is above
	// the caller's grant ceiling (design R2). Every manager's ceiling is admin
	// today, so this is a defensive error code for a future tightening.
	ErrKBMemberRoleExceedsGrantor = errors.New("kb member: role exceeds the grantor's authority")
	// ErrKBMemberRoleExceedsTenantCap is returned when the requested role is
	// above what the subject's workspace role can carry (design R3).
	ErrKBMemberRoleExceedsTenantCap = errors.New("kb member: role exceeds the subject's tenant role cap")
	// ErrKBVisibilityProbeFailed wraps any sharing-surface probe failure: the
	// switch fails closed with 503 (design §7.2).
	ErrKBVisibilityProbeFailed = errors.New("kb visibility: sharing-surface probe failed")
)

// KBMemberService is the production access.KBMemberLookup implementation and
// the member management service behind /knowledge-bases/:id/members and
// /knowledge-bases/:id/visibility (design §6.2 R1–R8, §7.2, §9).
type KBMemberService struct {
	repo         interfaces.KBMemberRepository
	kbRepo       interfaces.KnowledgeBaseRepository
	tenantMember interfaces.TenantMemberRepository
	userRepo     interfaces.UserRepository
	audit        interfaces.AuditLogService
	// probe detects sharing surfaces that still reference a KB. A nil probe
	// makes a tenant→members switch fail closed (503) instead of trusting "no
	// conflict"; the container always wires one.
	probe *KBVisibilityProbe
}

// NewKBMemberService builds the KB ACL service.
func NewKBMemberService(
	repo interfaces.KBMemberRepository,
	kbRepo interfaces.KnowledgeBaseRepository,
	tenantMember interfaces.TenantMemberRepository,
	userRepo interfaces.UserRepository,
	probe *KBVisibilityProbe,
	audit interfaces.AuditLogService,
) *KBMemberService {
	return &KBMemberService{
		repo:         repo,
		kbRepo:       kbRepo,
		tenantMember: tenantMember,
		userRepo:     userRepo,
		probe:        probe,
		audit:        audit,
	}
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
// Readability is "can read the KB" (the route guard enforced it); the member
// list itself is workspace-private, so a cross-tenant reader (org-shared KB)
// is refused here instead of being shown colleague emails. `tenant_role` is
// only disclosed to callers that can manage members (design Q1).
func (s *KBMemberService) ListMembers(
	ctx context.Context, kbID string, query types.KBMemberListQuery,
) (*types.KBMemberPage, error) {
	kb, err := s.loadKB(ctx, kbID)
	if err != nil {
		return nil, err
	}
	capability, err := s.resolveMemberCapability(ctx, kb)
	if err != nil {
		return nil, err
	}
	if !capability.SameTenant {
		return nil, ErrKBMemberNoAuthority
	}
	page, pageSize := normalizeKBMemberPaging(query)
	canManage := capability.CanManage

	result := &types.KBMemberPage{
		Page:     page,
		PageSize: pageSize,
		Caller: types.KBMemberCaller{
			MyKBRole:         capability.MyKBRole,
			CanManageMembers: canManage,
		},
	}
	if canManage {
		result.Caller.TenantRole = capability.Caller.Role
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

// AddMember grants a stored KB role to a workspace user (design R1–R8).
func (s *KBMemberService) AddMember(
	ctx context.Context, kbID string, req *types.AddKBMemberRequest,
) (*types.KBMemberView, error) {
	if req == nil {
		return nil, errors.New("kb member: nil request")
	}
	if !isKBMemberRole(req.Role) {
		return nil, ErrKBMemberInvalidRole
	}
	userID := strings.TrimSpace(req.UserID)
	if userID == "" {
		return nil, errors.New("kb member: empty user id")
	}
	kb, err := s.loadKB(ctx, kbID)
	if err != nil {
		return nil, err
	}
	capability, err := s.requireMemberManagement(ctx, kb)
	if err != nil {
		return nil, err
	}
	// R4: the creator is not a row and can never be added as a regular member.
	if kb.CreatorID != "" && userID == kb.CreatorID {
		return nil, ErrKBMemberCreatorProtected
	}
	// R7: POST is not idempotent; a duplicate active row is a 409
	// member_exists even before the role caps are considered (the client
	// already knows the user is a member).
	existing, err := s.repo.Get(ctx, kb.ID, types.KBMemberSubjectTypeUser, userID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, repository.ErrKBMemberExists
	}
	// R2: a manager can never grant above their own ceiling.
	if !capability.GrantCap.IsValid() || !capability.GrantCap.HasPermission(req.Role) {
		return nil, ErrKBMemberRoleExceedsGrantor
	}
	// R6: the subject must be an active member of the KB's own workspace.
	subject, err := s.tenantMember.Get(ctx, userID, kb.TenantID)
	if err != nil {
		return nil, err
	}
	if subject == nil || subject.Status != types.TenantMemberStatusActive {
		return nil, ErrKBMemberNotInWorkspace
	}
	// R3: the stored KB role may not exceed what the subject's workspace role
	// can carry (Viewer→viewer, Contributor→editor, Admin→admin).
	if access.TenantCap(req.Role, subject.Role) != req.Role {
		return nil, ErrKBMemberRoleExceedsTenantCap
	}

	member := &types.KBMember{
		TenantID:    kb.TenantID,
		KBID:        kb.ID,
		SubjectType: types.KBMemberSubjectTypeUser,
		SubjectID:   userID,
		Role:        req.Role,
		CreatedBy:   capability.Caller.UserID,
	}
	if err := ensureMemberTenantConsistency(kb, member); err != nil {
		return nil, err
	}
	if err := s.repo.Create(ctx, member); err != nil {
		return nil, err
	}
	s.recordMemberActivity(ctx, kb, types.AuditActionKBMemberAdded, userID, map[string]any{
		"user_id": userID,
		"role":    req.Role,
	})
	return s.memberView(ctx, member, subject.Role), nil
}

// UpdateMemberRole changes a member's stored KB role. A same-role PUT is
// idempotent: 200 with no audit entry (design R8).
func (s *KBMemberService) UpdateMemberRole(
	ctx context.Context, kbID, userID string, req *types.UpdateKBMemberRoleRequest,
) (*types.KBMemberView, error) {
	if req == nil || !isKBMemberRole(req.Role) {
		return nil, ErrKBMemberInvalidRole
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, repository.ErrKBMemberNotFound
	}
	kb, err := s.loadKB(ctx, kbID)
	if err != nil {
		return nil, err
	}
	capability, err := s.requireMemberManagement(ctx, kb)
	if err != nil {
		return nil, err
	}
	// R4: the creator's implicit admin membership is immutable.
	if kb.CreatorID != "" && userID == kb.CreatorID {
		return nil, ErrKBMemberCreatorProtected
	}
	member, err := s.repo.Get(ctx, kb.ID, types.KBMemberSubjectTypeUser, userID)
	if err != nil {
		return nil, err
	}
	if member == nil {
		return nil, repository.ErrKBMemberNotFound
	}
	subject, err := s.activeSubject(ctx, kb, userID)
	if err != nil {
		return nil, err
	}
	// R8: same role is a no-op success and is not audited.
	if member.Role == req.Role {
		return s.memberView(ctx, member, subject.Role), nil
	}
	// R2: grant ceiling.
	if !capability.GrantCap.IsValid() || !capability.GrantCap.HasPermission(req.Role) {
		return nil, ErrKBMemberRoleExceedsGrantor
	}
	// R3: subject workspace-role cap.
	if access.TenantCap(req.Role, subject.Role) != req.Role {
		return nil, ErrKBMemberRoleExceedsTenantCap
	}
	oldRole := member.Role
	if err := s.repo.UpdateRole(ctx, member.ID, req.Role); err != nil {
		return nil, err
	}
	member.Role = req.Role
	s.recordMemberActivity(ctx, kb, types.AuditActionKBMemberRoleChanged, userID, map[string]any{
		"user_id":  userID,
		"old_role": oldRole,
		"new_role": req.Role,
	})
	return s.memberView(ctx, member, subject.Role), nil
}

// RemoveMember revokes an explicit membership (design R4/R8).
func (s *KBMemberService) RemoveMember(ctx context.Context, kbID, userID string) error {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return repository.ErrKBMemberNotFound
	}
	kb, err := s.loadKB(ctx, kbID)
	if err != nil {
		return err
	}
	if _, err := s.requireMemberManagement(ctx, kb); err != nil {
		return err
	}
	// R4: the creator has no row and cannot be removed from their own KB.
	if kb.CreatorID != "" && userID == kb.CreatorID {
		return ErrKBMemberCreatorProtected
	}
	member, err := s.repo.Get(ctx, kb.ID, types.KBMemberSubjectTypeUser, userID)
	if err != nil {
		return err
	}
	if member == nil {
		return repository.ErrKBMemberNotFound
	}
	if err := s.repo.SoftDelete(ctx, member.ID); err != nil {
		return err
	}
	s.recordMemberActivity(ctx, kb, types.AuditActionKBMemberRemoved, userID, map[string]any{
		"user_id": userID,
		"role":    member.Role,
	})
	return nil
}

// CloneMembers snapshots the active members of a members-only KB onto the KB a
// copy produced (design §2.3). The target tenant is read from its authoritative
// row; a KB never moves between tenants. It keeps the error-only interface
// form; the copy path uses CloneMembersCount for the audit count.
func (s *KBMemberService) CloneMembers(
	ctx context.Context, sourceKBID, targetKBID string, actor types.Caller,
) error {
	_, err := s.CloneMembersCount(ctx, sourceKBID, targetKBID, actor)
	return err
}

// CloneMembersCount is CloneMembers plus the number of inserted snapshot rows,
// so the copy path can record kb.members_snapshot_copied with a count
// (design §9.8). Insertion is idempotent per subject, so a retried copy returns
// 0 for rows a previous attempt already wrote.
//
// The repository snapshot is a single transaction: a failure inserts no
// partial rows, and the reserved destination is kept so a retried copy task can
// finish the snapshot instead of hitting a soft-deleted primary key.
func (s *KBMemberService) CloneMembersCount(
	ctx context.Context, sourceKBID, targetKBID string, actor types.Caller,
) (int, error) {
	if sourceKBID == "" || targetKBID == "" {
		return 0, errors.New("kb member: empty clone source/target")
	}
	if sourceKBID == targetKBID {
		return 0, errors.New("kb member: clone source and target must differ")
	}
	source, err := s.kbRepo.GetKnowledgeBaseByID(ctx, sourceKBID)
	if err != nil {
		return 0, err
	}
	if source == nil {
		return 0, repository.ErrKnowledgeBaseNotFound
	}
	if source.Visibility.Normalize() != types.KBVisibilityMembers {
		return 0, ErrKBMemberSourceIsMembersOnly
	}
	target, err := s.kbRepo.GetKnowledgeBaseByID(ctx, targetKBID)
	if err != nil {
		return 0, err
	}
	if target == nil {
		return 0, repository.ErrKnowledgeBaseNotFound
	}
	if target.TenantID != source.TenantID {
		return 0, ErrKBMemberTenantMismatch
	}
	return s.repo.CloneMembers(ctx, source.ID, target.ID, target.TenantID, actor.UserID)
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

// loadKB loads the authoritative KB row for the member API. The repository
// getter is not tenant-scoped, so callers must compare the caller's tenant with
// the row's tenant themselves (resolveMemberCapability does).
func (s *KBMemberService) loadKB(ctx context.Context, kbID string) (*types.KnowledgeBase, error) {
	kbID = strings.TrimSpace(kbID)
	if kbID == "" {
		return nil, repository.ErrKnowledgeBaseNotFound
	}
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, repository.ErrKnowledgeBaseNotFound) {
			return nil, repository.ErrKnowledgeBaseNotFound
		}
		return nil, err
	}
	if kb == nil {
		return nil, repository.ErrKnowledgeBaseNotFound
	}
	return kb, nil
}

// activeSubject loads the subject's active workspace membership or fails with
// R6's 404 user_not_in_workspace.
func (s *KBMemberService) activeSubject(
	ctx context.Context, kb *types.KnowledgeBase, userID string,
) (*types.TenantMember, error) {
	subject, err := s.tenantMember.Get(ctx, userID, kb.TenantID)
	if err != nil {
		return nil, err
	}
	if subject == nil || subject.Status != types.TenantMemberStatusActive {
		return nil, ErrKBMemberNotInWorkspace
	}
	return subject, nil
}

// memberView projects one stored row as the API view, resolving display fields
// best-effort (a transient user lookup degrades to user_id only).
func (s *KBMemberService) memberView(
	ctx context.Context, member *types.KBMember, tenantRole types.TenantRole,
) *types.KBMemberView {
	if member == nil {
		return nil
	}
	view := &types.KBMemberView{
		UserID:     member.SubjectID,
		Role:       member.Role,
		Source:     types.KBMemberViewSourceMember,
		TenantRole: tenantRole,
		CreatedBy:  member.CreatedBy,
		CreatedAt:  member.CreatedAt,
	}
	if user, err := s.userRepo.GetUserByID(ctx, member.SubjectID); err == nil {
		applyKBUserFields(view, user)
	} else {
		logger.Warnf(ctx, "kb member view: user lookup failed for %s: %v", member.SubjectID, err)
	}
	return view
}

// recordMemberActivity appends one best-effort audit row for a member mutation.
// Audit failures never roll back the business mutation (design §9.8/Q6).
func (s *KBMemberService) recordMemberActivity(
	ctx context.Context, kb *types.KnowledgeBase, action types.AuditAction,
	targetID string, details map[string]any,
) {
	if kb == nil {
		return
	}
	recordKBActivity(
		ctx, s.audit, kb.TenantID, kb.ID, action,
		"kb_member", targetID, types.AuditOutcomeSuccess, details,
	)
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
