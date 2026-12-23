package im

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// AnswerFeedback only receives channel-authenticated events. A group or
// thread is shared by different senders, so it cannot serve as the actor.
type AnswerFeedback interface {
	RecordIM(context.Context, string, string, string, string)
	IMVote(context.Context, string, string, string, []string) (string, error)
}
type (
	feedbackOriginKey struct{}
	feedbackOrigin    struct{ channel, event string }
	feedbackCommand   struct{ service AnswerFeedback }
)

func (feedbackCommand) Name() string { return "feedback" }
func (feedbackCommand) Description() string {
	return "查看本人最近回答的评价码，提交或撤回评价"
}

func (c feedbackCommand) Execute(ctx context.Context, cmd *CommandContext, args []string) (*CommandResult, error) {
	if cmd.Incoming.UserID == "" || cmd.Incoming.MessageID == "" || cmd.Session == nil {
		return &CommandResult{Content: "无法验证评价来源。"}, nil
	}
	result, err := c.service.IMVote(ctx, cmd.Session.IMChannelID, cmd.Incoming.MessageID, cmd.Session.SessionID, args)
	if err != nil {
		result = "暂时无法评价，请发送 /feedback 获取最新评价码。"
	}
	return &CommandResult{Content: result}, nil
}

// SetAnswerFeedback connects IM commands to sender-bound feedback.
func (s *Service) SetAnswerFeedback(service AnswerFeedback) {
	s.feedback = service
	if s.cmdRegistry != nil && service != nil {
		s.cmdRegistry.Register(feedbackCommand{service})
	}
}

func (s *Service) rememberAnswer(ctx context.Context, m *types.Message) {
	if s.feedback == nil || m == nil {
		return
	}
	origin, ok := ctx.Value(feedbackOriginKey{}).(feedbackOrigin)
	if !ok {
		return
	}
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	s.feedback.RecordIM(persist, origin.channel, origin.event, m.SessionID, m.ID)
}
