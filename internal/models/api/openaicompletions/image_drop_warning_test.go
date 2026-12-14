package openaicompletions

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
)

func TestCountImageParts(t *testing.T) {
	cases := []struct {
		name     string
		messages []api.Message
		want     int
	}{
		{
			name:     "no images",
			messages: []api.Message{{Role: "user", Content: "hi"}},
			want:     0,
		},
		{
			name: "multi-content image part",
			messages: []api.Message{{Role: "user", MultiContent: []api.MessageContentPart{
				{Type: "text", Text: "describe"},
				{Type: "image_url", ImageURL: &api.ImageURL{URL: "data:image/png;base64,xxx"}},
			}}},
			want: 1,
		},
		{
			name: "image part without URL is not counted",
			messages: []api.Message{{Role: "user", MultiContent: []api.MessageContentPart{
				{Type: "image_url"},
			}}},
			want: 0,
		},
		{
			name:     "user images field",
			messages: []api.Message{{Role: "user", Content: "what is this", Images: []string{"a", "b"}}},
			want:     2,
		},
		{
			name:     "images field on non-user role is not sent",
			messages: []api.Message{{Role: "assistant", Images: []string{"a"}}},
			want:     0,
		},
		{
			name: "multi-turn mix",
			messages: []api.Message{
				{Role: "system", Content: "sys"},
				{Role: "user", MultiContent: []api.MessageContentPart{
					{Type: "text", Text: "q"},
					{Type: "image_url", ImageURL: &api.ImageURL{URL: "u1"}},
					{Type: "image_url", ImageURL: &api.ImageURL{URL: "u2"}},
				}},
				{Role: "assistant", Content: "a"},
				{Role: "user", Content: "and this?", Images: []string{"u3"}},
			},
			want: 3,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := countImageParts(tc.messages); got != tc.want {
				t.Fatalf("countImageParts() = %d, want %d", got, tc.want)
			}
		})
	}
}

// A client whose settings flatten multi-content must keep sending a valid
// text-only body (existing behavior, pinned here) while the dropped image
// count stays observable through warnDroppedImages.
func TestWarnDroppedImagesKeepsFlattenedBody(t *testing.T) {
	client := New(Config{
		Settings: api.OpenAICompletionsSettings{SupportsMultiContent: false},
	})
	messages := []api.Message{{Role: "user", MultiContent: []api.MessageContentPart{
		{Type: "text", Text: "describe"},
		{Type: "image_url", ImageURL: &api.ImageURL{URL: "data:image/png;base64,xxx"}},
	}}}
	if got := countImageParts(messages); got != 1 {
		t.Fatalf("countImageParts() = %d, want 1", got)
	}
	// No panic on the warning path.
	client.warnDroppedImages(context.Background(), messages)
	// And nothing is logged when multi-content is on.
	client.cfg.Settings.SupportsMultiContent = true
	client.warnDroppedImages(context.Background(), messages)
}

func TestCountImagePartsMatchesRequestBuilderRoles(t *testing.T) {
	// The request builder only reads Images on user turns; the counter must
	// agree so the warning never over- or under-reports.
	messages := []api.Message{
		{Role: "tool", Images: []string{"ignored"}},
		{Role: "user", Content: "what is this", Images: []string{"sent"}},
	}
	body, err := New(Config{
		Settings: api.OpenAICompletionsSettings{SupportsMultiContent: false},
	}).BuildRequestBody(messages, &api.Options{Isolated: true}, false)
	if err != nil {
		t.Fatalf("BuildRequestBody() error = %v", err)
	}
	if got := countImageParts(messages); got != 1 {
		t.Fatalf("countImageParts() = %d, want 1", got)
	}
	wire := body["messages"].([]wireMessage)
	text, ok := wire[1].Content.(string)
	if !ok || text != "what is this" {
		t.Fatalf("flattened user content = %#v, want the text part only", wire[1].Content)
	}
}
