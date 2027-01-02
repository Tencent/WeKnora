package feishu

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/Tencent/WeKnora/internal/logger"
)

// quoteLookupTimeout caps how long a quoted-message lookup may take so a slow
// Feishu API call never stalls the incoming message pipeline.
const quoteLookupTimeout = 3 * time.Second

// quotedMessageFetcher is implemented by Adapter and consumed by LongConnClient
// so both webhook and WebSocket paths resolve quoted messages through the same
// code. It is deliberately narrow so test doubles can implement it easily.
type quotedMessageFetcher interface {
	FetchQuotedMessage(ctx context.Context, parentID, botOpenID string) *im.QuotedMessage
}

var _ quotedMessageFetcher = (*Adapter)(nil)

// FetchQuotedMessage resolves the message referenced by a Feishu "reply/quote"
// event (parent_id) via GET /open-apis/im/v1/messages/:message_id and builds an
// im.QuotedMessage for downstream prompt injection.
//
// The downstream chain (formatQuotedContext -> QARequest.QuotedContext -> LLM
// prompt) already exists in internal/im; this method only fills the adapter-side
// gap. Any failure returns nil and logs a warning — a missing quote must never
// block the incoming message.
//
// Required app scopes: im:message / im:message:readonly (and im:message.group_msg
// to read group messages). If the bot lacks permission, Feishu returns a non-zero
// code and this function degrades gracefully to nil.
func (a *Adapter) FetchQuotedMessage(ctx context.Context, parentID, botOpenID string) *im.QuotedMessage {
	if parentID == "" {
		return nil
	}
	if !feishuSafePathParam(parentID) {
		logger.Warnf(ctx, "[%s] invalid parent_id for quote lookup: %q", a.region.Label, parentID)
		return nil
	}

	lookupCtx, cancel := context.WithTimeout(ctx, quoteLookupTimeout)
	defer cancel()

	accessToken, err := a.getTenantAccessToken(lookupCtx)
	if err != nil {
		logger.Warnf(ctx, "[%s] quote lookup: get access token failed: parent_id=%s err=%v",
			a.region.Label, parentID, err)
		return nil
	}

	apiURL := a.api("/open-apis/im/v1/messages/%s?user_id_type=open_id", parentID)
	req, err := http.NewRequestWithContext(lookupCtx, http.MethodGet, apiURL, nil)
	if err != nil {
		logger.Warnf(ctx, "[%s] quote lookup: create request failed: parent_id=%s err=%v",
			a.region.Label, parentID, err)
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := httpClient.Do(req)
	if err != nil {
		logger.Warnf(ctx, "[%s] quote lookup: request failed: parent_id=%s err=%v",
			a.region.Label, parentID, err)
		return nil
	}
	defer func() { _ = resp.Body.Close() }()

	var result struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			Items []*fetchedFeishuMessage `json:"items"`
		} `json:"data"`
	}
	if err := im.DecodeIMResponse(resp.Body, &result); err != nil {
		logger.Warnf(ctx, "[%s] quote lookup: decode response failed: parent_id=%s err=%v",
			a.region.Label, parentID, err)
		return nil
	}
	if result.Code != 0 {
		logger.Warnf(ctx, "[%s] quote lookup: API error: parent_id=%s code=%d msg=%s",
			a.region.Label, parentID, result.Code, result.Msg)
		return nil
	}
	if len(result.Data.Items) == 0 {
		logger.Warnf(ctx, "[%s] quote lookup: no items returned: parent_id=%s", a.region.Label, parentID)
		return nil
	}

	quote := buildQuotedMessage(result.Data.Items[0], parentID, botOpenID)
	if quote != nil {
		logger.Infof(ctx, "[%s] Quote resolved: parent_id=%s sender=%s is_bot=%v content_len=%d non_text_type=%q",
			a.region.Label, parentID, quote.SenderID, quote.IsBotMessage, len(quote.Content), quote.NonTextType)
	}
	return quote
}

