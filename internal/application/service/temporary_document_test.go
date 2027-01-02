package service

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	files "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// fakeVLM is a minimal VLM stub that records calls and returns a fixed response.
// The mutex guards calls because multi-page OCR requests run concurrently, so
// the stub must be safe under the race detector.
type fakeVLM struct {
	response string

	mu    sync.Mutex
	calls int
}

func (f *fakeVLM) Predict(context.Context, [][]byte, string) (string, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.response == "" {
		return "extracted document text from image", nil
	}
	return f.response, nil
}

// PredictWithOptions forwards to Predict; these tests pin the cascade between
// OCR and caption, not the thinking switch.
func (f *fakeVLM) PredictWithOptions(
	_ context.Context, _ [][]byte, _ string, _ *vlm.PredictOptions,
) (string, error) {
	return f.Predict(context.Background(), nil, "")
}

func (f *fakeVLM) GetModelName() string { return "fake-vlm" }
func (f *fakeVLM) GetModelID() string   { return "fake" }

// promptAwareVLM distinguishes OCR calls from caption calls by inspecting the
// prompt, so tests can assert the OCR-first cascade (caption only fires as a
// fallback). The caption prompt is the only one mentioning a "description of
// the main content" of the image.
type promptAwareVLM struct {
	ocrResponse     string
	captionResponse string

	mu           sync.Mutex
	ocrCalls     int
	captionCalls int
}

func (f *promptAwareVLM) Predict(_ context.Context, _ [][]byte, prompt string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.Contains(prompt, "description of the main content") {
		f.captionCalls++
		return f.captionResponse, nil
	}
	f.ocrCalls++
	return f.ocrResponse, nil
}

func (f *promptAwareVLM) PredictWithOptions(
	_ context.Context, _ [][]byte, prompt string, _ *vlm.PredictOptions,
) (string, error) {
	return f.Predict(context.Background(), nil, prompt)
}

func (f *promptAwareVLM) GetModelName() string { return "prompt-aware-vlm" }
func (f *promptAwareVLM) GetModelID() string   { return "fake" }

// fakeVLMModelService embeds the shared stub and overrides GetVLMModel.
type fakeVLMModelService struct {
	stubModelService
	model vlm.VLM
}

func (s *fakeVLMModelService) GetVLMModel(context.Context, string) (vlm.VLM, error) {
	return s.model, nil
}

func TestApproxTextContentRunes(t *testing.T) {
	if got := approxTextContentRunes("![page](provider://img/1.png)\n\n   "); got != 0 {
		t.Fatalf("image-only markdown should register as 0 text runes, got %d", got)
	}
	if got := approxTextContentRunes("hello world"); got != 11 {
		t.Fatalf("plain text rune count = %d, want 11", got)
	}
}

func TestTemporaryDocumentSupportsXMindWithoutEngineDiscovery(t *testing.T) {
	svc := &temporaryDocumentService{}
	if !svc.supportsExtension(context.Background(), 1, ".xmind") {
		t.Fatal("XMind must be accepted even when engine discovery is unavailable")
	}
	if svc.supportsExtension(context.Background(), 1, ".exe") {
		t.Fatal("unsupported attachments must still be rejected")
	}
}

func TestCollectImageBytes(t *testing.T) {
	refs := []types.ImageRef{
		{ImageData: []byte("a")},
		{ImageData: nil},
		{ImageData: []byte("b")},
		{ImageData: []byte("c")},
	}
	got := collectImageBytes(refs, 2)
	if len(got) != 2 {
		t.Fatalf("collectImageBytes cap = %d, want 2", len(got))
	}
	if collectImageBytes(refs, 0) != nil {
		t.Fatal("zero limit must yield no images")
	}
}

func TestApplyImageUnderstandingImageFileRunsVLM(t *testing.T) {
	fv := &fakeVLM{response: "a cat sitting on a mat"}
	svc := &temporaryDocumentService{modelService: &fakeVLMModelService{model: fv}}
	options := types.TemporaryDocumentCreateOptions{VLMModelID: "fake"}
	content := svc.applyImageUnderstanding(context.Background(), "png", options, []byte("imgbytes"), nil, "")
	if !strings.Contains(content, "a cat sitting on a mat") {
		t.Fatalf("image understanding should inject VLM text, got %q", content)
	}
	if fv.calls == 0 {
		t.Fatal("VLM should have been invoked for an image file")
	}
}

