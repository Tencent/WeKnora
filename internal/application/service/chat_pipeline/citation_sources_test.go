package chatpipeline

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestExpandedContextHasSeparateCitationBodies(t *testing.T) {
	a := &types.Chunk{
		ID:              "a",
		KnowledgeID:     "doc",
		KnowledgeBaseID: "kb",
		Content:         "Opening greeting.",
		ParentChunkID:   "p",
		ChunkType:       types.ChunkTypeText,
		IsEnabled:       true,
	}
	b := &types.Chunk{
		ID:              "b",
		KnowledgeID:     "doc",
		KnowledgeBaseID: "kb",
		Content:         "Exact later quotation.",
		ParentChunkID:   "p",
		ChunkType:       types.ChunkTypeText,
		IsEnabled:       true,
		ChunkIndex:      1,
	}
	disabled := &types.Chunk{
		ID:              "disabled",
		KnowledgeID:     "doc",
		KnowledgeBaseID: "kb",
		Content:         "Exact later quotation.",
		ParentChunkID:   "p",
		ChunkType:       types.ChunkTypeText,
	}
	foreign := &types.Chunk{
		ID:              "foreign",
		KnowledgeID:     "other",
		KnowledgeBaseID: "kb",
		Content:         "Opening greeting.",
		IsEnabled:       true,
	}
	repo := &expandChunkRepo{
		chunks: map[string]*types.Chunk{
			"a": a,
			"p": {
				ID:        "p",
				ChunkType: types.ChunkTypeParentText,
			},
		},
		children: map[string][]*types.Chunk{"p": {
			a,
			b,
			disabled,
			foreign,
		}},
	}
	p := &PluginMerge{chunkRepo: repo}
	merged := &types.SearchResult{
		ID:               "a",
		KnowledgeID:      "doc",
		KnowledgeBaseID:  "kb",
		Content:          "Opening greeting.\n\nExact later quotation.",
		ContentRewritten: true,
	}
	p.attachCitationSources(context.Background(), []*types.SearchResult{merged})
	got := expandCitationSources([]*types.SearchResult{merged, merged})
	require.Len(t, got, 2)
	require.Equal(t, "a", got[0].ID)
	require.Equal(t, a.Content, got[0].Content)
	require.Equal(t, "b", got[1].ID)
	require.Equal(t, b.Content, got[1].Content)
	require.Empty(t, got[0].SubChunkID)
}

func TestExpandedEvidenceFailsClosedAndPreservesPlainSources(t *testing.T) {
	got := expandCitationSources([]*types.SearchResult{
		{
			ID:               "expanded",
			Content:          "parent text under child ID",
			ContentRewritten: true,
		},
		{
			ID:      "plain",
			Content: "actual source",
		},
	})
	require.Len(t, got, 1)
	require.Equal(t, "plain", got[0].ID)
}

// Merge scoping keeps a sibling's image Markdown out of the merged Content and
// ImageInfo, yet the prompt renders the sibling's raw citation body, so an
// answer may cite that image. The handle must therefore survive in the
// persisted reference (what the message-file proxy authorizes from), not only
// in the in-memory citation sources (#5069).
func TestCitationSourceImageHandleSurvivesReferencePersistence(t *testing.T) {
	const siblingHandle = "SiBlInGpIcTuRe00000000"
	hit := &types.Chunk{
		ID:              "hit",
		KnowledgeID:     "doc",
		KnowledgeBaseID: "kb",
		Content:         "Hit body.",
		ParentChunkID:   "p",
		ChunkType:       types.ChunkTypeText,
		IsEnabled:       true,
	}
	sibling := &types.Chunk{
		ID:              "sibling",
		KnowledgeID:     "doc",
		KnowledgeBaseID: "kb",
		Content:         "Sibling body\n\n![diagram](resource://" + siblingHandle + ")",
		ParentChunkID:   "p",
		ChunkType:       types.ChunkTypeText,
		IsEnabled:       true,
		ChunkIndex:      1,
	}
	repo := &expandChunkRepo{
		chunks: map[string]*types.Chunk{
			"hit": hit,
			"p":   {ID: "p", ChunkType: types.ChunkTypeParentText},
		},
		children: map[string][]*types.Chunk{"p": {hit, sibling}},
	}
	p := &PluginMerge{chunkRepo: repo}
	// The merged result mirrors resolveParentChunks' output for a text hit:
	// parent content pruned of the sibling's image Markdown, ImageInfo scoped
	// to the matched child (empty here), ContentRewritten set.
	merged := &types.SearchResult{
		ID:               "hit",
		KnowledgeID:      "doc",
		KnowledgeBaseID:  "kb",
		Content:          "Hit body.\n\nSibling body",
		ContentRewritten: true,
	}
	p.attachCitationSources(context.Background(), []*types.SearchResult{merged})

	exposed := false
	for _, source := range merged.CitationSources {
		if source.ID == "sibling" {
			exposed = strings.Contains(source.Content, types.BuildResourcePath(siblingHandle))
		}
	}
	require.True(t, exposed, "scenario must expose the sibling image body to the model")

	raw, err := json.Marshal(types.References{merged})
	require.NoError(t, err)
	require.Contains(t, string(raw), types.BuildResourcePath(siblingHandle))
}

