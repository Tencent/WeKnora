package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

// MemoryScope is the resolved (workspace, principal) pair a memory operation
// runs under. Personal APIs derive it from the request context; administrator
// APIs resolve a subject UUID inside the authenticated caller's tenant after
// enforcing the administrator role. Request data never selects the tenant.
type MemoryScope struct {
	TenantID  uint64
	SubjectID string
	// Generation fences results computed before a clear. nil is an unguarded
	// operation; a pointer to "" captures the initial, pre-clear generation.
	Generation *string
}

// WithGeneration captures a generation once, preserving a caller's older fence.
func (s MemoryScope) WithGeneration(generation string) MemoryScope {
	if s.Generation == nil {
		s.Generation = &generation
	}
	return s
}

func (s MemoryScope) Valid() bool {
	return s.TenantID > 0 && s.SubjectID != ""
}

// MemoryVectorQuery is one semantic lookup over a subject's stored vectors.
type MemoryVectorQuery struct {
	// ModelID pins the vector space. Vectors from another model are skipped
	// rather than scored, because the distance between them is meaningless.
	ModelID string
	// Vector is the embedded query.
	Vector []float32
	// Kinds restricts which memories may come back. Empty means every kind.
	Kinds []string
	// MinScore is the cosine floor below which a match is not a match.
	MinScore float64
	// Limit is how many hits to return, best first.
	Limit int
}

// MemoryVectorHit is one semantic match and how close it was.
type MemoryVectorHit struct {
	Item  *types.MemoryItem
	Score float64
}

