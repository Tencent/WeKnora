package im

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

var pngBytes = []byte("\x89PNG\r\n\x1a\nfake-image-payload")

type compositeMediaTestAdapter struct {
	*lifecycleTestAdapter
	contents map[string][]byte
	errs     map[string]error
	calls    []string
	aesKeys  []string
	reqIDs   []string
}

func (a *compositeMediaTestAdapter) DownloadFile(_ context.Context, msg *IncomingMessage) (io.ReadCloser, string, error) {
	a.calls = append(a.calls, msg.FileKey)
	a.aesKeys = append(a.aesKeys, msg.Extra["aes_key"])
	a.reqIDs = append(a.reqIDs, msg.Extra["req_id"])
	if err := a.errs[msg.FileKey]; err != nil {
		return nil, "", err
	}
	content, ok := a.contents[msg.FileKey]
	if !ok {
		return nil, "", fmt.Errorf("unexpected file key %q", msg.FileKey)
	}
	return io.NopCloser(bytes.NewReader(content)), msg.FileName, nil
}

func compositeMixedMessage() *IncomingMessage {
	return &IncomingMessage{
		Platform:    PlatformWeCom,
		MessageType: MessageTypeImage,
		Content:     "比较这两张图",
		FileKey:     "img-1",
		FileName:    "msg-1.png",
		Extra:       map[string]string{"req_id": "req-1", "aes_key": "aes-1"},
		Media: []IncomingMediaPart{
			{MessageType: MessageTypeImage, FileKey: "img-1", FileName: "msg-1.png", Extra: map[string]string{"aes_key": "aes-1"}},
			{MessageType: MessageTypeImage, FileKey: "img-2", FileName: "msg-1-2.png", Extra: map[string]string{"aes_key": "aes-2"}},
		},
	}
}

func TestPrepareIMAttachmentsKeepsEveryCompositeImage(t *testing.T) {
	adapter := &compositeMediaTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		contents: map[string][]byte{
			"img-1": pngBytes,
			"img-2": pngBytes,
		},
	}

	attachments, imageURLs, downloaded, err := (&Service{}).prepareIMAttachments(context.Background(), compositeMixedMessage(), adapter)
	if err != nil {
		t.Fatalf("prepareIMAttachments() error = %v", err)
	}
	if len(attachments) != 2 {
		t.Fatalf("attachment count = %d, want 2", len(attachments))
	}
	if len(imageURLs) != 2 {
		t.Fatalf("image URL count = %d, want 2", len(imageURLs))
	}
	for i, url := range imageURLs {
		if !strings.HasPrefix(url, "data:image/png;base64,") {
			t.Errorf("imageURLs[%d] = %q, want PNG data URI", i, url)
		}
	}
	if len(downloaded) != 2 {
		t.Fatalf("downloaded count = %d, want 2", len(downloaded))
	}
	if got := strings.Join(adapter.calls, ","); got != "img-1,img-2" {
		t.Errorf("download calls = %q, want both parts in order", got)
	}
	if got := strings.Join(adapter.aesKeys, ","); got != "aes-1,aes-2" {
		t.Errorf("per-part aes keys = %q, want aes-1,aes-2", got)
	}
	if got := strings.Join(adapter.reqIDs, ","); got != "req-1,req-1" {
		t.Errorf("per-part req_id = %q, want top-level req_id preserved", got)
	}
}

func TestPrepareIMAttachmentsCompositeWithTextSurvivesPartFailure(t *testing.T) {
	adapter := &compositeMediaTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		contents: map[string][]byte{
			"img-1": pngBytes,
		},
		errs: map[string]error{
			"img-2": fmt.Errorf("aes decrypt failed"),
		},
	}

	attachments, imageURLs, downloaded, err := (&Service{}).prepareIMAttachments(context.Background(), compositeMixedMessage(), adapter)
	if err != nil {
		t.Fatalf("prepareIMAttachments() error = %v, want text+remaining image", err)
	}
	if len(attachments) != 1 || len(imageURLs) != 1 || len(downloaded) != 1 {
		t.Fatalf("attachments=%d imageURLs=%d downloaded=%d, want 1 each",
			len(attachments), len(imageURLs), len(downloaded))
	}
	if attachments[0].FileName != "msg-1.png" {
		t.Errorf("kept attachment = %q, want first image", attachments[0].FileName)
	}
}

func TestPrepareIMAttachmentsTextWithOneImageSurvivesFailure(t *testing.T) {
	msg := compositeMixedMessage()
	msg.Media = msg.Media[:1]
	adapter := &compositeMediaTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		contents:             map[string][]byte{},
		errs: map[string]error{
			"img-1": fmt.Errorf("download failed"),
		},
	}

	attachments, imageURLs, downloaded, err := (&Service{}).prepareIMAttachments(context.Background(), msg, adapter)
	if err != nil {
		t.Fatalf("prepareIMAttachments() error = %v, want text-only success", err)
	}
	if len(attachments) != 0 || len(imageURLs) != 0 || len(downloaded) != 0 {
		t.Fatalf("attachments=%d imageURLs=%d downloaded=%d, want 0 each",
			len(attachments), len(imageURLs), len(downloaded))
	}
}

func TestPrepareIMAttachmentsTextWithEveryImageFailedReturnsSuccessWithoutMedia(t *testing.T) {
	msg := compositeMixedMessage()
	adapter := &compositeMediaTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		contents:             map[string][]byte{},
		errs: map[string]error{
			"img-1": fmt.Errorf("expired url"),
			"img-2": fmt.Errorf("expired url"),
		},
	}

	attachments, imageURLs, downloaded, err := (&Service{}).prepareIMAttachments(context.Background(), msg, adapter)
	if err != nil {
		t.Fatalf("prepareIMAttachments() error = %v, want text-only success", err)
	}
	if len(attachments) != 0 || len(imageURLs) != 0 || len(downloaded) != 0 {
		t.Fatalf("attachments=%d imageURLs=%d downloaded=%d, want 0 each",
			len(attachments), len(imageURLs), len(downloaded))
	}
}