func TestModelHandlesReferenceTheActualExpandedChild(t *testing.T) {
	a := &types.SearchResult{
		ID:              "opening",
		KnowledgeID:     "doc",
		KnowledgeBaseID: "kb",
		KnowledgeTitle:  "Report",
		Content:         "Opening greeting.",
	}
	b := &types.SearchResult{
		ID:              "later",
		KnowledgeID:     "doc",
		KnowledgeBaseID: "kb",
		KnowledgeTitle:  "Report",
		ChunkIndex:      1,
		Content:         "Exact later quotation.",
	}
	rendered := "old expanded context"
	manage := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query:         "question",
			SummaryConfig: types.SummaryConfig{Prompt: "system"},
		},
		PipelineState: types.PipelineState{
			RenderedContexts: rendered,
			UserContent:      rendered,
			MergeResult: []*types.SearchResult{{
				ID:               "opening",
				ContentRewritten: true,
				CitationSources: []*types.SearchResult{
					a,
					b,
				},
			}},
		},
	}
	messages, registry := prepareMessagesWithModelContext(context.Background(), manage)
	require.Contains(t, messages[1].Content, `<chunk id="chunk://2"`)
	require.Contains(t, registry.DecodeOutputText(`<ref id="chunk://2"/>`), `chunk_id="later"`)
	require.Contains(t, registry.DecodeOutputText(`<ref id="chunk://1"/>`), `chunk_id="opening"`)
	manage.MergeResult[0].CitationSources = nil
	messages, _ = prepareMessagesWithModelContext(context.Background(), manage)
	require.NotContains(t, messages[1].Content, rendered)
	require.Contains(t, messages[1].Content, "could not be verified")
}

func TestPrepareMessagesDropsRewrittenEvidenceWhenAnchorRevisionChanges(t *testing.T) {
	ctx := context.Background()
	repo := &expandChunkRepo{chunks: map[string]*types.Chunk{
		"edited": {
			ID: "edited", KnowledgeID: "document-a", KnowledgeBaseID: "knowledge-library",
			Content:   "Replacement passage written after reranking.",
			ChunkType: types.ChunkTypeText, IsEnabled: true, ContentRevision: 2,
		},
		"unchanged": {
			ID: "unchanged", KnowledgeID: "document-a", KnowledgeBaseID: "knowledge-library",
			Content:   "Verified original passage.",
			ChunkType: types.ChunkTypeText, IsEnabled: true, ContentRevision: 1,
		},
	}}
	merge := &PluginMerge{chunkRepo: repo}
	results := []*types.SearchResult{
		{
			ID: "edited", KnowledgeID: "document-a", KnowledgeBaseID: "knowledge-library",
			Content: "Stale expanded context.", ContentRewritten: true, ContentRevision: 1,
		},
		{
			ID: "unchanged", KnowledgeID: "document-a", KnowledgeBaseID: "knowledge-library",
			Content: "Larger context around verified passage.", ContentRewritten: true, ContentRevision: 1,
		},
		{
			ID: "plain", KnowledgeID: "other", KnowledgeBaseID: "knowledge-library",
			Content: "Plain result without a reconstruction lookup.",
		},
	}
	merge.attachCitationSources(ctx, results)
	const rendered = "Stale expanded context."
	manage := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query: "question", SummaryConfig: types.SummaryConfig{Prompt: "system"},
		},
		PipelineState: types.PipelineState{
			RenderedContexts: rendered, UserContent: rendered + "\nQuestion: question", MergeResult: results,
		},
	}
	messages, refs := prepareMessagesWithModelContext(ctx, manage)
	require.Len(t, messages, 2)
	prompt := messages[1].Content
	require.NotContains(t, prompt, "Replacement passage written after reranking.")
	require.NotContains(t, prompt, rendered)
	require.Contains(t, prompt, "Verified original passage.")
	require.Contains(t, prompt, "Plain result without a reconstruction lookup.")
	require.Contains(t, refs.DecodeOutputText(`<ref id="chunk://1"/>`), `chunk_id="unchanged"`)
}