// MemoryRepository is the storage contract for long-term memory. Every method
// takes an explicit scope rather than reading it from ctx, so a background
// worker cannot accidentally operate on whatever the ambient context happens
// to hold.
type MemoryRepository interface {
	// ListSubjects 分页返回租户内主体标识及不含记忆内容的统计信息。
	ListSubjects(ctx context.Context, tenantID uint64, limit, offset int) ([]*types.MemorySubjectSummary, int64, error)
	// GetSubjectByID 按租户和主体 UUID 查询，缺失或属于其他租户时返回 nil。
	GetSubjectByID(ctx context.Context, tenantID uint64, id string) (*types.MemorySubject, error)
	// ClearSubjectMemory 原子清除主体记忆和派生状态，并保留开关与历史提取游标。
	ClearSubjectMemory(ctx context.Context, scope MemoryScope) (int64, error)
	// RejectPendingItem 在主体事务内校验待确认状态、记录拒绝并删除记忆。
	RejectPendingItem(ctx context.Context, scope MemoryScope, id string) error
	// SaveItemWithPendingLimit 原子保存记忆及替换关系，并归档超限的最旧待确认记忆。
	SaveItemWithPendingLimit(
		ctx context.Context, scope MemoryScope, item *types.MemoryItem, replacesID string, pendingLimit int,
	) error
	// GetSubject returns the memory space, or (nil, nil) when it does not exist.
	GetSubject(ctx context.Context, scope MemoryScope) (*types.MemorySubject, error)
	// EnsureSubject returns the memory space, creating it on first use.
	EnsureSubject(ctx context.Context, scope MemoryScope) (*types.MemorySubject, error)
	// UpdateSubjectEnabled flips the per-user opt out.
	UpdateSubjectEnabled(ctx context.Context, scope MemoryScope, enabled bool) error
	// UpdateSubjectBlock stores the rendered resident block and item count.
	UpdateSubjectBlock(ctx context.Context, scope MemoryScope, block string, itemCount int) error
	// EnqueuePendingSession records that a session has turns past the cursor
	// and claims the in-flight slot when no run is already scheduled. It
	// returns the subject as it was before the update plus whether this call
	// is the one responsible for enqueuing the task, so a burst of turns
	// produces exactly one task and never a dropped turn.
	EnqueuePendingSession(
		ctx context.Context, scope MemoryScope, sessionID string, inFlightTimeout time.Duration,
	) (*types.MemorySubject, bool, error)
	// ClaimPendingSessions leases a snapshot without removing durable work.
	// A nil batch means no work remains; RetryAt defers a busy lease.
	ClaimPendingSessions(ctx context.Context, scope MemoryScope, fallbackSession, leaseID string, ttl time.Duration) (*types.MemoryExtractionBatch, error)
	// CheckpointExtraction acknowledges a processed segment (or a recorded
	// skip). A concurrent enqueue changes Revision and keeps the session pending.
	CheckpointExtraction(ctx context.Context, scope MemoryScope, leaseID string, session types.MemoryExtractionSession, cursor types.MemoryMessageCursor, drained bool) error
	HasPendingExtraction(ctx context.Context, scope MemoryScope) (bool, error)
	// RecordExtractionFailure returns true after the bounded invalid-output
	// retry budget. It preserves a failure range without storing transcript text.
	RecordExtractionFailure(
		ctx context.Context, scope MemoryScope, leaseID string, session MemoryExtractionFailure,
	) (bool, error)
	FinishExtraction(ctx context.Context, scope MemoryScope, leaseID string) error
	// Empty leaseID only releases a queued task, never a running worker.
	ReleaseExtractionSlot(ctx context.Context, scope MemoryScope, leaseID string) error
	// SaveItem atomically inserts and resolves active/pending replacements.
	SaveItem(ctx context.Context, scope MemoryScope, item *types.MemoryItem, replacesID string) error
	// ConfirmPendingItem atomically activates a proposal and retires its target.
	ConfirmPendingItem(ctx context.Context, scope MemoryScope, id string) error

	// CreateItem inserts one memory item.
	CreateItem(ctx context.Context, item *types.MemoryItem) error
	// GetItem returns one item inside the scope, or (nil, nil) when absent.
	GetItem(ctx context.Context, scope MemoryScope, id string) (*types.MemoryItem, error)
	// ListActiveByKinds returns active items of the given kinds, newest first.
	ListActiveByKinds(ctx context.Context, scope MemoryScope, kinds []string, limit int) ([]*types.MemoryItem, error)
	// ListActiveResident returns the items that belong in the always-injected
	// block: stable traits, plus anything the user explicitly asked to keep.
	ListActiveResident(ctx context.Context, scope MemoryScope, limit int) ([]*types.MemoryItem, error)
	// ListItems returns items for the memory manager, filtered by status.
	ListItems(ctx context.Context, scope MemoryScope, status string, limit, offset int) ([]*types.MemoryItem, int64, error)
	// FindActiveByKey returns the active item occupying a topic key, if any.
	FindActiveByKey(ctx context.Context, scope MemoryScope, normalizedKey string) (*types.MemoryItem, error)
	// UpdateItemContent rewrites an item and records the provenance of the new
	// wording. User edits pass MemoryOriginManual; automatic maintenance passes
	// the item's current origin so it is not misreported as user-authored.
	UpdateItemContent(
		ctx context.Context, scope MemoryScope, id, content, normalizedKey string, importance int, origin string,
	) error
	// SupersedeItem marks an outdated item as replaced by another one.
	SupersedeItem(ctx context.Context, scope MemoryScope, id, supersededBy string) error
	// SupersedeItemIfUnchanged supersedes only while the item is still active
	// with exactly the expected content, reporting whether it did. A manual
	// edit that lands after the caller's snapshot makes it a no-op instead
	// of superseding the correction.
	SupersedeItemIfUnchanged(
		ctx context.Context, scope MemoryScope, id, supersededBy, expectedContent string,
	) (bool, error)
	// DeleteItem physically removes one item. Forgetting means forgetting.
	DeleteItem(ctx context.Context, scope MemoryScope, id string) error
	// DeleteAll removes every item in the scope and returns how many were removed.
	DeleteAll(ctx context.Context, scope MemoryScope) (int64, error)
	// TouchUsed records that items were injected into a turn.
	TouchUsed(ctx context.Context, scope MemoryScope, ids []string) error
	// AddTombstone records that a statement was deliberately forgotten. Only
	// the topic, a fingerprint and the originating message are stored, never
	// the statement itself.
	AddTombstone(ctx context.Context, scope MemoryScope, topic, fingerprint, sourceMessageID string) error
	// HasTombstoneForMessage reports whether a memory derived from this message
	// was rejected within the given window. The window matters: this rule
	// exists to stop the re-derivation that happens one debounce later, not to
	// ban a message for good.
	HasTombstoneForMessage(
		ctx context.Context, scope MemoryScope, sourceMessageID string, within time.Duration,
	) (bool, error)
	// ListTombstones returns the most recent rejections for this subject.
	ListTombstones(ctx context.Context, scope MemoryScope, limit int) ([]*types.MemoryTombstone, error)
	// HasTombstone reports whether this exact statement was already forgotten.
	HasTombstone(ctx context.Context, scope MemoryScope, fingerprint string) (bool, error)
	// ExpireOverdue archives items whose expires_at has passed and returns how
	// many were archived.
	ExpireOverdue(ctx context.Context, scope MemoryScope) (int64, error)
	// MarkConsolidated records that this subject's whole store was just
	// reviewed, so the next review waits out the interval.
	MarkConsolidated(ctx context.Context, scope MemoryScope) error
	// MarkForcedConsolidated records that this subject asked for a review
	// themselves. Kept apart from MarkConsolidated so the daily pass and the
	// button rate limit each other independently.
	MarkForcedConsolidated(ctx context.Context, scope MemoryScope) error
	// UpsertItemEmbedding stores or replaces the vector for one memory.
	UpsertItemEmbedding(ctx context.Context, scope MemoryScope, embedding *types.MemoryItemEmbedding) error
	// DeleteItemEmbedding drops one memory's vector. What a memory embeds to
	// can change after it is written — an interest embeds the other wordings
	// of its subject — and dropping the vector is how the existing backfill is
	// asked to rebuild it.
	DeleteItemEmbedding(ctx context.Context, scope MemoryScope, itemID string) error
	// ItemEmbeddings loads the vectors for the given items, keyed by item id.
	// Only vectors produced by modelID are returned: vectors from a different
	// model are not comparable, so mixing them would score nonsense.
	ItemEmbeddings(ctx context.Context, scope MemoryScope, itemIDs []string, modelID string) (map[string][]float32, error)
	// SearchItemsByVector returns this subject's semantically closest items,
	// ranked by the database over every vector it holds.
	//
	// It replaces "list some items, then score the ones that happened to be
	// listed". That order was the bug: candidates were chosen by importance,
	// which says nothing about whether an item answers the question, so a
	// well-matching memory outside the listed window could not be found at all.
	SearchItemsByVector(ctx context.Context, scope MemoryScope, query MemoryVectorQuery) ([]MemoryVectorHit, error)
	// SyncVectorColumn copies stored vectors into the database's own vector
	// type for rows written before there was one. Returns how many it moved,
	// and 0 on a deployment that scores in process. No model calls: the vector
	// already exists, only its representation is behind.
	SyncVectorColumn(ctx context.Context, scope MemoryScope, limit int) (int, error)
	// ItemsMissingEmbeddings returns active items that have no vector yet, so a
	// background pass can fill them in.
	ItemsMissingEmbeddings(ctx context.Context, scope MemoryScope, modelID string, limit int) ([]*types.MemoryItem, error)
	// ListLive returns items of one kind that the user can see: in use plus
	// proposed and awaiting a decision.
	ListLive(ctx context.Context, scope MemoryScope, kind string, limit int) ([]*types.MemoryItem, error)

	// BumpTopic records one more sighting of a topic and returns the running
	// total, so a caller can decide whether it has recurred enough to promote.
	BumpTopic(
		ctx context.Context, scope MemoryScope, topic, normalizedKey, alias string,
	) (*types.MemoryTopicStat, error)
	// RenameTopic gives a subject a better canonical label, keeping the old one
	// as an alias. Reports false when another row already holds the new key.
	RenameTopic(ctx context.Context, scope MemoryScope, oldKey, newKey, newLabel string) (bool, error)
	// MarkTopicPromoted stops a topic from being promoted again.
	MarkTopicPromoted(ctx context.Context, scope MemoryScope, normalizedKey string) error
	// TopTopics returns the most-asked topics, newest activity first.
	TopTopics(ctx context.Context, scope MemoryScope, limit int) ([]*types.MemoryTopicStat, error)
	// TopicByKey returns one subject's statistics, or nil when it is not
	// tracked. It exists so an interest can be embedded together with the
	// other wordings this person has used for the same subject.
	TopicByKey(ctx context.Context, scope MemoryScope, normalizedKey string) (*types.MemoryTopicStat, error)
	// TopicByID returns one topic row inside the scope, or (nil, nil) when it
	// is absent. Used by the memory manager so a user can promote or dismiss
	// a subject that has not yet become a memory.
	TopicByID(ctx context.Context, scope MemoryScope, id string) (*types.MemoryTopicStat, error)
	// ListUnpromotedTopics returns subjects that have been counted but have
	// not yet become an interest, closest to the threshold first.
	ListUnpromotedTopics(ctx context.Context, scope MemoryScope, limit, offset int) ([]*types.MemoryTopicStat, int64, error)
	// DeleteTopic removes one topic row. Counting starts over if the subject
	// is asked about again, unless a tombstone blocks promotion.
	DeleteTopic(ctx context.Context, scope MemoryScope, id string) error
	// DeleteAllTopics drops every topic counter in the scope. Clearing memory
	// has to include these, or a subject sitting at N-1 would promote on the
	// next question after the user asked to forget everything.
	DeleteAllTopics(ctx context.Context, scope MemoryScope) error

	// BumpDocAffinity records that an answer for this person drew on a document.
	BumpDocAffinity(ctx context.Context, scope MemoryScope, docs []types.MemoryDocAffinity) error
	// DocAffinity returns this person's affinity for the given documents.
	DocAffinity(ctx context.Context, scope MemoryScope, knowledgeIDs []string) (map[string]int, error)
	// TopDocAffinity returns the documents this person relies on most.
	TopDocAffinity(ctx context.Context, scope MemoryScope, limit int) ([]*types.MemoryDocAffinity, error)
	// DocAffinityByID returns one affinity row inside the scope, or (nil, nil)
	// when it is absent.
	DocAffinityByID(ctx context.Context, scope MemoryScope, id string) (*types.MemoryDocAffinity, error)
	// ListFamiliarDocs returns documents cited often enough to count as a
	// habit, most-used first.
	ListFamiliarDocs(ctx context.Context, scope MemoryScope, minHits, limit, offset int) ([]*types.MemoryDocAffinity, int64, error)
	// DeleteDocAffinity removes one document counter.
	DeleteDocAffinity(ctx context.Context, scope MemoryScope, id string) error
	// DeleteAllDocAffinity drops every document counter in the scope.
	DeleteAllDocAffinity(ctx context.Context, scope MemoryScope) error
	// ArchiveLowestRanked archives active items beyond the capacity cap and
	// returns how many were archived.
	ArchiveLowestRanked(ctx context.Context, scope MemoryScope, keep int) (int64, error)
	// CountActive returns the number of active items in the scope.
	CountActive(ctx context.Context, scope MemoryScope) (int64, error)
}

