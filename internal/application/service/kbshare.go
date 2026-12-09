package service

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

var (
	ErrShareNotFound         = errors.New("share not found")
	ErrSharePermissionDenied = errors.New("permission denied for this share operation")
	ErrKBNotFound            = errors.New("knowledge base not found")
	ErrNotKBOwner            = errors.New("only knowledge base owner can share")
	// ErrOrgRoleCannotShare: only editors and admins (in tenant's org role) may share KBs to that org; viewers cannot
	ErrOrgRoleCannotShare = errors.New("only editors and admins can share knowledge bases to this organization")
)

// kbShareService implements KBShareService.
//
// Plan 3 of #1303: permission checks resolve "is the *caller's tenant*
// in this org, with what role" rather than "is this user". The 3-D cap
// inside CheckTenantKBPermission encodes:
//
//	effective = min(share.Permission, tenant_org_role, tenant_role_cap)
//
// where tenant_role_cap pins tenant Viewers to OrgRoleViewer regardless
// of what the org-level grant said. That keeps the tenant RBAC promise
// — Viewer in your own tenant cannot write — even when the access is
// routed through cross-tenant sharing.
type kbShareService struct {
	shareRepo interfaces.KBShareRepository
	orgRepo   interfaces.OrganizationRepository
	kbRepo    interfaces.KnowledgeBaseRepository
	kgRepo    interfaces.KnowledgeRepository
	chunkRepo interfaces.ChunkRepository
	audit     interfaces.AuditLogService
	members   interfaces.KBMemberSharePolicyRepository
}

// NewKBShareService creates a new knowledge base share service
func NewKBShareService(
	shareRepo interfaces.KBShareRepository,
	orgRepo interfaces.OrganizationRepository,
	kbRepo interfaces.KnowledgeBaseRepository,
	kgRepo interfaces.KnowledgeRepository,
	chunkRepo interfaces.ChunkRepository,
	audit interfaces.AuditLogService,
) interfaces.KBShareService {
	return NewKBShareServiceWithMembers(shareRepo, orgRepo, kbRepo, kgRepo, chunkRepo, audit, nil)
}

func NewKBShareServiceWithMembers(
	shareRepo interfaces.KBShareRepository,
	orgRepo interfaces.OrganizationRepository,
	kbRepo interfaces.KnowledgeBaseRepository,
	kgRepo interfaces.KnowledgeRepository,
	chunkRepo interfaces.ChunkRepository,
	audit interfaces.AuditLogService,
	members interfaces.KBMemberSharePolicyRepository,
) interfaces.KBShareService {
	service := &kbShareService{
		shareRepo: shareRepo,
		orgRepo:   orgRepo,
		kbRepo:    kbRepo,
		kgRepo:    kgRepo,
		chunkRepo: chunkRepo,
		audit:     audit,
		members:   members,
	}
	if members != nil {
		return &kbMemberAwareShareService{kbShareService: service}
	}
	return service
}

type kbMemberAwareShareService struct {
	*kbShareService
}

var _ access.KBMemberPolicyLookup = (*kbMemberAwareShareService)(nil)

// applyTenantRoleCap applies the third dimension of the cap: a caller
// whose own tenant role is Viewer cannot exceed OrgRoleViewer on any
// shared resource, regardless of what the org-level grant said. Higher
// roles (Contributor / Admin / Owner) pass through unchanged.
func applyTenantRoleCap(p types.OrgMemberRole, callerTenantRole types.TenantRole) types.OrgMemberRole {
	if callerTenantRole == types.TenantRoleViewer && p.HasPermission(types.OrgRoleEditor) {
		return types.OrgRoleViewer
	}
	return p
}

