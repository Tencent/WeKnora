package types

import evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"

// EvaluationPassageOrigin describes declared source provenance, not permission
// to read its source or proof that a generated answer cites it correctly.
type EvaluationPassageOrigin struct {
	Contract         string            `json:"contract"`
	DatasetReference string            `json:"dataset_reference"`
	DatasetVersion   string            `json:"dataset_version"`
	PassageID        string            `json:"passage_id"`
	Ordinal          int               `json:"ordinal"`
	Title            string            `json:"title"`
	Source           evaldata.Citation `json:"source"`
	FixtureScope     string            `json:"fixture_scope,omitempty"`
	OriginalSHA256   string            `json:"original_sha256"`
	StoredSHA256     string            `json:"stored_sha256"`
	TextTransform    string            `json:"text_transform"`
}

// EvaluationCorpusEntry binds an actual persisted chunk UUID to its origin.
type EvaluationCorpusEntry struct {
	ChunkID string                  `json:"chunk_id"`
	Origin  EvaluationPassageOrigin `json:"origin"`
}

// EvaluationCorpusManifest is retained in the existing indexing receipt. Its
// tenant, corpus and knowledge identities must match before resolving hits.
type EvaluationCorpusManifest struct {
	Contract         string                  `json:"contract"`
	RunID            string                  `json:"run_id"`
	TenantID         uint64                  `json:"tenant_id"`
	KnowledgeBaseID  string                  `json:"knowledge_base_id"`
	KnowledgeID      string                  `json:"knowledge_id"`
	DatasetReference string                  `json:"dataset_reference"`
	Entries          []EvaluationCorpusEntry `json:"entries"`
}

// EvaluationOriginResolution keeps unresolved rank slots observable as well as
// verified stored-chunk bindings. It does not grade answer citation correctness.
type EvaluationOriginResolution struct {
	Status         string `json:"status"`
	ChunkID        string `json:"chunk_id,omitempty"`
	EntryIndex     *int   `json:"manifest_entry,omitempty"`
	MetadataSHA256 string `json:"metadata_sha256,omitempty"`
}
