package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/application/repository"
	documentaclnative "github.com/Tencent/WeKnora/internal/documentacl/native"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestReadDocumentCitationIdentitySurvivesClientAndHistoryCompaction(t *testing.T) {
	knowledge := &types.Knowledge{
		ID: "doc-1", KnowledgeBaseID: "kb-1", Title: "Proposal.pptx", FileName: "Proposal.pptx",
	}
	rows := []readChunkRow{
		{chunk: &types.Chunk{ID: "chunk-1", Content: "First body"}},
		{chunk: &types.Chunk{
			ID: "chunk-2", Content: "Cited body",
			SourceLocators: types.SourceLocators{{Type: types.SourceLocatorSlide, Slide: 8}},
		}},
	}
	data := (&ReadDocumentTool{}).buildData(knowledge, 2, rows)
	result := &types.ToolResult{Success: true, Data: data, Output: "full model-only output"}
	steps := []types.AgentStep{{ToolCalls: []types.ToolCall{{Name: ToolReadDocument, Result: result}}}}
	stored := SanitizeAgentStepsForStorage(steps)[0].ToolCalls[0].Result
	for name, compact := range map[string]map[string]interface{}{
		"live":    SanitizeToolResultForClient(ToolReadDocument, result),
		"history": stored.Data,
	} {
		t.Run(name, func(t *testing.T) {
			if compact["knowledge_id"] != "doc-1" || compact["knowledge_base_id"] != "kb-1" ||
				compact["source_chunk_id"] != "chunk-2" {
				t.Fatalf("lost citation provenance: %#v", compact)
			}
			if !reflect.DeepEqual(compact["chunk_ids"], []string{"chunk-1", "chunk-2"}) {
				t.Fatalf("lost cited chunk IDs: %#v", compact["chunk_ids"])
			}
			if _, exists := compact["chunks"]; exists {
				t.Fatal("chunk bodies should still be omitted")
			}
		})
	}
	if len(data["chunks"].([]map[string]interface{})) != 2 || result.Output != "full model-only output" {
		t.Fatal("compaction must not mutate the full model result")
	}
}

// ---- fakes -----------------------------------------------------------------

type readDocKnowledgeService struct {
	interfaces.KnowledgeService
	docs        map[string]*types.Knowledge
	pages       map[string]*types.PageResult // keyed by kb id
	tags        map[string][]*types.KnowledgeTag
	listFilters []types.KnowledgeListFilter
}

func (f *readDocKnowledgeService) GetKnowledgeBatch(
	_ context.Context, _ uint64, ids []string,
) ([]*types.Knowledge, error) {
	out := make([]*types.Knowledge, 0, len(ids))
	for _, id := range ids {
		if k, ok := f.docs[id]; ok {
			out = append(out, k)
		}
	}
	return out, nil
}

func (f *readDocKnowledgeService) GetKnowledgeByIDOnly(_ context.Context, id string) (*types.Knowledge, error) {
	if k, ok := f.docs[id]; ok {
		return k, nil
	}
	return nil, errors.New("record not found")
}

func (f *readDocKnowledgeService) GetKnowledgeTags(
	_ context.Context, ids []string,
) (map[string][]*types.KnowledgeTag, error) {
	out := make(map[string][]*types.KnowledgeTag, len(ids))
	for _, id := range ids {
		if tags, ok := f.tags[id]; ok {
			out[id] = tags
		}
	}
	return out, nil
}

func (f *readDocKnowledgeService) ListPagedKnowledgeByKnowledgeBaseID(
	_ context.Context, kbID string, page *types.Pagination, filter types.KnowledgeListFilter,
) (*types.PageResult, error) {
	f.listFilters = append(f.listFilters, filter)
	result, ok := f.pages[kbID]
	if !ok {
		return &types.PageResult{Page: page.Page, PageSize: page.PageSize, Data: []*types.Knowledge{}}, nil
	}
	rows, _ := result.Data.([]*types.Knowledge)
	if len(filter.TagIDs) > 0 {
		wanted := make(map[string]bool, len(filter.TagIDs))
		for _, id := range filter.TagIDs {
			wanted[id] = true
		}
		tagged := make([]*types.Knowledge, 0, len(rows))
		for _, k := range rows {
			for _, tag := range f.tags[k.ID] {
				if wanted[tag.ID] {
					tagged = append(tagged, k)
					break
				}
			}
		}
		rows = tagged
	}
	if filter.Keyword != "" {
		filtered := make([]*types.Knowledge, 0, len(rows))
		for _, k := range rows {
			if strings.Contains(strings.ToLower(k.Title), strings.ToLower(filter.Keyword)) {
				filtered = append(filtered, k)
			}
		}
		rows = filtered
	}
	total := int64(len(rows))
	start := (page.Page - 1) * page.PageSize
	if start > len(rows) {
		start = len(rows)
	}
	end := start + page.PageSize
	if end > len(rows) {
		end = len(rows)
	}
	return &types.PageResult{Total: total, Page: page.Page, PageSize: page.PageSize, Data: rows[start:end]}, nil
}