func TestApplyImageUnderstandingImageOCRSufficientSkipsCaption(t *testing.T) {
	fv := &promptAwareVLM{
		ocrResponse:     strings.Repeat("发票明细行内容 ", 8), // > temporaryDocumentOCRSufficientRunes
		captionResponse: "should-not-be-used",
	}
	svc := &temporaryDocumentService{modelService: &fakeVLMModelService{model: fv}}
	options := types.TemporaryDocumentCreateOptions{VLMModelID: "fake"}
	content := svc.applyImageUnderstanding(context.Background(), "png", options, []byte("imgbytes"), nil, "")
	if strings.Contains(content, "should-not-be-used") {
		t.Fatalf("text-rich OCR must not trigger a caption fallback, got %q", content)
	}
	if fv.captionCalls != 0 {
		t.Fatalf("caption calls = %d, want 0 when OCR is sufficient", fv.captionCalls)
	}
	if fv.ocrCalls != 1 {
		t.Fatalf("ocr calls = %d, want 1 for a single image", fv.ocrCalls)
	}
}

func TestApplyImageUnderstandingImageCaptionFallbackOnSparseOCR(t *testing.T) {
	fv := &promptAwareVLM{
		ocrResponse:     "No text content.", // sanitized to empty → sparse OCR
		captionResponse: "a flowchart describing the login process",
	}
	svc := &temporaryDocumentService{modelService: &fakeVLMModelService{model: fv}}
	options := types.TemporaryDocumentCreateOptions{VLMModelID: "fake"}
	content := svc.applyImageUnderstanding(context.Background(), "png", options, []byte("imgbytes"), nil, "")
	if !strings.Contains(content, "a flowchart describing the login process") {
		t.Fatalf("sparse OCR should fall back to a caption, got %q", content)
	}
	if fv.captionCalls != 1 {
		t.Fatalf("caption calls = %d, want 1 as an OCR fallback", fv.captionCalls)
	}
	if fv.ocrCalls != 1 {
		t.Fatalf("ocr calls = %d, want 1 before falling back", fv.ocrCalls)
	}
}

func TestApplyImageUnderstandingScannedDocumentNeverCaptions(t *testing.T) {
	fv := &promptAwareVLM{
		ocrResponse:     "No text content.",
		captionResponse: "should-not-be-used",
	}
	svc := &temporaryDocumentService{modelService: &fakeVLMModelService{model: fv}}
	options := types.TemporaryDocumentCreateOptions{VLMModelID: "fake", ImageUnderstanding: true}
	pages := [][]byte{[]byte("page-1"), []byte("page-2")}
	content := svc.applyImageUnderstanding(context.Background(), "pdf", options, nil, pages, "![p](x)")
	if strings.Contains(content, "should-not-be-used") {
		t.Fatalf("scanned documents must not use the caption fallback, got %q", content)
	}
	if fv.captionCalls != 0 {
		t.Fatalf("caption calls = %d, want 0 for scanned documents", fv.captionCalls)
	}
}

func TestApplyImageUnderstandingWithoutVLMModelIsNoop(t *testing.T) {
	fv := &fakeVLM{}
	svc := &temporaryDocumentService{modelService: &fakeVLMModelService{model: fv}}
	options := types.TemporaryDocumentCreateOptions{}
	if got := svc.applyImageUnderstanding(context.Background(), "png", options, []byte("x"), nil, ""); got != "" {
		t.Fatalf("no VLM model should be a no-op, got %q", got)
	}
	if fv.calls != 0 {
		t.Fatal("VLM must not be called without a configured model")
	}
}

func TestApplyImageUnderstandingDocumentGatedByFlag(t *testing.T) {
	fv := &fakeVLM{}
	svc := &temporaryDocumentService{modelService: &fakeVLMModelService{model: fv}}
	options := types.TemporaryDocumentCreateOptions{VLMModelID: "fake", ImageUnderstanding: false}
	pages := [][]byte{[]byte("page-1")}
	if got := svc.applyImageUnderstanding(context.Background(), "pdf", options, nil, pages, "![p](x)"); got != "" {
		t.Fatalf("OCR fallback must stay off when the switch is disabled, got %q", got)
	}
	if fv.calls != 0 {
		t.Fatal("VLM must not run for a document when understanding is disabled")
	}
}

func TestApplyImageUnderstandingScannedDocumentRunsOCR(t *testing.T) {
	fv := &fakeVLM{response: "第一页扫描文字内容"}
	svc := &temporaryDocumentService{modelService: &fakeVLMModelService{model: fv}}
	options := types.TemporaryDocumentCreateOptions{VLMModelID: "fake", ImageUnderstanding: true}
	pages := [][]byte{[]byte("page-1")}
	content := svc.applyImageUnderstanding(context.Background(), "pdf", options, nil, pages, "![p](x)")
	if !strings.Contains(content, "第一页扫描文字内容") {
		t.Fatalf("scanned document should get OCR text merged, got %q", content)
	}
}

