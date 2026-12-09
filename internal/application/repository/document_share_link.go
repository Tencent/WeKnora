package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

type documentShareLinkRepository struct {
	db *gorm.DB
}

func NewDocumentShareLinkRepository(db *gorm.DB) interfaces.DocumentShareLinkRepository {
	return &documentShareLinkRepository{db: db}
}

// The document, its original KB, and its creator must all still be live.
// Alias names are fixed SQL literals shared by issuance and every read.
const documentShareSourceJoins = `
	JOIN knowledge_bases kb ON kb.id = knowledges.knowledge_base_id
	    AND kb.tenant_id = knowledges.tenant_id AND kb.deleted_at IS NULL
	JOIN users issuer ON issuer.id = kb.creator_id AND issuer.is_active AND issuer.deleted_at IS NULL
	JOIN tenant_members membership ON membership.tenant_id = kb.tenant_id
	    AND membership.user_id = issuer.id AND membership.deleted_at IS NULL
	    AND membership.status = 'active' AND membership.role IN ('contributor', 'admin', 'owner')`

const documentShareLinkSource = `
	link.knowledge_id = knowledges.id AND link.knowledge_base_id = kb.id
	AND link.tenant_id = kb.tenant_id AND link.issuer_user_id = issuer.id`

func (r *documentShareLinkRepository) Issue(ctx context.Context, link *types.DocumentShareLink) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if link.RecipientEmail != "" {
			var users []struct{ ID string }
			if err := tx.Table("users").Select("id").
				Where("LOWER(email) = LOWER(?) AND is_active AND deleted_at IS NULL", link.RecipientEmail).
				Limit(2).Find(&users).Error; err != nil {
				return err
			}
			if len(users) != 1 || types.IsSyntheticUserID(users[0].ID) || users[0].ID == "" {
				return interfaces.ErrDocumentShareLinkRecipient
			}
			link.RecipientUserID = &users[0].ID
		}

		// Recheck the source in the write statement to cover reassignment or
		// deletion between the application policy check and insertion.
		result := tx.Exec(`
			INSERT INTO document_share_links
				(id, knowledge_id, knowledge_base_id, tenant_id, issuer_user_id, recipient_user_id,
				 recipient_email, token_hash, created_at, expires_at)
			SELECT ?, knowledges.id, kb.id, kb.tenant_id, issuer.id, ?, ?, ?, ?, ?
			FROM knowledges `+documentShareSourceJoins+`
			WHERE knowledges.id = ? AND kb.id = ? AND kb.tenant_id = ?
			  AND issuer.id = ? AND knowledges.deleted_at IS NULL`,
			link.ID, link.RecipientUserID, link.RecipientEmail, link.TokenHash, link.CreatedAt, link.ExpiresAt,
			link.KnowledgeID, link.KnowledgeBaseID, link.TenantID, link.IssuerUserID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return interfaces.ErrDocumentShareLinkNotFound
		}
		return nil
	})
}

func (r *documentShareLinkRepository) List(ctx context.Context, issuerID, knowledgeID string) ([]types.DocumentShareLink, error) {
	links := make([]types.DocumentShareLink, 0)
	query := r.db.WithContext(ctx).Table("document_share_links link").Select("link.*").
		Joins("JOIN knowledges ON knowledges.id = link.knowledge_id AND knowledges.deleted_at IS NULL").
		Joins(documentShareSourceJoins).
		Where(documentShareLinkSource).Where("link.issuer_user_id = ?", issuerID)
	if knowledgeID == "" {
		query = query.Limit(50)
	} else {
		query = query.Where("link.knowledge_id = ?", knowledgeID)
	}
	err := query.Order("link.created_at DESC, link.id DESC").Find(&links).Error
	return links, err
}

func (r *documentShareLinkRepository) Revoke(ctx context.Context, id, issuerID string, now time.Time) error {
	result := r.db.WithContext(ctx).Model(&types.DocumentShareLink{}).
		Where("id = ? AND issuer_user_id = ?", id, issuerID).
		UpdateColumn("revoked_at", gorm.Expr("COALESCE(revoked_at, ?)", now))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return interfaces.ErrDocumentShareLinkNotFound
	}
	return nil
}

func (r *documentShareLinkRepository) Resolve(ctx context.Context, hash, readerID string, now time.Time) (*types.Knowledge, error) {
	db := r.db.WithContext(ctx)
	expiresAfter := "link.expires_at > ?"
	if db.Dialector.Name() == "sqlite" {
		expiresAfter = "julianday(link.expires_at) > julianday(?)"
	}

	var row struct {
		types.Knowledge  `gorm:"embedded"`
		ShareRecipientID *string
	}
	err := db.Model(&types.Knowledge{}).Select("knowledges.*, recipient.id AS share_recipient_id").
		Joins(documentShareSourceJoins).
		Joins("JOIN document_share_links link ON "+documentShareLinkSource).
		Joins("LEFT JOIN users recipient ON recipient.id = link.recipient_user_id AND recipient.is_active AND recipient.deleted_at IS NULL").
		Where("link.token_hash = ? AND link.revoked_at IS NULL", hash).
		Where(expiresAfter, now).
		Where("link.recipient_user_id IS NULL OR recipient.id IS NOT NULL").
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, interfaces.ErrDocumentShareLinkNotFound
	}
	if err != nil {
		return nil, err
	}
	if row.ShareRecipientID != nil {
		if readerID == "" {
			return nil, interfaces.ErrDocumentShareLinkLoginRequired
		}
		if readerID != *row.ShareRecipientID {
			return nil, interfaces.ErrDocumentShareLinkNotFound
		}
	}
	return &row.Knowledge, nil
}