type sharedCitationAuthStub struct {
	sharedKBs  map[string]bool
	kbTenants  map[string]uint64
	refTenants map[string]uint64
	boundByKB  map[string]map[string]bool
}

func (s sharedCitationAuthStub) CheckTenantKBPermission(
	_ context.Context, kbID string, _ uint64, _ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	return types.OrgRoleViewer, s.sharedKBs[kbID], nil
}

func (s sharedCitationAuthStub) GetKnowledgeBasesByIDsOnly(
	_ context.Context, ids []string,
) ([]*types.KnowledgeBase, error) {
	out := make([]*types.KnowledgeBase, 0, len(ids))
	for _, id := range ids {
		if tid, ok := s.kbTenants[id]; ok {
			out = append(out, &types.KnowledgeBase{ID: id, TenantID: tid})
		}
	}
	return out, nil
}

func (s sharedCitationAuthStub) IsReferencedByKnowledgeBase(
	_ context.Context, tenantID uint64, kbID, ref string,
) (bool, error) {
	return s.kbTenants[kbID] == tenantID && s.boundByKB[kbID][ref], nil
}

func (s sharedCitationAuthStub) ResolvePath(
	_ context.Context, reference string,
) (string, *types.StoredResource, error) {
	handle, ok := types.ParseResourcePath(reference)
	if !ok {
		return reference, nil, nil
	}
	tid := s.refTenants[reference]
	if tid == 0 {
		return "", nil, access.ErrNotFound
	}
	return "local://2/img/" + handle + ".png", &types.StoredResource{
		Handle: handle, TenantID: tid, PhysicalPath: "local://2/img/" + handle + ".png",
	}, nil
}

