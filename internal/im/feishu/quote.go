package feishu

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Tencent/WeKnora/internal/im"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

// Only parent_id identifies the message being quoted. root_id can refer to a
// different message in the thread. Keep the raw chat ID even for direct chats.
func quotedParent(parentID, chatID string) *im.QuotedMessage {
	if parentID == "" {
		return nil
	}
	return &im.QuotedMessage{MessageID: parentID, ChatID: chatID}
}

// ResolveQuotedAttachment fetches the parent metadata using the same region,
// proxy and tenant token as DownloadFile. It never follows nested quotes.
func (a *Adapter) ResolveQuotedAttachment(ctx context.Context, quote *im.QuotedMessage) (*im.IncomingMessage, error) {
	if !feishuSafePathParam(quote.MessageID) || quote.ChatID == "" {
		return nil, fmt.Errorf("invalid quoted message or chat ID")
	}
	token, err := a.getTenantAccessToken(ctx)
	if err != nil {
		return nil, fmt.Errorf("get access token: %w", err)
	}
	url := a.api("/open-apis/im/v1/messages/%s", quote.MessageID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get quoted message: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get quoted message: status=%d", resp.StatusCode)
	}
	var result larkim.GetMessageResp
	if err := im.DecodeIMResponse(resp.Body, &result); err != nil {
		return nil, fmt.Errorf("decode quoted message: %w", err)
	}
	if !result.Success() || result.Data == nil {
		return nil, fmt.Errorf("get quoted message: code=%d", result.Code)
	}
	// Merged forwards can include other messages in items. Never use one of
	// those resources in place of the requested parent.
	for _, item := range result.Data.Items {
		if item == nil || ptrStr(item.MessageId) != quote.MessageID || ptrStr(item.ChatId) != quote.ChatID {
			continue
		}
		if (item.Deleted != nil && *item.Deleted) || item.Body == nil {
			break
		}
		event := &larkim.EventMessage{Content: item.Body.Content}
		var attachment *im.IncomingMessage
		switch ptrStr(item.MsgType) {
		case "file":
			attachment = convertFileEvent(a.region, event, "", quote.ChatID, "", quote.MessageID)
		case "image":
			attachment = convertImageEvent(a.region, event, "", quote.ChatID, "", quote.MessageID)
		default:
			return nil, nil
		}
		if attachment == nil {
			return nil, fmt.Errorf("invalid quoted attachment content")
		}
		return attachment, nil
	}
	return nil, fmt.Errorf("quoted message unavailable in this chat")
}
