package feishu

import (
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/im"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

// renderTextMentions uses the event's mention metadata instead of sending
// Feishu's opaque placeholders to the agent. Only this app's own mention is
// removed from group messages; mentions of people and other bots are retained.
//
// Placeholders are replaced by exact key match against the mention metadata,
// never by a regex over the body text: a placeholder glued to body text
// without a separating space (e.g. `@_user_1` + `192.0.2.10`) must not have
// the body's leading digits mistaken for part of the key. Keys are processed
// longest-first so `@_user_1` never matches the prefix of `@_user_10`.
func renderTextMentions(
	content string, mentions []*larkim.MentionEvent, botOpenID string, chatType im.ChatType,
) string {
	if len(mentions) == 0 {
		if chatType == im.ChatTypeGroup {
			return stripLeadingMentionPlaceholders(content)
		}
		return content
	}

	keys := make([]string, 0, len(mentions))
	byKey := make(map[string]*larkim.MentionEvent, len(mentions))
	for _, mention := range mentions {
		if mention != nil && ptrStr(mention.Key) != "" {
			key := ptrStr(mention.Key)
			if _, ok := byKey[key]; !ok {
				keys = append(keys, key)
			}
			byKey[key] = mention
		}
	}
	slices.SortFunc(keys, func(a, b string) int { return len(b) - len(a) })
	for _, key := range keys {
		mention := byKey[key]
		if isOwnBotMention(mention, botOpenID, chatType) {
			content = replaceMentionKey(content, key, "", true)
		} else {
			name := ptrStr(mention.Name)
			if name == "" {
				name = "用户"
				if ptrStr(mention.MentionedType) == "bot" {
					name = "机器人"
				}
			}
			content = replaceMentionKey(content, key, "@"+name, false)
		}
	}
	return content
}

// replaceMentionKey replaces every occurrence of key with replacement. The
// mention metadata is authoritative: if key is listed in the event's
// mentions, an occurrence of it in the text is that mention, even when body
// text starting with a digit is glued to it (e.g. `@_user_1` +
// `192.0.2.10`). Keys are processed longest-first by the caller, so
// `@_user_1` never matches the prefix of a longer listed key such as
// `@_user_10`. When swallowSpace is true (an own-bot mention removed
// entirely), one space following the key is consumed as well; otherwise the
// space is kept so the rendered name stays separated from the following text.
func replaceMentionKey(content, key, replacement string, swallowSpace bool) string {
	var b strings.Builder
	b.Grow(len(content))
	for {
		idx := strings.Index(content, key)
		if idx < 0 {
			b.WriteString(content)
			return b.String()
		}
		end := idx + len(key)
		b.WriteString(content[:idx])
		b.WriteString(replacement)
		content = content[end:]
		if swallowSpace && strings.HasPrefix(content, " ") {
			content = content[1:]
		}
	}
}

func renderPostMention(userID string, mentions []*larkim.MentionEvent, botOpenID string, chatType im.ChatType) string {
	if userID == "all" {
		return "@所有人"
	}
	if len(mentions) == 0 {
		return ""
	}
	for _, mention := range mentions {
		if mention == nil || mention.Id == nil || ptrStr(mention.Id.OpenId) != userID {
			continue
		}
		if isOwnBotMention(mention, botOpenID, chatType) {
			return ""
		}
		if name := ptrStr(mention.Name); name != "" {
			return "@" + name
		}
		return "@用户"
	}
	return "@用户"
}

func isOwnBotMention(mention *larkim.MentionEvent, botOpenID string, chatType im.ChatType) bool {
	return chatType == im.ChatTypeGroup && botOpenID != "" && mention.Id != nil &&
		ptrStr(mention.MentionedType) == "bot" && ptrStr(mention.Id.OpenId) == botOpenID
}

// stripLeadingMentionPlaceholders removes leading `@_user_<digits>` tokens
// when no mention metadata is available to resolve them. A token is only
// stripped when its boundary is unambiguous: the digit run must be followed
// by a space, the end of the string, or another `@_user_` placeholder.
// Anything else (e.g. `@_user_1192.0.2.10`, where the digits may belong to
// the body text such as an IP address) is left untouched so the body is
// never corrupted.
func stripLeadingMentionPlaceholders(content string) string {
	for strings.HasPrefix(content, "@_user_") {
		rest := content[len("@_user_"):]
		digits := 0
		for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
			digits++
		}
		if digits == 0 {
			break
		}
		after := rest[digits:]
		switch {
		case after == "":
			return ""
		case after[0] == ' ':
			content = after[1:]
		case strings.HasPrefix(after, "@_user_"):
			content = after
		default:
			return content
		}
	}
	return content
}