func TestPrepareIMAttachmentsImageOnlyAllFailedStillErrors(t *testing.T) {
	msg := compositeMixedMessage()
	msg.MessageType = MessageTypeImage
	msg.Content = fileMessageQAContent(msg)
	msg.contentSynthesized = true
	adapter := &compositeMediaTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		contents:             map[string][]byte{},
		errs: map[string]error{
			"img-1": fmt.Errorf("expired url"),
			"img-2": fmt.Errorf("expired url"),
		},
	}

	if _, _, _, err := (&Service{}).prepareIMAttachments(context.Background(), msg, adapter); err == nil {
		t.Fatal("prepareIMAttachments() error = nil, want failure for bare image with no text")
	}
}

func TestPrepareIMAttachmentsBareImageFailureStillErrors(t *testing.T) {
	adapter := &compositeMediaTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		errs: map[string]error{
			"img-1": fmt.Errorf("download failed"),
		},
	}
	msg := &IncomingMessage{
		Platform:    PlatformWeCom,
		MessageType: MessageTypeImage,
		FileKey:     "img-1",
		FileName:    "msg-1.png",
	}
	msg.Content = fileMessageQAContent(msg)
	msg.contentSynthesized = true

	if _, _, _, err := (&Service{}).prepareIMAttachments(context.Background(), msg, adapter); err == nil {
		t.Fatal("prepareIMAttachments() error = nil, want existing single-attachment failure behaviour")
	}
}

func TestPrepareIMAttachmentsCaptionedSingleAttachmentStillErrors(t *testing.T) {
	cases := []struct {
		name string
		msg  *IncomingMessage
		errs map[string]error
	}{
		{
			name: "oversized",
			msg: &IncomingMessage{
				Platform:    PlatformSlack,
				MessageType: MessageTypeFile,
				Content:     "please summarize this file",
				FileKey:     "file-1",
				FileName:    "big.pdf",
				FileSize:    maxIMAttachmentBytes + 1,
			},
		},
		{
			name: "download failure",
			msg: &IncomingMessage{
				Platform:    PlatformSlack,
				MessageType: MessageTypeFile,
				Content:     "please summarize this file",
				FileKey:     "file-1",
				FileName:    "big.pdf",
			},
			errs: map[string]error{"file-1": fmt.Errorf("download failed")},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			adapter := &compositeMediaTestAdapter{
				lifecycleTestAdapter: &lifecycleTestAdapter{},
				errs:                 tc.errs,
			}
			if _, _, _, err := (&Service{}).prepareIMAttachments(context.Background(), tc.msg, adapter); err == nil {
				t.Fatal("prepareIMAttachments() error = nil, want single captioned attachment failure")
			}
		})
	}
}

type timeoutMediaTestAdapter struct {
	*lifecycleTestAdapter
	blockKey string
	contents map[string][]byte
	calls    []string
}

func (a *timeoutMediaTestAdapter) DownloadFile(ctx context.Context, msg *IncomingMessage) (io.ReadCloser, string, error) {
	a.calls = append(a.calls, msg.FileKey)
	if msg.FileKey == a.blockKey {
		<-ctx.Done()
		return nil, "", ctx.Err()
	}
	content, ok := a.contents[msg.FileKey]
	if !ok {
		return nil, "", fmt.Errorf("unexpected file key %q", msg.FileKey)
	}
	return io.NopCloser(bytes.NewReader(content)), msg.FileName, nil
}

func TestPrepareIMAttachmentsGivesEachPartItsOwnTimeout(t *testing.T) {
	adapter := &timeoutMediaTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		blockKey:             "img-1",
		contents:             map[string][]byte{"img-2": pngBytes},
	}

	attachments, imageURLs, downloaded, err := (&Service{}).prepareIMAttachmentsWithTimeout(
		context.Background(), compositeMixedMessage(), adapter, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("prepareIMAttachments() error = %v, want later part to use a fresh timeout", err)
	}
	if got := strings.Join(adapter.calls, ","); got != "img-1,img-2" {
		t.Errorf("download calls = %q, want both parts attempted", got)
	}
	if len(attachments) != 1 || len(imageURLs) != 1 || len(downloaded) != 1 {
		t.Fatalf("attachments=%d imageURLs=%d downloaded=%d, want 1 each",
			len(attachments), len(imageURLs), len(downloaded))
	}
	if attachments[0].FileName != "msg-1-2.png" {
		t.Errorf("kept attachment = %q, want second image", attachments[0].FileName)
	}
}

func TestIncomingMediaPartsKeepsLegacySingleAttachment(t *testing.T) {
	parts := incomingMediaParts(&IncomingMessage{
		MessageType: MessageTypeFile,
		FileKey:     "file-1",
		FileName:    "spec.pdf",
		FileSize:    42,
		Extra:       map[string]string{"k": "v"},
	})
	if len(parts) != 1 {
		t.Fatalf("part count = %d, want 1", len(parts))
	}
	if parts[0].MessageType != MessageTypeFile || parts[0].FileKey != "file-1" ||
		parts[0].FileName != "spec.pdf" || parts[0].FileSize != 42 {
		t.Fatalf("part = %#v, want top-level attachment fields", parts[0])
	}
	if got := incomingMediaParts(&IncomingMessage{MessageType: MessageTypeText, FileKey: "ignored"}); got != nil {
		t.Fatalf("text message without Media returned %#v, want nil", got)
	}
}
