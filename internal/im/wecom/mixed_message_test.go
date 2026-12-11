package wecom

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/im"
)

func mixedTextItem(content string) botMixedItem {
	item := botMixedItem{MsgType: "text"}
	item.Text.Content = content
	return item
}

func mixedImageItem(url, aesKey string) botMixedItem {
	item := botMixedItem{MsgType: "image"}
	item.Image.URL = url
	item.Image.AESKey = aesKey
	return item
}

func newMixedBotMessage(msgID string, items ...botMixedItem) *botMessage {
	msg := &botMessage{
		MsgID:   msgID,
		ChatID:  "chat-1",
		MsgType: "mixed",
	}
	msg.From.UserID = "user-1"
	msg.Mixed.MsgItem = items
	return msg
}

func TestConvertMixedMessageKeepsTextAndAllImages(t *testing.T) {
	msg := newMixedBotMessage("msg-1",
		mixedTextItem("请看这两张图"),
		mixedImageItem("https://img.example/1", "aes-1"),
		mixedTextItem("有什么不同"),
		mixedImageItem("https://img.example/2", "aes-2"),
	)

	got := (&LongConnClient{}).convertMixedMessage(msg, "", im.ChatTypeDirect, "req-1")
	if got == nil {
		t.Fatal("convertMixedMessage() = nil, want message")
	}
	if got.MessageType != im.MessageTypeImage {
		t.Errorf("MessageType = %q, want %q", got.MessageType, im.MessageTypeImage)
	}
	if want := "请看这两张图\n有什么不同"; got.Content != want {
		t.Errorf("Content = %q, want %q", got.Content, want)
	}
	if len(got.Media) != 2 {
		t.Fatalf("Media length = %d, want 2", len(got.Media))
	}
	if got.FileKey != "https://img.example/1" || got.FileName != "msg-1.png" {
		t.Errorf("top-level file fields = (%q, %q), want first image", got.FileKey, got.FileName)
	}
	if got.Extra["aes_key"] != "aes-1" || got.Extra["req_id"] != "req-1" {
		t.Errorf("Extra = %#v, want first AES key and req_id", got.Extra)
	}
	wantURLs := []string{"https://img.example/1", "https://img.example/2"}
	wantAES := []string{"aes-1", "aes-2"}
	for i, part := range got.Media {
		if part.MessageType != im.MessageTypeImage {
			t.Errorf("Media[%d].MessageType = %q, want image", i, part.MessageType)
		}
		if part.FileKey != wantURLs[i] {
			t.Errorf("Media[%d].FileKey = %q, want %q", i, part.FileKey, wantURLs[i])
		}
		if part.Extra["aes_key"] != wantAES[i] {
			t.Errorf("Media[%d] aes_key = %q, want %q", i, part.Extra["aes_key"], wantAES[i])
		}
	}
	if got.Media[1].FileName != "msg-1-2.png" {
		t.Errorf("Media[1].FileName = %q, want msg-1-2.png", got.Media[1].FileName)
	}
}

func TestConvertMixedMessageTextOnly(t *testing.T) {
	msg := newMixedBotMessage("msg-2",
		mixedTextItem("第一段"),
		mixedTextItem("第二段"),
	)
	got := (&LongConnClient{}).convertMixedMessage(msg, "", im.ChatTypeDirect, "req-2")
	if got == nil {
		t.Fatal("convertMixedMessage() = nil, want message")
	}
	if got.MessageType != im.MessageTypeText || got.Content != "第一段\n第二段" {
		t.Errorf("got type=%q content=%q, want text with joined content", got.MessageType, got.Content)
	}
	if len(got.Media) != 0 || got.FileKey != "" {
		t.Errorf("text-only mixed message gained media: %#v filekey=%q", got.Media, got.FileKey)
	}
}

func TestConvertMixedMessageImageOnlyKeepsExistingShape(t *testing.T) {
	msg := newMixedBotMessage("msg-3",
		mixedImageItem("https://img.example/only", "aes-3"),
	)
	got := (&LongConnClient{}).convertMixedMessage(msg, "", im.ChatTypeDirect, "req-3")
	if got == nil {
		t.Fatal("convertMixedMessage() = nil, want message")
	}
	if got.MessageType != im.MessageTypeImage {
		t.Errorf("MessageType = %q, want image", got.MessageType)
	}
	if got.Content != "" {
		t.Errorf("Content = %q, want empty", got.Content)
	}
	if got.FileKey != "https://img.example/only" || got.FileName != "msg-3.png" {
		t.Errorf("file fields = (%q, %q)", got.FileKey, got.FileName)
	}
	if got.Extra["aes_key"] != "aes-3" || got.Extra["req_id"] != "req-3" {
		t.Errorf("Extra = %#v", got.Extra)
	}
	if len(got.Media) != 1 {
		t.Fatalf("Media length = %d, want 1", len(got.Media))
	}
}

func TestConvertMixedMessageSkipsEmptyImagesAndEmptyMessage(t *testing.T) {
	msg := newMixedBotMessage("msg-4",
		mixedTextItem("   "),
		mixedImageItem("", "aes-4"),
	)
	if got := (&LongConnClient{}).convertMixedMessage(msg, "", im.ChatTypeDirect, ""); got != nil {
		t.Fatalf("convertMixedMessage() = %#v, want nil", got)
	}
}

func TestConvertMixedMessageStripsGroupMention(t *testing.T) {
	msg := newMixedBotMessage("msg-5",
		mixedTextItem("@WeKnora Bot  这张图是什么意思"),
		mixedImageItem("https://img.example/5", "aes-5"),
	)
	client, err := NewLongConnClient("bot", "secret", "", "WeKnora Bot", nil)
	if err != nil {
		t.Fatalf("NewLongConnClient() error = %v", err)
	}
	got := client.convertMixedMessage(msg, "group-1", im.ChatTypeGroup, "req-5")
	if got == nil {
		t.Fatal("convertMixedMessage() = nil, want message")
	}
	if got.Content != "这张图是什么意思" {
		t.Errorf("Content = %q, want mention stripped", got.Content)
	}
	if len(got.Media) != 1 {
		t.Errorf("Media length = %d, want 1", len(got.Media))
	}
}