// ShareKnowledgeBase shares a knowledge base to an organization.
// Caller must be in a tenant that owns the KB *and* be a member of the
// target org with at least editor role.
func (s *kbShareService) ShareKnowledgeBase(ctx context.Context, kbID string, orgID string, userID string, tenantID uint64, permission types.OrgMemberRole) (*types.KnowledgeBaseShare, error) {
	logger.Infof(ctx, "Sharing knowledge base %s to organization %s", kbID, orgID)

	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return nil, ErrKBNotFound
	}
	if kb.MemberSharingEnabled {
		return nil, repository.ErrKBShareMemberScoped
	}
	if kb.TenantID != tenantID {
		return nil, ErrNotKBOwner
	}

	_, err = s.orgRepo.GetByID(ctx, orgID)
	if err != nil {
		if errors.Is(err, repository.ErrOrganizationNotFound) {
			return nil, ErrOrgNotFound
		}
		return nil, err
	}

	// Caller's tenant must be an org member with editor+ role to share.
	tm, err := s.orgRepo.GetTenantMember(ctx, orgID, tenantID)
	if err != nil {
		if errors.Is(err, repository.ErrOrgMemberNotFound) {
			return nil, ErrTenantNotInOrg
		}
		return nil, err
	}
	if !tm.Role.HasPermission(types.OrgRoleEditor) {
		return nil, ErrOrgRoleCannotShare
	}

	if !permission.IsValid() {
		return nil, ErrInvalidRole
	}

	share := &types.KnowledgeBaseShare{
		ID:              uuid.New().String(),
		KnowledgeBaseID: kbID,
		OrganizationID:  orgID,
		SharedByUserID:  userID,
		SourceTenantID:  tenantID,
		Permission:      permission,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}

	if err := s.shareRepo.Create(ctx, share); err != nil {
		if errors.Is(err, repository.ErrKBShareAlreadyExists) {
			existingShare, err := s.shareRepo.GetByKBAndOrg(ctx, kbID, orgID)
			if err != nil {
				return nil, err
			}
			existingShare.Permission = permission
			existingShare.UpdatedAt = time.Now()
			if err := s.shareRepo.Update(ctx, existingShare); err != nil {
				return nil, err
			}
			recordKBActivity(ctx, s.audit, kb.TenantID, kb.ID, types.AuditActionKBSharePermissionChanged,
				"knowledge_base_share", existingShare.ID, types.AuditOutcomeSuccess,
				map[string]any{"organization_id": orgID, "permission": permission})
			return existingShare, nil
		}
		return nil, err
	}

	logger.Infof(ctx, "Knowledge base %s shared successfully to organization %s", kbID, orgID)
	recordKBActivity(ctx, s.audit, kb.TenantID, kb.ID, types.AuditActionKBShareAdded,
		"knowledge_base_share", share.ID, types.AuditOutcomeSuccess,
		map[string]any{"organization_id": orgID, "permission": permission})
	return share, nil
}

// UpdateSharePermission updates a share's permission. See canManageShare for
// who may do so; an org admin outside the source tenant may only lower it.
func (s *kbShareService) UpdateSharePermission(ctx context.Context, shareID string, permission types.OrgMemberRole, userID string, tenantID uint64) error {
	share, err := s.shareRepo.GetByID(ctx, shareID)
	if err != nil {
		if errors.Is(err, repository.ErrKBShareNotFound) {
			return ErrShareNotFound
		}
		return err
	}

	if !permission.IsValid() {
		return ErrInvalidRole
	}

	record := shareRecord{
		sharedByUserID: share.SharedByUserID, sourceTenantID: share.SourceTenantID,
		orgID: share.OrganizationID, permission: share.Permission,
	}
	if !canManageShare(ctx, s.orgRepo, record, permission, userID, tenantID) {
		return ErrSharePermissionDenied
	}

	share.Permission = permission
	share.UpdatedAt = time.Now()

	if err := s.shareRepo.Update(ctx, share); err != nil {
		return err
	}
	recordKBActivity(ctx, s.audit, share.SourceTenantID, share.KnowledgeBaseID, types.AuditActionKBSharePermissionChanged,
		"knowledge_base_share", share.ID, types.AuditOutcomeSuccess,
		map[string]any{"organization_id": share.OrganizationID, "permission": permission})
	return nil
}

