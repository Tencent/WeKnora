package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
)

// SessionService defines the session service interface
type SessionService interface {
	// CreateSession creates a session
	CreateSession(ctx context.Context, session *types.Session) (*types.Session, error)
	// GetSession gets a session, honoring the caller's per-user scope with an
	// Admin+ read fallback for tenant channel sessions (API / IM / embed).
	// Use only for read paths.
	GetSession(ctx context.Context, id string) (*types.Session, error)
	// GetOwnedSession gets a session strictly within the caller's owner scope
	// (no Admin+ API-key fallback). Write/mutation endpoints must use this so a
	// tenant admin cannot alter API-key sessions they can only read.
	GetOwnedSession(ctx context.Context, id string) (*types.Session, error)
	// GetSessionByID loads a session by tenant and id without user scoping.
	GetSessionByID(ctx context.Context, tenantID uint64, id string) (*types.Session, error)
	// SetSessionOwnerID assigns sessions.user_id for the given session row.
	SetSessionOwnerID(ctx context.Context, tenantID uint64, sessionID, ownerID string) error
	// ListEmbedVisitorSessions returns sessions strictly owned by a host-bound
	// embed visitor in a single embed channel, newest first.
	ListEmbedVisitorSessions(
		ctx context.Context, tenantID uint64, ownerID, channelDescription string, limit int,
	) ([]*types.EmbedVisitorSessionItem, error)
	// GetSessionsByTenant gets all sessions of a tenant
	GetSessionsByTenant(ctx context.Context) ([]*types.Session, error)
	// GetPagedSessionsByTenant gets paged sessions of a tenant
	GetPagedSessionsByTenant(ctx context.Context, page *types.Pagination) (*types.PageResult, error)
	// UpdateSession updates a session
	UpdateSession(ctx context.Context, session *types.Session) error
	// UpdateSessionLastRequestState records the input-bar state used for the
	// most recent QA request on this session. Best-effort: callers should log
	// but not surface failures to the user.
	UpdateSessionLastRequestState(ctx context.Context, sessionID string, state *types.SessionLastRequestState) error
	// DeleteSession deletes a session
	DeleteSession(ctx context.Context, id string) error
	// BatchDeleteSessions deletes multiple sessions by IDs
	BatchDeleteSessions(ctx context.Context, ids []string) error
	// DeleteAllSessions deletes all sessions for the current tenant
	DeleteAllSessions(ctx context.Context) error
	// ListSessions returns a page of sessions for the current tenant/user with
	// search/source filters and pin-aware ordering. User scope is pulled from ctx.
	ListSessions(ctx context.Context, query *types.SessionListQuery) (*types.PageResult, error)
	// CountSessionsBySource returns the total for a source filter without the
	// Admin+ gate applied by ListSessions (for aggregate stats endpoints).
	CountSessionsBySource(ctx context.Context, query *types.SessionListQuery) (int64, error)
	// SetSessionPinned pins or unpins the session for the current user scope.
	// Returns the number of rows affected; 0 signals "not found" to the handler.
	SetSessionPinned(ctx context.Context, sessionID string, pinned bool) (int64, error)
	// GenerateTitle generates a title for the current conversation
	// modelID: optional model ID to use for title generation (if empty, uses first available KnowledgeQA model)
	GenerateTitle(ctx context.Context, session *types.Session, messages []types.Message, modelID string) (string, error)
	// GenerateTitleAsync generates a title for the session asynchronously
	// It emits an event when the title is generated
	// modelID: optional model ID to use for title generation (if empty, uses first available KnowledgeQA model)
	GenerateTitleAsync(ctx context.Context, session *types.Session, userQuery string, modelID string, eventBus *event.EventBus)
	// KnowledgeQA performs knowledge-based question answering.
	// Events are emitted through eventBus (references, answer chunks, completion).
	KnowledgeQA(ctx context.Context, req *types.QARequest, eventBus *event.EventBus) error
	// KnowledgeQAByEvent performs knowledge-based question answering by event
	KnowledgeQAByEvent(ctx context.Context, chatManage *types.ChatManage, eventList []types.EventType) error
	// SearchKnowledge performs knowledge-based search, without summarization
	// knowledgeBaseIDs: list of knowledge base IDs to search (supports multi-KB)
	// knowledgeIDs: list of specific knowledge (file) IDs to search
	// opts: caller overrides of the tenant retrieval config; nil keeps it
	SearchKnowledge(
		ctx context.Context,
		knowledgeBaseIDs []string,
		knowledgeIDs []string,
		tagScopes []types.TagScope,
		query string,
		opts *types.KnowledgeSearchOptions,
	) (*types.RetrievalResult, error)
	// AgentQA performs agent-based question answering with conversation history and streaming support.
	AgentQA(ctx context.Context, req *types.QARequest, eventBus *event.EventBus) error
	AuthorizeRestrictedAgentDocuments(ctx context.Context, tenantID uint64, ids []string) error
}