type readDocChunkRepo struct {
	interfaces.ChunkRepository
	ordered  []*types.Chunk // document order
	listErr  error
	requests []types.Pagination
}

func (r *readDocChunkRepo) ListReadableDocumentChunks(
	_ context.Context, _ uint64, _, _ string, page *types.Pagination, _ []types.ChunkType,
) ([]*types.Chunk, int64, error) {
	if r.listErr != nil {
		return nil, 0, r.listErr
	}
	r.requests = append(r.requests, *page)
	start := (page.Page - 1) * page.PageSize
	end := start + page.PageSize
	total := int64(len(r.ordered))
	if start >= len(r.ordered) {
		return nil, total, nil
	}
	if end > len(r.ordered) {
		end = len(r.ordered)
	}
	out := make([]*types.Chunk, end-start)
	copy(out, r.ordered[start:end])
	return out, total, nil
}

func (r *readDocChunkRepo) ListChunksByParentIDs(context.Context, uint64, []string) ([]*types.Chunk, error) {
	return nil, nil
}

func (r *readDocChunkRepo) ListDocumentChunkNeighbors(
	_ context.Context, _ uint64, _, _ string, chunkIndex, before, after int, _ []types.ChunkType,
) ([]*types.Chunk, error) {
	var preceding, following []*types.Chunk
	for _, c := range r.ordered {
		switch {
		case c.ChunkIndex < chunkIndex:
			preceding = append(preceding, c)
		case c.ChunkIndex > chunkIndex && len(following) < after:
			following = append(following, c)
		}
	}
	if len(preceding) > before {
		preceding = preceding[len(preceding)-before:]
	}
	return append(preceding, following...), nil
}

type readDocChunkService struct {
	interfaces.ChunkService
	repo *readDocChunkRepo
}

func (s *readDocChunkService) GetChunkByIDOnly(_ context.Context, id string) (*types.Chunk, error) {
	for _, c := range s.repo.ordered {
		if c.ID == id {
			return c, nil
		}
	}
	return nil, errors.New("chunk not found")
}

func (s *readDocChunkService) GetRepository() interfaces.ChunkRepository { return s.repo }

func testDocumentChunks(knowledgeID string, n int) []*types.Chunk {
	chunks := make([]*types.Chunk, 0, n)
	for i := 0; i < n; i++ {
		chunks = append(chunks, &types.Chunk{
			ID: fmt.Sprintf("chunk-%d", i), TenantID: 7, KnowledgeID: knowledgeID, KnowledgeBaseID: "kb-1",
			ChunkIndex: i, ChunkType: types.ChunkTypeText, IsEnabled: true,
			Content: fmt.Sprintf("Section %d body. %s", i, engineSentence(i == 4 || i == 9)),
		})
	}
	return chunks
}

func engineSentence(present bool) string {
	if present {
		return "The psionic engine is here."
	}
	return ""
}

func newReadDocumentFixture(chunkCount int) (*ReadDocumentTool, *readDocChunkRepo) {
	doc := &types.Knowledge{
		ID: "doc-1", TenantID: 7, KnowledgeBaseID: "kb-1", Title: "Engine Manual", Type: "file",
		FileName: "manual.pdf", FileType: "pdf", FileSize: 2048, ParseStatus: "completed",
		Description: "How the engine works",
	}
	repo := &readDocChunkRepo{ordered: testDocumentChunks(doc.ID, chunkCount)}
	tool := NewReadDocumentTool(
		&readDocKnowledgeService{docs: map[string]*types.Knowledge{doc.ID: doc}},
		&readDocChunkService{repo: repo},
		types.SearchTargets{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 7}},
	)
	return tool, repo
}