// An image child citation source whose OCR/caption content omits the Markdown
// image still receives `![image](resource://...)` from getEnrichedPassageForChat.
// Its handle must survive JSON persistence on the merged SearchResult so
// org-shared KB viewers can authorize the rendered image, while unrelated text
// in caption/OCR metadata must never authorize another handle.
func TestImageChildCitationSourceEvidenceSurvivesPersistenceAndAuthorizes(t *testing.T) {
	const (
		kbID          = "33333333-3333-4333-8333-333333333333"
		imageHandle   = "ChIlDiMaGeHaNdLe000001"
		captionHandle = "CaPtIoNoNlYhAnDlE00002"
	)
	imageRef := types.BuildResourcePath(imageHandle)
	captionRef := types.BuildResourcePath(captionHandle)
	imageInfo, err := json.Marshal([]types.ImageInfo{{
		URL:     imageRef,
		Caption: "do not trust caption text " + captionRef,
	}})
	require.NoError(t, err)

	imgChunk := &types.Chunk{
		ID:              "img-ocr-1",
		KnowledgeID:     "doc-1",
		KnowledgeBaseID: kbID,
		ParentChunkID:   "text-parent-1",
		ChunkType:       types.ChunkTypeImageOCR,
		Content:         "图表识别文字：季度收入增长 32%",
		ImageInfo:       string(imageInfo),
		IsEnabled:       true,
	}
	textParent := &types.Chunk{
		ID:              "text-parent-1",
		KnowledgeID:     "doc-1",
		KnowledgeBaseID: kbID,
		ChunkType:       types.ChunkTypeText,
		Content:         "本节概述了季度业绩表现。",
		IsEnabled:       true,
	}
	repo := &expandChunkRepo{chunks: map[string]*types.Chunk{
		imgChunk.ID:   imgChunk,
		textParent.ID: textParent,
	}}

	merged := &types.SearchResult{
		ID:               imgChunk.ID,
		KnowledgeID:      "doc-1",
		KnowledgeBaseID:  kbID,
		ParentChunkID:    textParent.ID,
		ChunkType:        string(types.ChunkTypeImageOCR),
		Content:          textParent.Content + "\n\n" + imgChunk.Content,
		ImageInfo:        "",
		SubChunkID:       []string{imgChunk.ID},
		ContentRewritten: true,
	}
	(&PluginMerge{chunkRepo: repo}).attachCitationSources(context.Background(), []*types.SearchResult{merged})

	manage := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query:         "季度收入情况",
			SummaryConfig: types.SummaryConfig{Prompt: "system"},
		},
		PipelineState: types.PipelineState{
			RenderedContexts: "ctx",
			UserContent:      "ctx",
			MergeResult:      []*types.SearchResult{merged},
		},
	}
	messages, registry := prepareMessagesWithModelContext(context.Background(), manage)
	require.Contains(t, registry.DecodeOutputText(messages[1].Content), imageRef,
		"model prompt must expose the image child URL from ImageInfo")

	raw, err := json.Marshal(types.References{merged})
	require.NoError(t, err)
	var persisted types.References
	require.NoError(t, json.Unmarshal(raw, &persisted))

	callerCtx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 1, UserID: "viewer", Role: types.TenantRoleViewer,
	})
	stub := sharedCitationAuthStub{
		sharedKBs:  map[string]bool{kbID: true},
		kbTenants:  map[string]uint64{kbID: 2},
		refTenants: map[string]uint64{imageRef: 2, captionRef: 2},
		boundByKB:  map[string]map[string]bool{kbID: {imageRef: true, captionRef: true}},
	}
	auth := access.MessageKBShareAuthorizer{ShareGuard: stub, KBs: stub, Bindings: stub}
	msg := &types.Message{
		ID:                  "msg-rag-img",
		Role:                "assistant",
		AgentID:             "builtin-quick-answer",
		AgentTenantID:       1,
		Content:             "如图：![收入](" + imageRef + ") ![](" + captionRef + ")",
		KnowledgeReferences: persisted,
	}

	_, err = access.AuthorizeMessageFile(callerCtx, msg, imageRef, nil, stub, auth)
	require.NoError(t, err)

	_, err = access.AuthorizeMessageFile(callerCtx, msg, captionRef, nil, stub, auth)
	require.True(t, errors.Is(err, access.ErrForbidden),
		"handle appearing only inside ImageInfo.Caption must not authorize")
}

func TestRelativeImageCitationSourceEvidenceSurvivesPersistenceAndAuthorizes(t *testing.T) {
	const (
		kbID      = "33333333-3333-4333-8333-333333333333"
		imageRef  = "resource://AbCdEfGhIjKlMnOpQrStUv"
		orphanRef = "resource://ZbCdEfGhIjKlMnOpQrStUv"
	)
	info, err := json.Marshal([]types.ImageInfo{
		{OriginalURL: "images/board.png", URL: imageRef},
		{OriginalURL: "images/orphan.png", URL: orphanRef},
		{OriginalURL: "images/ambiguous.png", URL: "resource://1bCdEfGhIjKlMnOpQrStUv"},
		{OriginalURL: "images/ambiguous.png", URL: "resource://2bCdEfGhIjKlMnOpQrStUv"},
	})
	require.NoError(t, err)
	merged := &types.SearchResult{
		KnowledgeID: "doc-1", KnowledgeBaseID: kbID, Content: "Merged text without image addresses.",
		CitationSources: []*types.SearchResult{{
			ChunkType: string(types.ChunkTypeText),
			Content:   `![Board](images/board.png) <img src="images/ambiguous.png">`,
			ImageInfo: string(info),
		}},
	}
	recordCitationSourceEvidence(merged)
	require.Equal(t, []string{imageRef}, merged.EvidenceHandles)
	raw, err := json.Marshal(types.References{merged})
	require.NoError(t, err)
	var persisted types.References
	require.NoError(t, json.Unmarshal(raw, &persisted))

	callerCtx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 1, UserID: "viewer", Role: types.TenantRoleViewer,
	})
	stub := sharedCitationAuthStub{
		sharedKBs:  map[string]bool{kbID: true},
		kbTenants:  map[string]uint64{kbID: 2},
		refTenants: map[string]uint64{imageRef: 2, orphanRef: 2},
		boundByKB:  map[string]map[string]bool{kbID: {imageRef: true, orphanRef: true}},
	}
	auth := access.MessageKBShareAuthorizer{ShareGuard: stub, KBs: stub, Bindings: stub}
	msg := &types.Message{
		ID: "msg-rag-relative-img", Role: "assistant", AgentID: "builtin-quick-answer", AgentTenantID: 1,
		Content:             "![Board](" + imageRef + ") ![Other](" + orphanRef + ")",
		KnowledgeReferences: persisted,
	}
	_, err = access.AuthorizeMessageFile(callerCtx, msg, imageRef, nil, stub, auth)
	require.NoError(t, err)
	_, err = access.AuthorizeMessageFile(callerCtx, msg, orphanRef, nil, stub, auth)
	require.ErrorIs(t, err, access.ErrForbidden)
}