// MemoryExtractionFailure identifies an invalid-output range without retaining message text.
type MemoryExtractionFailure struct {
	Session types.MemoryExtractionSession
	End     types.MemoryMessageCursor
	Code    string
}

// MemoryRecall is what one turn pulls in: the resident block plus any
// situational items matched against the query.
type MemoryRecall struct {
	// Prompt is the ready-to-append envelope, empty when nothing was recalled.
	Prompt string
	// Items are the situational items plus the resident items that produced
	// Prompt, in the order they appear. Surfaced to the chat UI.
	Items []*types.MemoryItem
}

// MemorySearchResult is what an on-demand lookup into the memory store
// returns.
//
// It is a separate type from MemoryRecall because the two have different
// consumers. Recall produces a prompt envelope for a turn; a search produces
// items for a tool, and that tool has to tell the model *why* it got nothing.
// "This user has memory switched off" and "nothing stored matches" call for
// different answers, and collapsing both into an empty slice would have the
// agent report a blank memory store to someone who simply disabled it.
type MemorySearchResult struct {
	// Available is false when memory is off at any level — workspace, user or
	// the agent handling this request.
	Available bool
	// ReadFailed reports that the candidate query failed after memory was enabled.
	ReadFailed bool
	// Items are the matches, most relevant first.
	Items []*types.MemoryItem
}