func chunkIDsFromData(t *testing.T, data map[string]interface{}) []string {
	t.Helper()
	rows, ok := data["chunks"].([]map[string]interface{})
	if !ok {
		t.Fatalf("chunks payload = %#v", data["chunks"])
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, fmt.Sprint(r["chunk_id"]))
	}
	return ids
}

// ---- tests -----------------------------------------------------------------

func TestReadDocumentRequiresID(t *testing.T) {
	tool, _ := newReadDocumentFixture(3)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
	if err == nil || res.Success || !strings.Contains(res.Error, "id is required") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestReadDocumentPagesFromExactOffset(t *testing.T) {
	tool, repo := newReadDocumentFixture(12)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-1","offset":5,"limit":4}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if got := chunkIDsFromData(t, res.Data); strings.Join(got, ",") != "chunk-5,chunk-6,chunk-7,chunk-8" {
		t.Fatalf("window = %v", got)
	}
	if res.Data["next_offset"] != 9 || res.Data["total_chunks"] != int64(12) || res.Data["fetched_chunks"] != 4 {
		t.Fatalf("pagination data = %+v", res.Data)
	}
	if len(repo.requests) != 2 {
		t.Fatalf("an unaligned window needs exactly two page fetches, got %v", repo.requests)
	}
	info, _ := res.Data["document"].(map[string]interface{})
	if info["title"] != "Engine Manual" || info["file_type"] != "pdf" || info["chunk_count"] != int64(12) {
		t.Fatalf("document header = %+v", info)
	}
	if !strings.Contains(res.Output, `title="Engine Manual"`) ||
		!strings.Contains(res.Output, "<description>How the engine works</description>") {
		t.Fatalf("output header missing: %s", res.Output)
	}
}

func TestReadDocumentUnalignedWindowReachesDocumentEnd(t *testing.T) {
	tool, repo := newReadDocumentFixture(9)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-1","offset":6,"limit":4}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if got := chunkIDsFromData(t, res.Data); strings.Join(got, ",") != "chunk-6,chunk-7,chunk-8" {
		t.Fatalf("window past the document end = %v, want every remaining chunk", got)
	}
	if _, ok := res.Data["next_offset"]; ok {
		t.Fatalf("nothing remains after chunk-8: %+v", res.Data)
	}
	if len(repo.requests) != 2 {
		t.Fatalf("expected the second page to be fetched, requests=%v", repo.requests)
	}
}

func TestReadDocumentChunkContextNearDocumentEnd(t *testing.T) {
	tool, _ := newReadDocumentFixture(9)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"chunk-7","context":2}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if got := chunkIDsFromData(t, res.Data); strings.Join(got, ",") != "chunk-5,chunk-6,chunk-7,chunk-8" {
		t.Fatalf("context near the end = %v", got)
	}
	if res.Data["total_chunks"] != int64(9) {
		t.Fatalf("total = %+v", res.Data)
	}
}

type storedReadDocumentChunks struct {
	interfaces.ChunkService
	repo interfaces.ChunkRepository
}

func (s storedReadDocumentChunks) GetChunkByIDOnly(ctx context.Context, id string) (*types.Chunk, error) {
	return s.repo.GetChunkByIDOnly(ctx, id)
}

func (s storedReadDocumentChunks) GetRepository() interfaces.ChunkRepository { return s.repo }

type readDocumentAccess struct {
	documentaclnative.RetrievalAuthorization
	check func(context.Context, string, string) (bool, error)
}

func (a readDocumentAccess) Check(ctx context.Context, kb, id string) (bool, error) {
	return a.check(ctx, kb, id)
}

