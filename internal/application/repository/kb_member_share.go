package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrKBMemberShareNotFound    = errors.New("knowledge base, member, or invitation not found")
	ErrKBMemberAlreadyAccepted  = errors.New("user already has an accepted knowledge base share")
	ErrKBMemberInvalidRecipient = errors.New("recipient must be an active user other than the creator")
	ErrKBMemberActiveOrgShare   = errors.New("knowledge base has active organization sharing")
)

type kbMemberShareRepository struct {
	db *gorm.DB
}

func NewKBMemberShareRepository(db *gorm.DB) interfaces.KBMemberShareRepository {
	return &kbMemberShareRepository{db: db}
}

func NewKBMemberSharePolicyRepository(db *gorm.DB) interfaces.KBMemberSharePolicyRepository {
	return &kbMemberShareRepository{db: db}
}

// CheckMemberKB reads the mode and the named user's grant in one snapshot.
func (r *kbMemberShareRepository) CheckMemberKB(ctx context.Context, kbID, userID string) (types.OrgMemberRole, bool, error) {
	var row struct {
		MemberSharingEnabled bool
		CreatorID            string
		ActiveUserID         string
		Permission           types.OrgMemberRole
	}
	err := r.db.WithContext(ctx).Model(&types.KnowledgeBase{}).
		Select("knowledge_bases.member_sharing_enabled, knowledge_bases.creator_id, users.id AS active_user_id, kb_member_shares.permission").
		Joins("LEFT JOIN users ON knowledge_bases.member_sharing_enabled AND users.id = ? AND users.is_active AND users.deleted_at IS NULL", userID).
		Joins("LEFT JOIN kb_member_shares ON kb_member_shares.knowledge_base_id = knowledge_bases.id AND kb_member_shares.user_id = users.id AND kb_member_shares.accepted_at IS NOT NULL AND kb_member_shares.revoked_at IS NULL").
		Where("knowledge_bases.id = ?", kbID).Take(&row).Error
	if err != nil {
		return "", false, kbMemberNotFound(err)
	}
	if !row.MemberSharingEnabled || row.ActiveUserID == "" {
		return "", row.MemberSharingEnabled, nil
	}
	if row.ActiveUserID == row.CreatorID {
		return types.OrgRoleAdmin, true, nil
	}
	return row.Permission, true, nil
}

func (r *kbMemberShareRepository) ListAcceptedMemberShares(ctx context.Context, userID string) ([]types.KBMemberShare, error) {
	var shares []types.KBMemberShare
	err := r.db.WithContext(ctx).Model(&types.KBMemberShare{}).Select("kb_member_shares.*").
		Joins("JOIN knowledge_bases ON knowledge_bases.id = kb_member_shares.knowledge_base_id AND knowledge_bases.deleted_at IS NULL AND knowledge_bases.member_sharing_enabled").
		Joins("JOIN users ON users.id = kb_member_shares.user_id AND users.is_active AND users.deleted_at IS NULL").
		Where("kb_member_shares.user_id = ? AND kb_member_shares.accepted_at IS NOT NULL AND kb_member_shares.revoked_at IS NULL", userID).
		Order("kb_member_shares.accepted_at DESC").Find(&shares).Error
	return shares, err
}

func creatorMemberShareKB(db *gorm.DB, kbID, creatorID string) *gorm.DB {
	return db.Model(&types.KnowledgeBase{}).Where("knowledge_bases.id = ? AND knowledge_bases.creator_id = ?", kbID, creatorID)
}

func currentKBMembers(db *gorm.DB, kbID string, now time.Time) *gorm.DB {
	return db.Model(&types.KBMemberShare{}).
		Where("knowledge_base_id = ? AND revoked_at IS NULL", kbID).
		Where("accepted_at IS NOT NULL OR "+kbMemberExpiresAfter(db), now)
}

func kbMemberExpiresAfter(db *gorm.DB) string {
	if db.Dialector.Name() == "sqlite" {
		// SQLite stores timestamps as text. Compare instants even if their
		// stored UTC offsets differ.
		return "julianday(kb_member_shares.expires_at) > julianday(?)"
	}
	return "kb_member_shares.expires_at > ?"
}

