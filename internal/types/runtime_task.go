package types

import (
	"errors"
	"time"
)

var (
	// ErrInvalidRuntimeTaskCursor means the client supplied a cursor that was
	// malformed or belonged to another queue/state view.
	ErrInvalidRuntimeTaskCursor = errors.New("invalid runtime task cursor")
	// ErrExpiredRuntimeTaskCursor means every task anchor retained in the
	// cursor has left the selected live state. The caller should refresh from
	// the first page rather than falling back to offset pagination.
	ErrExpiredRuntimeTaskCursor = errors.New("expired runtime task cursor")
)

// RuntimeTaskState is the stable operator-facing task lifecycle. It mirrors
// the durable states exposed by asynq while keeping the HTTP API independent
// from the queue library's Go enum.
type RuntimeTaskState string

const (
	RuntimeTaskPending   RuntimeTaskState = "pending"
	RuntimeTaskActive    RuntimeTaskState = "active"
	RuntimeTaskScheduled RuntimeTaskState = "scheduled"
	RuntimeTaskRetry     RuntimeTaskState = "retry"
	RuntimeTaskArchived  RuntimeTaskState = "archived"
	RuntimeTaskCompleted RuntimeTaskState = "completed"
)

func (s RuntimeTaskState) Valid() bool {
	switch s {
	case RuntimeTaskPending, RuntimeTaskActive, RuntimeTaskScheduled,
		RuntimeTaskRetry, RuntimeTaskArchived, RuntimeTaskCompleted:
		return true
	default:
		return false
	}
}

// RuntimeTaskAction is returned by the backend for every task. The frontend
// renders only these actions instead of inferring safety from the state.
type RuntimeTaskAction string

const (
	RuntimeTaskActionCancel RuntimeTaskAction = "cancel"
	RuntimeTaskActionRunNow RuntimeTaskAction = "run_now"
	RuntimeTaskActionDelete RuntimeTaskAction = "delete"
)

// RuntimeTaskInfo is the safe SystemAdmin projection of one queue task.
// Raw payloads and results are deliberately excluded because they may contain
// document content, signed object URLs, or connector credentials.
type RuntimeTaskInfo struct {
	// ParseAttempt is used only when re-reading a selected task for cancellation.
	ParseAttempt   int  `json:"-"`
	SummaryRefresh bool `json:"-"`
	// ErrorCategory is a heuristic summary; raw upstream errors are not sent to the assistant.
	ErrorCategory   string              `json:"error_category,omitempty" extensions:"x-agent"`
	ID              string              `json:"id" extensions:"x-agent"`
	Queue           string              `json:"queue" extensions:"x-agent"`
	Type            string              `json:"type" extensions:"x-agent"`
	State           RuntimeTaskState    `json:"state" extensions:"x-agent"`
	AllowedActions  []RuntimeTaskAction `json:"allowed_actions"`
	LastError       string              `json:"last_error,omitempty"`
	LastFailedAt    *time.Time          `json:"last_failed_at,omitempty" extensions:"x-agent"`
	NextProcessAt   *time.Time          `json:"next_process_at,omitempty" extensions:"x-agent"`
	StartedAt       *time.Time          `json:"started_at,omitempty" extensions:"x-agent"`
	CompletedAt     *time.Time          `json:"completed_at,omitempty" extensions:"x-agent"`
	Deadline        *time.Time          `json:"deadline,omitempty" extensions:"x-agent"`
	EnqueuedAt      *time.Time          `json:"enqueued_at,omitempty" extensions:"x-agent"`
	Retried         int                 `json:"retried" extensions:"x-agent"`
	MaxRetry        int                 `json:"max_retry" extensions:"x-agent"`
	IsOrphaned      bool                `json:"is_orphaned,omitempty" extensions:"x-agent"`
	Worker          string              `json:"worker,omitempty"`
	TenantID        uint64              `json:"tenant_id,omitempty" extensions:"x-agent"`
	KnowledgeBaseID string              `json:"knowledge_base_id,omitempty" extensions:"x-agent"`
	KnowledgeID     string              `json:"knowledge_id,omitempty" extensions:"x-agent"`
	TaskID          string              `json:"task_id,omitempty" extensions:"x-agent"`
	SourceID        string              `json:"source_id,omitempty"`
	TargetID        string              `json:"target_id,omitempty"`
	SourceKBID      string              `json:"source_kb_id,omitempty"`
	TargetKBID      string              `json:"target_kb_id,omitempty"`
	DataSourceID    string              `json:"data_source_id,omitempty" extensions:"x-agent"`
	SyncLogID       string              `json:"sync_log_id,omitempty" extensions:"x-agent"`
	KnowledgeCount  int                 `json:"knowledge_count,omitempty"`
}

// RuntimeTaskPage is one stable slice of the operator task list. NextCursor
// is opaque to HTTP clients and remains tied to the selected queue/state.
type RuntimeTaskPage struct {
	Tasks      []RuntimeTaskInfo
	NextCursor string
	HasMore    bool
}

func (t RuntimeTaskInfo) Allows(action RuntimeTaskAction) bool {
	for _, allowed := range t.AllowedActions {
		if allowed == action {
			return true
		}
	}
	return false
}