// RemoveShare removes a share. See canManageShare for who may do so.
func (s *kbShareService) RemoveShare(ctx context.Context, shareID string, userID string, tenantID uint64) error {
	share, err := s.shareRepo.GetByID(ctx, shareID)
	if err != nil {
		if errors.Is(err, repository.ErrKBShareNotFound) {
			return ErrShareNotFound
		}
		return err
	}

	record := shareRecord{
		sharedByUserID: share.SharedByUserID, sourceTenantID: share.SourceTenantID,
		orgID: share.OrganizationID, permission: share.Permission,
	}
	if !canManageShare(ctx, s.orgRepo, record, "", userID, tenantID) {
		return ErrSharePermissionDenied
	}
	if err := s.shareRepo.Delete(ctx, shareID); err != nil {
		return err
	}
	recordKBActivity(ctx, s.audit, share.SourceTenantID, share.KnowledgeBaseID, types.AuditActionKBShareRemoved,
		"knowledge_base_share", share.ID, types.AuditOutcomeSuccess,
		map[string]any{"organization_id": share.OrganizationID, "permission": share.Permission})
	return nil
}

// shareRecord is the part of a KB or agent share that decides who may
// mutate it.
type shareRecord struct {
	sharedByUserID string
	sourceTenantID uint64
	orgID          string
	permission     types.OrgMemberRole
}

// canManageShare is the "who can mutate this share" rule for KB and agent
// shares. requested is the new permission of an update and empty for a
// removal. The caller's tenant role comes from ctx; a missing role counts as
// Viewer (fail-closed). Allowed callers:
//
//	(1) the original sharer, acting from the source tenant as Contributor+
//	    — the user ID alone is not proof once they left or were demoted;
//	(2) a source-tenant Admin+: Plan 3 ownership is tenant-level, so any
//	    Admin can manage what the tenant shared after the sharer has gone;
//	(3) an Admin+ of a tenant that is admin in the target org, for
//	    governance (e.g. repairing shares whose sharer left). It may remove a
//	    share or lower its permission, but never grant more than the source
//	    tenant did: that would hand every editor member write access to
//	    another tenant's KB. The tenant-role floor matches the
//	    /organizations management routes.
func canManageShare(
	ctx context.Context,
	orgRepo interfaces.OrganizationRepository,
	share shareRecord,
	requested types.OrgMemberRole,
	callerUserID string,
	callerTenantID uint64,
) bool {
	if callerTenantID == 0 {
		return false
	}
	role := types.TenantRoleFromContext(ctx)
	if callerTenantID == share.sourceTenantID {
		isSharer := callerUserID != "" && share.sharedByUserID == callerUserID &&
			role.HasPermission(types.TenantRoleContributor)
		if isSharer || role.HasPermission(types.TenantRoleAdmin) {
			return true
		}
	}
	if !role.HasPermission(types.TenantRoleAdmin) {
		return false
	}
	if requested != "" && !share.permission.HasPermission(requested) {
		return false
	}
	tm, err := orgRepo.GetTenantMember(ctx, share.orgID, callerTenantID)
	return err == nil && tm.Role == types.OrgRoleAdmin
}

// ListSharesByKnowledgeBase lists shares for a knowledge base; caller's tenant must own the KB.
func (s *kbShareService) ListSharesByKnowledgeBase(ctx context.Context, kbID string, tenantID uint64) ([]*types.KnowledgeBaseShare, error) {
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return nil, ErrKBNotFound
	}
	if kb.TenantID != tenantID {
		return nil, ErrNotKBOwner
	}
	return s.shareRepo.ListByKnowledgeBase(ctx, kbID)
}

// ListSharesByOrganization lists all shares for an organization
func (s *kbShareService) ListSharesByOrganization(ctx context.Context, orgID string) ([]*types.KnowledgeBaseShare, error) {
	return s.shareRepo.ListByOrganization(ctx, orgID)
}