func (r *kbMemberShareRepository) ListOutgoing(ctx context.Context, tenantID uint64, creatorID string, now time.Time) ([]types.OutgoingKnowledgeBaseShare, error) {
	db := r.db.WithContext(ctx)
	members := db.Model(&types.KBMemberShare{}).Select("1").
		Joins("JOIN users ON users.id = kb_member_shares.user_id AND users.is_active AND users.deleted_at IS NULL").
		Where("kb_member_shares.knowledge_base_id = knowledge_bases.id AND kb_member_shares.revoked_at IS NULL")
	accepted := members.Session(&gorm.Session{}).Where("kb_member_shares.accepted_at IS NOT NULL")
	currentMembers := members.Session(&gorm.Session{}).Where("(kb_member_shares.accepted_at IS NOT NULL OR "+kbMemberExpiresAfter(db)+")", now)
	organizations := db.Model(&types.KnowledgeBaseShare{}).Select("1").
		Joins(kbShareSourceMemberJoin).
		Joins("JOIN organizations ON organizations.id = kb_shares.organization_id AND organizations.deleted_at IS NULL").
		Where("kb_shares.knowledge_base_id = knowledge_bases.id AND kb_shares.source_tenant_id = knowledge_bases.tenant_id")
	ready := db.Model(&types.Knowledge{}).Select("COUNT(*)").
		Where("knowledges.knowledge_base_id = knowledge_bases.id AND knowledges.tenant_id = knowledge_bases.tenant_id").
		Where("knowledges.parse_status = ?", types.ParseStatusCompleted)

	rows := []types.OutgoingKnowledgeBaseShare{}
	err := db.Model(&types.KnowledgeBase{}).
		Select("knowledge_bases.id AS knowledge_base_id, knowledge_bases.name AS knowledge_base_name, "+
			"(?) AS ready_knowledge_count, "+
			"(NOT knowledge_bases.member_sharing_enabled OR EXISTS (?)) AS active", ready, accepted).
		Where("knowledge_bases.tenant_id = ? AND knowledge_bases.creator_id = ?", tenantID, creatorID).
		Where("knowledge_bases.type = ? AND NOT knowledge_bases.is_temporary", types.KnowledgeBaseTypeDocument).
		Where("((knowledge_bases.member_sharing_enabled AND EXISTS (?)) OR "+
			"(NOT knowledge_bases.member_sharing_enabled AND EXISTS (?)))", currentMembers, organizations).
		Order("knowledge_bases.created_at DESC, knowledge_bases.id").Find(&rows).Error
	return rows, err
}

func (r *kbMemberShareRepository) List(ctx context.Context, kbID, creatorID string, now time.Time) (*types.KBMemberShareList, error) {
	db := r.db.WithContext(ctx)
	kb := creatorMemberShareKB(db, kbID, creatorID)
	permission, err := readMemberShareDefaultPermission(kb.Session(&gorm.Session{}))
	if err != nil {
		return nil, err
	}
	var members []types.KBMemberShare
	err = memberSharesWithUser(currentKBMembers(db, kbID, now)).
		Where("knowledge_base_id IN (?)", kb.Select("id")).
		Order("kb_member_shares.id").Find(&members).Error
	if err != nil {
		return nil, err
	}
	result := &types.KBMemberShareList{
		Members: make([]types.KBMemberView, 0, len(members)), DefaultPermission: permission,
	}
	for _, member := range members {
		result.Members = append(result.Members, member.View())
	}
	return result, nil
}

func memberSharesWithUser(query *gorm.DB) *gorm.DB {
	return query.Select("kb_member_shares.*, users.email, users.username").
		Joins("LEFT JOIN users ON users.id = kb_member_shares.user_id AND users.deleted_at IS NULL")
}

func readMemberShareDefaultPermission(kb *gorm.DB) (types.OrgMemberRole, error) {
	var row struct {
		Permission types.OrgMemberRole
	}
	err := kb.Select("member_share_default_permission AS permission").Take(&row).Error
	return row.Permission, kbMemberNotFound(err)
}

