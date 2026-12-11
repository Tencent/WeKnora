package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// MessageService defines the message service interface
type MessageService interface {
	// HasLiveArtifactReferences protects legacy provider/scoped aliases before physical reclamation.
	HasLiveArtifactReferences(ctx context.Context, urls ...string) (bool, error)
	// PrepareDeletedEmbedArtifacts tombstones a page of artifacts for deleted Embed storage cleanup.
	PrepareDeletedEmbedArtifacts(
		ctx context.Context, sessionID string, after types.ArtifactPurgeCursor,
	) (*types.ArtifactPurgePage, error)
	// CreateMessage creates a message
	CreateMessage(ctx context.Context, message *types.Message) (*types.Message, error)

	// GetMessage gets a message
	GetMessage(ctx context.Context, sessionID string, id string) (*types.Message, error)

	// GetMessagesBySession gets all messages of a session
	GetMessagesBySession(ctx context.Context, sessionID string, page int, pageSize int) ([]*types.Message, error)

	// GetRecentMessagesBySession gets recent messages of a session
	GetRecentMessagesBySession(ctx context.Context, sessionID string, limit int) ([]*types.Message, error)

	// GetRecentUserMessages returns a session's latest user messages, oldest
	// first. The role filter runs before the limit.
	GetRecentUserMessages(ctx context.Context, sessionID string, limit int) ([]*types.Message, error)

	// GetMessagesBySessionBeforeTime gets messages before a specific time of a session
	GetMessagesBySessionBeforeTime(
		ctx context.Context, sessionID string, beforeTime time.Time, limit int,
	) ([]*types.Message, error)

	// UpdateMessage updates a message
	UpdateMessage(ctx context.Context, message *types.Message) error

	// UpdateMessageImages updates only the images JSONB column for a message.
	UpdateMessageImages(ctx context.Context, sessionID, messageID string, images types.MessageImages) error

	// UpdateMessageRenderedContent updates the rendered_content column for a user message.
	UpdateMessageRenderedContent(ctx context.Context, sessionID, messageID string, renderedContent string) error

	// DeleteMessage deletes a message
	DeleteMessage(ctx context.Context, sessionID string, id string) error

	// ClearSessionMessages deletes all messages in a session, along with their chat history KB entries
	ClearSessionMessages(ctx context.Context, sessionID string) error

	// SearchMessages searches messages by keyword and/or vector similarity across the caller's own sessions.
	// Uses the chat history knowledge base for vector search instead of in-memory computation.
	SearchMessages(ctx context.Context, params *types.MessageSearchParams) (*types.MessageSearchResult, error)

	// IndexMessageToKB indexes a message (Q&A pair) into the chat history knowledge base asynchronously.
	// Called after assistant message is created to enable future vector search.
	IndexMessageToKB(ctx context.Context, userQuery string, assistantAnswer string, messageID string, sessionID string)

	// DeleteMessageKnowledge deletes the Knowledge entry associated with a message from the chat history KB.
	DeleteMessageKnowledge(ctx context.Context, knowledgeID string)

	// DeleteSessionKnowledge deletes all Knowledge entries for messages in a session from the chat history KB.
	DeleteSessionKnowledge(ctx context.Context, sessionID string)

	// GetChatHistoryKBStats returns statistics about the chat history knowledge base (indexed message count, etc.)
	GetChatHistoryKBStats(ctx context.Context) (*types.ChatHistoryKBStats, error)

	// UpdateChatHistoryConfig serializes configuration changes with indexing and cleanup.
	// KnowledgeBaseID is managed internally; a model change requires an empty index.
	UpdateChatHistoryConfig(ctx context.Context, config *types.ChatHistoryConfig) (*types.ChatHistoryConfig, error)

	// ClearChatHistoryIndex pauses indexing and removes only the current workspace's
	// chat-history knowledge, chunks and retrieval indexes, preserving conversations.
	ClearChatHistoryIndex(ctx context.Context) (*types.ChatHistoryKBStats, error)

	// GetSessionArtifacts returns every skill-produced MessageArtifact
	// recorded against any assistant message of the session. Used to power
	// the frontend "download files generated in this session" drawer and
	// to clean up storage blobs on session deletion.
	GetSessionArtifacts(ctx context.Context, sessionID string) (types.MessageArtifacts, error)

	// ListArtifactLibrary lists the latest version of every artifact across
	// the caller's sessions, newest first. Tenant and owner scope come from
	// ctx; query.TenantID and query.UserID are overwritten.
	ListArtifactLibrary(ctx context.Context, query *types.ArtifactLibraryQuery) (*types.PageResult, error)

	// DeleteSessionArtifact tombstones a skill-generated file (and optionally
	// every version of it) in a session the caller owns, and reports the blobs
	// whose bytes the caller should now reclaim. Shared-agent read access does
	// not carry delete rights.
	DeleteSessionArtifact(
		ctx context.Context, req *types.ArtifactDeleteRequest,
	) (*types.ArtifactDeleteResult, error)
}