func TestReadDocumentNeighborOwnershipAndRevocation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Chunk{}))
	repo := repository.NewChunkRepository(db)
	tool, _ := newReadDocumentFixture(0)
	tool.chunkService = storedReadDocumentChunks{repo: repo}
	chunks := testDocumentChunks("doc-1", 6)
	chunks[1].KnowledgeID = "other-doc"
	chunks[3].KnowledgeBaseID = "other-kb"
	chunks[4].TenantID = 8
	ctx := context.Background()
	require.NoError(t, repo.CreateChunks(ctx, chunks))
	input := json.RawMessage(`{"id":"chunk-2","context":1}`)
	for _, scenario := range []struct {
		name         string
		checkAllowed []bool
	}{
		{name: "no authorization", checkAllowed: []bool{false}},
		{name: "granted", checkAllowed: []bool{true, true}},
		{name: "revoked during read", checkAllowed: []bool{true, false}},
		{name: "revoked before next read", checkAllowed: []bool{false}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			checks := 0
			tool.WithDocumentACL(readDocumentAccess{check: func(_ context.Context, kb, id string) (bool, error) {
				require.Equal(t, "kb-1", kb)
				require.Equal(t, "doc-1", id)
				require.Less(t, checks, len(scenario.checkAllowed))
				allowed := scenario.checkAllowed[checks]
				checks++
				return allowed, nil
			}})
			result, err := tool.Execute(ctx, input)
			require.Equal(t, len(scenario.checkAllowed), checks)
			if !scenario.checkAllowed[checks-1] {
				require.ErrorIs(t, err, documentaclnative.ErrRetrievalUnavailable)
				require.Nil(t, result)
				return
			}
			require.NoError(t, err)
			require.True(t, result.Success)
			require.Equal(t, []string{"chunk-0", "chunk-2", "chunk-5"}, chunkIDsFromData(t, result.Data))
			require.Equal(t, int64(3), result.Data["total_chunks"])
		})
	}
}

// Parent, summary and image chunks share the chunk_index sequence but are not
// readable text, so readable chunks have gaps in their indexes. Neighbours
// must follow the index order, not list positions derived from it.
func TestReadDocumentChunkContextFollowsIndexesAcrossGaps(t *testing.T) {
	tool, repo := newReadDocumentFixture(6)
	for i, c := range repo.ordered {
		c.ChunkIndex = i * 3 // 0, 3, 6, 9, 12, 15
	}
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"chunk-3","context":1}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if got := chunkIDsFromData(t, res.Data); strings.Join(got, ",") != "chunk-2,chunk-3,chunk-4" {
		t.Fatalf("neighbours across index gaps = %v", got)
	}
	rows := res.Data["chunks"].([]map[string]interface{})
	if rows[0]["role"] != "context_before" || rows[1]["role"] != "focus" || rows[2]["role"] != "context_after" {
		t.Fatalf("roles = %v %v %v", rows[0]["role"], rows[1]["role"], rows[2]["role"])
	}
}

func TestReadDocumentQueryWithChunkHandleSearchesOwningDocument(t *testing.T) {
	tool, _ := newReadDocumentFixture(12)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"chunk-1","query":"psionic"}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if res.Data["match_count"] != 2 || res.Data["query"] != "psionic" {
		t.Fatalf("query must run against the owning document, data=%+v", res.Data)
	}
}