// ListSharedKnowledgeBases combines a caller's accepted member shares with
// the legacy organization grants of the active workspace.
func (s *kbShareService) ListSharedKnowledgeBases(ctx context.Context, tenantID uint64, callerTenantRole types.TenantRole) ([]*types.SharedKnowledgeBaseInfo, error) {
	shares, err := s.shareRepo.ListSharedKBsForTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}

	kbInfoMap := make(map[string]*types.SharedKnowledgeBaseInfo)

	for _, share := range shares {
		if share.SourceTenantID == tenantID {
			continue
		}
		if share.KnowledgeBase == nil || share.KnowledgeBase.MemberSharingEnabled {
			continue
		}

		kbID := share.KnowledgeBase.ID

		tm, err := s.orgRepo.GetTenantMember(ctx, share.OrganizationID, tenantID)
		if err != nil {
			continue
		}

		// 3-D cap: share × tenant_org_role × tenant_role_cap.
		effective := types.MinOrgRole(share.Permission, tm.Role)
		effective = applyTenantRoleCap(effective, callerTenantRole)

		kb := share.KnowledgeBase
		switch kb.Type {
		case types.KnowledgeBaseTypeDocument:
			knowledgeCount, err := s.kgRepo.CountKnowledgeByKnowledgeBaseID(ctx, share.SourceTenantID, kb.ID)
			if err != nil {
				logger.Warnf(ctx, "Failed to get knowledge count for shared KB %s: %v", kb.ID, err)
			} else {
				kb.KnowledgeCount = knowledgeCount
			}
			fillReadyKnowledgeCount(ctx, s.kgRepo, kb)
		case types.KnowledgeBaseTypeFAQ:
			chunkCount, err := s.chunkRepo.CountChunksByKnowledgeBaseID(ctx, share.SourceTenantID, kb.ID)
			if err != nil {
				logger.Warnf(ctx, "Failed to get chunk count for shared KB %s: %v", kb.ID, err)
			} else {
				kb.ChunkCount = chunkCount
			}
		}

		info := &types.SharedKnowledgeBaseInfo{
			KnowledgeBase:  kb,
			ShareID:        share.ID,
			OrganizationID: share.OrganizationID,
			OrgName:        "",
			Permission:     effective,
			SourceTenantID: share.SourceTenantID,
			SharedAt:       share.CreatedAt,
		}

		if share.Organization != nil {
			info.OrgName = share.Organization.Name
		}

		existing, exists := kbInfoMap[kbID]
		if !exists {
			kbInfoMap[kbID] = info
		} else {
			if effective.HasPermission(existing.Permission) && effective != existing.Permission {
				kbInfoMap[kbID] = info
			}
		}
	}

	result := make([]*types.SharedKnowledgeBaseInfo, 0, len(kbInfoMap))
	for _, info := range kbInfoMap {
		result = append(result, info)
	}

	direct, err := s.listMemberScopedKBs(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return append(result, direct...), nil
}

func (s *kbShareService) listMemberScopedKBs(ctx context.Context, tenantID uint64) ([]*types.SharedKnowledgeBaseInfo, error) {
	if s.members == nil {
		return nil, nil
	}
	caller := types.CallerFromContext(ctx).Normalize()
	userID, err := SignedInKBMember(ctx)
	if err != nil || caller.TenantID != tenantID {
		return nil, nil
	}
	shares, err := s.members.ListAcceptedMemberShares(ctx, userID)
	if err != nil || len(shares) == 0 {
		return nil, err
	}
	ids := make([]string, 0, len(shares))
	for _, share := range shares {
		ids = append(ids, share.KnowledgeBaseID)
	}
	bases, err := s.kbRepo.GetKnowledgeBaseByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*types.KnowledgeBase, len(bases))
	for _, kb := range bases {
		if kb != nil && kb.MemberSharingEnabled {
			byID[kb.ID] = kb
		}
	}
	result := make([]*types.SharedKnowledgeBaseInfo, 0, len(shares))
	for _, share := range shares {
		kb := byID[share.KnowledgeBaseID]
		if kb == nil || share.AcceptedAt == nil || !types.IsKBMemberPermission(share.Permission) {
			continue
		}
		switch kb.Type {
		case types.KnowledgeBaseTypeDocument:
			if count, err := s.kgRepo.CountKnowledgeByKnowledgeBaseID(ctx, kb.TenantID, kb.ID); err == nil {
				kb.KnowledgeCount = count
			}
			fillReadyKnowledgeCount(ctx, s.kgRepo, kb)
		case types.KnowledgeBaseTypeFAQ:
			if count, err := s.chunkRepo.CountChunksByKnowledgeBaseID(ctx, kb.TenantID, kb.ID); err == nil {
				kb.ChunkCount = count
			}
		}
		result = append(result, &types.SharedKnowledgeBaseInfo{
			KnowledgeBase: kb, MemberScoped: true, ShareID: share.ID,
			SourceTenantID: kb.TenantID, SharedAt: *share.AcceptedAt,
			Permission: applyTenantRoleCap(share.Permission, caller.Role),
		})
	}
	return result, nil
}

