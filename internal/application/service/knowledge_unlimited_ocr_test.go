package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func standaloneOCRKB() *types.KnowledgeBase {
	return &types.KnowledgeBase{ID: "kb-1", TenantID: 1, ChunkingConfig: types.ChunkingConfig{
		ParserEngineRules: []types.ParserEngineRule{
			{FileTypes: []string{"png", "jpg", "jpeg"}, Engine: "unlimited_ocr"},
		},
	}}
}

func TestUnlimitedOCRImageImportGatesDoNotRequireVLM(t *testing.T) {
	kb := standaloneOCRKB()
	for _, fileType := range []string{"png", "jpg", ".JPEG"} {
		eff, err := resolveFileImportProcessConfig(t.Context(), kb, fileType, nil, nil)
		require.NoError(t, err, "explicit standalone OCR must pass the normal upload gate")
		require.False(t, eff.EnableMultimodel)
		require.False(t, eff.VLMConfig.IsEnabled())
		require.NoError(t, validateEffectiveProcessOverrides(eff, []string{fileType}))
	}
	eff := ResolveProcessConfig(kb, nil)
	require.Error(t, validateEffectiveProcessOverrides(eff, []string{"png", "gif"}),
		"mixed uploads retain VLM requirements")
	for _, engine := range []string{"", "simple", "builtin", "mineru", "UNLIMITED_OCR", " unlimited_ocr "} {
		kb.ChunkingConfig.ParserEngineRules[0].Engine = engine
		_, err := resolveFileImportProcessConfig(t.Context(), kb, "png", nil, nil)
		require.Error(t, err, "no implicit/default parser bypass: %q", engine)
	}
	kb = standaloneOCRKB()
	kb.ChunkingConfig.ParserEngineRules = append([]types.ParserEngineRule{
		{FileTypes: []string{"png"}, Engine: "simple"},
	}, kb.ChunkingConfig.ParserEngineRules...)
	_, err := resolveFileImportProcessConfig(t.Context(), kb, "png", nil, nil)
	require.Error(t, err, "the first matching rule controls the image prerequisite")
	kb = &types.KnowledgeBase{}
	overrides := &types.KnowledgeProcessOverrides{ParserEngineRules: standaloneOCRKB().ChunkingConfig.ParserEngineRules}
	eff, err = resolveFileImportProcessConfig(t.Context(), kb, "png", overrides, nil)
	require.NoError(t, err, "per-upload explicit parser rules have the same behavior")
	require.False(t, eff.EnableMultimodel)
	_, err = resolveFileImportProcessConfig(t.Context(), standaloneOCRKB(), "png",
		&types.KnowledgeProcessOverrides{ParserEngineRules: []types.ParserEngineRule{}}, nil)
	require.Error(t, err, "clearing the explicit rule restores the normal prerequisite")
}

func TestUnlimitedOCRNormalWorkerParsesImageWithoutVLM(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1,localhost")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	var modelCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/chat/completions", r.URL.Path)
		modelCalls.Add(1)
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": "stop", "message": map[string]string{
				"content": "<PAGE><BLOCK>text[0,0,1000,1000]<FORK>Readable OCR document text.",
			},
		}}}))
	}))
	defer server.Close()
	knowledge := &types.Knowledge{
		ID: "knowledge-ocr", TenantID: 1, KnowledgeBaseID: "kb-1", FileType: "png",
		FilePath: "scan.png", ParseStatus: types.ParseStatusPending,
	}
	chunkRepo := &inlineImageChunkRepo{}
	catalog := &fakeBindCatalog{resources: make(map[string]*types.StoredResource)}
	storage := &inlineImageStorageState{catalog: catalog}
	tracker := &inlineImageSpanTracker{}
	svc := &knowledgeService{
		repo:      &embedFailureKnowledgeRepo{knowledge: knowledge},
		kbService: &reparseFailureKBService{kb: standaloneOCRKB()},
		tenantRepo: &inlineImageTenantRepo{tenant: &types.Tenant{
			ID:                 1,
			ParserEngineConfig: &types.ParserEngineConfig{UnlimitedOCREndpoint: server.URL},
		}},
		tenantService: &inlineImageTenantService{},
		fileSvc:       inlineImageFileService{content: string(inlineImageTestPNG(t)), state: storage},
		imageResolver: docparser.NewImageResolver(), chunkRepo: chunkRepo, graphEngine: parentChildGraphRepo{},
		spanTracker: tracker, resourceCatalog: catalog,
	}
	payload := types.DocumentProcessPayload{
		TenantID: 1, KnowledgeID: knowledge.ID, KnowledgeBaseID: "kb-1",
		FilePath: "scan.png", FileName: "scan.png", FileType: "png", EnableMultimodel: false, Attempt: 1,
	}
	task := asynq.NewTask(types.TypeDocumentProcess, mustMarshalDocumentPayload(t, payload))
	err := svc.ProcessDocument(context.Background(), task)
	require.NoError(t, err)
	require.Equal(t, int32(1), modelCalls.Load(), "normal processing must reach the configured OCR reader")
	require.NotEqual(t, types.ParseStatusFailed, knowledge.ParseStatus, knowledge.ErrorMessage)
	require.True(t, chunkRepo.created)
	var content strings.Builder
	for _, chunk := range chunkRepo.chunks {
		_, _ = fmt.Fprint(&content, chunk.Content)
	}
	require.Contains(t, content.String(), "Readable OCR document text.")
	require.False(t, payload.EnableMultimodel, "standalone OCR must not turn on VLM enrichment")
}
