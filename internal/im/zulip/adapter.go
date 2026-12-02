package zulip

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/gin-gonic/gin"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

var (
	_ im.Adapter      = (*Adapter)(nil)
	_ im.StreamSender = (*Adapter)(nil)
)

// Adapter receives the native Zulip webhook format. Attachments remain text links.
type Adapter struct {
	client *Client
	token  string
}

type webhookPayload struct {
	Token       string `json:"token"`
	BotEmail    string `json:"bot_email"`
	BotFullName string `json:"bot_full_name"`
	Data        string `json:"data"`
	Message     struct {
		ID               int64           `json:"id"`
		SenderID         int64           `json:"sender_id"`
		SenderEmail      string          `json:"sender_email"`
		SenderFullName   string          `json:"sender_full_name"`
		Type             string          `json:"type"`
		StreamID         int64           `json:"stream_id"`
		Subject          string          `json:"subject"`
		DisplayRecipient json.RawMessage `json:"display_recipient"`
	} `json:"message"`
}

// Platform identifies this adapter in the shared IM pipeline.
func (*Adapter) Platform() im.Platform { return im.PlatformZulip }

// HandleURLVerification returns false because Zulip has no URL challenge.
func (*Adapter) HandleURLVerification(*gin.Context) bool { return false }

// EndStream needs no separate API call after the final message edit.
func (*Adapter) EndStream(context.Context, *im.IncomingMessage, string) error { return nil }

func readPayload(c *gin.Context) (*webhookPayload, error) {
	im.LimitWebhookBody(c)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil, fmt.Errorf("read zulip callback: %w", err)
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
	var payload webhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("invalid zulip callback JSON")
	}
	return &payload, nil
}

// VerifyCallback checks the native callback secret and target bot identity.
func (a *Adapter) VerifyCallback(c *gin.Context) error {
	payload, err := readPayload(c)
	if err != nil {
		return err
	}
	if a.client == nil || a.token == "" || subtle.ConstantTimeCompare([]byte(payload.Token), []byte(a.token)) != 1 ||
		!strings.EqualFold(payload.BotEmail, a.client.email) {
		return fmt.Errorf("invalid zulip callback credentials")
	}
	return nil
}

// ParseCallback extracts raw text and preserves the channel/topic or DM recipients.
func (a *Adapter) ParseCallback(c *gin.Context) (*im.IncomingMessage, error) {
	payload, err := readPayload(c)
	if err != nil {
		return nil, err
	}
	if a.client == nil {
		return nil, fmt.Errorf("zulip adapter is not initialized")
	}
	m := payload.Message
	if strings.EqualFold(m.SenderEmail, a.client.email) || strings.TrimSpace(payload.Data) == "" {
		return nil, nil
	}
	if m.ID <= 0 || m.SenderID <= 0 {
		return nil, fmt.Errorf("zulip callback requires message and sender IDs")
	}
	content := strings.TrimSpace(payload.Data)
	if payload.BotFullName != "" {
		// Strip only the leading bot mention; literal mentions later in a
		// tutorial or quoted example must remain untouched.
		mention := regexp.MustCompile(`^@\*\*` + regexp.QuoteMeta(payload.BotFullName) + `(?:\|[0-9]+)?\*\*\s*`)
		content = strings.TrimSpace(mention.ReplaceAllString(content, ""))
	}
	if content == "" {
		return nil, nil
	}
	message := &im.IncomingMessage{
		Platform: im.PlatformZulip, MessageType: im.MessageTypeText,
		UserID: a.client.namespace() + ":" + strconv.FormatInt(m.SenderID, 10), UserName: m.SenderFullName,
		MessageID: "zulip:" + a.client.namespace() + ":" + strconv.FormatInt(m.ID, 10),
		Content:   content, Extra: map[string]string{},
	}
	switch m.Type {
	case "stream", "channel":
		if m.StreamID <= 0 {
			return nil, fmt.Errorf("zulip channel message requires a channel ID")
		}
		message.ChatType = im.ChatTypeGroup
		message.ChatID = a.client.namespace() + ":stream:" + strconv.FormatInt(m.StreamID, 10)
		// Zulip groups case variants into one topic; keep the original spelling for replies.
		topicKey := cases.Lower(language.Und).String(m.Subject)
		message.ThreadID = fmt.Sprintf("topic:%x", sha256.Sum256([]byte(topicKey)))
		message.Extra["stream_id"], message.Extra["topic"] = strconv.FormatInt(m.StreamID, 10), m.Subject
	case "private", "direct":
		var recipients []struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(m.DisplayRecipient, &recipients); err != nil || len(recipients) == 0 {
			return nil, fmt.Errorf("zulip direct message requires recipient IDs")
		}
		ids := []int64{m.SenderID}
		seen := map[int64]bool{m.SenderID: true}
		for _, recipient := range recipients {
			if recipient.ID <= 0 {
				return nil, fmt.Errorf("zulip direct message has an invalid recipient")
			}
			if !seen[recipient.ID] {
				ids = append(ids, recipient.ID)
				seen[recipient.ID] = true
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		encoded, _ := json.Marshal(ids)
		message.ChatType = im.ChatTypeDirect
		message.ChatID = fmt.Sprintf("%s:dm:%x", a.client.namespace(), sha256.Sum256(encoded))
		message.Extra["recipients"] = string(encoded)
	default:
		return nil, nil
	}
	return message, nil
}

// SendReply sends one completed answer to the original conversation.
func (a *Adapter) SendReply(ctx context.Context, incoming *im.IncomingMessage, reply *im.ReplyMessage) error {
	_, err := a.client.send(ctx, incoming, reply.Content)
	return err
}

// StartStream creates the replaceable reply and returns its server-assigned message ID.
func (a *Adapter) StartStream(ctx context.Context, incoming *im.IncomingMessage) (string, error) {
	return a.client.send(ctx, incoming, im.ThinkingPlaceholder(ctx))
}

// UpdateStreamContent replaces the reply with the complete accumulated text.
func (a *Adapter) UpdateStreamContent(ctx context.Context, _ *im.IncomingMessage, id, content string) error {
	if content == "" {
		return nil
	}
	return a.client.edit(ctx, id, content)
}

// FinalizeStream replaces the reply with the final answer.
func (a *Adapter) FinalizeStream(ctx context.Context, incoming *im.IncomingMessage, id, content string) error {
	return a.UpdateStreamContent(ctx, incoming, id, content)
}