func TestReadDocumentQueryStopsAtOutputBudget(t *testing.T) {
	tool, repo := newReadDocumentFixture(12)
	for _, c := range repo.ordered {
		c.Content = "needle " + strings.Repeat("x", 400)
	}
	ctx := WithOutputBudget(context.Background(), 1500)
	res, err := tool.Execute(ctx, json.RawMessage(`{"id":"doc-1","query":"needle"}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if res.Data["truncated"] != true {
		t.Fatalf("budget exhaustion must be reported: %+v", res.Data)
	}
	if fetched := res.Data["fetched_chunks"].(int); fetched == 0 || fetched >= 12 {
		t.Fatalf("expected a partial, budget-bound result, fetched=%d", fetched)
	}
}

func TestReadDocumentQueryKeepsRenderedPageWithinDefaultBudget(t *testing.T) {
	tool, repo := newReadDocumentFixture(4)
	repo.ordered[0].Content = "needle first " + strings.Repeat("a", 6000)
	repo.ordered[1].Content = "needle second " + strings.Repeat("b", 6500)
	repo.ordered[2].Content = "worksheet notes " + strings.Repeat("c", 5900)
	repo.ordered[3].Content = "needle final " + strings.Repeat("d", 6900)

	first, err := tool.Execute(t.Context(), json.RawMessage(`{"id":"doc-1","query":"needle"}`))
	if err != nil || !first.Success {
		t.Fatalf("query failed: %v", err)
	}
	rendered := modelcontext.NewRegistry(true).ModelToolResultForTool(ToolReadDocument, first)
	size := utf8.RuneCountInString(rendered)
	t.Logf("first model page: %d runes, budget: %d", size, DefaultMaxToolOutput)
	if size > DefaultMaxToolOutput {
		t.Errorf("model received %d runes, budget is %d", size, DefaultMaxToolOutput)
	}
	if first.Data["match_count"] != 2 || first.Data["next_offset"] != 3 || first.Data["truncated"] != true {
		t.Fatalf("expected two matches and offset 3, got match_count=%v next_offset=%v truncated=%v",
			first.Data["match_count"], first.Data["next_offset"], first.Data["truncated"])
	}

	next, err := tool.Execute(t.Context(), json.RawMessage(`{"id":"doc-1","query":"needle","offset":3}`))
	if err != nil || !next.Success || next.Data["match_count"] != 1 || next.Data["truncated"] != false {
		t.Fatalf("resume failed: %+v, err=%v", next, err)
	}
	rendered = modelcontext.NewRegistry(true).ModelToolResultForTool(ToolReadDocument, next)
	if !strings.Contains(rendered, "needle final") {
		t.Fatal("resumed page lost the deferred match")
	}
}

func TestReadDocumentQueryOmitsNeighborsThatWouldOverflow(t *testing.T) {
	tool, repo := newReadDocumentFixture(3)
	repo.ordered[0].Content = strings.Repeat("图", 1400)
	repo.ordered[1].Content = "needle: relevant worksheet answer"
	repo.ordered[2].Content = strings.Repeat("表", 1400)

	ctx := WithOutputBudget(t.Context(), 1500)
	result, err := tool.Execute(ctx, json.RawMessage(`{"id":"doc-1","query":"needle"}`))
	if err != nil || !result.Success {
		t.Fatalf("query failed: %v", err)
	}
	if got := chunkIDsFromData(t, result.Data); !reflect.DeepEqual(got, []string{"chunk-1"}) {
		t.Fatalf("got %v, expected only the matching chunk", got)
	}
	if result.Data["match_count"] != 1 || result.Data["truncated"] != false {
		t.Fatalf("omitted context should not mark a complete match list as truncated")
	}
}

func TestReadDocumentQueryAdvancesPastOversizedFirstMatch(t *testing.T) {
	tool, repo := newReadDocumentFixture(2)
	repo.ordered[0].Content = "needle " + strings.Repeat("a", 2000)
	repo.ordered[1].Content = "needle second"

	ctx := WithOutputBudget(t.Context(), 1500)
	result, err := tool.Execute(ctx, json.RawMessage(`{"id":"doc-1","query":"needle"}`))
	if err != nil || !result.Success || result.Data["match_count"] != 1 || result.Data["next_offset"] != 1 {
		t.Fatalf("oversized first match must advance the cursor: %+v, err=%v", result, err)
	}
	if got := chunkIDsFromData(t, result.Data); !reflect.DeepEqual(got, []string{"chunk-0"}) {
		t.Fatalf("got %v, expected the first match", got)
	}
}

func TestReadDocumentPageStopsAtOutputBudget(t *testing.T) {
	tool, repo := newReadDocumentFixture(12)
	for _, c := range repo.ordered {
		c.Content = strings.Repeat("x", 400)
	}
	ctx := WithOutputBudget(context.Background(), 2000)
	res, err := tool.Execute(ctx, json.RawMessage(`{"id":"doc-1","offset":2,"limit":10}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	got := chunkIDsFromData(t, res.Data)
	if len(got) == 0 || len(got) >= 10 {
		t.Fatalf("expected a partial, budget-bound page, got %v", got)
	}
	if res.Data["next_offset"] != 2+len(got) {
		t.Fatalf("next_offset must resume after the last returned chunk: %+v", res.Data)
	}

	// A single chunk larger than the budget is still returned so paging
	// always advances.
	repo.ordered[0].Content = strings.Repeat("y", 5000)
	res, err = tool.Execute(ctx, json.RawMessage(`{"id":"doc-1","limit":10}`))
	if err != nil || !res.Success || res.Data["next_offset"] != 1 {
		t.Fatalf("oversized first chunk: res=%+v err=%v", res, err)
	}
}

func TestReadDocumentLastPageHasNoNextOffset(t *testing.T) {
	tool, _ := newReadDocumentFixture(5)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-1","offset":0,"limit":20}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if _, ok := res.Data["next_offset"]; ok {
		t.Fatalf("complete read must not advertise a next page: %+v", res.Data)
	}
	if got := chunkIDsFromData(t, res.Data); len(got) != 5 {
		t.Fatalf("expected all 5 chunks, got %v", got)
	}
}

func TestReadDocumentOffsetOutOfRangeSuggestsValidOffset(t *testing.T) {
	tool, _ := newReadDocumentFixture(5)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-1","offset":40,"limit":20}`))
	if err != nil {
		t.Fatalf("out-of-range is a tool-level error, not a Go error: %v", err)
	}
	if res.Success || !strings.Contains(res.Error, "offset 40 is out of range") ||
		!strings.Contains(res.Error, "offset=0") {
		t.Fatalf("res=%+v", res)
	}
}

func TestReadDocumentByChunkHandleWithContext(t *testing.T) {
	tool, _ := newReadDocumentFixture(10)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"chunk-4","context":1}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if got := chunkIDsFromData(t, res.Data); strings.Join(got, ",") != "chunk-3,chunk-4,chunk-5" {
		t.Fatalf("context window = %v", got)
	}
	rows := res.Data["chunks"].([]map[string]interface{})
	if rows[0]["role"] != "context_before" || rows[1]["role"] != "focus" || rows[2]["role"] != "context_after" {
		t.Fatalf("roles = %v %v %v", rows[0]["role"], rows[1]["role"], rows[2]["role"])
	}
	if res.Data["focus_chunk_id"] != "chunk-4" || res.Data["single_chunk"] != false {
		t.Fatalf("data = %+v", res.Data)
	}
}

