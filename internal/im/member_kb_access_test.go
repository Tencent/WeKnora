package im

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type memberIMKBLookup struct{ channelKBLookup }

func (k memberIMKBLookup) ListKnowledgeBases(ctx context.Context) ([]*types.KnowledgeBase, error) {
	var kbs []*types.KnowledgeBase
	for _, id := range []string{"own-kb", "member-kb"} {
		kb, err := k.GetKnowledgeBaseByIDOnly(ctx, id)
		if err != nil {
			return nil, err
		}
		kbs = append(kbs, kb)
	}
	return kbs, nil
}

func (k memberIMKBLookup) ListKnowledgeBasesByTenantID(ctx context.Context, _ uint64) ([]*types.KnowledgeBase, error) {
	return k.ListKnowledgeBases(ctx)
}

type memberIMSearchSession struct {
	interfaces.SessionService
	searched []string
}

func (s *memberIMSearchSession) SearchKnowledge(_ context.Context, kbIDs, _ []string, _ []types.TagScope, _ string, _ *types.KnowledgeSearchOptions) (*types.RetrievalResult, error) {
	s.searched = append(s.searched, kbIDs...)
	return &types.RetrievalResult{}, nil
}

func TestIMSearchExcludesMemberLibraries(t *testing.T) {
	for _, mode := range []string{"all", "selected", ""} {
		t.Run(mode, func(t *testing.T) {
			session := &memberIMSearchSession{}
			command := newSearchCommand(session, memberIMKBLookup{})
			ctx := &CommandContext{CustomAgent: &types.CustomAgent{Config: types.CustomAgentConfig{
				KBSelectionMode: mode, KnowledgeBases: []string{"member-kb", "missing", "own-kb"},
			}}}
			_, err := command.Execute(context.Background(), ctx, []string{"query"})
			require.NoError(t, err)
			require.Equal(t, []string{"own-kb"}, session.searched)
			session.searched = nil
			ctx.CustomAgent.Config.KBSelectionMode = "selected"
			ctx.CustomAgent.Config.KnowledgeBases = []string{"member-kb"}
			_, err = command.Execute(context.Background(), ctx, []string{"query"})
			require.NoError(t, err)
			require.Empty(t, session.searched)
		})
	}
}

func TestIMInfoExcludesMemberLibraries(t *testing.T) {
	for _, mode := range []string{"all", "selected"} {
		cmd := newInfoCommand(memberIMKBLookup{})
		result, err := cmd.Execute(context.Background(), &CommandContext{
			TenantID: 7, CustomAgent: &types.CustomAgent{Config: types.CustomAgentConfig{
				KBSelectionMode: mode, KnowledgeBases: []string{"own-kb", "member-kb"},
			}},
		}, nil)
		require.NoError(t, err)
		require.NotContains(t, result.Content, "member-kb")
		require.Contains(t, result.Content, "共 1 个")
	}
}

type memberIMQASession struct {
	*fullOutputSessionService
	allowed chan [2]bool
}

func (s *memberIMQASession) KnowledgeQA(ctx context.Context, req *types.QARequest, bus *event.EventBus) error {
	permissions := access.NewKBPermissions(ctx, nil)
	legacy, err := permissions.Check("own-kb", 7, types.OrgRoleViewer)
	if err != nil {
		return err
	}
	member, err := permissions.Check("member-kb", 7, types.OrgRoleViewer)
	if err != nil {
		return err
	}
	s.allowed <- [2]bool{legacy, member}
	return s.fullOutputSessionService.KnowledgeQA(ctx, req, bus)
}

func TestIMKnowledgeAnswerUsesMemberPolicyForPrivateWechat(t *testing.T) {
	service, adapter, session, _ := newFullOutputHarness("legacy answer")
	allowed := make(chan [2]bool, 1)
	service.sessionService = &memberIMQASession{fullOutputSessionService: session, allowed: allowed}
	service.kbService = memberIMKBLookup{}
	channel := &IMChannel{ID: "private", TenantID: 7, Platform: string(PlatformWeChat), OutputMode: "full"}
	msg := &IncomingMessage{Platform: PlatformWeChat, UserID: "paired-sender", Content: "question"}
	parent := types.WithCaller(context.Background(), types.Caller{TenantID: 7, UserID: "web-user", Role: types.TenantRoleAdmin})
	ctx, cancel := context.WithCancel(withIMIdentity(parent, channel, msg))
	defer cancel()
	require.Equal(t, "system-7", types.CallerFromContext(ctx).UserID)
	service.executeQARequest(&qaRequest{
		ctx: ctx, cancel: cancel, msg: msg, session: &types.Session{ID: "session-1"},
		tenant: &types.Tenant{ID: 7}, channel: channel, adapter: adapter, userKey: "paired-sender",
	})
	require.Len(t, allowed, 1)
	require.Equal(t, [2]bool{true, false}, <-allowed)
	require.Equal(t, "legacy answer", adapter.finalContent)
}