func (r *kbMemberShareRepository) UpdateDefaultPermission(ctx context.Context, kbID, creatorID string, permission types.OrgMemberRole) error {
	result := creatorMemberShareKB(r.db.WithContext(ctx), kbID, creatorID).
		UpdateColumn("member_share_default_permission", permission)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrKBMemberShareNotFound
	}
	return nil
}

func (r *kbMemberShareRepository) Issue(ctx context.Context, creatorID, recipientEmail string, member *types.KBMemberShare, now time.Time) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		kb := creatorMemberShareKB(tx, member.KnowledgeBaseID, creatorID)
		if err := lockMemberShareKB(kb.Session(&gorm.Session{})); err != nil {
			return err
		}
		if err := rejectActiveKBOrgShare(tx, member.KnowledgeBaseID); err != nil {
			return err
		}
		var state types.KnowledgeBase
		if err := kb.Session(&gorm.Session{}).Select("tenant_id", "member_sharing_enabled").Take(&state).Error; err != nil {
			return err
		}
		if !state.MemberSharingEnabled {
			if err := rejectUnboundKBFiles(tx, member.KnowledgeBaseID, state.TenantID); err != nil {
				return err
			}
		}
		if member.Permission == "" {
			permission, err := readMemberShareDefaultPermission(kb)
			if err != nil {
				return err
			}
			member.Permission = permission
		}
		recipient, err := findKBMemberRecipient(tx, creatorID, member.UserID, recipientEmail)
		if err != nil {
			return err
		}
		member.UserID, member.Email, member.Username = recipient.ID, recipient.Email, recipient.Username

		pair := tx.Model(&types.KBMemberShare{}).
			Where("knowledge_base_id = ? AND user_id = ? AND revoked_at IS NULL", member.KnowledgeBaseID, member.UserID)
		var existing types.KBMemberShare
		err = pair.Session(&gorm.Session{}).Take(&existing).Error
		if err == nil {
			if existing.AcceptedAt != nil {
				return ErrKBMemberAlreadyAccepted
			}
			// Reissuing a pending invite invalidates its old link atomically.
			if err := pair.UpdateColumn("revoked_at", now).Error; err != nil {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Create(member).Error; err != nil {
			return err
		}
		// The creator's first successful issue switches just this library.
		// The mode stays enabled after every invitation and grant is revoked.
		return tx.Table("knowledge_bases").Where("id = ? AND NOT member_sharing_enabled", member.KnowledgeBaseID).
			UpdateColumn("member_sharing_enabled", true).Error
	})
}

// Use the same live organization and source membership as the shared list.
func rejectActiveKBOrgShare(tx *gorm.DB, kbID string) error {
	var share types.KnowledgeBaseShare
	err := tx.Model(&types.KnowledgeBaseShare{}).Select("kb_shares.id").
		Joins(kbShareSourceMemberJoin).
		Joins("JOIN organizations ON organizations.id = kb_shares.organization_id AND organizations.deleted_at IS NULL").
		Where("kb_shares.knowledge_base_id = ?", kbID).
		Take(&share).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrKBMemberActiveOrgShare
}

func findKBMemberRecipient(db *gorm.DB, creatorID, userID, email string) (*types.User, error) {
	query := db.Model(&types.User{}).Select("id", "email", "username").Where("is_active = ?", true)
	if email != "" {
		query = query.Where("LOWER(email) = LOWER(?)", email)
	} else {
		query = query.Where("id = ?", userID)
	}
	var recipients []types.User
	if err := query.Limit(2).Find(&recipients).Error; err != nil {
		return nil, err
	}
	if len(recipients) != 1 || recipients[0].ID == creatorID {
		return nil, ErrKBMemberInvalidRecipient
	}
	return &recipients[0], nil
}

func (r *kbMemberShareRepository) UpdatePermission(ctx context.Context, kbID, creatorID, memberID string, permission types.OrgMemberRole, now time.Time) (*types.KBMemberShare, error) {
	var member types.KBMemberShare
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockMemberShareKB(creatorMemberShareKB(tx, kbID, creatorID)); err != nil {
			return err
		}
		if err := memberSharesWithUser(currentKBMembers(tx, kbID, now)).Where("kb_member_shares.id = ?", memberID).Take(&member).Error; err != nil {
			return kbMemberNotFound(err)
		}
		if err := tx.Model(&member).UpdateColumn("permission", permission).Error; err != nil {
			return err
		}
		member.Permission = permission
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &member, nil
}