// ListSharedKnowledgeBasesInOrganization returns all knowledge bases shared to
// the given organization (including those shared from the caller's tenant) for
// list-page display when the user picks a space.
func (s *kbShareService) ListSharedKnowledgeBasesInOrganization(ctx context.Context, orgID string, tenantID uint64, callerTenantRole types.TenantRole) ([]*types.OrganizationSharedKnowledgeBaseItem, error) {
	tm, err := s.orgRepo.GetTenantMember(ctx, orgID, tenantID)
	if err != nil {
		if errors.Is(err, repository.ErrOrgMemberNotFound) {
			return nil, ErrTenantNotInOrg
		}
		return nil, err
	}

	shares, err := s.shareRepo.ListByOrganization(ctx, orgID)
	if err != nil {
		return nil, err
	}

	result := make([]*types.OrganizationSharedKnowledgeBaseItem, 0, len(shares))
	for _, share := range shares {
		if share.KnowledgeBase == nil || share.KnowledgeBase.MemberSharingEnabled {
			continue
		}

		effective := types.MinOrgRole(share.Permission, tm.Role)
		effective = applyTenantRoleCap(effective, callerTenantRole)

		kb := share.KnowledgeBase
		switch kb.Type {
		case types.KnowledgeBaseTypeDocument:
			if count, err := s.kgRepo.CountKnowledgeByKnowledgeBaseID(ctx, share.SourceTenantID, kb.ID); err == nil {
				kb.KnowledgeCount = count
			}
			fillReadyKnowledgeCount(ctx, s.kgRepo, kb)
		case types.KnowledgeBaseTypeFAQ:
			if count, err := s.chunkRepo.CountChunksByKnowledgeBaseID(ctx, share.SourceTenantID, kb.ID); err == nil {
				kb.ChunkCount = count
			}
		}

		orgName := ""
		if share.Organization != nil {
			orgName = share.Organization.Name
		}
		item := &types.OrganizationSharedKnowledgeBaseItem{
			SharedKnowledgeBaseInfo: types.SharedKnowledgeBaseInfo{
				KnowledgeBase:  kb,
				ShareID:        share.ID,
				OrganizationID: share.OrganizationID,
				OrgName:        orgName,
				Permission:     effective,
				SourceTenantID: share.SourceTenantID,
				SharedAt:       share.CreatedAt,
			},
			IsMine: share.SourceTenantID == tenantID,
		}
		result = append(result, item)
	}
	return result, nil
}

// ListSharedKnowledgeBaseIDsByOrganizations returns per-org direct shared KB
// IDs (batch); only orgs where the caller's tenant is a member.
func (s *kbShareService) ListSharedKnowledgeBaseIDsByOrganizations(ctx context.Context, orgIDs []string, tenantID uint64) (map[string][]string, error) {
	if len(orgIDs) == 0 {
		return make(map[string][]string), nil
	}
	members, err := s.orgRepo.ListTenantMembersByTenantForOrgs(ctx, tenantID, orgIDs)
	if err != nil {
		return nil, err
	}
	shares, err := s.shareRepo.ListByOrganizations(ctx, orgIDs)
	if err != nil {
		return nil, err
	}
	byOrg := make(map[string][]string)
	for _, share := range shares {
		if share == nil || members[share.OrganizationID] == nil {
			continue
		}
		kbID := share.KnowledgeBaseID
		if kbID == "" && share.KnowledgeBase != nil {
			kbID = share.KnowledgeBase.ID
		}
		if kbID != "" {
			byOrg[share.OrganizationID] = append(byOrg[share.OrganizationID], kbID)
		}
	}
	return byOrg, nil
}

// GetShare gets a share by ID
func (s *kbShareService) GetShare(ctx context.Context, shareID string) (*types.KnowledgeBaseShare, error) {
	share, err := s.shareRepo.GetByID(ctx, shareID)
	if err != nil {
		if errors.Is(err, repository.ErrKBShareNotFound) {
			return nil, ErrShareNotFound
		}
		return nil, err
	}
	return share, nil
}

