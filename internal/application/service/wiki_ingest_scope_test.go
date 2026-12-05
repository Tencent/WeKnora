package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

// wikiScopeCaptureModel records every prompt it receives so tests can assert
// which scope configuration actually reached the model. The citation pass
// fans batches out concurrently, so recording is mutex-guarded.
type wikiScopeCaptureModel struct {
	mu      sync.Mutex
	prompts []string
}

func (m *wikiScopeCaptureModel) Chat(
	_ context.Context, messages []chat.Message, _ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	var sb strings.Builder
	for _, msg := range messages {
		sb.WriteString(msg.Content)
		sb.WriteByte('\n')
	}
	m.mu.Lock()
	m.prompts = append(m.prompts, sb.String())
	m.mu.Unlock()
	return &types.ChatResponse{Content: `{"citations":{},"new_slugs":[]}`}, nil
}

func (*wikiScopeCaptureModel) ChatStream(
	context.Context, []chat.Message, *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	return nil, errors.New("scope tests do not use streaming")
}

func (*wikiScopeCaptureModel) GetModelName() string { return "wiki-scope-fixture" }
func (*wikiScopeCaptureModel) GetModelID() string   { return "wiki-scope-fixture" }

func (m *wikiScopeCaptureModel) captured() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.prompts...)
}

// TestClassifyChunkCitationsInjectsExtractionScope pins the fix for the
// secondary-extraction gap: new_slugs discovered by the citation pass must be
// governed by the SAME scope configuration as Pass 0 — the user's extraction
// instructions and the granularity threshold preset.
func TestClassifyChunkCitationsInjectsExtractionScope(t *testing.T) {
	chunks := []*types.Chunk{
		{ID: "chunk-1", ChunkIndex: 0, Content: "Alpha is a product.", ChunkType: types.ChunkTypeText},
	}
	candidatesXML := renderCandidateSlugsXML(
		[]extractedItem{{Name: "Alpha", Slug: "entity/alpha", Description: "a product"}}, nil)

	t.Run("instructions and granularity reach the model", func(t *testing.T) {
		model := &wikiScopeCaptureModel{}
		svc := &wikiIngestService{}
		batchCtx := &WikiBatchContext{
			ExtractionGranularity:  types.WikiExtractionFocused,
			ExtractionInstructions: "Only extract products and versions.",
		}
		_, _, batches := svc.classifyChunkCitations(
			context.Background(), model, candidatesXML, chunks, "English", batchCtx)
		if batches != 1 {
			t.Fatalf("batches = %d, want 1", batches)
		}
		prompts := model.captured()
		if len(prompts) != 1 {
			t.Fatalf("model calls = %d, want 1", len(prompts))
		}
		for _, want := range []string{
			// The closing tag only exists when a business block was actually
			// appended — the template's precedence clause merely references
			// the opening tag name.
			"</wiki_extraction_business_instructions>",
			"Only extract products and versions.",
			"FOCUSED mode",
			"Extraction scope for new items",
			"TAKE PRECEDENCE",
		} {
			if !strings.Contains(prompts[0], want) {
				t.Errorf("citation prompt missing %q", want)
			}
		}
	})

	t.Run("empty instructions append no business block", func(t *testing.T) {
		model := &wikiScopeCaptureModel{}
		svc := &wikiIngestService{}
		batchCtx := &WikiBatchContext{ExtractionGranularity: types.WikiExtractionStandard}
		svc.classifyChunkCitations(
			context.Background(), model, candidatesXML, chunks, "English", batchCtx)
		prompts := model.captured()
		if len(prompts) != 1 {
			t.Fatalf("model calls = %d, want 1", len(prompts))
		}
		if strings.Contains(prompts[0], "</wiki_extraction_business_instructions>") {
			t.Error("empty instructions must not append a business block")
		}
		if !strings.Contains(prompts[0], "STANDARD mode") {
			t.Error("granularity guidance must reach the citation pass even without instructions")
		}
	})
}

// TestGranularityGuidanceHasNoNumericQuota guards the scope-driven contract:
// the presets define WHAT qualifies, never HOW MANY. Numeric caps belong to
// MaxPagesPerIngest (code-level safety valve), not to extraction prompts.
func TestGranularityGuidanceHasNoNumericQuota(t *testing.T) {
	for _, g := range []string{"focused", "standard", "exhaustive"} {
		text := agent.WikiGranularityGuidance(g)
		if strings.Contains(text, "3-7") || strings.Contains(text, "At most") {
			t.Errorf("%s guidance still carries a numeric quota", g)
		}
	}
}

// TestExtractionPromptsDeclareBusinessInstructionPrecedence ensures the
// scope-driven extraction prompts (Pass 0 and the citation secondary task)
// carry both the granularity preset and the clause letting user instructions win.
func TestExtractionPromptsDeclareBusinessInstructionPrecedence(t *testing.T) {
	prompts := map[string]string{
		"WikiCandidateSlugPrompt": agent.WikiCandidateSlugPrompt,
		"WikiChunkCitationPrompt": agent.WikiChunkCitationPrompt,
	}
	for name, tpl := range prompts {
		if !strings.Contains(tpl, "TAKE PRECEDENCE") {
			t.Errorf("%s missing business-instruction precedence clause", name)
		}
		if !strings.Contains(tpl, "{{.GranularityGuidance}}") {
			t.Errorf("%s missing granularity guidance injection", name)
		}
	}
}