// fetchedFeishuMessage mirrors the subset of GET /im/v1/messages/:message_id's
// data.items[0] needed to construct a QuotedMessage.
type fetchedFeishuMessage struct {
	MessageID string `json:"message_id"`
	MsgType   string `json:"msg_type"`
	Body      struct {
		Content string `json:"content"`
	} `json:"body"`
	Sender struct {
		ID         string `json:"id"`
		IDType     string `json:"id_type"`
		SenderType string `json:"sender_type"`
	} `json:"sender"`
}

// buildQuotedMessage turns a fetched Feishu message into an im.QuotedMessage.
// Returns nil when the message carries neither text nor a usable type label.
func buildQuotedMessage(item *fetchedFeishuMessage, parentID, botOpenID string) *im.QuotedMessage {
	if item == nil {
		return nil
	}
	senderType := strings.ToLower(item.Sender.SenderType)
	isBot := senderType == "bot" || senderType == "app" || (botOpenID != "" && item.Sender.ID == botOpenID)
	content, nonTextType := extractQuotedFeishuContent(item.MsgType, item.Body.Content)
	if content == "" && nonTextType == "" {
		return nil
	}
	return &im.QuotedMessage{
		MessageID:    parentID,
		Content:      content,
		SenderID:     item.Sender.ID,
		IsBotMessage: isBot,
		NonTextType:  nonTextType,
	}
}

// extractQuotedFeishuContent returns (text, nonTextType). When text can be
// extracted, nonTextType is empty; otherwise content is empty and nonTextType
// records the original msg_type so downstream generates a safe LLM instruction
// instead of a hallucination-inducing placeholder (mirrors wecom/quote.go).
func extractQuotedFeishuContent(msgType, rawContent string) (string, string) {
	if rawContent == "" {
		return "", msgType
	}
	switch msgType {
	case "text":
		var textContent struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(rawContent), &textContent); err != nil {
			return "", msgType
		}
		text := strings.TrimSpace(textContent.Text)
		if text == "" {
			return "", msgType
		}
		return text, ""
	case "post":
		text := extractQuotedPostText(rawContent)
		if text == "" {
			return "", msgType
		}
		return text, ""
	case "interactive":
		// Card messages can carry text in markdown / lark_md elements; collect
		// those so quoting the bot's previous card answer still gives context.
		text := extractQuotedCardText(rawContent)
		if text == "" {
			return "", msgType
		}
		return text, ""
	default:
		// image, file, audio, video, sticker, etc. — no textual content.
		return "", msgType
	}
}

// extractQuotedPostText extracts plain text from a Feishu rich-text (post)
// payload: {"title":"...","content":[[{"tag":"text","text":"..."}, ...]]}.
func extractQuotedPostText(raw string) string {
	var post struct {
		Title   string              `json:"title"`
		Content [][]json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal([]byte(raw), &post); err != nil {
		return ""
	}
	var parts []string
	if post.Title != "" {
		parts = append(parts, post.Title)
	}
	for _, line := range post.Content {
		var sb strings.Builder
		for _, elem := range line {
			var tag struct {
				Tag  string `json:"tag"`
				Text string `json:"text"`
			}
			if err := json.Unmarshal(elem, &tag); err != nil {
				continue
			}
			switch tag.Tag {
			case "text", "a":
				sb.WriteString(tag.Text)
			}
		}
		if t := strings.TrimSpace(sb.String()); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

// extractQuotedCardText walks a card JSON tree and collects text-bearing fields
// (content, text, title) into a single string. Slightly noisy but bounded
// downstream by maxQuoteContentLength, and far more useful than discarding a
// quoted bot card entirely.
func extractQuotedCardText(raw string) string {
	var doc any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return ""
	}
	var parts []string
	collectCardText(doc, &parts)
	return strings.Join(parts, "\n")
}

func collectCardText(v any, parts *[]string) {
	switch node := v.(type) {
	case map[string]any:
		for _, key := range []string{"title", "content", "text"} {
			if s, ok := node[key].(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					*parts = append(*parts, s)
				}
			}
		}
		for k, child := range node {
			if k == "title" || k == "content" || k == "text" {
				if _, ok := child.(string); ok {
					continue
				}
			}
			collectCardText(child, parts)
		}
	case []any:
		for _, child := range node {
			collectCardText(child, parts)
		}
	}
}