func TestReadDocumentByChunkHandleAloneIsSingleChunk(t *testing.T) {
	tool, _ := newReadDocumentFixture(3)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"chunk-2"}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if got := chunkIDsFromData(t, res.Data); strings.Join(got, ",") != "chunk-2" {
		t.Fatalf("chunks = %v", got)
	}
	if res.Data["single_chunk"] != true || res.Data["knowledge_title"] != "Engine Manual" {
		t.Fatalf("data = %+v", res.Data)
	}
}

func TestReadDocumentQueryReturnsMatchesWithContext(t *testing.T) {
	tool, _ := newReadDocumentFixture(12)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-1","query":"PSIONIC engine"}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	want := "chunk-3,chunk-4,chunk-5,chunk-8,chunk-9,chunk-10"
	if got := chunkIDsFromData(t, res.Data); strings.Join(got, ",") != want {
		t.Fatalf("matches with context = %v", got)
	}
	if res.Data["match_count"] != 2 || res.Data["truncated"] != false || res.Data["query"] != "PSIONIC engine" {
		t.Fatalf("data = %+v", res.Data)
	}
	rows := res.Data["chunks"].([]map[string]interface{})
	if rows[1]["role"] != "match" || rows[1]["match_snippet"] == nil {
		t.Fatalf("match row = %+v", rows[1])
	}
	if !strings.Contains(res.Output, "<query>PSIONIC engine</query>") {
		t.Fatalf("output = %s", res.Output)
	}
}

func TestReadDocumentQueryIsLiteralUnlessRegex(t *testing.T) {
	tool, repo := newReadDocumentFixture(3)
	repo.ordered[1].Content = "Compile with C++ and check v1.2"
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-1","query":"C++"}`))
	if err != nil || !res.Success || res.Data["match_count"] != 1 {
		t.Fatalf("literal C++ should match once: res=%+v err=%v", res, err)
	}
	res, err = tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-1","query":"C++","regex":true}`))
	if err == nil || res.Success || !strings.Contains(res.Error, "invalid regex") {
		t.Fatalf("C++ is not a valid regex: res=%+v err=%v", res, err)
	}
	alternation := json.RawMessage(`{"id":"doc-1","query":"v1\\.2|nothing","regex":true}`)
	res, err = tool.Execute(context.Background(), alternation)
	if err != nil || !res.Success || res.Data["match_count"] != 1 {
		t.Fatalf("regex alternation: res=%+v err=%v", res, err)
	}
}

