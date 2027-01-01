package telegram

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/Tencent/WeKnora/internal/logger"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// Compile-time checks.
var (
	_ im.Adapter        = (*Adapter)(nil)
	_ im.StreamSender   = (*Adapter)(nil)
	_ im.FileDownloader = (*Adapter)(nil)
)

// Adapter implements im.Adapter for Telegram Bot API.
type Adapter struct {
	botToken    string
	secretToken string // required for webhook verification, unused by long polling
	client      *LongConnClient
}

// NewWebhookAdapter creates a Telegram adapter for webhook mode.
func NewWebhookAdapter(botToken, secretToken string) *Adapter {
	startStreamReaper()
	return &Adapter{
		botToken:    botToken,
		secretToken: secretToken,
	}
}

// NewAdapter creates a Telegram adapter backed by a long-polling client.
func NewAdapter(client *LongConnClient, botToken string) *Adapter {
	startStreamReaper()
	return &Adapter{
		botToken: botToken,
		client:   client,
	}
}

func (a *Adapter) Platform() im.Platform {
	return im.PlatformTelegram
}

func (a *Adapter) HandleURLVerification(c *gin.Context) bool {
	return false // Telegram does not require URL verification challenges.
}

func (a *Adapter) VerifyCallback(c *gin.Context) error {
	if strings.TrimSpace(a.secretToken) == "" {
		return fmt.Errorf("webhook verification secret is required")
	}
	token := c.GetHeader("X-Telegram-Bot-Api-Secret-Token")
	if subtle.ConstantTimeCompare([]byte(token), []byte(a.secretToken)) != 1 {
		return fmt.Errorf("invalid secret token")
	}
	return nil
}

// telegramUpdate represents an incoming Telegram update (subset of fields).
type telegramUpdate struct {
	UpdateID int          `json:"update_id"`
	Message  *telegramMsg `json:"message"`
}

type telegramMsg struct {
	MessageID       int             `json:"message_id"`
	MessageThreadID int             `json:"message_thread_id"`
	IsTopicMessage  bool            `json:"is_topic_message"`
	From            *telegramUser   `json:"from"`
	Chat            telegramChat    `json:"chat"`
	Text            string          `json:"text"`
	Caption         string          `json:"caption"`
	Document        *telegramDoc    `json:"document"`
	Photo           []telegramPhoto `json:"photo"`
}

type telegramUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type telegramChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // "private", "group", "supergroup", "channel"
}

type telegramDoc struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	FileSize int64  `json:"file_size"`
	MimeType string `json:"mime_type"`
}

