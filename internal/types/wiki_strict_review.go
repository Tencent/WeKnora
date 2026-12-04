package types

import "time"

// WikiStrictReviewReference contains identities only, never source or model text.
// ProtectedPage describes the canonical row at the refused write, which can
// differ from the generation input (including an absent-page input).
type WikiStrictReviewReference struct {
	TenantID               uint64 `json:"tenant_id"`
	KnowledgeBaseID        string `json:"knowledge_base_id"`
	ProtectedPageID        string `json:"protected_page_id"`
	ProtectedSlug          string `json:"protected_slug"`
	ProtectedVersion       int    `json:"protected_version"`
	ProtectedBodyETag      string `json:"protected_body_etag"`
	ProposedContentDigest  string `json:"proposed_content_digest"`
	RefusalClass           string `json:"refusal_class"`
	CheckpointKey          string `json:"checkpoint_key,omitempty"`
	ResultSHA256           string `json:"result_sha256,omitempty"`
	GenerationInputPageID  string `json:"generation_input_page_id,omitempty"`
	GenerationInputVersion int    `json:"generation_input_version"`
	GenerationInputETag    string `json:"generation_input_etag,omitempty"`
	SourceSetFingerprint   string `json:"source_set_fingerprint,omitempty"`
	RetentionStatus        string `json:"retention_status"`
}

// WikiStrictReviewMetadata binds an unresolved episode to immutable audit references.
type WikiStrictReviewMetadata struct {
	Version              int                         `json:"version"`
	GroupID              string                      `json:"group_id"`
	ReferenceCount       int                         `json:"reference_count"`
	References           []WikiStrictReviewReference `json:"references"`
	Overflow             bool                        `json:"overflow"`
	UnassociatedRefusals bool                        `json:"unassociated_refusals"`
}

// WikiStrictReviewView is exposed only by the management endpoint after fresh source
// checks; the general Wiki stats response deliberately omits these identifiers.
type WikiStrictReviewView struct {
	ReviewID     string                  `json:"review_id"`
	CheckedAt    time.Time               `json:"checked_at"`
	GroupID      string                  `json:"group_id,omitempty"`
	Status       string                  `json:"status"`
	Total        int                     `json:"total"`
	Unassociated bool                    `json:"unassociated"`
	Entries      []WikiStrictReviewEntry `json:"entries"`
	NextCursor   string                  `json:"next_cursor,omitempty"`
}

// WikiStrictReviewEntry redacts identities when current source checks fail.
type WikiStrictReviewEntry struct {
	Status    string                     `json:"status"`
	Reference *WikiStrictReviewReference `json:"reference,omitempty"`
}
