package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	documentaclnative "github.com/Tencent/WeKnora/internal/documentacl/native"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type aclTableChunks struct {
	interfaces.ChunkRepository
	reads  int
	rows   []*types.Chunk
	onRead func()
}

func (r *aclTableChunks) ListPagedChunksByKnowledgeID(
	context.Context, uint64, string, *types.Pagination, []types.ChunkType, []string,
	string, string, string, string, *bool,
) ([]*types.Chunk, int64, error) {
	r.reads++
	if r.onRead != nil {
		r.onRead()
	}
	return r.rows, int64(len(r.rows)), nil
}

type aclTableFile struct {
	interfaces.FileService
	reads  int
	data   string
	onRead func()
}

func (f *aclTableFile) GetFile(context.Context, string) (io.ReadCloser, error) {
	f.reads++
	if f.onRead != nil {
		f.onRead()
	}
	if f.data == "" {
		return nil, errors.New("fixture has no table payload")
	}
	return io.NopCloser(strings.NewReader(f.data)), nil
}

func TestAgentStructuredDocumentToolsRequireACL(t *testing.T) {
	knowledge := &types.Knowledge{
		ID: "doc", KnowledgeBaseID: "kb", TenantID: 1, FileType: "csv", FilePath: "fixture.csv",
	}
	knowledgeService := &readDocKnowledgeService{docs: map[string]*types.Knowledge{knowledge.ID: knowledge}}
	targets := types.SearchTargets{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb", TenantID: 1}}

	t.Run("schema", func(t *testing.T) {
		repo := &aclTableChunks{}
		tool := NewDataSchemaTool(knowledgeService, repo).WithSearchTargets(targets)
		_, err := tool.Execute(t.Context(), json.RawMessage(`{"knowledge_id":"doc"}`))
		require.Error(t, err)
		require.Zero(t, repo.reads, "without document ACL the tool must not read schema chunks")
	})

	t.Run("analysis", func(t *testing.T) {
		files := &aclTableFile{}
		tool := NewDataAnalysisTool(nil, knowledgeService, nil, files, nil, "session").WithSearchTargets(targets)
		_, err := tool.Execute(t.Context(), json.RawMessage(`{"knowledge_id":"doc"}`))
		require.Error(t, err)
		require.Zero(t, files.reads, "without document ACL the tool must not open the file")
	})
}

type tableDocumentChecker func(context.Context, string, string) (bool, error)

func (check tableDocumentChecker) Check(ctx context.Context, kb, doc string) (bool, error) {
	return check(ctx, kb, doc)
}

func TestAgentStructuredDocumentToolsRecheckAccessAndPublishSources(t *testing.T) {
	doc := &types.Knowledge{
		ID: "doc", KnowledgeBaseID: "kb", TenantID: 1, FileType: "csv", FilePath: "fixture.csv",
	}
	knowledgeService := &readDocKnowledgeService{docs: map[string]*types.Knowledge{doc.ID: doc}}
	targets := types.SearchTargets{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb", TenantID: 1}}
	wantSources := []types.ToolDocumentSource{{KnowledgeBaseID: doc.KnowledgeBaseID, KnowledgeID: doc.ID}}
	granted := true
	check := tableDocumentChecker(func(_ context.Context, kb, id string) (bool, error) {
		return granted && kb == doc.KnowledgeBaseID && id == doc.ID, nil
	})

	t.Run("schema", func(t *testing.T) {
		granted = true
		repo := &aclTableChunks{rows: []*types.Chunk{
			{ChunkType: types.ChunkTypeTableSummary, Content: "fixture summary"},
			{ChunkType: types.ChunkTypeTableColumn, Content: "fixture columns"},
		}}
		tool := NewDataSchemaTool(knowledgeService, repo).WithSearchTargets(targets).WithDocumentACL(check)
		args := json.RawMessage(`{"knowledge_id":"doc"}`)
		result, err := tool.Execute(t.Context(), args)
		require.NoError(t, err)
		require.True(t, result.Success)
		require.Equal(t, wantSources, result.DocumentSources)
		require.True(t, IsNativeDocumentResultTool(tool.Name()))
		repo.onRead = func() { granted = false }
		result, err = tool.Execute(t.Context(), args)
		require.ErrorIs(t, err, documentaclnative.ErrRetrievalUnavailable)
		require.False(t, result.Success)
		require.Empty(t, result.Output)
		require.Empty(t, result.Data)
	})

	t.Run("analysis", func(t *testing.T) {
		granted = true
		db := newPlainDuckDB(t)
		files := &aclTableFile{data: "name,value\nfixture,1\n"}
		tool := NewDataAnalysisTool(nil, knowledgeService, nil, files, db, "table-test").
			WithSearchTargets(targets).WithDocumentACL(check)
		t.Cleanup(func() { tool.Cleanup(context.Background()) })
		args := json.RawMessage(`{"knowledge_id":"doc","sql":"SELECT COUNT(*) FROM dataset"}`)
		result, err := tool.Execute(t.Context(), args)
		require.NoError(t, err)
		require.True(t, result.Success)
		require.Equal(t, wantSources, result.DocumentSources)
		require.True(t, IsNativeDocumentResultTool(tool.Name()))
		files.onRead = func() { granted = false }
		result, err = tool.Execute(t.Context(), args)
		require.ErrorIs(t, err, documentaclnative.ErrRetrievalUnavailable)
		require.False(t, result.Success)
		require.Empty(t, result.Output)
		require.Empty(t, result.Data)
	})
}