// MessageRepository defines the message repository interface
type MessageRepository interface {
	// ListDeletedEmbedSessions is the tenant-scoped inventory for storage GC.
	ListDeletedEmbedSessions(ctx context.Context, afterID string, limit int) ([]*types.Session, error)
	// ListDeletedEmbedArtifacts includes tombstones so failed storage deletes can be retried.
	// It rejects live sessions, non-embed sessions and sessions outside tenantID.
	ListDeletedEmbedArtifacts(
		ctx context.Context, tenantID uint64, sessionID string, after types.ArtifactPurgeCursor, limit int,
	) ([]types.MessageArtifactRecord, error)
	// CreateMessage creates a message
	CreateMessage(ctx context.Context, message *types.Message) (*types.Message, error)
	// GetMessage gets a message
	GetMessage(ctx context.Context, sessionID string, id string) (*types.Message, error)
	// GetMessagesBySession gets all messages of a session
	GetMessagesBySession(ctx context.Context, sessionID string, page int, pageSize int) ([]*types.Message, error)
	// GetRecentMessagesBySession gets recent messages of a session
	GetRecentMessagesBySession(ctx context.Context, sessionID string, limit int) ([]*types.Message, error)
	// GetRecentUserMessages returns a session's latest user messages, oldest
	// first. The role filter runs before the limit.
	GetRecentUserMessages(ctx context.Context, sessionID string, limit int) ([]*types.Message, error)
	// GetMessagesBySessionBeforeTime gets messages before a specific time of a session
	GetMessagesBySessionBeforeTime(
		ctx context.Context, sessionID string, beforeTime time.Time, limit int,
	) ([]*types.Message, error)
	// ListMessagesBySessionAfterTime returns messages created strictly after
	// afterTime, oldest first. Long-term memory distillation walks forward from
	// a watermark, so it needs the oldest unprocessed messages rather than the
	// newest ones: paging from the newest end would skip everything in between
	// once a session outruns the page size.
	ListMessagesBySessionAfterTime(
		ctx context.Context, sessionID string, afterTime time.Time, limit int,
	) ([]*types.Message, error)
	// ListMessagesBySessionAfterCursor uses (created_at, id) for lossless paging.
	ListMessagesBySessionAfterCursor(ctx context.Context, sessionID string, cursor types.MemoryMessageCursor, limit int) ([]*types.Message, error)
	// ListMessagesBySessionBeforeCursor pages a session backwards: up to limit
	// messages sorting strictly before (before, beforeID), newest first. A zero
	// cursor starts from the newest message.
	ListMessagesBySessionBeforeCursor(
		ctx context.Context, sessionID string, before time.Time, beforeID string, limit int,
	) ([]*types.Message, error)
	// ListMessagesBySessionBeforeCursorForLLM has the same paging contract but
	// omits Message.Artifacts. LLM history replay does not consume artifact
	// metadata, so this avoids a side query for every page.
	ListMessagesBySessionBeforeCursorForLLM(
		ctx context.Context, sessionID string, before time.Time, beforeID string, limit int,
	) ([]*types.Message, error)
	// ListMessagesBySessionUpTo returns every message sorting strictly before
	// the (boundary, boundaryID) composite cursor, oldest first. Used by
	// session fork to copy the history preceding a fork point.
	ListMessagesBySessionUpTo(
		ctx context.Context, sessionID string, boundary time.Time, boundaryID string,
	) ([]*types.Message, error)
	// UpdateMessage updates a message
	UpdateMessage(ctx context.Context, message *types.Message) error
	// UpdateMessageImages updates only the images JSONB column for a message
	UpdateMessageImages(ctx context.Context, sessionID, messageID string, images types.MessageImages) error
	// UpdateMessageRenderedContent updates the rendered_content column for a user message
	UpdateMessageRenderedContent(ctx context.Context, sessionID, messageID string, renderedContent string) error
	// UpdateMessageContextCheckpoint writes only the context_checkpoint column
	// of an assistant message.
	UpdateMessageContextCheckpoint(
		ctx context.Context, sessionID, messageID string, checkpoint *types.ContextCheckpoint,
	) error
	// GetLatestContextCheckpoint returns the newest assistant message in the
	// session that carries a context checkpoint, projected to the columns
	// history loading needs, or nil when there is none.
	GetLatestContextCheckpoint(ctx context.Context, sessionID string) (*types.Message, error)
	// DeleteMessage deletes a message
	DeleteMessage(ctx context.Context, sessionID string, id string) error
	// DeleteMessagesFrom deletes every message at or after the
	// (boundary, boundaryID) composite cursor and returns the deleted rows,
	// oldest first. inclusive keeps or drops the boundary message itself,
	// which is what separates a user rewind point from an assistant one.
	DeleteMessagesFrom(
		ctx context.Context, sessionID string, boundary time.Time, boundaryID string, inclusive bool,
	) ([]*types.Message, error)
	// DeleteMessagesBySessionID deletes all messages belonging to a session
	DeleteMessagesBySessionID(ctx context.Context, sessionID string) error
	// GetFirstMessageOfUser gets the first message of a user
	GetFirstMessageOfUser(ctx context.Context, sessionID string) (*types.Message, error)
	// SearchMessagesByKeyword searches messages by keyword across sessions for a tenant
	// OwnedSessionIDs narrows a set of session ids to the ones this person owns.
	OwnedSessionIDs(ctx context.Context, tenantID uint64, ownerID string, sessionIDs []string) (map[string]bool, error)
	SearchMessagesByKeyword(ctx context.Context, tenantID uint64, ownerID, keyword string, sessionIDs []string, limit int) ([]*types.MessageWithSession, error)
	// GetMessagesByKnowledgeIDs retrieves messages by their associated Knowledge IDs
	GetMessagesByKnowledgeIDs(ctx context.Context, knowledgeIDs []string) ([]*types.MessageWithSession, error)
	// GetMessagesByRequestIDs retrieves messages by request ID inside one session
	// (used to fetch Q&A pair partners). Empty sessionID returns no rows.
	GetMessagesByRequestIDs(
		ctx context.Context, sessionID string, requestIDs []string,
	) ([]*types.MessageWithSession, error)
	// GetKnowledgeIDsBySessionID retrieves all knowledge IDs for messages in a session
	GetKnowledgeIDsBySessionID(ctx context.Context, sessionID string) ([]string, error)
	// UpdateMessageKnowledgeID updates the knowledge_id field for a message
	UpdateMessageKnowledgeID(ctx context.Context, messageID string, knowledgeID string) error
	// GetSessionArtifacts returns every skill-produced MessageArtifact recorded
	// against any assistant message of the session, in creation order. The
	// implementation only projects the artifacts JSONB column, so it stays
	// cheap even for long conversations. Empty slice + nil error means the
	// session has no artifacts yet (never an error).
	GetSessionArtifacts(ctx context.Context, sessionID string) (types.MessageArtifacts, error)
	// ListArtifactLibrary returns one page of the latest artifact versions in
	// the sessions query.TenantID / query.UserID can see, plus the total.
	ListArtifactLibrary(
		ctx context.Context, query *types.ArtifactLibraryQuery,
	) ([]*types.ArtifactLibraryItem, int64, error)
	// FindSessionArtifact returns the live artifact row addressed by
	// (session, message, position), or nil when there is none. A tombstoned
	// row reads as absent.
	FindSessionArtifact(
		ctx context.Context, sessionID, messageID string, position int,
	) (*types.MessageArtifactRecord, error)
	// FindSessionArtifactVersions returns every live row of the session sharing
	// sourcePath — the regenerations the artifact library folds into one entry.
	// An empty sourcePath yields nothing: such artifacts have no version group.
	FindSessionArtifactVersions(
		ctx context.Context, sessionID, sourcePath string,
	) ([]types.MessageArtifactRecord, error)
	// SoftDeleteSessionArtifacts tombstones the referenced rows and returns the
	// subset it marked, leaving out rows another caller already tombstoned.
	SoftDeleteSessionArtifacts(
		ctx context.Context, sessionID string, refs []types.ArtifactRef, at time.Time,
	) ([]types.ArtifactRef, error)
	// CountLiveArtifactsByURL counts undeleted artifact rows pointing at a
	// stored object, across every session. Callers use it as the last guard
	// before reclaiming bytes that a fork copy, a legacy raw path or a later
	// re-attachment may still need.
	CountLiveArtifactsByURL(ctx context.Context, url string) (int64, error)
	// GetSessionAttachments returns every user-uploaded attachment recorded in
	// the session. Implementations should project only the attachments column.
	GetSessionAttachments(ctx context.Context, sessionID string) (types.MessageAttachments, error)
	// RewriteSandboxCheckpoints replaces SandboxID on every copied checkpoint
	// in the session that still points at oldSandboxID, keeping CommitSHA and
	// CommittedAt. Used after a forked sandbox boots so a later fork-of-fork
	// compares against the live handle rather than the parent's sandbox.
	RewriteSandboxCheckpoints(ctx context.Context, sessionID, oldSandboxID, newSandboxID string) error
}