func TestReadDocumentQueryMatchesEveryWordInAnyOrder(t *testing.T) {
	tool, repo := newReadDocumentFixture(4)
	repo.ordered[1].Content = "Let f(n,k) be the least size forcing a sunflower."
	repo.ordered[2].Content = "A sunflower alone."
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-1","query":"Sunflower  f(n,k)"}`))
	if err != nil || !res.Success || res.Data["match_count"] != 1 {
		t.Fatalf("words should match in any order, and only together: res=%+v err=%v", res, err)
	}
	rows := res.Data["chunks"].([]map[string]interface{})
	if rows[1]["chunk_id"] != "chunk-1" || rows[1]["role"] != "match" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestReadDocumentQueryWithoutMatchesKeepsHeader(t *testing.T) {
	tool, _ := newReadDocumentFixture(3)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-1","query":"absent"}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if res.Data["match_count"] != 0 || res.Data["fetched_chunks"] != 0 {
		t.Fatalf("data = %+v", res.Data)
	}
	if info, _ := res.Data["document"].(map[string]interface{}); info["title"] != "Engine Manual" {
		t.Fatalf("header must survive an empty match set: %+v", res.Data)
	}
}

func TestReadDocumentRejectsUnknownIDAndOutOfScopeDocument(t *testing.T) {
	tool, _ := newReadDocumentFixture(3)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"nope"}`))
	if err == nil || res.Success || !strings.Contains(res.Error, "neither a document") {
		t.Fatalf("unknown id: res=%+v err=%v", res, err)
	}

	foreign := &types.Knowledge{ID: "doc-2", TenantID: 9, KnowledgeBaseID: "kb-9", Title: "Other"}
	tool.knowledgeService = &readDocKnowledgeService{docs: map[string]*types.Knowledge{"doc-2": foreign}}
	res, err = tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-2"}`))
	if err == nil || res.Success || !strings.Contains(res.Error, "not accessible") {
		t.Fatalf("out-of-scope document: res=%+v err=%v", res, err)
	}
}

