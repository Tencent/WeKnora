package types

import (
	"errors"
	"time"
)

// ErrOrdinaryCandidatePending prevents replacing a version still owned by durable processing.
var ErrOrdinaryCandidatePending = errors.New("previous source version is still settling")

// GitLabItemRetryScope isolates automatic file compensation from Wiki and manual recovery work.
const GitLabItemRetryScope = "gitlab_item_retry"

// GitLabItemFailure owns an unaccepted file independently of the project cursor.
// It contains only source identity and receipts, never a document body or credentials.
type GitLabItemFailure struct {
	TenantID            uint64    `json:"tenant_id"`
	KnowledgeBaseID     string    `json:"knowledge_base_id"`
	DataSourceID        string    `json:"datasource_id"`
	ExternalID          string    `json:"external_id"`
	ProjectID           string    `json:"project_id"`
	Ref                 string    `json:"ref"`
	CommitSHA           string    `json:"commit_sha"`
	Path                string    `json:"file_path"`
	ContentSHA256       string    `json:"content_sha256"`
	ConfigurationHash   string    `json:"configuration_hash"`
	ErrorCode           string    `json:"error_code"`
	RetryCount          int       `json:"retry_count"`
	NextRetryAt         time.Time `json:"next_retry_at"`
	SyncLogID           string    `json:"sync_log_id"`
	ExecutionGeneration int64     `json:"execution_generation"`
}