func TestApplyImageUnderstandingHighTextDocumentSkipsOCR(t *testing.T) {
	fv := &fakeVLM{}
	svc := &temporaryDocumentService{modelService: &fakeVLMModelService{model: fv}}
	options := types.TemporaryDocumentCreateOptions{VLMModelID: "fake", ImageUnderstanding: true}
	pages := [][]byte{[]byte("page-1")}
	longText := strings.Repeat("这是一段已经解析出来的正文内容。", 40)
	if got := svc.applyImageUnderstanding(context.Background(), "pdf", options, nil, pages, longText); got != "" {
		t.Fatalf("text-rich document should not trigger OCR, got a change")
	}
	if fv.calls != 0 {
		t.Fatal("VLM must not run when the document already has enough text")
	}
}

func TestSelectTemporaryDocumentContentReturnsFullSmallDocument(t *testing.T) {
	document := &types.TemporaryDocument{Content: "complete document", TokenCount: 42}
	content, selected, total := selectTemporaryDocumentContent(document, "question")
	if content != document.Content || selected != 0 || total != 0 {
		t.Fatalf("small document selection = (%q, %d, %d)", content, selected, total)
	}
}

func TestSelectTemporaryDocumentContentRanksRelevantLargeDocumentChunks(t *testing.T) {
	chunks := make([]types.TemporaryDocumentChunk, 0, 20)
	for i := 0; i < 20; i++ {
		content := "ordinary background material"
		if i == 17 {
			content = "退款政策规定，订阅后七天内可以退款。"
		}
		chunks = append(chunks, types.TemporaryDocumentChunk{Seq: i, Content: content, TokenCount: 900})
	}
	raw, err := json.Marshal(chunks)
	if err != nil {
		t.Fatal(err)
	}
	document := &types.TemporaryDocument{Content: "large", TokenCount: 18000, Chunks: types.JSON(raw)}
	content, selected, total := selectTemporaryDocumentContent(document, "退款政策是什么？")
	if !strings.Contains(content, "七天内可以退款") {
		t.Fatalf("relevant chunk was not selected: %q", content)
	}
	if selected == 0 || selected >= total || total != 20 {
		t.Fatalf("selected=%d total=%d, want a strict subset of 20", selected, total)
	}
}

func TestSelectTemporaryDocumentContentHonorsSharedPromptBudget(t *testing.T) {
	chunks := make([]types.TemporaryDocumentChunk, 0, 10)
	for i := 0; i < 10; i++ {
		chunks = append(chunks, types.TemporaryDocumentChunk{Seq: i, Content: "section", TokenCount: 1000})
	}
	raw, _ := json.Marshal(chunks)
	document := &types.TemporaryDocument{Content: "complete", TokenCount: 10000, Chunks: types.JSON(raw)}
	_, selected, total := selectTemporaryDocumentContentWithBudget(document, "", 2500)
	if selected != 2 || total != 10 {
		t.Fatalf("selected=%d total=%d, want 2/10 within a 2500-token share", selected, total)
	}
}

type recordingTempDocEnqueuer struct {
	interfaces.TaskEnqueuer
	tasks []*asynq.Task
}

func (e *recordingTempDocEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	e.tasks = append(e.tasks, task)
	return &asynq.TaskInfo{ID: "task-1", Type: task.Type()}, nil
}