type telegramPhoto struct {
	FileID   string `json:"file_id"`
	FileSize int    `json:"file_size"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

func (a *Adapter) ParseCallback(c *gin.Context) (*im.IncomingMessage, error) {
	im.LimitWebhookBody(c)
	bodyBytes, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))

	var update telegramUpdate
	if err := json.Unmarshal(bodyBytes, &update); err != nil {
		return nil, fmt.Errorf("parse update: %w", err)
	}

	return parseUpdate(&update), nil
}

func parseUpdate(update *telegramUpdate) *im.IncomingMessage {
	if update.Message == nil {
		return nil
	}
	return parseTelegramMessage(update.Message)
}

func parseTelegramMessage(msg *telegramMsg) *im.IncomingMessage {
	if msg == nil {
		return nil
	}

	chatType := im.ChatTypeDirect
	chatID := ""
	if msg.Chat.Type == "group" || msg.Chat.Type == "supergroup" {
		chatType = im.ChatTypeGroup
		chatID = fmt.Sprintf("%d", msg.Chat.ID)
	}

	userID := ""
	userName := ""
	if msg.From != nil {
		userID = fmt.Sprintf("%d", msg.From.ID)
		userName = strings.TrimSpace(msg.From.FirstName + " " + msg.From.LastName)
		if userName == "" {
			userName = msg.From.Username
		}
	}

	// message_thread_id names a forum topic only when is_topic_message is set.
	// A reply in a group without topics carries the id of its reply chain
	// there, and sending to that id fails with "message thread not found".
	threadID := ""
	if msg.IsTopicMessage && msg.MessageThreadID != 0 {
		threadID = fmt.Sprintf("%d", msg.MessageThreadID)
	}

	// A photo or document has no text; what the user wrote with it is the
	// caption.
	text := msg.Text
	if text == "" {
		text = msg.Caption
	}

	incoming := &im.IncomingMessage{
		Platform:    im.PlatformTelegram,
		UserID:      userID,
		UserName:    userName,
		ChatID:      chatID,
		ChatType:    chatType,
		MessageID:   fmt.Sprintf("%d", msg.MessageID),
		ThreadID:    threadID,
		MessageType: im.MessageTypeText,
		Content:     text,
	}

	if chatType == im.ChatTypeGroup {
		incoming.Content = stripGroupAddressing(text)
	}

	// Handle document
	if msg.Document != nil {
		incoming.MessageType = im.MessageTypeFile
		incoming.FileKey = msg.Document.FileID
		incoming.FileName = msg.Document.FileName
		incoming.FileSize = msg.Document.FileSize
	}

	// Handle photo (use the largest photo)
	if len(msg.Photo) > 0 {
		largest := msg.Photo[len(msg.Photo)-1]
		incoming.MessageType = im.MessageTypeImage
		incoming.FileKey = largest.FileID
		incoming.FileName = "photo.jpg"
		incoming.FileSize = int64(largest.FileSize)
	}

	return incoming
}

// addressedCommandRe matches a bot command with the bot's name attached, the
// form Telegram clients send in a group: "/command@botname".
var addressedCommandRe = regexp.MustCompile(`^(/[A-Za-z0-9_]+)@[A-Za-z0-9_]+$`)

// stripGroupAddressing removes the way a group message addresses the bot and
// keeps what was said to it: "@botname question" becomes "question" and
// "/command@botname args" becomes "/command args".
func stripGroupAddressing(text string) string {
	content := strings.TrimSpace(text)
	first, rest := content, ""
	if idx := strings.IndexFunc(content, unicode.IsSpace); idx > 0 {
		first, rest = content[:idx], strings.TrimSpace(content[idx:])
	}
	if m := addressedCommandRe.FindStringSubmatch(first); m != nil {
		return strings.TrimSpace(m[1] + " " + rest)
	}
	if rest != "" && strings.Contains(first, "@") {
		return rest
	}
	return content
}

// resolveChatID returns ChatID if set, otherwise falls back to UserID (for direct messages).
func resolveChatID(incoming *im.IncomingMessage) string {
	if incoming.ChatID != "" {
		return incoming.ChatID
	}
	return incoming.UserID
}

// ── Send reply ──

func (a *Adapter) SendReply(ctx context.Context, incoming *im.IncomingMessage, reply *im.ReplyMessage) error {
	chatID := resolveChatID(incoming)
	text := im.FormatIMDisplayContent(reply.Content, im.StreamDisplayFinal)

	for _, part := range splitMessageText(text) {
		if err := a.sendMessage(ctx, chatID, incoming.ThreadID, part); err != nil {
			return err
		}
	}
	return nil
}

// maxMessageUnits is the Bot API limit on the text of sendMessage and
// editMessageText: "1-4096 characters after entities parsing". It is counted
// here in UTF-16 code units, the unit of the API's entity offsets; a text never
// has fewer of them than code points, so a part fits under either reading. The
// text before parsing is never shorter than after.
const maxMessageUnits = 4096

// splitMessageText cuts text into parts of at most maxMessageUnits, at a rune
// boundary and at a line break when one falls in the second half of a part.
// The parts joined together are the text again.
func splitMessageText(text string) []string {
	var parts []string
	for {
		cut, units := 0, 0
		for i, r := range text {
			if units += utf16.RuneLen(r); units > maxMessageUnits {
				cut = i
				break
			}
		}
		if cut == 0 {
			return append(parts, text)
		}
		if newline := strings.LastIndexByte(text[:cut], '\n'); newline >= cut/2 {
			cut = newline + 1
		}
		parts = append(parts, text[:cut])
		text = text[cut:]
	}
}

// sendMessage sends one message. A part of a split answer can end inside a
// Markdown entity, which Telegram rejects, so it is retried as plain text.
func (a *Adapter) sendMessage(ctx context.Context, chatID, threadID, text string) error {
	body := map[string]interface{}{
		"chat_id":    chatID,
		"text":       text,
		"parse_mode": "Markdown",
	}
	if threadID != "" {
		if tid, err := strconv.Atoi(threadID); err == nil {
			body["message_thread_id"] = tid
		}
	}
	err := a.callAPI(ctx, "sendMessage", body)
	if err != nil {
		logger.Warnf(ctx, "[Telegram] Markdown send failed, retrying plain: %v", err)
		delete(body, "parse_mode")
		err = a.callAPI(ctx, "sendMessage", body)
	}
	return err
}

func (a *Adapter) editMessage(ctx context.Context, chatID, messageID, text, parseMode string) error {
	body := map[string]interface{}{
		"chat_id":    chatID,
		"message_id": json.Number(messageID),
		"text":       text,
	}
	if parseMode != "" {
		body["parse_mode"] = parseMode
	}
	return a.callAPI(ctx, "editMessageText", body)
}

// httpClient is a shared HTTP client with a reasonable timeout for Telegram API calls.
var httpClient = secutils.NewSSRFSafeHTTPClient(secutils.SSRFSafeHTTPClientConfig{
	Timeout:      15 * time.Second,
	MaxRedirects: 5,
})

// callAPI calls the Telegram Bot API, discarding the result.
func (a *Adapter) callAPI(ctx context.Context, method string, body interface{}) error {
	return a.callAPIWithResult(ctx, method, body, nil)
}

// callAPIWithResult calls the Telegram Bot API and optionally decodes the result field.
func (a *Adapter) callAPIWithResult(ctx context.Context, method string, body interface{}, result interface{}) error {
	url := fmt.Sprintf("https://api.telegram.org/bot%s/%s", a.botToken, method)

	jsonBody, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(jsonBody))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("do request: %w", err)
	}
	defer resp.Body.Close()

	// A failed call carries error_code and description and no result.
	var apiResp struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
	}
	if err := im.DecodeIMResponse(resp.Body, &apiResp); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	if !apiResp.OK {
		return fmt.Errorf("telegram API %s failed (%d): %s", method, apiResp.ErrorCode, apiResp.Description)
	}
	if result != nil {
		if err := json.Unmarshal(apiResp.Result, result); err != nil {
			return fmt.Errorf("decode result: %w", err)
		}
	}
	return nil
}

// ── StreamSender implementation (edit message in-place) ──

// minEditInterval is the minimum time between consecutive editMessageText calls
// to avoid hitting Telegram's rate limit (~30 msg/sec global, ~20 edit/min per chat).
const minEditInterval = 500 * time.Millisecond

type streamState struct {
	mu        sync.Mutex
	content   strings.Builder
	msgID     string // Telegram message ID of the "thinking" message
	chatID    string
	lastEdit  time.Time // last successful editMessageText timestamp
	createdAt time.Time // for orphan stream detection
}

const (
	streamOrphanTTL      = 5 * time.Minute
	streamReaperInterval = 1 * time.Minute
)

var (
	streamsMu       sync.Mutex
	streams         = map[string]*streamState{}
	startReaperOnce sync.Once
	reaperStopCh    = make(chan struct{})
)

// startStreamReaper starts a background goroutine (once) that periodically
// removes orphaned stream entries. This prevents memory leaks when EndStream
// is never called due to panics or pipeline errors.
func startStreamReaper() {
	startReaperOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(streamReaperInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					cutoff := time.Now().Add(-streamOrphanTTL)
					streamsMu.Lock()
					for id, state := range streams {
						if state.createdAt.Before(cutoff) {
							delete(streams, id)
						}
					}
					streamsMu.Unlock()
				case <-reaperStopCh:
					return
				}
			}
		}()
	})
}

func (a *Adapter) StartStream(ctx context.Context, incoming *im.IncomingMessage) (string, error) {
	chatID := resolveChatID(incoming)

	// Send initial "thinking" message
	body := map[string]interface{}{
		"chat_id": chatID,
		"text":    im.ThinkingPlaceholder(ctx),
	}
	if incoming.ThreadID != "" {
		if tid, err := strconv.Atoi(incoming.ThreadID); err == nil {
			body["message_thread_id"] = tid
		}
	}
	var sentMsg struct {
		MessageID int `json:"message_id"`
	}
	if err := a.callAPIWithResult(ctx, "sendMessage", body, &sentMsg); err != nil {
		return "", fmt.Errorf("telegram start stream: %w", err)
	}

	msgID := fmt.Sprintf("%d", sentMsg.MessageID)
	streamID := fmt.Sprintf("%s:%s", chatID, msgID)

	streamsMu.Lock()
	streams[streamID] = &streamState{
		msgID:     msgID,
		chatID:    chatID,
		createdAt: time.Now(),
	}
	streamsMu.Unlock()

	logger.Infof(ctx, "[Telegram] Streaming started: stream_id=%s", streamID)
	return streamID, nil
}

func (a *Adapter) UpdateStreamContent(ctx context.Context, incoming *im.IncomingMessage, streamID string, fullContent string) error {
	if fullContent == "" {
		return nil
	}

	streamsMu.Lock()
	state, ok := streams[streamID]
	streamsMu.Unlock()
	if !ok {
		return fmt.Errorf("unknown stream ID: %s", streamID)
	}

	state.mu.Lock()
	if time.Since(state.lastEdit) < minEditInterval {
		state.content.Reset()
		state.content.WriteString(fullContent)
		state.mu.Unlock()
		return nil
	}
	state.content.Reset()
	state.content.WriteString(fullContent)
	chatID := state.chatID
	msgID := state.msgID
	state.lastEdit = time.Now()
	state.mu.Unlock()

	if err := a.editMessage(ctx, chatID, msgID, fullContent, ""); err != nil {
		logger.Warnf(ctx, "[Telegram] Failed to update stream content: %v", err)
	}
	return nil
}

func (a *Adapter) FinalizeStream(ctx context.Context, incoming *im.IncomingMessage, streamID string, finalContent string) error {
	streamsMu.Lock()
	state, ok := streams[streamID]
	streamsMu.Unlock()
	if !ok {
		return fmt.Errorf("unknown stream ID: %s", streamID)
	}

	state.mu.Lock()
	state.content.Reset()
	state.content.WriteString(finalContent)
	chatID := state.chatID
	msgID := state.msgID
	state.mu.Unlock()

	// The placeholder holds the first part of an answer over the message
	// limit; the rest follows as new messages.
	parts := splitMessageText(finalContent)
	if err := a.editMessage(ctx, chatID, msgID, parts[0], "Markdown"); err != nil {
		logger.Warnf(ctx, "[Telegram] Markdown finalize failed, retrying plain: %v", err)
		if retryErr := a.editMessage(ctx, chatID, msgID, parts[0], ""); retryErr != nil {
			logger.Warnf(ctx, "[Telegram] Failed to finalize stream: %v", retryErr)
			// Report the failure so the IM service resends the whole answer
			// as a message. An edit Telegram rejects only because the text is
			// already there has still delivered it.
			if !isMessageNotModified(retryErr) {
				return fmt.Errorf("telegram finalize stream: %w", retryErr)
			}
		}
	}
	for _, part := range parts[1:] {
		if strings.TrimSpace(part) == "" {
			continue // Telegram rejects a message with no text
		}
		if err := a.sendMessage(ctx, chatID, incoming.ThreadID, part); err != nil {
			return fmt.Errorf("telegram finalize stream: %w", err)
		}
	}
	return nil
}

// isMessageNotModified reports whether Telegram rejected an edit because the
// message already holds that text, which means the text is delivered.
func isMessageNotModified(err error) bool {
	return err != nil && strings.Contains(err.Error(), "message is not modified")
}

func (a *Adapter) SendStreamChunk(ctx context.Context, incoming *im.IncomingMessage, streamID string, content string) error {
	return a.UpdateStreamContent(ctx, incoming, streamID, content)
}

func (a *Adapter) EndStream(ctx context.Context, incoming *im.IncomingMessage, streamID string) error {
	streamsMu.Lock()
	_, ok := streams[streamID]
	delete(streams, streamID)
	streamsMu.Unlock()

	if !ok {
		return nil
	}

	logger.Infof(ctx, "[Telegram] Streaming ended: stream_id=%s", streamID)
	return nil
}

// ── FileDownloader implementation ──

func (a *Adapter) DownloadFile(ctx context.Context, msg *im.IncomingMessage) (io.ReadCloser, string, error) {
	if msg.FileKey == "" {
		return nil, "", fmt.Errorf("file_key is required")
	}

	// Get file path via getFile API
	var fileInfo struct {
		FilePath string `json:"file_path"`
		FileSize int64  `json:"file_size"`
	}
	if err := a.callAPIWithResult(ctx, "getFile", map[string]string{"file_id": msg.FileKey}, &fileInfo); err != nil {
		return nil, "", fmt.Errorf("get file info: %w", err)
	}

	// Download the file
	downloadURL := fmt.Sprintf("https://api.telegram.org/file/bot%s/%s", a.botToken, fileInfo.FilePath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("create download request: %w", err)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("download file: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, "", fmt.Errorf("download failed with status %d", resp.StatusCode)
	}

	return resp.Body, msg.FileName, nil
}