// RetrievalContext is what memory contributes to retrieval rather than to the
// answer prompt: who this person is, what they keep asking about, and which
// documents they rely on.
//
// This is the part of memory that earns its keep in a knowledge-base product.
// The same question means different things to different people — "how do I tune
// the segmentation" from someone working on medical imaging should not retrieve
// the same passages as it would from someone working on autonomous driving —
// and that difference has to be applied before retrieval, not after.
type RetrievalContext struct {
	// Background is a compact description of the person, for query rewriting.
	Background string
	// Interests are the topics they keep returning to.
	Interests []string
	// Documents are titles they rely on, as vocabulary for the rewriter.
	Documents []string
	// Items are the memories behind the above, so the UI can show what
	// influenced retrieval instead of it happening invisibly.
	Items []*types.MemoryItem
}

func (c RetrievalContext) Empty() bool {
	return c.Background == "" && len(c.Interests) == 0 && len(c.Documents) == 0
}

// MemoryService is the read/write API for long-term memory.
type MemoryService interface {
	// AdminListSubjects 分页列出租户主体及不含记忆内容的统计，仅限具有用户身份的管理员。
	AdminListSubjects(ctx context.Context, limit, offset int) ([]*types.MemorySubjectSummary, int64, error)
	// AdminListItems 按主体 UUID 查询记忆，不受记忆开关限制。
	AdminListItems(ctx context.Context, subjectID, status string, limit, offset int) ([]*types.MemoryItem, int64, error)
	// AdminConfirmItem 确认指定主体的待确认记忆。
	AdminConfirmItem(ctx context.Context, subjectID, itemID string) (*types.MemoryItem, error)
	// AdminRejectItem 拒绝指定主体的待确认记忆。
	AdminRejectItem(ctx context.Context, subjectID, itemID string) error
	// AdminClear 原子清除指定主体的记忆快照，保留开关和提取游标。
	AdminClear(ctx context.Context, subjectID string) (int64, error)
	// AdminSetEnabled 更新指定主体的记忆开关。
	AdminSetEnabled(ctx context.Context, subjectID string, enabled bool) error
	// Recall assembles the memory to inject for one turn. It performs no LLM
	// calls and returns an empty recall (never an error) whenever memory is
	// disabled at any level, so callers can use it unconditionally.
	Recall(ctx context.Context, query string) MemoryRecall
	// SearchMemory ranks the user's stored memories against an arbitrary
	// query, for callers that need to reach past what Recall's per-turn budget
	// admitted. Candidate read failures are reported in the result.
	SearchMemory(ctx context.Context, query string, limit int) MemorySearchResult
	// MemoryAvailable reports whether this request may read memory at all:
	// the workspace switch, the user's own opt out and the agent's preference
	// combined.
	//
	// Read paths do not need this — Recall and SearchMemory already degrade on
	// their own. It exists for callers that must decide whether to *offer* a
	// memory-backed feature, where the difference between "off" and "empty"
	// has to be settled before anything is built rather than after it is
	// called.
	MemoryAvailable(ctx context.Context) bool
	// RetrievalContextFor returns what memory contributes to retrieval. Like
	// Recall it makes no model call and degrades to an empty value.
	RetrievalContextFor(ctx context.Context) RetrievalContext
	// DocumentAffinity scores the given documents by how much this person has
	// relied on them before. Absent documents simply have no entry.
	DocumentAffinity(ctx context.Context, knowledgeIDs []string) map[string]int
	// RecordAnswerSources notes which documents an answer drew on, which is the
	// only per-person retrieval signal available without asking anything.
	RecordAnswerSources(ctx context.Context, refs []types.MemoryDocAffinity)
	// ObserveQuestionTopics counts what a person asked about so a recurring
	// subject can become an interest. Returns any newly promoted interests.
	ObserveQuestionTopics(ctx context.Context, topics []string) []string
	// Remember stores a statement the user explicitly asked to keep.
	Remember(ctx context.Context, item types.MemoryItem) (*types.MemoryItem, error)
	// ScheduleExtraction debounces and enqueues background distillation for a
	// finished turn. Best effort: failures are logged, never returned.
	ScheduleExtraction(ctx context.Context, sessionID, messageID, chatModelID string)
	// Handle runs the background distillation task.
	Handle(ctx context.Context, task *asynq.Task) error

	// ListItems backs the memory manager list.
	ListItems(ctx context.Context, status string, limit, offset int) ([]*types.MemoryItem, int64, error)
	// ListTopics returns subjects that have been counted but not yet promoted
	// into an interest, so the memory manager can show what is still forming.
	ListTopics(ctx context.Context, limit, offset int) ([]*types.MemoryTopicView, int64, error)
	// PromoteTopic turns a counted subject into an interest immediately,
	// without waiting for the remaining hits.
	PromoteTopic(ctx context.Context, id string) (*types.MemoryItem, error)
	// DeleteTopic stops tracking a subject. The refusal is remembered so the
	// same topic is not promoted automatically later.
	DeleteTopic(ctx context.Context, id string) error
	// ListDocuments returns documents this person keeps drawing answers from.
	ListDocuments(ctx context.Context, limit, offset int) ([]*types.MemoryDocView, int64, error)
	// DeleteDocument stops using one document as a personal retrieval signal.
	DeleteDocument(ctx context.Context, id string) error
	// FamiliarKnowledgeIDs returns the knowledge ids that have been cited
	// often enough to count as a habit. Used to highlight Wiki pages whose
	// source documents this person actually works from. Empty on any failure
	// so callers can use it unconditionally.
	FamiliarKnowledgeIDs(ctx context.Context) []string
	// CreateItem adds a memory typed by the user in the memory manager.
	CreateItem(ctx context.Context, kind, content string, importance int) (*types.MemoryItem, error)
	// ConfirmItem accepts a memory the system inferred, so it starts being used.
	ConfirmItem(ctx context.Context, id string) (*types.MemoryItem, error)
	// RejectItem declines an inference and remembers the refusal, so the same
	// guess is not proposed again next week.
	RejectItem(ctx context.Context, id string) error
	// UpdateItem edits one item's content and importance.
	UpdateItem(ctx context.Context, id, content string, importance int) (*types.MemoryItem, error)
	// DeleteItem forgets one item.
	DeleteItem(ctx context.Context, id string) error
	// Clear forgets everything in the caller's memory space.
	Clear(ctx context.Context) (int64, error)
	// ConsolidateNow reviews the caller's store for near-duplicates and stale
	// tasks immediately, without waiting for the daily distillation pass.
	ConsolidateNow(ctx context.Context) (*types.MemoryConsolidationResult, error)
	// GetSettings returns the effective per-user memory settings.
	GetSettings(ctx context.Context) (*types.MemorySettings, error)
	// SetEnabled flips the per-user opt out.
	SetEnabled(ctx context.Context, enabled bool) error
}