// GetShareByKBAndOrg gets a share by knowledge base and organization
func (s *kbShareService) GetShareByKBAndOrg(ctx context.Context, kbID string, orgID string) (*types.KnowledgeBaseShare, error) {
	share, err := s.shareRepo.GetByKBAndOrg(ctx, kbID, orgID)
	if err != nil {
		if errors.Is(err, repository.ErrKBShareNotFound) {
			return nil, ErrShareNotFound
		}
		return nil, err
	}
	return share, nil
}

// CheckMemberKB implements the optional access.KBMemberPolicyLookup.
func (s *kbMemberAwareShareService) CheckMemberKB(ctx context.Context, kbID string, caller types.Caller) (types.OrgMemberRole, bool, error) {
	userID, err := SignedInKBMember(ctx)
	if err != nil || types.CallerFromContext(ctx).Normalize() != caller.Normalize() {
		userID = ""
	}
	role, scoped, err := s.members.CheckMemberKB(ctx, kbID, userID)
	if errors.Is(err, repository.ErrKBMemberShareNotFound) {
		return "", false, access.ErrNotFound
	}
	if role != types.OrgRoleAdmin {
		role = applyTenantRoleCap(role, caller.Normalize().Role)
	}
	return role, scoped, err
}

// CheckTenantKBPermission resolves the caller's effective permission on a KB
// reached via org sharing. Returns (effectiveRole, isShared, err).
//
// effectiveRole is the maximum role across all shares of this KB into orgs
// where the caller's tenant is a member, capped by the 3-D rule. Empty
// when isShared is false.
func (s *kbShareService) CheckTenantKBPermission(ctx context.Context, kbID string, callerTenantID uint64, callerTenantRole types.TenantRole) (types.OrgMemberRole, bool, error) {
	shares, err := s.shareRepo.ListByKnowledgeBase(ctx, kbID)
	if err != nil {
		return "", false, err
	}

	var highest types.OrgMemberRole
	isShared := false

	for _, share := range shares {
		// A share lapses with its organization and with its source tenant's
		// membership (see kbShareSourceMemberJoin).
		if share.Organization == nil {
			continue
		}
		if _, err := s.orgRepo.GetTenantMember(ctx, share.OrganizationID, share.SourceTenantID); err != nil {
			continue
		}
		tm, err := s.orgRepo.GetTenantMember(ctx, share.OrganizationID, callerTenantID)
		if err != nil {
			continue
		}

		isShared = true

		effective := types.MinOrgRole(share.Permission, tm.Role)
		effective = applyTenantRoleCap(effective, callerTenantRole)

		if highest == "" || effective.HasPermission(highest) {
			highest = effective
		}
	}

	return highest, isShared, nil
}

// HasTenantKBPermission is a thin "do I have at least N" wrapper over
// CheckTenantKBPermission for callers that don't need the granular role.
func (s *kbShareService) HasTenantKBPermission(ctx context.Context, kbID string, callerTenantID uint64, callerTenantRole types.TenantRole, requiredRole types.OrgMemberRole) (bool, error) {
	return access.NewKBSharePermissions(ctx, s, callerTenantID, callerTenantRole).Check(kbID, requiredRole)
}

// GetKBSourceTenant gets the source tenant ID for a shared knowledge base
func (s *kbShareService) GetKBSourceTenant(ctx context.Context, kbID string) (uint64, error) {
	shares, err := s.shareRepo.ListByKnowledgeBase(ctx, kbID)
	if err != nil {
		return 0, err
	}

	if len(shares) > 0 {
		return shares[0].SourceTenantID, nil
	}

	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return 0, ErrKBNotFound
	}

	return kb.TenantID, nil
}

// CountSharesByKnowledgeBaseIDs counts the number of shares for multiple knowledge bases
func (s *kbShareService) CountSharesByKnowledgeBaseIDs(ctx context.Context, kbIDs []string) (map[string]int64, error) {
	return s.shareRepo.CountSharesByKnowledgeBaseIDs(ctx, kbIDs)
}

// CountByOrganizations returns share counts per organization (for list sidebar); excludes deleted KBs
func (s *kbShareService) CountByOrganizations(ctx context.Context, orgIDs []string) (map[string]int64, error) {
	return s.shareRepo.CountByOrganizations(ctx, orgIDs)
}
