package feishu

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestRenderTextMentions(t *testing.T) {
	botMention := func(key string) *larkim.MentionEvent {
		return &larkim.MentionEvent{
			Key:           stringPtr(key),
			Name:          stringPtr("WeKnora"),
			MentionedType: stringPtr("bot"),
			Id:            &larkim.UserId{OpenId: stringPtr("ou_bot")},
		}
	}
	personMention := func(key, name string) *larkim.MentionEvent {
		return &larkim.MentionEvent{
			Key:  stringPtr(key),
			Name: stringPtr(name),
			Id:   &larkim.UserId{OpenId: stringPtr("ou_person")},
		}
	}

	tests := []struct {
		name      string
		content   string
		mentions  []*larkim.MentionEvent
		botOpenID string
		chatType  im.ChatType
		want      string
	}{
		{
			name:      "issue 6267: bot placeholder glued to IP address keeps the IP intact",
			content:   "@_user_1192.0.2.10 这台服务器的信息",
			mentions:  []*larkim.MentionEvent{botMention("@_user_1")},
			botOpenID: "ou_bot",
			chatType:  im.ChatTypeGroup,
			want:      "192.0.2.10 这台服务器的信息",
		},
		{
			name:      "person placeholder glued to digits keeps the digits",
			content:   "@_user_1192.0.2.10 这台服务器的信息",
			mentions:  []*larkim.MentionEvent{personMention("@_user_1", "王五")},
			botOpenID: "ou_bot",
			chatType:  im.ChatTypeDirect,
			want:      "@王五192.0.2.10 这台服务器的信息",
		},
		{
			name:      "longer key wins over its prefix",
			content:   "@_user_10 你好",
			mentions:  []*larkim.MentionEvent{personMention("@_user_1", "王五"), personMention("@_user_10", "赵六")},
			botOpenID: "ou_bot",
			chatType:  im.ChatTypeDirect,
			want:      "@赵六 你好",
		},
		{
			name:      "shorter key still resolves when it is the whole token",
			content:   "@_user_1 你好",
			mentions:  []*larkim.MentionEvent{personMention("@_user_1", "王五"), personMention("@_user_10", "赵六")},
			botOpenID: "ou_bot",
			chatType:  im.ChatTypeDirect,
			want:      "@王五 你好",
		},
		{
			// The mentions list is authoritative: it says only @_user_1 was
			// mentioned, so the text's "@_user_10" is that mention glued to
			// body text starting with "0", not an unknown longer key.
			name:      "known key glued to a leading body digit is still that key",
			content:   "@_user_10 你好",
			mentions:  []*larkim.MentionEvent{personMention("@_user_1", "王五")},
			botOpenID: "ou_bot",
			chatType:  im.ChatTypeDirect,
			want:      "@王五0 你好",
		},
		{
			name:      "unknown placeholder is left untouched",
			content:   "@_user_9 你好",
			mentions:  []*larkim.MentionEvent{personMention("@_user_1", "王五")},
			botOpenID: "ou_bot",
			chatType:  im.ChatTypeDirect,
			want:      "@_user_9 你好",
		},
		{
			name:      "person mention with separating space keeps the space",
			content:   "@_user_1 能获取到信息吗？",
			mentions:  []*larkim.MentionEvent{personMention("@_user_1", "李朝盛")},
			botOpenID: "ou_bot",
			chatType:  im.ChatTypeDirect,
			want:      "@李朝盛 能获取到信息吗？",
		},
		{
			name:      "bot mention with separating space is removed with the space",
			content:   "@_user_1 hello",
			mentions:  []*larkim.MentionEvent{botMention("@_user_1")},
			botOpenID: "ou_bot",
			chatType:  im.ChatTypeGroup,
			want:      "hello",
		},
		{
			name:      "person before the bot is retained",
			content:   "@_user_1 @_user_2 请查询",
			mentions:  []*larkim.MentionEvent{personMention("@_user_1", "王五"), botMention("@_user_2")},
			botOpenID: "ou_bot",
			chatType:  im.ChatTypeGroup,
			want:      "@王五 请查询",
		},
		{
			name:      "mid-text person mention resolves",
			content:   "请问 @_user_1 在吗",
			mentions:  []*larkim.MentionEvent{personMention("@_user_1", "王五")},
			botOpenID: "ou_bot",
			chatType:  im.ChatTypeDirect,
			want:      "请问 @王五 在吗",
		},
		{
			name:      "repeated placeholder resolves every occurrence",
			content:   "@_user_1 你好 @_user_1 再见",
			mentions:  []*larkim.MentionEvent{personMention("@_user_1", "王五")},
			botOpenID: "ou_bot",
			chatType:  im.ChatTypeDirect,
			want:      "@王五 你好 @王五 再见",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := renderTextMentions(tt.content, tt.mentions, tt.botOpenID, tt.chatType); got != tt.want {
				t.Fatalf("renderTextMentions() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStripLeadingMentionPlaceholders(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "single placeholder with space", content: "@_user_1 hello", want: "hello"},
		{name: "placeholder alone", content: "@_user_1", want: ""},
		{name: "two placeholders with spaces", content: "@_user_1 @_user_2 hello", want: "hello"},
		{name: "two placeholders glued together", content: "@_user_1@_user_2 hello", want: "hello"},
		{
			name:    "glued IP address is kept, placeholder is not stripped",
			content: "@_user_1192.0.2.10 这台服务器的信息",
			want:    "@_user_1192.0.2.10 这台服务器的信息",
		},
		{name: "glued CJK text is kept", content: "@_user_1你好", want: "@_user_1你好"},
		{name: "no leading placeholder", content: "hello @_user_1", want: "hello @_user_1"},
		{name: "plain text", content: "hello", want: "hello"},
		{name: "empty", content: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stripLeadingMentionPlaceholders(tt.content); got != tt.want {
				t.Fatalf("stripLeadingMentionPlaceholders() = %q, want %q", got, tt.want)
			}
		})
	}
}
