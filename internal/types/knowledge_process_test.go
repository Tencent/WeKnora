package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func boolPtr(v bool) *bool {
	return &v
}

func TestKnowledgeProcessOverridesRoundtrip(t *testing.T) {
	k := &Knowledge{}
	overrides := &KnowledgeProcessOverrides{
		EnableMultimodel:      boolPtr(true),
		ChunkingConfig:        &ChunkingConfigOverride{ChunkSize: 1024},
		ParserEngineOverrides: map[string]string{"pdf_force_scanned": "true"},
	}
	require.NoError(t, k.SetProcessOverrides(overrides))
	got, err := k.ProcessOverrides()
	require.NoError(t, err)
	require.NotNil(t, got)
	require.True(t, *got.EnableMultimodel)
	require.Equal(t, 1024, got.ChunkingConfig.ChunkSize)
	require.Equal(t, "true", got.ParserEngineOverrides["pdf_force_scanned"])
}

func TestSetProcessOverridesPreservesOtherMetadata(t *testing.T) {
	k := &Knowledge{}
	manualMeta := NewManualKnowledgeMetadata("# hello", ManualKnowledgeStatusDraft, 1)
	require.NoError(t, k.SetManualMetadata(manualMeta))

	overrides := &KnowledgeProcessOverrides{
		EnableMultimodel: boolPtr(false),
	}
	require.NoError(t, k.SetProcessOverrides(overrides))

	gotManual, err := k.ManualMetadata()
	require.NoError(t, err)
	require.NotNil(t, gotManual)
	require.Equal(t, "# hello", gotManual.Content)
	require.Equal(t, ManualKnowledgeFormatMarkdown, gotManual.Format)
	require.Equal(t, ManualKnowledgeStatusDraft, gotManual.Status)

	gotOverrides, err := k.ProcessOverrides()
	require.NoError(t, err)
	require.NotNil(t, gotOverrides)
	require.False(t, *gotOverrides.EnableMultimodel)
}

func TestLegacyUploadFormAndExplicitRequestWithSameFields(t *testing.T) {
	const form = `{"chunking_config":{"chunk_size":800},"asr_config":{},"vlm_config":{"model_id":"old"},
	"enable_multimodel":true,"question_generation_config":{},"extract_config":{},"graph_enabled":false,
	"summary_enabled":false,"parser_engine_overrides":{"pdf_force_scanned":"true"}}`
	doc := &Knowledge{Metadata: JSON(`{"process_overrides":` + form + `,"reference":9007199254740993}`)}
	view := doc.WithDocumentOverrides()
	require.JSONEq(t, `{"reference":9007199254740993,"process_overrides":{
		"summary_enabled":false,"parser_engine_overrides":{"pdf_force_scanned":"true"}}}`, string(view.Metadata))
	require.Contains(t, string(view.Metadata), "9007199254740993")
	require.Contains(t, string(doc.Metadata), "old", "reading a document must not rewrite history")
	var request KnowledgeProcessOverrides
	require.NoError(t, json.Unmarshal([]byte(form), &request))
	require.NoError(t, doc.SetProcessOverrides(&request))
	require.NoError(t, doc.SetManualMetadata(NewManualKnowledgeMetadata("修订稿", ManualKnowledgeStatusPublish, 2)))
	rawView, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NotContains(t, string(rawView), "_explicit")
	require.NotContains(t, doc.GetMetadata()[metadataKeyProcessOverrides], "_explicit")
	choices, err := doc.ProcessOverrides()
	require.NoError(t, err)
	require.Equal(t, &request, choices)
	require.NoError(t, doc.SetProcessOverrides(&KnowledgeProcessOverrides{}))
	choices, err = doc.ProcessOverrides()
	require.NoError(t, err)
	require.Nil(t, choices)
	manual, err := doc.ManualMetadata()
	require.NoError(t, err)
	require.Equal(t, "修订稿", manual.Content)
}

func TestPreDeltaChunkSizeInheritsOverlap(t *testing.T) {
	doc := &Knowledge{Metadata: JSON(`{"process_overrides":{"chunking_config":{
		"chunk_size":1024,"chunk_overlap":0,"separators":null}}}`)}
	o, err := doc.ProcessOverrides()
	require.NoError(t, err)
	require.Equal(t, 1024, o.ChunkingConfig.ChunkSize)
	require.Nil(t, o.ChunkingConfig.ChunkOverlap)
	require.NotContains(t, string(doc.WithDocumentOverrides().Metadata), "chunk_overlap")
	o.ChunkingConfig.ChunkOverlap = new(0)
	require.NoError(t, doc.SetProcessOverrides(o))
	got, err := doc.ProcessOverrides()
	require.NoError(t, err)
	require.Equal(t, o, got)
}

func TestKnowledgeResponsesNeverExposeInlineVisionCredentials(t *testing.T) {
	doc := &Knowledge{ID: "doc", Metadata: JSON(`{"source":"手册","process_overrides":{
		"vlm_config":{"api_key":"docsecret","model_name":"vision","base_url":"https://example.com"}}}`)}
	for _, response := range []any{doc, []*Knowledge{doc}, []Knowledge{*doc}} {
		b, err := json.Marshal(response)
		require.NoError(t, err)
		require.NotContains(t, string(b), "docsecret")
		require.Contains(t, string(b), "手册")
		require.Contains(t, string(b), "vision")
	}
	metaMap := doc.GetMetadata()
	require.Equal(t, "手册", metaMap["source"])
	require.NotContains(t, metaMap[metadataKeyProcessOverrides], "docsecret")
	require.Contains(t, metaMap[metadataKeyProcessOverrides], "vision")
	stored, err := doc.ProcessOverrides()
	require.NoError(t, err)
	require.Equal(t, "docsecret", stored.VLMConfig.APIKey)
	edited, err := doc.WithDocumentOverrides().ProcessOverrides()
	require.NoError(t, err)
	edited.SummaryEnabled = new(false)
	require.NoError(t, doc.SetProcessOverrides(edited))
	require.Empty(t, edited.VLMConfig.APIKey)
	stored, err = doc.ProcessOverrides()
	require.NoError(t, err)
	require.Equal(t, "docsecret", stored.VLMConfig.APIKey)
	edited.VLMConfig.BaseURL = "https://other.example.com"
	require.NoError(t, doc.SetProcessOverrides(edited))
	stored, err = doc.ProcessOverrides()
	require.NoError(t, err)
	require.Empty(t, stored.VLMConfig.APIKey)
	doc.Metadata = JSON(`{"source":"手册","process_overrides":{"graph_enabled":3,"vlm_config":{"api_key":"docsecret"}}}`)
	b, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NotContains(t, string(b), "docsecret")
	require.Contains(t, string(b), "手册")
	malformedMeta := doc.GetMetadata()
	require.Equal(t, "手册", malformedMeta["source"])
	require.NotContains(t, malformedMeta[metadataKeyProcessOverrides], "docsecret")
}
