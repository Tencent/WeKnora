package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// embedMembersLookup marks KBs as members-only for the anonymous embed surface.
type embedMembersLookup struct {
	membersOnly map[string]bool
	err         error
}

func (m *embedMembersLookup) LoadKBACL(_ context.Context, kbID string) (*types.KBAccessRecord, error) {
	if m.err != nil {
		return nil, m.err
	}
	visibility := types.KBVisibilityTenant
	if m.membersOnly[kbID] {
		visibility = types.KBVisibilityMembers
	}
	return &types.KBAccessRecord{ID: kbID, TenantID: 5, Visibility: visibility}, nil
}

func (m *embedMembersLookup) MemberRole(context.Context, string, string) (types.OrgMemberRole, error) {
	return "", nil
}

func (m *embedMembersLookup) MemberKBIDs(context.Context, uint64, string) ([]string, error) {
	return nil, nil
}

func newEmbedMembersService(mode string, kbIDs []string, members access.KBMemberLookup) *embedChannelService {
	return &embedChannelService{
		agentService: &stubAgentForEmbed{agent: &types.CustomAgent{
			ID:       "agent-1",
			TenantID: 5,
			Config:   types.CustomAgentConfig{KBSelectionMode: mode, KnowledgeBases: kbIDs},
		}},
		members: members,
	}
}

func TestEmbedChunkAnswers404ForMembersOnlyKB(t *testing.T) {
	members := &embedMembersLookup{membersOnly: map[string]bool{"kb-members": true}}
	ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}
	for _, mode := range []string{"all", "selected", "none"} {
		t.Run(mode, func(t *testing.T) {
			svc := newEmbedMembersService(mode, []string{"kb-members"}, members)
			svc.chunkService = &stubChunkForEmbed{chunks: map[string]*types.Chunk{
				"secret": {ID: "secret", TenantID: 5, KnowledgeBaseID: "kb-members"},
			}}
			chunk, err := svc.EmbedChunk(context.Background(), ch, "secret")
			require.Nil(t, chunk)
			require.ErrorIs(t, err, ErrEmbedChunkNotFound,
				"members-only chunks must be indistinguishable from missing ones")
			require.False(t, svc.chunkAllowedForEmbed(
				context.Background(), ch,
				&types.Chunk{ID: "secret", TenantID: 5, KnowledgeBaseID: "kb-members"},
			))
		})
	}
}

func TestEmbedChunkVisibilityLookupFailureFailsClosed(t *testing.T) {
	svc := newEmbedMembersService("all", nil, &embedMembersLookup{err: errors.New("acl store down")})
	svc.chunkService = &stubChunkForEmbed{chunks: map[string]*types.Chunk{
		"open": {ID: "open", TenantID: 5, KnowledgeBaseID: "kb-open"},
	}}
	_, err := svc.EmbedChunk(
		context.Background(), &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}, "open")
	require.ErrorIs(t, err, ErrEmbedChunkNotFound)
}

func TestEmbedFileScopeDropsMembersOnlyKBs(t *testing.T) {
	members := &embedMembersLookup{membersOnly: map[string]bool{"kb-members": true}}
	ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1"}

	svc := newEmbedMembersService("selected", []string{"kb-members"}, members)
	require.Equal(t, types.EmbedFileScope{}, svc.EmbedFileScope(context.Background(), ch),
		"a selected scope that only names members-only KBs may serve nothing")

	svc = newEmbedMembersService("selected", []string{"kb-members", "kb-open"}, members)
	scope := svc.EmbedFileScope(context.Background(), ch)
	require.True(t, scope.Allowed)
	require.Equal(t, []string{"kb-open"}, scope.KnowledgeBaseIDs)

	svc = newEmbedMembersService("all", nil, members)
	require.Equal(t, types.EmbedFileScope{Allowed: true}, svc.EmbedFileScope(context.Background(), ch),
		"all scope keeps the tenant-wide form; ResolveEmbedFile filters bindings")

	svc = newEmbedMembersService("selected", []string{"kb-open"}, &embedMembersLookup{err: errors.New("down")})
	require.Equal(t, types.EmbedFileScope{}, svc.EmbedFileScope(context.Background(), ch),
		"an unresolved visibility must not produce an allowed scope")
}

func TestPublicConfigHidesMembersOnlyKBIDs(t *testing.T) {
	members := &embedMembersLookup{membersOnly: map[string]bool{"kb-members": true}}
	ch := &types.EmbedChannel{ID: "ch-1", TenantID: 5, AgentID: "agent-1", Name: "Support"}

	svc := newEmbedMembersService("selected", []string{"kb-members", "kb-open"}, members)
	cfg := svc.PublicConfig(context.Background(), ch)
	require.Equal(t, []string{"kb-open"}, cfg.KnowledgeBaseIDs)

	svc = newEmbedMembersService("selected", []string{"kb-members"}, members)
	cfg = svc.PublicConfig(context.Background(), ch)
	require.Empty(t, cfg.KnowledgeBaseIDs)

	svc = newEmbedMembersService("selected", []string{"kb-open"}, &embedMembersLookup{err: errors.New("down")})
	cfg = svc.PublicConfig(context.Background(), ch)
	require.Empty(t, cfg.KnowledgeBaseIDs, "a lookup failure must not disclose unverified KB ids")
}