func (r *kbMemberShareRepository) Revoke(ctx context.Context, kbID, creatorID, memberID string, now time.Time) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockMemberShareKB(creatorMemberShareKB(tx, kbID, creatorID)); err != nil {
			return err
		}
		query := tx.Model(&types.KBMemberShare{}).Where("knowledge_base_id = ? AND revoked_at IS NULL", kbID)
		if memberID != "" {
			query = query.Where("id = ?", memberID)
		}
		result := query.UpdateColumn("revoked_at", now)
		if result.Error != nil {
			return result.Error
		}
		count = result.RowsAffected
		if count == 0 && memberID != "" {
			return ErrKBMemberShareNotFound
		}
		return nil
	})
	return count, err
}

func kbInvitationByToken(db *gorm.DB, tokenHash, userID string, now time.Time) *gorm.DB {
	return db.Model(&types.KBMemberShare{}).
		Where("kb_member_shares.token_hash = ? AND kb_member_shares.user_id = ?", tokenHash, userID).
		Where("kb_member_shares.revoked_at IS NULL").
		Where(kbMemberExpiresAfter(db), now)
}

func findKBInvitation(db *gorm.DB, tokenHash, userID string, now time.Time) (*types.KBMemberInvitationView, error) {
	var row struct {
		types.KBMemberShare
		KnowledgeBaseName string
	}
	err := kbInvitationByToken(db, tokenHash, userID, now).
		Select("kb_member_shares.*, knowledge_bases.name AS knowledge_base_name").
		Joins("JOIN knowledge_bases ON knowledge_bases.id = kb_member_shares.knowledge_base_id AND knowledge_bases.deleted_at IS NULL").
		Take(&row).Error
	if err != nil {
		return nil, kbMemberNotFound(err)
	}
	return &types.KBMemberInvitationView{
		KnowledgeBaseID: row.KnowledgeBaseID, KnowledgeBaseName: row.KnowledgeBaseName, Member: row.View(),
	}, nil
}

func (r *kbMemberShareRepository) Preview(ctx context.Context, tokenHash, userID string, now time.Time) (*types.KBMemberInvitationView, error) {
	return findKBInvitation(r.db.WithContext(ctx), tokenHash, userID, now)
}

func (r *kbMemberShareRepository) Accept(ctx context.Context, tokenHash, userID string, now time.Time) (*types.KBMemberInvitationView, error) {
	var result *types.KBMemberInvitationView
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		inviteKB := kbInvitationByToken(tx, tokenHash, userID, now).Select("knowledge_base_id")
		kb := tx.Model(&types.KnowledgeBase{}).Where("knowledge_bases.id IN (?)", inviteKB)
		if err := lockMemberShareKB(kb); err != nil {
			return err
		}
		invitation, err := findKBInvitation(tx, tokenHash, userID, now)
		if err != nil {
			return err
		}
		// The library could have been shared to an organization after issuance.
		if err := rejectActiveKBOrgShare(tx, invitation.KnowledgeBaseID); err != nil {
			return err
		}
		if invitation.Member.AcceptedAt == nil {
			member := invitation.Member.KBMemberShare
			if err := tx.Model(&member).UpdateColumn("accepted_at", now).Error; err != nil {
				return err
			}
			member.AcceptedAt = &now
			invitation.Member = member.View()
		}
		result = invitation
		return nil
	})
	return result, err
}

func lockMemberShareKB(query *gorm.DB) error {
	return kbMemberNotFound(lockKnowledgeBase(query))
}

// SQLite has no SELECT FOR UPDATE, so acquire its write lock first.
func lockKnowledgeBase(query *gorm.DB) error {
	if query.Dialector.Name() == "sqlite" {
		result := query.UpdateColumn("id", gorm.Expr("id"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	}
	return query.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Take(&types.KnowledgeBase{}).Error
}

func kbMemberNotFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrKBMemberShareNotFound
	}
	return err
}