// When ParentSlotAggregation collapses an image_vector hit into a text parent
// hit, the image URL survives only in MatchedImages (with its own KB ID).
// Persisted references must still authorize that shared-KB image.
func TestParentSlotAggregationMatchedImageAuthorizesSharedKB(t *testing.T) {
	const (
		textKB   = "44444444-4444-4444-8444-444444444444"
		imageKB  = "55555555-5555-4555-8555-555555555555"
		chartRef = "resource://MaTcHeDiMaGe0000000001"
	)
	info, err := json.Marshal([]types.ImageInfo{{URL: chartRef, Caption: "Revenue chart"}})
	require.NoError(t, err)

	textHit := &types.SearchResult{
		ID: "page-1", KnowledgeID: "doc-1", KnowledgeBaseID: textKB, Score: 0.9,
		ChunkType: string(types.ChunkTypeText), Content: "Summary without image link",
	}
	imageHit := &types.SearchResult{
		ID: "chart-1", KnowledgeID: "doc-1", KnowledgeBaseID: imageKB, ParentChunkID: textHit.ID,
		Score: 0.8, ChunkType: string(types.ChunkTypeImageVector), Content: "Chart caption",
		ImageInfo: string(info),
	}
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{RerankTopK: 1, ParentSlotAggregation: true},
		PipelineState:   types.PipelineState{MergeResult: []*types.SearchResult{textHit, imageHit}},
	}
	require.Nil(t, (&PluginFilterTopK{}).OnEvent(
		context.Background(), types.FILTER_TOP_K, cm, func() *PluginError { return nil },
	))
	require.Len(t, cm.MergeResult, 1)

	raw, err := json.Marshal(types.References(cm.MergeResult))
	require.NoError(t, err)
	var persisted types.References
	require.NoError(t, json.Unmarshal(raw, &persisted))

	callerCtx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 1, UserID: "viewer", Role: types.TenantRoleViewer,
	})
	stub := sharedCitationAuthStub{
		sharedKBs:  map[string]bool{imageKB: true},
		kbTenants:  map[string]uint64{textKB: 2, imageKB: 2},
		refTenants: map[string]uint64{chartRef: 2},
		boundByKB:  map[string]map[string]bool{imageKB: {chartRef: true}},
	}
	auth := access.MessageKBShareAuthorizer{ShareGuard: stub, KBs: stub, Bindings: stub}
	msg := &types.Message{
		ID:                  "msg-matched-img",
		Role:                "assistant",
		AgentID:             "builtin-quick-answer",
		AgentTenantID:       1,
		Content:             "![chart](" + chartRef + ")",
		KnowledgeReferences: persisted,
	}

	_, err = access.AuthorizeMessageFile(callerCtx, msg, chartRef, nil, stub, auth)
	require.NoError(t, err)

	stub.sharedKBs[imageKB] = false
	_, err = access.AuthorizeMessageFile(callerCtx, msg, chartRef, nil, stub, auth)
	require.True(t, errors.Is(err, access.ErrForbidden))
}
