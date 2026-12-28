package im

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func resolveGroupTestMessage(
	t *testing.T, s *Service, user, chatID, thread, agent, mode string, chatType ChatType,
) *ChannelSession {
	t.Helper()
	cs, err := s.resolveSession(context.Background(), &IncomingMessage{
		Platform: PlatformFeishu, UserID: user, ChatID: chatID,
		ChatType: chatType, ThreadID: thread, Content: "hello",
	}, 1, agent, "channel", mode)
	require.NoError(t, err)
	return cs
}

func TestGroupModeSharesSessionAcrossMembers(t *testing.T) {
	s := newResolutionService(t)
	alice := resolveGroupTestMessage(t, s, "alice", "oc_chat_1", "", "agent", "group", ChatTypeGroup)
	bob := resolveGroupTestMessage(t, s, "bob", "oc_chat_1", "", "agent", "group", ChatTypeGroup)
	carol := resolveGroupTestMessage(t, s, "carol", "oc_chat_1", "some_thread", "agent", "group", ChatTypeGroup)

	require.Equal(t, alice.SessionID, bob.SessionID, "different members of one group must share history")
	require.Equal(t, alice.SessionID, carol.SessionID, "group mode must ignore thread/reply ids")
	require.Equal(t, alice.ID, bob.ID, "one mapping row per group")
	require.Equal(t, groupSessionUserSentinel, alice.UserID)
	require.Empty(t, alice.ThreadID)
}

func TestGroupModeIsolatesDistinctGroupsAndAgents(t *testing.T) {
	s := newResolutionService(t)
	g1 := resolveGroupTestMessage(t, s, "alice", "oc_chat_1", "", "agent", "group", ChatTypeGroup)
	g2 := resolveGroupTestMessage(t, s, "alice", "oc_chat_2", "", "agent", "group", ChatTypeGroup)
	otherAgent := resolveGroupTestMessage(t, s, "alice", "oc_chat_1", "", "agent-2", "group", ChatTypeGroup)

	require.NotEqual(t, g1.SessionID, g2.SessionID, "different groups must not share context")
	require.NotEqual(t, g1.SessionID, otherAgent.SessionID, "different agents must not share context")
}

func TestGroupModeDirectMessageFallsBackToUser(t *testing.T) {
	s := newResolutionService(t)
	aliceDM := resolveGroupTestMessage(t, s, "alice", "", "", "agent", "group", ChatTypeDirect)
	bobDM := resolveGroupTestMessage(t, s, "bob", "", "", "agent", "group", ChatTypeDirect)

	require.NotEqual(t, aliceDM.SessionID, bobDM.SessionID, "direct messages stay isolated per user")
	require.Equal(t, "alice", aliceDM.UserID)
	require.Equal(t, aliceDM.SessionID,
		resolveGroupTestMessage(t, s, "alice", "", "", "agent", "group", ChatTypeDirect).SessionID,
		"same user's DM reuses its session")
}

func TestGroupModeStaysSeparateFromUserAndThread(t *testing.T) {
	for _, firstMode := range []string{"user", "thread", "group"} {
		t.Run(firstMode+" first", func(t *testing.T) {
			s := newResolutionService(t)
			resolveGroupTestMessage(t, s, "alice", "oc_chat_1", "topic", "agent", firstMode, ChatTypeGroup)
			user := resolveGroupTestMessage(t, s, "alice", "oc_chat_1", "topic", "agent", "user", ChatTypeGroup)
			thread := resolveGroupTestMessage(t, s, "alice", "oc_chat_1", "topic", "agent", "thread", ChatTypeGroup)
			group := resolveGroupTestMessage(t, s, "alice", "oc_chat_1", "topic", "agent", "group", ChatTypeGroup)

			require.NotEqual(t, user.SessionID, group.SessionID, "user and group mappings must not collide")
			require.NotEqual(t, thread.SessionID, group.SessionID, "thread and group mappings must not collide")
			require.Equal(t, group.SessionID,
				resolveGroupTestMessage(t, s, "bob", "oc_chat_1", "", "agent", "group", ChatTypeGroup).SessionID)
		})
	}
}

func TestGroupModeRecoversConcurrentCreation(t *testing.T) {
	s := newResolutionService(t)
	var winner *ChannelSession
	// Force a competing creation between the first request's miss and insert.
	s.sessionService.(*resolutionSessionService).afterCreate = func() {
		winner = resolveGroupTestMessage(t, s, "alice", "oc_chat_1", "", "agent", "group", ChatTypeGroup)
	}
	got := resolveGroupTestMessage(t, s, "bob", "oc_chat_1", "", "agent", "group", ChatTypeGroup)
	require.Equal(t, winner.ID, got.ID)

	var liveSessions, liveMappings int64
	require.NoError(t, s.db.Model(&types.Session{}).Count(&liveSessions).Error)
	require.NoError(t, s.db.Model(&ChannelSession{}).Count(&liveMappings).Error)
	require.Equal(t, int64(1), liveSessions, "losing creation must clean up its session")
	require.Equal(t, int64(1), liveMappings)
}

func TestGroupSpeakerLabelAndContentAttribution(t *testing.T) {
	named := &IncomingMessage{Platform: PlatformFeishu, UserID: "ou_1234567890abcdef", UserName: "Alice", ChatType: ChatTypeGroup}
	require.Equal(t, "Alice", groupSpeakerLabel(named))
	require.Equal(t, "[Alice] What is the release owner?",
		applyGroupSpeakerLabel("What is the release owner?", named, "group"))

	unnamed := &IncomingMessage{Platform: PlatformFeishu, UserID: "ou_1234567890abcdef", ChatType: ChatTypeGroup}
	require.Equal(t, "user 90abcdef", groupSpeakerLabel(unnamed))
	require.Equal(t, "[user 90abcdef] more details",
		applyGroupSpeakerLabel("more details", unnamed, "group"))

	// Non-group modes and direct messages must not be altered.
	require.Equal(t, "What is the release owner?", applyGroupSpeakerLabel("What is the release owner?", named, "user"))
	require.Equal(t, "What is the release owner?", applyGroupSpeakerLabel("What is the release owner?", named, "thread"))
	named.ChatType = ChatTypeDirect
	require.Equal(t, "What is the release owner?", applyGroupSpeakerLabel("What is the release owner?", named, "group"))
}

func TestGroupSessionTitleAndValidation(t *testing.T) {
	require.Equal(t, "group 90abcdef", buildGroupSessionTitle(&IncomingMessage{ChatID: "oc_chat_1234567890abcdef"}))
	require.Equal(t, "group", buildGroupSessionTitle(&IncomingMessage{}))

	ch := &IMChannel{Platform: "feishu", SessionMode: "group"}
	require.NoError(t, ch.validateSessionMode())
	ch.SessionMode = "bogus"
	require.Error(t, ch.validateSessionMode())
}