// SessionRepository defines the session repository interface
type SessionRepository interface {
	// Create creates a session
	Create(ctx context.Context, session *types.Session) (*types.Session, error)
	// Get gets a session visible to the tenant/user scope.
	Get(ctx context.Context, tenantID uint64, userID string, id string) (*types.Session, error)
	// GetByID loads a session by tenant and id without user scoping. Callers
	// must enforce access (e.g. embed channel + session signature).
	GetByID(ctx context.Context, tenantID uint64, id string) (*types.Session, error)
	// GetIMPlatform returns the IM platform bound to a session via
	// im_channel_sessions, or "" when the session has no IM mapping. Used to
	// classify a session's origin folder on read without a full list query.
	GetIMPlatform(ctx context.Context, tenantID uint64, sessionID string) (string, error)
	// GetByTenantID gets all sessions visible to the tenant/user scope.
	GetByTenantID(ctx context.Context, tenantID uint64, userID string) ([]*types.Session, error)
	// GetPagedByTenantID gets paged sessions visible to the tenant/user scope.
	GetPagedByTenantID(ctx context.Context, tenantID uint64, userID string, page *types.Pagination) ([]*types.Session, int64, error)
	// QueryPaged lists sessions with filters, user-scoped ownership and pin-aware ordering.
	QueryPaged(ctx context.Context, q *types.SessionListQuery) ([]*types.SessionListItem, int64, error)
	// Update updates a session visible to the tenant/user scope.
	Update(ctx context.Context, session *types.Session, userID string) (int64, error)
	// SetOwnerID assigns sessions.user_id for a tenant-scoped row.
	SetOwnerID(ctx context.Context, tenantID uint64, id, ownerID string) (int64, error)
	// ListByExactOwnerAndDescription returns normal sessions strictly matching
	// tenant_id, non-empty user_id, and description, newest first.
	ListByExactOwnerAndDescription(
		ctx context.Context, tenantID uint64, ownerID, description string, limit int,
	) ([]*types.EmbedVisitorSessionItem, error)
	// UpdateLastRequestState persists the most recent input-bar state for a
	// session (agent, model, KB scope, etc.) so the chat UI can restore it
	// when the session is reopened. Scope rules match Update.
	UpdateLastRequestState(ctx context.Context, tenantID uint64, userID string, sessionID string, state *types.SessionLastRequestState) (int64, error)
	// SetPinned pins or unpins a session row scoped by tenant.
	// userID, when non-empty, is enforced so users cannot pin sessions they don't own.
	// Returns the number of rows affected; 0 means the session doesn't exist or is
	// not visible to this caller.
	SetPinned(ctx context.Context, tenantID uint64, userID string, id string, pinned bool) (int64, error)
	// Delete deletes a session visible to the tenant/user scope.
	Delete(ctx context.Context, tenantID uint64, userID string, id string) (int64, error)
	// BatchDelete deletes multiple sessions visible to the tenant/user scope.
	BatchDelete(ctx context.Context, tenantID uint64, userID string, ids []string) (int64, error)
	// DeleteAllByTenantID deletes all sessions visible to the tenant/user scope.
	DeleteAllByTenantID(ctx context.Context, tenantID uint64, userID string) (int64, error)
	// CreateForked persists a forked session and its copied history atomically.
	CreateForked(ctx context.Context, session *types.Session, messages []*types.Message) error
	// UpdateForkBootstrap overwrites a session's fork bootstrap. Passing nil clears it.
	UpdateForkBootstrap(ctx context.Context, sessionID string, b *types.ForkBootstrap) error
	// ListUnconsumedForks returns fork bootstraps the snapshot reaper should
	// try to retire: unopened forks older than olderThan, plus consumed forks
	// that still name a snapshot.
	ListUnconsumedForks(ctx context.Context, olderThan time.Time) ([]*types.Session, error)
	// HasOtherUnconsumedForkSnapshot reports whether another session still
	// needs snapshotID to boot. excludeSessionID is the row currently being
	// consumed or reaped.
	HasOtherUnconsumedForkSnapshot(ctx context.Context, snapshotID, excludeSessionID string) (bool, error)
	// UnconsumedForkSnapshotHolders returns session IDs that still need
	// snapshotID to provision. The reaper uses this to avoid deleting a
	// snapshot while a fork within retention still depends on it.
	UnconsumedForkSnapshotHolders(ctx context.Context, snapshotID string) ([]string, error)
	// CreateForkSnapshotLease records a provider snapshot ID before the forked
	// session row exists, so a crash or CreateForked failure cannot hide it
	// from the reaper.
	CreateForkSnapshotLease(ctx context.Context, lease *types.ForkSnapshotLease) error
	// DeleteForkSnapshotLease drops a lease after the session owns the
	// snapshot, or after the snapshot itself has been deleted.
	DeleteForkSnapshotLease(ctx context.Context, snapshotID string) error
	// ListStaleForkSnapshotLeases returns leases older than olderThan.
	ListStaleForkSnapshotLeases(ctx context.Context, olderThan time.Time) ([]*types.ForkSnapshotLease, error)
}
