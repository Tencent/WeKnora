package im

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChatSessionModeIsAccepted(t *testing.T) {
	channel := &IMChannel{Platform: "wecom", SessionMode: "chat"}
	require.NoError(t, channel.validateSessionMode())
	channel.Platform = "slack"
	require.Error(t, channel.validateSessionMode(), "only the requested WeCom platform exposes chat mode")
}

func TestChatModePrivateMessagesAndMissingGroupIDsRemainPerUser(t *testing.T) {
	for _, kind := range []ChatType{ChatTypeDirect, ChatTypeGroup} {
		t.Run(string(kind), func(t *testing.T) {
			s := newResolutionService(t)
			resolve := func(user, mode string) *ChannelSession {
				t.Helper()
				mapping, err := s.resolveSession(context.Background(), &IncomingMessage{
					Platform: PlatformWeCom, UserID: user, ChatType: kind, Content: "question",
				}, 1, "agent", "channel", mode)
				require.NoError(t, err)
				return mapping
			}
			first := resolve("alice", "chat")
			require.Equal(t, first.ID, resolve("alice", "user").ID)
			require.NotEqual(t, first.SessionID, resolve("bob", "chat").SessionID)
		})
	}
}

func TestChatModeConcurrentCreationAndClear(t *testing.T) {
	s := newResolutionService(t)
	msg := &IncomingMessage{
		Platform: PlatformWeCom, UserID: "alice", ChatID: "group", ChatType: ChatTypeGroup,
		ThreadID: "original-provider-thread", Content: "question",
	}
	resolve := func(user string) *ChannelSession {
		t.Helper()
		message := *msg
		message.UserID = user
		mapping, err := s.resolveSession(context.Background(), &message, 1, "agent", "channel", "chat")
		require.NoError(t, err)
		require.Equal(t, msg.ThreadID, message.ThreadID, "reply routing must keep the real provider thread")
		return mapping
	}
	var winner *ChannelSession
	s.sessionService.(*resolutionSessionService).afterCreate = func() { winner = resolve("bob") }
	got := resolve("alice")
	require.Equal(t, winner.ID, got.ID)
	var live int64
	require.NoError(t, s.db.Model(&ChannelSession{}).Count(&live).Error)
	require.Equal(t, int64(1), live)
	// /clear soft-deletes the shared mapping. The next member starts a fresh group session.
	require.NoError(t, s.db.Delete(got).Error)
	next := resolve("charlie")
	require.NotEqual(t, got.SessionID, next.SessionID)
}

func TestChatModeSharesGroupHistory(t *testing.T) {
	s := newResolutionService(t)
	resolve := func(user, chat, thread, channel, agent, mode string, tenant uint64) *ChannelSession {
		t.Helper()
		mapping, err := s.resolveSession(context.Background(), &IncomingMessage{
			Platform: PlatformWeCom, UserID: user, ChatID: chat, ChatType: ChatTypeGroup,
			ThreadID: thread, Content: "question",
		}, tenant, agent, channel, mode)
		require.NoError(t, err)
		return mapping
	}
	first := resolve("alice", "group-1", "", "channel-1", "agent-1", "chat", 1)
	second := resolve("bob", "group-1", "topic", "channel-1", "agent-1", "chat", 1)
	require.Equal(t, first.SessionID, second.SessionID, "group members must share conversation context")
	for _, other := range []*ChannelSession{
		resolve("alice", "group-2", "", "channel-1", "agent-1", "chat", 1),
		resolve("alice", "group-1", "", "channel-2", "agent-1", "chat", 1),
		resolve("alice", "group-1", "", "channel-1", "agent-2", "chat", 1),
		resolve("alice", "group-1", "", "channel-1", "agent-1", "chat", 2),
		resolve("alice", "group-1", "", "channel-1", "agent-1", "user", 1),
		resolve("alice", "group-1", "topic", "channel-1", "agent-1", "thread", 1),
	} {
		require.NotEqual(t, first.SessionID, other.SessionID)
	}
}
