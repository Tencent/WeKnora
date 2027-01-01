package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// EmbedChannelRepository persists web embed channel rows.
type EmbedChannelRepository interface {
	Create(ctx context.Context, ch *types.EmbedChannel) error
	GetByID(ctx context.Context, id string) (*types.EmbedChannel, error)
	GetByPublishToken(ctx context.Context, token string) (*types.EmbedChannel, error)
	ListByAgent(ctx context.Context, tenantID uint64, agentID string) ([]*types.EmbedChannel, error)
	ListByTenant(ctx context.Context, tenantID uint64) ([]*types.EmbedChannel, error)
	Update(ctx context.Context, ch *types.EmbedChannel) error
	Delete(ctx context.Context, tenantID uint64, id string) error
}

// EmbedChannelService manages web embed channel lifecycle.
type EmbedChannelService interface {
	Create(ctx context.Context, tenantID uint64, agentID string, req *types.EmbedChannel) (*types.EmbedChannel, string, error)
	ListByAgent(ctx context.Context, tenantID uint64, agentID string) ([]*types.EmbedChannel, error)
	ListByTenant(ctx context.Context, tenantID uint64) ([]*types.EmbedChannel, error)
	Update(ctx context.Context, tenantID uint64, id string, req *types.EmbedChannel, enabled *bool, showSuggested *bool, allowWebSearch *bool, allowFileUpload *bool, defaultLocale *string, webhookURL *string, webhookSecret *string) (*types.EmbedChannel, error)
	Delete(ctx context.Context, tenantID uint64, id string) error
	RotateToken(ctx context.Context, tenantID uint64, id string) (*types.EmbedChannel, string, error)
	LookupForEmbed(ctx context.Context, channelID, token string) (*types.EmbedChannel, error)
	LookupEnabledChannel(ctx context.Context, channelID string) (*types.EmbedChannel, error)
	IssueSessionToken(ctx context.Context, channelID, visitorID string) (sessionToken string, expiresIn int, err error)
	IssuePreviewSession(ctx context.Context, tenantID uint64, channelID string) (sessionToken string, expiresIn int, err error)
	ResolveSessionToken(ctx context.Context, token string) (*types.EmbedSessionGrant, error)
	PublicConfig(ctx context.Context, ch *types.EmbedChannel) types.EmbedChannelPublicConfig
	// EmbedFileScope resolves which stored files this channel may serve to an
	// anonymous visitor. The answer repeats the agent's KB selection used by
	// EmbedChunk, so the file proxy and the chunk proxy cannot drift apart.
	EmbedFileScope(ctx context.Context, ch *types.EmbedChannel) types.EmbedFileScope
	// EmbedMCPServiceAllowed reports whether the channel's agent may use the
	// given MCP service. The embed surface must not expose OAuth for services
	// the channel's agent cannot reach: another agent's service in the same
	// workspace is a different authorization scope.
	EmbedMCPServiceAllowed(ctx context.Context, ch *types.EmbedChannel, serviceID string) (bool, error)
	SuggestedQuestions(ctx context.Context, ch *types.EmbedChannel, limit int) ([]types.SuggestedQuestion, error)
	EmbedChunk(ctx context.Context, ch *types.EmbedChannel, chunkID string) (*types.Chunk, error)
	// EmbedWikiPage serves one wiki page to an embed visitor. The page's KB
	// must be inside the channel's KB scope, the page must belong to the
	// channel's tenant, and only published pages are exposed.
	EmbedWikiPage(ctx context.Context, ch *types.EmbedChannel, kbID, slug string) (*types.WikiPage, error)
	EmbedDisplayTitle(ctx context.Context, ch *types.EmbedChannel) string
	GetOwnedChannel(ctx context.Context, tenantID uint64, id string) (*types.EmbedChannel, error)
}
