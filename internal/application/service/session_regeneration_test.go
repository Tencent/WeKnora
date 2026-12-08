package service

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRegenerationQuestionIgnoresLaterSteerAndOtherSessions(t *testing.T) {
	now := time.Now()
	answer := &types.Message{SessionID: "source", RequestID: "original-request", CreatedAt: now}
	question := func(id, session, request string, at time.Time) *types.MessageWithSession {
		return &types.MessageWithSession{Message: types.Message{
			ID: id, SessionID: session, RequestID: request, Role: "user", CreatedAt: at,
		}}
	}
	rows := []*types.MessageWithSession{
		question("foreign", "foreign", answer.RequestID, now.Add(-time.Second)),
		question("later-steer", "source", answer.RequestID, now.Add(time.Second)),
		question("different-turn", "source", "later-request", now.Add(-time.Second)),
		question("original", "source", answer.RequestID, now.Add(-time.Second)),
	}
	require.Equal(t, "original", regenerationQuestion(answer, rows).ID)
	rows = append(rows, question("ambiguous-earlier", "source", answer.RequestID, now.Add(-2*time.Second)))
	require.Nil(t, regenerationQuestion(answer, rows))
}