func TestTemporaryDocumentCreateInjectsTracingAndModelActivity(t *testing.T) {
	type payloadEnvelope struct {
		types.TracingContext
		TenantID   uint64 `json:"tenant_id"`
		DocumentID string `json:"document_id"`
	}

	newService := func(t *testing.T) (*temporaryDocumentService, *recordingTempDocEnqueuer) {
		t.Helper()
		enq := &recordingTempDocEnqueuer{}
		svc := &temporaryDocumentService{
			repo:         &attachmentLifecycleRepo{docs: map[string]*types.TemporaryDocument{}},
			fileService:  files.NewLocalFileService(t.TempDir(), ""),
			taskEnqueuer: enq,
		}
		return svc, enq
	}

	t.Run("same-tenant injects model_activity even when Langfuse is disabled", func(t *testing.T) {
		_, _ = langfuse.Init(langfuse.Config{Enabled: false})
		svc, enq := newService(t)

		ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(41))
		ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "alice"})
		ctx = types.WithAuditAPIKey(ctx, types.AuditAPIKey{ID: 73, Name: "secret-key-name"})
		ctx = types.WithModelAgent(ctx, &types.CustomAgent{ID: "agent-1"})

		doc, err := svc.Create(
			ctx, 41, "sess-1", "notes.txt", "text/plain", 5, strings.NewReader("hello"),
			types.TemporaryDocumentCreateOptions{},
		)
		require.NoError(t, err)
		require.Len(t, enq.tasks, 1)
		require.Equal(t, types.TypeTemporaryDocumentProcess, enq.tasks[0].Type())
		require.NotContains(t, string(enq.tasks[0].Payload()), "secret-key-name")

		var got payloadEnvelope
		require.NoError(t, json.Unmarshal(enq.tasks[0].Payload(), &got))
		require.Equal(t, uint64(41), got.TenantID)
		require.Equal(t, doc.ID, got.DocumentID)
		require.Empty(t, got.LangfuseTraceparent)
		require.NotNil(t, got.ModelActivity)
		require.Equal(t, "agent-1", got.ModelActivity.AgentID)
		require.NotNil(t, got.ModelActivity.Origin)
		require.Equal(t, uint64(41), got.ModelActivity.Origin.TenantID)
		require.Equal(t, "web_user:alice", got.ModelActivity.Origin.Principal)
		require.Equal(t, uint64(73), got.ModelActivity.Origin.APIKeyID)
		require.Equal(t, "sess-1", got.ModelActivity.Origin.SessionID)
	})

	t.Run("same-tenant injects traceparent when Langfuse is enabled", func(t *testing.T) {
		mgr, err := langfuse.Init(langfuse.Config{
			Enabled:   true,
			Host:      "http://127.0.0.1:1",
			PublicKey: "pk-test",
			SecretKey: "sk-test",
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = mgr.Shutdown(context.Background())
			_, _ = langfuse.Init(langfuse.Config{Enabled: false})
		})

		svc, enq := newService(t)
		ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(41))
		ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "alice"})
		ctx, tr := mgr.StartTrace(ctx, langfuse.TraceOptions{
			Name:      "POST /api/v1/sessions/:session_id/attachments",
			SessionID: "sess-trace",
		})
		defer tr.Finish(nil, nil)

		_, err = svc.Create(
			ctx, 41, "sess-trace", "notes.txt", "text/plain", 5, strings.NewReader("hello"),
			types.TemporaryDocumentCreateOptions{},
		)
		require.NoError(t, err)
		require.Len(t, enq.tasks, 1)

		var got payloadEnvelope
		require.NoError(t, json.Unmarshal(enq.tasks[0].Payload(), &got))
		require.NotEmpty(t, got.LangfuseTraceparent)
		require.True(t, strings.HasPrefix(got.LangfuseTraceparent, "00-"+tr.ID+"-"),
			"traceparent %q should carry upload trace id %s", got.LangfuseTraceparent, tr.ID)
		require.Equal(t, tr.ID, got.LangfuseTraceID)

		var workerTraceID string
		mw := langfuse.AsynqMiddleware()(asynq.HandlerFunc(func(workerCtx context.Context, _ *asynq.Task) error {
			if wtr, ok := langfuse.TraceFromContext(workerCtx); ok && wtr != nil {
				workerTraceID = wtr.ID
			}
			return nil
		}))
		require.NoError(t, mw.ProcessTask(context.Background(), enq.tasks[0]))
		require.Equal(t, tr.ID, workerTraceID, "AsynqMiddleware must resume the upload trace")
	})

	t.Run("cross-tenant shared agent marks source=shared without leaking borrower origin", func(t *testing.T) {
		_, _ = langfuse.Init(langfuse.Config{Enabled: false})
		svc, enq := newService(t)

		ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(41))
		ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "borrower-alice"})
		ctx = types.WithAuditAPIKey(ctx, types.AuditAPIKey{ID: 73, Name: "borrower-key"})
		ctx = types.WithModelAgent(ctx, &types.CustomAgent{ID: "shared-agent", TenantID: 84})

		_, err := svc.Create(
			ctx, 41, "borrower-sess", "notes.txt", "text/plain", 5, strings.NewReader("hello"),
			types.TemporaryDocumentCreateOptions{ResourceTenantID: 84},
		)
		require.NoError(t, err)
		require.Len(t, enq.tasks, 1)

		raw := string(enq.tasks[0].Payload())
		require.NotContains(t, raw, "borrower-alice")
		require.NotContains(t, raw, "borrower-sess")

		var got payloadEnvelope
		require.NoError(t, json.Unmarshal(enq.tasks[0].Payload(), &got))
		require.NotNil(t, got.ModelActivity)
		require.Equal(t, "shared", got.ModelActivity.Source)
		require.Nil(t, got.ModelActivity.Origin)
	})
}
