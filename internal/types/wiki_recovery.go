package types

import "time"

// WikiDocument separates source ingestion from its Wiki result.
type WikiDocument struct {
	WikiUpdatedAt *time.Time `json:"wiki_updated_at,omitempty"`
	ModelCalls    int64      `json:"model_calls"`
	ReportedCalls int64      `json:"reported_calls"`
	Tokens        int64      `json:"tokens"`
	PageRetries   int        `json:"page_retries"`
	PagesDone     int        `json:"pages_done"`
	PagesTotal    int        `json:"pages_total"`
	KnowledgeID   string     `json:"knowledge_id"`
	Title         string     `json:"title"`
	ParseStatus   string     `json:"parse_status"`
	WikiStatus    string     `json:"wiki_status"`
	LastError     string     `json:"last_error"`
	FailCount     int        `json:"fail_count"`
}

// WikiDocumentList is a paginated view of document-level Wiki results.
type WikiDocumentList struct {
	Documents   []*WikiDocument `json:"documents"`
	Total       int64           `json:"total"`
	FailedTotal int64           `json:"failed_total"`
}
