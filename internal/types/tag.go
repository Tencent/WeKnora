package types

import (
	"time"

	"github.com/Tencent/WeKnora/internal/database/dialect"
	"gorm.io/gorm"
)

// KnowledgeTag represents a tag (category) under a specific knowledge base.
// Tags are scoped by knowledge base (and tenant) and are used to categorize
// Knowledge (documents) and FAQ Chunks.
type KnowledgeTag struct {
	// Unique identifier of the tag (UUID)
	ID string `json:"id"                gorm:"type:varchar(36);primaryKey" extensions:"x-agent=tag_id"`
	// SeqID is an auto-increment integer ID for external API usage
	SeqID int64 `json:"seq_id"            gorm:"type:bigint;uniqueIndex;autoIncrement" extensions:"x-agent=tag_seq_id"`
	// Workspace ID
	TenantID uint64 `json:"tenant_id"`
	// Knowledge base ID that this tag belongs to
	KnowledgeBaseID string `json:"knowledge_base_id" gorm:"type:varchar(36);index"`
	// Tag name, unique within the same knowledge base
	Name string `json:"name"              gorm:"type:varchar(128);not null" extensions:"x-agent"`
	// Optional display color
	Color string `json:"color"             gorm:"type:varchar(32)"`
	// Sort order within the same knowledge base
	SortOrder int `json:"sort_order"        gorm:"default:0"`
	// Creation time
	CreatedAt time.Time `json:"created_at"`
	// Last updated time
	UpdatedAt time.Time `json:"updated_at"`
}

// KnowledgeTagSeqID retains the high-water mark even after tags are hard deleted.
type KnowledgeTagSeqID struct {
	ID        int   `gorm:"primaryKey"`
	LastSeqID int64 `gorm:"not null"`
}

// TableName overrides the default table name.
func (KnowledgeTagSeqID) TableName() string {
	return "knowledge_tag_seq_ids"
}

// BeforeCreate ensures SeqID is populated for databases that don't support
// autoIncrement on non-primary-key columns (e.g. SQLite).
// On PostgreSQL the DB sequence handles this, so we skip to avoid
// duplicate key races under concurrent inserts.
func (t *KnowledgeTag) BeforeCreate(tx *gorm.DB) error {
	if !dialect.IsSQLite(tx) {
		return nil
	}
	increment := 0
	if t.SeqID == 0 {
		increment = 1
	}
	db := tx.Session(&gorm.Session{NewDB: true})
	var next int64
	if err := db.Raw(`INSERT INTO knowledge_tag_seq_ids (id, last_seq_id)
		VALUES (1, MAX(COALESCE((SELECT MAX(seq_id) FROM knowledge_tags), 0), ?) + ?)
		ON CONFLICT(id) DO UPDATE SET last_seq_id = MAX(
			knowledge_tag_seq_ids.last_seq_id,
			COALESCE((SELECT MAX(seq_id) FROM knowledge_tags), 0), ?
		) + ? RETURNING last_seq_id`, t.SeqID, increment, t.SeqID, increment).Scan(&next).Error; err != nil {
		return err
	}
	if t.SeqID == 0 {
		t.SeqID = next
	}
	return nil
}

// KnowledgeTagWithStats represents tag information along with usage statistics.
type KnowledgeTagWithStats struct {
	KnowledgeTag
	KnowledgeCount int64 `json:"knowledge_count" extensions:"x-agent"`
	ChunkCount     int64 `json:"chunk_count"`
}

// TagReferenceCounts holds the reference counts for a tag.
type TagReferenceCounts struct {
	KnowledgeCount int64
	ChunkCount     int64
}

// KnowledgeTagRelation represents a many-to-many association between
// a document knowledge entry and a tag in the knowledge_tag_relations table.
type KnowledgeTagRelation struct {
	KnowledgeID string    `gorm:"type:varchar(36);primaryKey"`
	TagID       string    `gorm:"type:varchar(36);primaryKey"`
	CreatedAt   time.Time `gorm:"autoCreateTime"`
}

// TableName overrides the default table name.
func (KnowledgeTagRelation) TableName() string {
	return "knowledge_tag_relations"
}
