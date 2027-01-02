package im

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

type attachmentTestAdapter struct {
	*lifecycleTestAdapter
	content  []byte
	fileName string
}

func (a *attachmentTestAdapter) DownloadFile(context.Context, *IncomingMessage) (io.ReadCloser, string, error) {
	return io.NopCloser(bytes.NewReader(a.content)), a.fileName, nil
}

type quotedFileAdapter struct {
	*attachmentTestAdapter
	downloadID string
	lookupErr  error
}

func (a *quotedFileAdapter) ResolveQuotedAttachment(_ context.Context, quote *QuotedMessage) (*IncomingMessage, error) {
	if a.lookupErr != nil {
		return nil, a.lookupErr
	}
	return &IncomingMessage{MessageType: MessageTypeFile, MessageID: quote.MessageID, FileKey: "file_1"}, nil
}

func (a *quotedFileAdapter) DownloadFile(ctx context.Context, msg *IncomingMessage) (io.ReadCloser, string, error) {
	a.downloadID = msg.MessageID
	return a.attachmentTestAdapter.DownloadFile(ctx, msg)
}

func TestPrepareIMAttachmentsQuotedFile(t *testing.T) {
	adapter := &quotedFileAdapter{attachmentTestAdapter: &attachmentTestAdapter{
		content: []byte("quarterly report"), fileName: "report.txt",
	}}
	msg := &IncomingMessage{
		MessageType: MessageTypeText, MessageID: "reply", Content: "summarize",
		Quote: &QuotedMessage{MessageID: "parent"},
	}
	files, _, save, err := (&Service{}).prepareIMAttachments(t.Context(), msg, adapter)
	if err != nil || len(files) != 1 || files[0].Content != "quarterly report" {
		t.Fatalf("quoted file missing from QA: files=%+v, err=%v", files, err)
	}
	if adapter.downloadID != "parent" || msg.MessageID != "reply" || msg.Content != "summarize" {
		t.Fatalf("downloaded from %q, reply=%+v", adapter.downloadID, msg)
	}
	if save != nil || formatQuotedContext(msg.Quote) != "" {
		t.Fatal("a quoted file should neither be re-imported nor described as unavailable")
	}

	// An @mention without a caption can still reference a usable attachment.
	msg.Content = ""
	files, _, _, err = (&Service{}).prepareIMAttachments(t.Context(), msg, adapter)
	if err != nil || len(files) != 1 || msg.Content == "" {
		t.Fatalf("bare mention lost its attachment: files=%+v, msg=%+v, err=%v", files, msg, err)
	}

	adapter.lookupErr = io.EOF
	adapter.downloadID = ""
	msg.Content = "summarize"
	files, _, _, err = (&Service{}).prepareIMAttachments(t.Context(), msg, adapter)
	if err != nil || len(files) != 0 || adapter.downloadID != "" ||
		!strings.Contains(formatQuotedContext(msg.Quote), "无法读取") {
		t.Fatalf("expected QA with a missing-quote hint, got files=%+v, quote=%+v, err=%v", files, msg.Quote, err)
	}
	msg.Content = ""
	if _, _, _, err := (&Service{}).prepareIMAttachments(t.Context(), msg, adapter); err == nil {
		t.Fatal("a bare mention of an unreadable attachment must not start QA with an empty question")
	}
}

func TestQuotedFileReadFailure(t *testing.T) {
	// Lookup succeeds, but a file without an extension cannot be parsed.
	adapter := &quotedFileAdapter{attachmentTestAdapter: &attachmentTestAdapter{fileName: "report"}}
	msg := &IncomingMessage{
		MessageType: MessageTypeText, Content: "summarize", Quote: &QuotedMessage{MessageID: "parent"},
	}
	files, images, save, err := (&Service{}).prepareIMAttachments(t.Context(), msg, adapter)
	if err != nil || len(files) != 0 || len(images) != 0 || save != nil || !msg.Quote.Unavailable ||
		msg.Content != "summarize" || adapter.downloadID != "parent" {
		t.Errorf("expected question without attachment: msg=%+v, err=%v", msg, err)
	}
	msg.Content = ""
	msg.Quote = &QuotedMessage{MessageID: "parent"}
	if _, _, _, err := (&Service{}).prepareIMAttachments(t.Context(), msg, adapter); err == nil || msg.Content != "" {
		t.Errorf("failed read must not synthesize a question: msg=%+v, err=%v", msg, err)
	}
}

