package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type imageSourceEnqueuer struct{ tasks []*asynq.Task }

func (e *imageSourceEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	e.tasks = append(e.tasks, task)
	return &asynq.TaskInfo{}, nil
}

// Exercise the real fan-out and its OCR prompt consumer without a model call.
func TestPDFImageSourceReachesExistingOCR(t *testing.T) {
	for _, tc := range []struct {
		name, sources string
		want          []string
	}{
		{
			name:    "mixed pages",
			sources: `{"images/原图.jpg":"pdf_text_layer","images/page_2.jpg":"scanned_pdf"}`,
			want:    []string{"pdf_text_layer", "scanned_pdf"},
		},
		{"old docreader", "", []string{"scanned_pdf", "scanned_pdf"}},
		{"invalid JSON", `{`, []string{"scanned_pdf", "scanned_pdf"}},
		{
			name:    "invalid value",
			sources: `{"images/原图.jpg":"pdf_text_layer","images/page_2.jpg":1}`,
			want:    []string{"scanned_pdf", "scanned_pdf"},
		},
		{"missing scan entry", `{"images/原图.jpg":"pdf_text_layer"}`, []string{"pdf_text_layer", "scanned_pdf"}},
		{"empty entry", `{"images/原图.jpg":""}`, []string{"scanned_pdf", "scanned_pdf"}},
		{"exact reference required", `{"原图.jpg":"pdf_text_layer"}`, []string{"scanned_pdf", "scanned_pdf"}},
		{"unknown kind", `{"images/原图.jpg":"unrecognized"}`, []string{"scanned_pdf", "scanned_pdf"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			knowledge := &types.Knowledge{ID: uuid.NewString(), TenantID: 17, KnowledgeBaseID: "source-kb"}
			t.Cleanup(func() { liteMultimodalDel(multimodalPendingKey(knowledge.ID)) })
			kb := &types.KnowledgeBase{ID: knowledge.KnowledgeBaseID, TenantID: knowledge.TenantID}
			images := []docparser.StoredImage{
				{
					OriginalRef:    "images/原图.jpg",
					ServingURL:     "local://native.jpg",
					SourceLocators: types.SourceLocators{{Type: "pdf", Page: 1}},
				},
				{
					OriginalRef:    "images/page_2.jpg",
					ServingURL:     "local://scan.jpg",
					SourceLocators: types.SourceLocators{{Type: "pdf", Page: 2}},
				},
			}
			chunks := []types.ParsedChunk{
				{ChunkID: "native-owner", Content: "![figure](local://native.jpg)"},
				{ChunkID: "scan-owner", Content: "![page](local://scan.jpg)"},
			}
			enqueuer := &imageSourceEnqueuer{}
			service := &knowledgeService{task: enqueuer}
			require.NoError(t, service.enqueueImageMultimodalTasks(context.Background(), knowledge, kb, images, chunks,
				map[string]string{"image_source_type": "scanned_pdf", "image_source_types": tc.sources}))
			require.Len(t, enqueuer.tasks, 2, "source metadata must not change the existing task count")
			for index, task := range enqueuer.tasks {
				require.Equal(t, types.TypeImageMultimodal, task.Type())
				var payload types.ImageMultimodalPayload
				require.NoError(t, json.Unmarshal(task.Payload(), &payload))
				require.Equal(
					t,
					tc.want[index],
					payload.ImageSourceType,
					"mixed PDF image must retain its own source kind",
				)
				require.Equal(t, knowledge.TenantID, payload.TenantID)
				require.Equal(t, knowledge.ID, payload.KnowledgeID)
				require.Equal(t, kb.ID, payload.KnowledgeBaseID)
				require.Equal(t, chunks[index].ChunkID, payload.ChunkID)
				require.Equal(t, images[index].SourceLocators, payload.SourceLocators)
				require.Equal(t, index, payload.ImageIndex)
				require.True(t, payload.EnableOCR)
				require.True(t, payload.EnableCaption)
				wantPrompt := vlmOCRPrompt
				if tc.want[index] == "scanned_pdf" {
					wantPrompt = vlmOCRScannedPDFPrompt
				}
				require.Equal(t, wantPrompt, buildVLMOCRPrompt(payload.ImageSourceType,
					types.VLMConfig{CustomInstructions: "must not enter OCR"}))
			}
		})
	}
}
