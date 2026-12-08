package types

import "time"

// DocumentShareLink identifies one stored document and the user who can
// authorize its publication. Only the digest of the capability is persisted.
type DocumentShareLink struct {
	ID              string     `json:"id" gorm:"primaryKey"`
	KnowledgeID     string     `json:"knowledge_id"`
	KnowledgeBaseID string     `json:"knowledge_base_id"`
	TenantID        uint64     `json:"-"`
	IssuerUserID    string     `json:"-"`
	RecipientUserID *string    `json:"-"`
	RecipientEmail  string     `json:"recipient_email,omitempty"`
	TokenHash       string     `json:"-"`
	CreatedAt       time.Time  `json:"created_at"`
	ExpiresAt       time.Time  `json:"expires_at"`
	RevokedAt       *time.Time `json:"revoked_at"`
}

type DocumentShareLinkIssueResult struct {
	DocumentShareLink
	Token string `json:"token"`
}

// SharedDocument is the external read projection; storage paths and workspace
// metadata are deliberately excluded.
type SharedDocument struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	FileName    string    `json:"file_name"`
	FileType    string    `json:"file_type"`
	ParseStatus string    `json:"parse_status"`
	HasOriginal bool      `json:"has_original"`
	Content     *string   `json:"content,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type SharedDocumentChunk struct {
	ID             string         `json:"id"`
	KnowledgeID    string         `json:"knowledge_id"`
	Content        string         `json:"content"`
	ChunkType      ChunkType      `json:"chunk_type"`
	ChunkIndex     int            `json:"chunk_index"`
	SourceLocators SourceLocators `json:"source_locators,omitempty"`
}

type DocumentShareLinkReadResult struct {
	KnowledgeID     string         `json:"knowledge_id"`
	KnowledgeBaseID string         `json:"knowledge_base_id"`
	Document        SharedDocument `json:"document"`
}