func TestReadDocumentSurfacesRepositoryFailure(t *testing.T) {
	tool, repo := newReadDocumentFixture(3)
	repo.listErr = errors.New("db down")
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-1"}`))
	if err == nil || res.Success || !strings.Contains(res.Error, "db down") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestReadDocumentFAQChunkExposesQuestion(t *testing.T) {
	tool, repo := newReadDocumentFixture(2)
	faq := repo.ordered[0]
	faq.ChunkType = types.ChunkTypeFAQ
	meta := &types.FAQChunkMetadata{StandardQuestion: "How to reset?", Answers: []string{"Hold the button."}}
	if err := faq.SetFAQMetadata(meta); err != nil {
		t.Fatal(err)
	}
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"chunk-0"}`))
	if err != nil || !res.Success {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if res.Data["faq_question"] != "How to reset?" || res.Data["faq_id"] != "chunk-0" {
		t.Fatalf("data = %+v", res.Data)
	}
	if !strings.Contains(res.Output, "<answer>Hold the button.</answer>") {
		t.Fatalf("output = %s", res.Output)
	}
}

// A truncated query result says where to continue, and offset resumes the
// scan there; matches past the cap used to be reachable only by paging the
// whole document.
func TestReadDocumentQueryContinuesFromNextOffset(t *testing.T) {
	tool, repo := newReadDocumentFixture(12)
	for _, c := range repo.ordered {
		c.Content = "needle " + strings.Repeat("x", 400)
	}
	ctx := WithOutputBudget(context.Background(), 1500)
	first, err := tool.Execute(ctx, json.RawMessage(`{"id":"doc-1","query":"needle"}`))
	if err != nil || !first.Success || first.Data["truncated"] != true {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	next, ok := first.Data["next_offset"].(int)
	if !ok || next <= 0 || next >= 12 {
		t.Fatalf("next_offset = %v", first.Data["next_offset"])
	}
	firstIDs := chunkIDsFromData(t, first.Data)

	second, err := tool.Execute(ctx, json.RawMessage(fmt.Sprintf(`{"id":"doc-1","query":"needle","offset":%d}`, next)))
	if err != nil || !second.Success {
		t.Fatalf("second=%+v err=%v", second, err)
	}
	secondIDs := chunkIDsFromData(t, second.Data)
	if len(secondIDs) == 0 {
		t.Fatal("continuation returned nothing")
	}
	for _, id := range secondIDs {
		for _, seen := range firstIDs {
			if id == seen && id != secondIDs[0] {
				t.Fatalf("continuation repeated %s: first=%v second=%v", id, firstIDs, secondIDs)
			}
		}
	}
}

func TestReadDocumentQueryCountsEscapedMarkupAndContinues(t *testing.T) {
	tool, repo := newReadDocumentFixture(3)
	repo.ordered[0].Content = "needle first " + strings.Repeat("<td>&</td>", 700)
	repo.ordered[1].Content = "needle second " + strings.Repeat("<td>&</td>", 700)
	repo.ordered[2].Content = "needle final"

	var found []string
	offset := 0
	for {
		input := json.RawMessage(fmt.Sprintf(`{"id":"doc-1","query":"needle","offset":%d}`, offset))
		result, err := tool.Execute(t.Context(), input)
		if err != nil || !result.Success {
			t.Fatalf("query failed at offset %d: %v", offset, err)
		}
		output := modelcontext.NewRegistry(true).ModelToolResultForTool(ToolReadDocument, result)
		size := utf8.RuneCountInString(output)
		t.Logf("offset %d rendered %d runes, next offset: %v", offset, size, result.Data["next_offset"])
		if size > DefaultMaxToolOutput {
			t.Fatalf("model received %d runes at offset %d, budget is %d", size, offset, DefaultMaxToolOutput)
		}
		for _, row := range result.Data["chunks"].([]map[string]interface{}) {
			if row["role"] == "match" {
				found = append(found, row["chunk_id"].(string))
			}
		}
		next, ok := result.Data["next_offset"].(int)
		if !ok {
			break
		}
		if next <= offset || next >= len(repo.ordered) {
			t.Fatalf("cursor must advance within the document, offset=%d next=%d", offset, next)
		}
		offset = next
	}
	if want := []string{"chunk-0", "chunk-1", "chunk-2"}; !reflect.DeepEqual(found, want) {
		t.Fatalf("match pagination got %v, want %v", found, want)
	}
}

func TestReadDocumentQueryBudgetsFAQAnswersAcrossScanPages(t *testing.T) {
	tool, repo := newReadDocumentFixture(readDocumentScanPageSize + 2)
	first := readDocumentScanPageSize - 2
	for i, chunk := range repo.ordered {
		chunk.ChunkType = types.ChunkTypeFAQ
		question := fmt.Sprintf("Question %d", i)
		answer := "Short answer"
		if i >= first {
			question = "needle " + question
			answer = strings.Repeat("a", 6600)
		}
		// Question-only indexing excludes the answer from Chunk.Content.
		chunk.Content = "Q: " + question + "\n"
		if err := chunk.SetFAQMetadata(&types.FAQChunkMetadata{
			StandardQuestion: question,
			Answers:          []string{answer},
		}); err != nil {
			t.Fatal(err)
		}
	}

	var matched []string
	var offsets []int
	for offset := 0; ; {
		args := json.RawMessage(fmt.Sprintf(`{"id":"doc-1","query":"needle","offset":%d}`, offset))
		res, err := tool.Execute(t.Context(), args)
		if err != nil || !res.Success {
			t.Fatalf("offset %d: %v", offset, err)
		}
		rendered := modelcontext.NewRegistry(true).ModelToolResultForTool(ToolReadDocument, res)
		size := utf8.RuneCountInString(rendered)
		t.Logf("offset=%d rendered=%d next_offset=%v", offset, size, res.Data["next_offset"])
		if size > DefaultMaxToolOutput {
			t.Fatalf("offset %d: rendered %d runes over budget %d", offset, size, DefaultMaxToolOutput)
		}
		for _, row := range res.Data["chunks"].([]map[string]interface{}) {
			if row["role"] == "match" {
				matched = append(matched, row["faq_id"].(string))
			}
		}
		next, ok := res.Data["next_offset"].(int)
		if !ok {
			break
		}
		if next <= offset || next >= len(repo.ordered) {
			t.Fatalf("offset %d did not advance to a valid position: %d", offset, next)
		}
		offsets = append(offsets, next)
		offset = next
	}

	var want []string
	for _, chunk := range repo.ordered[first:] {
		want = append(want, chunk.ID)
	}
	if !reflect.DeepEqual(matched, want) || len(offsets) == 0 || offsets[0] != readDocumentScanPageSize {
		t.Fatalf("matches=%v (want %v), cursors=%v (want first cursor %d)",
			matched, want, offsets, readDocumentScanPageSize)
	}
}
