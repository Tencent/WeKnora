package native

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type fakeEngine struct {
	interfaces.RetrieveEngineService
	calls      int
	engine     types.RetrieverEngineType
	rows       []*types.IndexWithScore
	onRetrieve func()
}

func (f *fakeEngine) EngineType() types.RetrieverEngineType { return f.engine }
func (f *fakeEngine) Retrieve(_ context.Context, p types.RetrieveParams) ([]*types.RetrieveResult, error) {
	f.calls++
	if f.onRetrieve != nil {
		f.onRetrieve()
	}
	for _, row := range f.rows {
		if len(p.KnowledgeIDs) == 0 || slices.Contains(p.KnowledgeIDs, row.KnowledgeID) {
			return []*types.RetrieveResult{
				{Results: []*types.IndexWithScore{row}, RetrieverEngineType: f.engine, RetrieverType: p.RetrieverType},
			}, nil
		}
	}
	return nil, nil
}

type fakeNativeRetrievalAuthorization struct {
	unrestricted bool
}

func (*fakeNativeRetrievalAuthorization) Scope(context.Context, string) ([]string, error) {
	return nil, nil
}

func (*fakeNativeRetrievalAuthorization) Check(context.Context, string, string) (bool, error) {
	return true, nil
}

func (a *fakeNativeRetrievalAuthorization) CheckUnrestrictedRetrieval(context.Context, string) (bool, error) {
	return a.unrestricted, nil
}

func TestPostgresRetrieverRequiresPredicate(t *testing.T) {
	engine := &fakeEngine{engine: types.PostgresRetrieverEngineType}
	guard := NewGuardedEngine(engine, &fakeNativeRetrievalAuthorization{unrestricted: true})
	results, err := guard.Retrieve(t.Context(), types.RetrieveParams{KnowledgeBaseIDs: []string{"kb"}, TopK: 1})
	if !errors.Is(err, ErrRetrievalUnavailable) || len(results) != 0 || engine.calls != 0 {
		t.Fatalf("missing PostgreSQL ACL predicate: %v %v calls=%d", results, err, engine.calls)
	}
}

func TestNonPostgresRetrieverHonorsUnrestrictedScope(t *testing.T) {
	ctx := t.Context()
	params := types.RetrieveParams{
		KnowledgeBaseIDs: []string{"kb"},
		TopK:             1, RetrieverType: types.VectorRetrieverType,
	}

	auth := &fakeNativeRetrievalAuthorization{unrestricted: true}
	engine := &fakeEngine{
		engine: types.SQLiteRetrieverEngineType,
		rows:   []*types.IndexWithScore{{KnowledgeID: "ordinary", KnowledgeBaseID: "kb", Score: 1}},
	}
	guard := NewGuardedEngine(engine, auth)
	result, err := guard.Retrieve(ctx, params)
	if err != nil || len(result) != 1 || len(result[0].Results) != 1 || result[0].Results[0].KnowledgeID != "ordinary" {
		t.Fatalf("ordinary scope: %v %v", result, err)
	}

	auth.unrestricted = false
	result, err = guard.Retrieve(ctx, params)
	if !errors.Is(err, ErrRetrievalUnavailable) || len(result) != 0 || engine.calls != 1 {
		t.Fatalf("restricted scope: %v %v calls=%d", result, err, engine.calls)
	}

	auth.unrestricted = true
	engine.onRetrieve = func() { auth.unrestricted = false }
	result, err = guard.Retrieve(ctx, params)
	if !errors.Is(err, ErrRetrievalUnavailable) || len(result) != 0 || engine.calls != 2 {
		t.Fatalf("scope restricted during recall: %v %v calls=%d", result, err, engine.calls)
	}

	auth.unrestricted = true
	engine.onRetrieve = nil
	engine.rows[0].KnowledgeBaseID = "different-kb"
	result, err = guard.Retrieve(ctx, params)
	if !errors.Is(err, ErrRetrievalUnavailable) || len(result) != 0 {
		t.Fatalf("unrelated result: %v %v", result, err)
	}
}