type textParentAdapter struct{ *fullOutputAdapter }

func (*textParentAdapter) ResolveQuotedAttachment(context.Context, *QuotedMessage) (*IncomingMessage, error) {
	return nil, nil
}

func TestQuotedTextBareMention(t *testing.T) {
	s, adapter, _, _ := newFullOutputHarness("unexpected QA")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	msg := &IncomingMessage{MessageType: MessageTypeText, Quote: &QuotedMessage{MessageID: "parent"}}
	want, _ := emptyIncomingMessageReply(msg)
	s.executeQARequest(&qaRequest{
		ctx: ctx, cancel: cancel, msg: msg, adapter: &textParentAdapter{adapter},
		channel: &IMChannel{}, session: &types.Session{ID: "session"},
	})
	if adapter.plainReplies != 1 || adapter.plainContent != want {
		t.Fatalf("expected the empty message hint, got %q", adapter.plainContent)
	}
}

func TestFileMessageQAContent(t *testing.T) {
	tests := []struct {
		name string
		msg  *IncomingMessage
		want string
	}{
		{
			name: "preserves caption",
			msg:  &IncomingMessage{Content: "请总结这个文件", FileName: "report.pdf"},
			want: "请总结这个文件",
		},
		{
			name: "builds query for file-only event",
			msg:  &IncomingMessage{FileName: "report.pdf"},
			want: "我上传了文件「report.pdf」。请确认已收到，并告知我接下来可以如何协助。",
		},
		{
			name: "uses safe name when platform omits filename",
			msg:  &IncomingMessage{},
			want: "我上传了文件「未命名文件」。请确认已收到，并告知我接下来可以如何协助。",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fileMessageQAContent(tt.msg); got != tt.want {
				t.Errorf("fileMessageQAContent() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEmptyIncomingMessageReply(t *testing.T) {
	tests := []struct {
		name      string
		msg       *IncomingMessage
		wantEmpty bool
		wantHint  string
	}{
		{
			name:      "text content is accepted",
			msg:       &IncomingMessage{MessageType: MessageTypeText, Content: " hello "},
			wantEmpty: false,
		},
		{
			name:      "blank text is rejected",
			msg:       &IncomingMessage{MessageType: MessageTypeText, Content: " \n\t "},
			wantEmpty: true,
			wantHint:  "未能识别这条消息中的文字内容。请改用纯文本发送；图片或文件请单独发送。",
		},
		{
			name:      "image without caption is accepted before QA content fill",
			msg:       &IncomingMessage{MessageType: MessageTypeImage, FileKey: "pic-1", FileName: "pic-1.png"},
			wantEmpty: false,
		},
		{
			name:      "file without caption is accepted before QA content fill",
			msg:       &IncomingMessage{MessageType: MessageTypeFile, FileKey: "file-1", FileName: "spec.pdf"},
			wantEmpty: false,
		},
		{
			name:      "file key is treated as an attachment even if type stays text",
			msg:       &IncomingMessage{MessageType: MessageTypeText, FileKey: "pic-1"},
			wantEmpty: false,
		},
		{
			name: "audio without recognition uses a voice-specific hint",
			msg: &IncomingMessage{
				MessageType: MessageTypeText,
				Extra:       map[string]string{"raw_msgtype": "audio"},
			},
			wantEmpty: true,
			wantHint:  "未能识别这条语音中的文字内容。请改用纯文本发送，或再说一遍。",
		},
		{
			name: "video uses an unsupported-type hint",
			msg: &IncomingMessage{
				MessageType: MessageTypeText,
				Extra:       map[string]string{"raw_msgtype": "video"},
			},
			wantEmpty: true,
			wantHint:  "暂不支持视频消息。请改用纯文本发送；图片或文件请单独发送。",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotHint, gotEmpty := emptyIncomingMessageReply(tt.msg)
			if gotEmpty != tt.wantEmpty {
				t.Fatalf("empty = %v, want %v", gotEmpty, tt.wantEmpty)
			}
			if gotHint != tt.wantHint {
				t.Fatalf("hint = %q, want %q", gotHint, tt.wantHint)
			}
		})
	}
}

func TestEmptyIncomingMessageReplyAfterFileQAContent(t *testing.T) {
	msg := &IncomingMessage{MessageType: MessageTypeImage, FileName: "shot.png"}
	msg.Content = fileMessageQAContent(msg)
	if hint, empty := emptyIncomingMessageReply(msg); empty {
		t.Fatalf("image after fileMessageQAContent was rejected: hint=%q", hint)
	}
}

func TestApplyIMAttachmentTruncationByLineCount(t *testing.T) {
	lines := make([]string, maxIMAttachmentLines+1)
	for i := range lines {
		lines[i] = "line"
	}
	attachment := &types.MessageAttachment{}
	applyIMAttachmentTruncation(strings.Join(lines, "\n"), attachment)

	if !attachment.IsTruncated {
		t.Fatal("expected content to be truncated")
	}
	if attachment.LineCount != maxIMAttachmentLines+1 {
		t.Errorf("LineCount = %d, want %d", attachment.LineCount, maxIMAttachmentLines+1)
	}
	if got := len(strings.Split(attachment.Content, "\n")); got != maxIMAttachmentLines {
		t.Errorf("kept lines = %d, want %d", got, maxIMAttachmentLines)
	}
}

func TestApplyIMAttachmentTruncationLimitsLargeSingleLine(t *testing.T) {
	attachment := &types.MessageAttachment{}
	applyIMAttachmentTruncation(strings.Repeat("x", 20<<20), attachment)

	if !attachment.IsTruncated {
		t.Fatal("expected content to be truncated")
	}
	if got := len(attachment.Content); got != maxIMAttachmentContentBytes {
		t.Fatalf("content bytes = %d, want %d", got, maxIMAttachmentContentBytes)
	}
	if attachment.LineCount != 1 {
		t.Fatalf("LineCount = %d, want 1", attachment.LineCount)
	}
}

func TestApplyIMAttachmentTruncationPreservesUTF8(t *testing.T) {
	attachment := &types.MessageAttachment{}
	applyIMAttachmentTruncation(strings.Repeat("中", maxIMAttachmentContentBytes), attachment)

	if !attachment.IsTruncated {
		t.Fatal("expected content to be truncated")
	}
	if !utf8.ValidString(attachment.Content) {
		t.Fatal("truncated content is not valid UTF-8")
	}
	if len(attachment.Content) > maxIMAttachmentContentBytes {
		t.Fatalf("content bytes = %d, exceeds %d", len(attachment.Content), maxIMAttachmentContentBytes)
	}
}

func TestPrepareIMAttachmentsDetectsImageMIMEFromContent(t *testing.T) {
	// The platform may name a JPEG resource with a .png suffix. The data URI
	// must use its actual content type for vision model compatibility.
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
	adapter := &attachmentTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		content:              jpeg,
		fileName:             "platform-image.png",
	}

	attachments, imageURLs, _, err := (&Service{}).prepareIMAttachments(context.Background(), &IncomingMessage{
		MessageType: MessageTypeImage,
		FileName:    "platform-image.png",
	}, adapter)
	if err != nil {
		t.Fatalf("prepareIMAttachments() error = %v", err)
	}
	if len(attachments) != 1 {
		t.Fatalf("attachment count = %d, want 1", len(attachments))
	}
	if len(imageURLs) != 1 || !strings.HasPrefix(imageURLs[0], "data:image/jpeg;base64,") {
		t.Fatalf("image URL = %v, want JPEG data URI", imageURLs)
	}
}
