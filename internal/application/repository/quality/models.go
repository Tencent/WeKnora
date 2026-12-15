package quality

import (
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// Row identifies a versioned record within one tenant.
type Row struct {
	TenantID  uint64    `json:"-" gorm:"column:tenant_id;primaryKey;autoIncrement:false"`
	ID        string    `json:"id" gorm:"column:id;primaryKey;autoIncrement:false"`
	Version   int       `json:"version" gorm:"column:version"`
	CreatedAt time.Time `json:"created_at" gorm:"column:created_at"`
	UpdatedAt time.Time `json:"updated_at" gorm:"column:updated_at"`
}

// Trace stores a bounded summary for one execution of an assistant turn.
type Trace struct {
	Row
	SessionID     string     `json:"session_id" gorm:"column:session_id"`
	MessageID     string     `json:"message_id" gorm:"column:message_id"`
	ActorKey      string     `json:"-" gorm:"column:actor_key"`
	Source        string     `json:"source" gorm:"column:source"`
	ParentTraceID string     `json:"parent_trace_id" gorm:"column:parent_trace_id"`
	KBID          string     `json:"kb_id" gorm:"column:kb_id"`
	Status        string     `json:"status" gorm:"column:status"`
	Coverage      string     `json:"coverage" gorm:"column:coverage"`
	Summary       types.JSON `json:"summary" gorm:"column:summary"`
	ExpiresAt     time.Time  `json:"expires_at" gorm:"column:expires_at"`
}

// TableName maps Trace to the retrieval_traces table.
func (Trace) TableName() string { return "retrieval_traces" }

// TraceDetail holds a short-lived, text-free decision graph for one invocation.
type TraceDetail struct {
	Row
	TraceID       string    `json:"trace_id" gorm:"column:trace_id"`
	InvocationID  int       `json:"invocation_id" gorm:"column:invocation_id"`
	SchemaVersion int       `json:"schema_version" gorm:"column:schema_version"`
	Payload       []byte    `json:"payload" gorm:"column:payload"`
	ExpiresAt     time.Time `json:"expires_at" gorm:"column:expires_at"`
}

// TableName maps TraceDetail to the retrieval_trace_details table.
func (TraceDetail) TableName() string { return "retrieval_trace_details" }

// Feedback records one actor's current vote or withdrawal tombstone.
type Feedback struct {
	Row
	SessionID  string     `json:"session_id" gorm:"column:session_id"`
	MessageID  string     `json:"message_id" gorm:"column:message_id"`
	ActorKey   string     `json:"-" gorm:"column:actor_key"`
	ChannelID  string     `json:"channel_id" gorm:"column:channel_id"`
	Vote       string     `json:"vote" gorm:"column:vote"`
	Reasons    types.JSON `json:"reasons" gorm:"column:reasons"`
	ShareState string     `json:"share_state" gorm:"column:share_state"`
	ExpiresAt  time.Time  `json:"expires_at" gorm:"column:expires_at"`
}

// TableName maps Feedback to the answer_feedback table.
func (Feedback) TableName() string { return "answer_feedback" }

// Case tracks triage and verification for one knowledge base.
type Case struct {
	Row
	Question   string     `json:"question,omitempty" gorm:"-"`
	KBID       string     `json:"kb_id" gorm:"column:kb_id"`
	Status     string     `json:"status" gorm:"column:status"`
	Severity   string     `json:"severity" gorm:"column:severity"`
	Symptom    string     `json:"symptom" gorm:"column:symptom"`
	Diagnosis  string     `json:"diagnosis" gorm:"column:diagnosis"`
	Expected   types.JSON `json:"expected" gorm:"column:expected"`
	AssigneeID string     `json:"assignee_id" gorm:"column:assignee_id"`
	OpenKey    *string    `json:"-" gorm:"column:open_key"`
}

// TableName maps Case to the quality_cases table.
func (Case) TableName() string { return "quality_cases" }

// Source ties the consented projection to the exact version of the vote.
type Source struct {
	Row
	CaseID           string     `json:"case_id" gorm:"column:case_id"`
	FeedbackID       string     `json:"feedback_id" gorm:"column:feedback_id"`
	FeedbackVersion  int        `json:"feedback_version" gorm:"column:feedback_version"`
	TraceIDs         types.JSON `json:"trace_ids" gorm:"column:trace_ids"`
	Submission       types.JSON `json:"submission" gorm:"column:submission"`
	ProjectionState  string     `json:"projection_state" gorm:"column:projection_state"`
	SharedProjection types.JSON `json:"shared_projection" gorm:"column:shared_projection"`
	ExpiresAt        time.Time  `json:"expires_at" gorm:"column:expires_at"`
	RevokedAt        *time.Time `json:"revoked_at" gorm:"column:revoked_at"`
}

// TableName maps Source to the quality_case_sources table.
func (Source) TableName() string { return "quality_case_sources" }

// Event records an auditable case or repair transition.
type Event struct {
	Row
	CaseID     string `json:"case_id" gorm:"column:case_id"`
	Seq        int    `json:"seq" gorm:"column:seq"`
	ActorKey   string `json:"-" gorm:"column:actor_key"`
	Action     string `json:"action" gorm:"column:action"`
	FromState  string `json:"from_state" gorm:"column:from_state"`
	ToState    string `json:"to_state" gorm:"column:to_state"`
	RefID      string `json:"ref_id" gorm:"column:ref_id"`
	ReasonCode string `json:"reason_code" gorm:"column:reason_code"`
}

// TableName maps Event to the quality_case_events table.
func (Event) TableName() string { return "quality_case_events" }

// Operation binds an idempotency key to a request fingerprint and receipt.
type Operation struct {
	Row
	ActorKey      string    `json:"-" gorm:"column:actor_key"`
	Operation     string    `json:"operation" gorm:"column:operation"`
	TargetKey     string    `json:"target_key" gorm:"column:target_key"`
	Token         string    `json:"-" gorm:"column:token"`
	PayloadHash   string    `json:"-" gorm:"column:payload_hash"`
	ResourceID    string    `json:"resource_id" gorm:"column:resource_id"`
	ResultVersion int       `json:"result_version" gorm:"column:result_version"`
	ExpiresAt     time.Time `json:"expires_at" gorm:"column:expires_at"`
}

// TableName maps Operation to the quality_operations table.
func (Operation) TableName() string { return "quality_operations" }

// Test holds the mutable head of a regression question.
type Test struct {
	Row
	Question   string `json:"question,omitempty" gorm:"-"`
	Severity   string `json:"severity,omitempty" gorm:"-"`
	Cohort     string `json:"cohort,omitempty" gorm:"-"`
	KBID       string `json:"kb_id" gorm:"column:kb_id"`
	CaseID     string `json:"case_id" gorm:"column:case_id"`
	State      string `json:"state" gorm:"column:state"`
	CurrentRev int    `json:"current_rev" gorm:"column:current_rev"`
}

// TableName maps Test to the quality_tests table.
func (Test) TableName() string { return "quality_tests" }

// TestVersion freezes the scope, assertions and evidence of a regression question.
type TestVersion struct {
	Row
	TestID     string     `json:"test_id" gorm:"column:test_id"`
	Rev        int        `json:"rev" gorm:"column:rev"`
	Spec       types.JSON `json:"spec" gorm:"column:spec"`
	Hash       string     `json:"hash" gorm:"column:hash"`
	SourceID   string     `json:"source_id" gorm:"column:source_id"`
	ApprovedBy string     `json:"approved_by" gorm:"column:approved_by"`
	RevokedAt  *time.Time `json:"revoked_at" gorm:"column:revoked_at"`
}

// TableName maps TestVersion to the quality_test_versions table.
func (TestVersion) TableName() string { return "quality_test_versions" }

// Suite tracks the latest revision of a named test set.
type Suite struct {
	Row
	KBID       string `json:"kb_id" gorm:"column:kb_id"`
	Name       string `json:"name" gorm:"column:name"`
	CurrentRev int    `json:"current_rev" gorm:"column:current_rev"`
}

// TableName maps Suite to the quality_suites table.
func (Suite) TableName() string { return "quality_suites" }

// SuiteVersion pins each member to a specific question revision.
type SuiteVersion struct {
	Row
	SuiteID string     `json:"suite_id" gorm:"column:suite_id"`
	Rev     int        `json:"rev" gorm:"column:rev"`
	Members types.JSON `json:"members" gorm:"column:members"`
	Hash    string     `json:"hash" gorm:"column:hash"`
}

// TableName maps SuiteVersion to the quality_suite_versions table.
func (SuiteVersion) TableName() string { return "quality_suite_versions" }

// Run persists a frozen evaluation plan, its deadline and its verdict.
type Run struct {
	Row
	KBID          string     `json:"kb_id" gorm:"column:kb_id"`
	OwnerID       string     `json:"owner_id" gorm:"column:owner_id"`
	ParentRunID   string     `json:"parent_run_id" gorm:"column:parent_run_id"`
	SuiteID       string     `json:"suite_id" gorm:"column:suite_id"`
	SuiteRev      int        `json:"suite_rev" gorm:"column:suite_rev"`
	Mode          string     `json:"mode" gorm:"column:mode"`
	Profile       string     `json:"profile" gorm:"column:profile"`
	Purpose       string     `json:"purpose" gorm:"column:purpose"`
	RepairID      string     `json:"repair_id" gorm:"column:repair_id"`
	Manifest      types.JSON `json:"manifest" gorm:"column:manifest"`
	Baseline      types.JSON `json:"baseline" gorm:"column:baseline"`
	Candidate     types.JSON `json:"candidate" gorm:"column:candidate"`
	MetricVersion string     `json:"metric_version" gorm:"column:metric_version"`
	Metrics       types.JSON `json:"metrics" gorm:"column:metrics"`
	RepeatCount   int        `json:"repeat_count" gorm:"column:repeat_count"`
	Status        string     `json:"status" gorm:"column:status"`
	Verdict       string     `json:"verdict" gorm:"column:verdict"`
	Report        types.JSON `json:"report" gorm:"column:report"`
	ExpiresAt     time.Time  `json:"expires_at" gorm:"column:expires_at"`
	Deadline      time.Time  `json:"deadline" gorm:"column:deadline"`
}

// TableName maps Run to the quality_runs table.
func (Run) TableName() string { return "quality_runs" }

// Item represents one execution of one question, arm and repetition.
type Item struct {
	Row
	Question    string     `json:"question,omitempty" gorm:"-"`
	ReviewRound int        `json:"review_round,omitempty" gorm:"-"`
	RunID       string     `json:"run_id" gorm:"column:run_id"`
	TestID      string     `json:"test_id" gorm:"column:test_id"`
	TestRev     int        `json:"test_rev" gorm:"column:test_rev"`
	Arm         string     `json:"arm" gorm:"column:arm"`
	RepeatNo    int        `json:"repeat_no" gorm:"column:repeat_no"`
	Status      string     `json:"status" gorm:"column:status"`
	Attempt     int        `json:"attempt" gorm:"column:attempt"`
	LeaseToken  string     `json:"-" gorm:"column:lease_token"`
	LeaseUntil  *time.Time `json:"lease_until" gorm:"column:lease_until"`
	Result      types.JSON `json:"result" gorm:"column:result"`
	ErrorCode   string     `json:"error_code" gorm:"column:error_code"`
}

// TableName maps Item to the quality_run_items table.
func (Item) TableName() string { return "quality_run_items" }

// Slot serializes runs for a tenant across workers.
type Slot struct {
	Row
	SlotType   string    `json:"slot_type" gorm:"column:slot_type"`
	SlotNo     int       `json:"slot_no" gorm:"column:slot_no"`
	RunID      string    `json:"run_id" gorm:"column:run_id"`
	ItemID     string    `json:"item_id" gorm:"column:item_id"`
	LeaseToken string    `json:"-" gorm:"column:lease_token"`
	LeaseUntil time.Time `json:"lease_until" gorm:"column:lease_until"`
}

// TableName maps Slot to the quality_run_slots table.
func (Slot) TableName() string { return "quality_run_slots" }

// Review records a single reviewer's findings in one round.
type Review struct {
	Row
	ItemID        string     `json:"item_id" gorm:"column:item_id"`
	ReviewerID    string     `json:"reviewer_id" gorm:"column:reviewer_id"`
	Round         int        `json:"round" gorm:"column:round"`
	Decision      string     `json:"decision" gorm:"column:decision"`
	RubricVersion string     `json:"rubric_version" gorm:"column:rubric_version"`
	Findings      types.JSON `json:"findings" gorm:"column:findings"`
	ExpiresAt     time.Time  `json:"expires_at" gorm:"column:expires_at"`
}

// TableName maps Review to the quality_item_reviews table.
func (Review) TableName() string { return "quality_item_reviews" }

// Repair binds a case to the old and applied target revisions.
type Repair struct {
	Row
	CaseID            string     `json:"case_id" gorm:"column:case_id"`
	Kind              string     `json:"kind" gorm:"column:kind"`
	TargetRef         string     `json:"target_ref" gorm:"column:target_ref"`
	BaseRev           string     `json:"base_rev" gorm:"column:base_rev"`
	Draft             types.JSON `json:"draft" gorm:"column:draft"`
	RequiredTests     types.JSON `json:"required_tests" gorm:"column:required_tests"`
	State             string     `json:"state" gorm:"column:state"`
	AppliedRev        string     `json:"applied_rev" gorm:"column:applied_rev"`
	VerificationRunID string     `json:"verification_run_id" gorm:"column:verification_run_id"`
	ReviewerID        string     `json:"reviewer_id" gorm:"column:reviewer_id"`
}

// TableName maps Repair to the quality_repairs table.
func (Repair) TableName() string { return "quality_repairs" }

// Resource registers the owner and expiry of a temporary index experiment.
type Resource struct {
	Row
	RunID          string    `json:"run_id" gorm:"column:run_id"`
	Arm            string    `json:"arm" gorm:"column:arm"`
	Backend        string    `json:"backend" gorm:"column:backend"`
	Namespace      string    `json:"namespace" gorm:"column:namespace"`
	ResourceRef    string    `json:"resource_ref" gorm:"column:resource_ref"`
	OwnershipToken string    `json:"-" gorm:"column:ownership_token"`
	State          string    `json:"state" gorm:"column:state"`
	ExpiresAt      time.Time `json:"expires_at" gorm:"column:expires_at"`
}

// TableName maps Resource to the quality_experiment_resources table.
func (Resource) TableName() string { return "quality_experiment_resources" }

// ChannelReceipt ties an IM event to its original questioner and assistant answer.
type ChannelReceipt struct {
	Row
	ChannelID  string    `json:"channel_id" gorm:"column:channel_id"`
	ActorKey   string    `json:"-" gorm:"column:actor_key"`
	SessionID  string    `json:"session_id" gorm:"column:session_id"`
	MessageID  string    `json:"message_id" gorm:"column:message_id"`
	EventKey   string    `json:"event_key" gorm:"column:event_key"`
	ExternalID string    `json:"external_id" gorm:"column:external_id"`
	ExpiresAt  time.Time `json:"expires_at" gorm:"column:expires_at"`
}

// TableName maps ChannelReceipt to the quality_channel_receipts table.
func (ChannelReceipt) TableName() string { return "quality_channel_receipts" }

// Setting stores tenant-specific online capture preferences.
type Setting struct {
	Row
	Mode string `json:"mode" gorm:"column:mode"`
}

// TableName maps Setting to the quality_settings table.
func (Setting) TableName() string { return "quality_settings" }
