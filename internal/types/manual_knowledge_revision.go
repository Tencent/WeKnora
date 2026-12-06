package types

import "time"

// ManualKnowledgeRevision is an immutable full-source Markdown snapshot.
// Version follows manual metadata versions; status-only saves may leave gaps.
type ManualKnowledgeRevision struct {
	KnowledgeID string    `json:"knowledge_id" gorm:"primaryKey;type:varchar(36)"`
	Version     int       `json:"version" gorm:"primaryKey"`
	TenantID    uint64    `json:"-"`
	Title       string    `json:"title"`
	Content     string    `json:"content,omitempty" gorm:"type:text"`
	Status      string    `json:"status"`
	EditorID    string    `json:"editor_id" gorm:"type:varchar(64)"`
	CreatedAt   time.Time `json:"created_at"`
}

// ManualKnowledgeRevisionPage omits content from list items and pages newest first.
type ManualKnowledgeRevisionPage struct {
	Items      []ManualKnowledgeRevision `json:"items"`
	NextCursor int                       `json:"next_cursor,omitempty"`
}
