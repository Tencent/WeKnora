package im

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/ratelimit"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type dedupReplyAdapter struct {
	lifecycleTestAdapter
	replies int
}

func (a *dedupReplyAdapter) SendReply(context.Context, *IncomingMessage, *ReplyMessage) error {
	a.replies++
	return nil
}

func TestHandleMessageScopesTelegramDedup(t *testing.T) {
	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			adapter := &dedupReplyAdapter{}
			svc := &Service{
				channels: map[string]*channelState{
					"first":  {Channel: &IMChannel{}, Adapter: adapter},
					"second": {Channel: &IMChannel{}, Adapter: adapter},
				},
				cmdRegistry:  NewCommandRegistry(),
				rateLimiter:  ratelimit.New(nil, RedisKeyRateLimit, time.Minute, "test"),
				rateLimitMax: 100,
			}
			if backend == "redis" {
				server := miniredis.RunT(t)
				svc.redis = redis.NewClient(&redis.Options{Addr: server.Addr()})
				t.Cleanup(func() { _ = svc.redis.Close() })
			}
			for _, tc := range []struct {
				name, channel, chat, user string
				wantReplies               int
			}{
				{"first group", "first", "-101", "10", 1},
				{"same group redelivery", "first", "-101", "10", 1},
				{"second group with same sender", "first", "-102", "10", 2},
				{"another channel in first group", "second", "-101", "10", 3},
				{"first private chat", "first", "", "10", 4},
				{"same private chat redelivery", "first", "", "10", 4},
				{"second private chat", "first", "", "11", 5},
			} {
				msg := &IncomingMessage{Platform: PlatformTelegram, ChatID: tc.chat, UserID: tc.user, MessageID: "42"}
				if err := svc.HandleMessage(t.Context(), msg, tc.channel); err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				if adapter.replies != tc.wantReplies {
					t.Fatalf("%s: sent %d replies, want %d", tc.name, adapter.replies, tc.wantReplies)
				}
			}
		})
	}
}
