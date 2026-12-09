package memory

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	documentaclnative "github.com/Tencent/WeKnora/internal/documentacl/native"
	documentaclservice "github.com/Tencent/WeKnora/internal/documentacl/service"
	documentaclstore "github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestListDocumentsShowsHabitsNotOneOffs(t *testing.T) {
	svc, _, tenantRepo := newMemoryHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")

	ref := []types.MemoryDocAffinity{{
		KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1", Title: "排班手册",
	}}
	svc.RecordAnswerSources(ctx, ref)
	docs, total, err := svc.ListDocuments(ctx, 10, 0)
	require.NoError(t, err)
	require.Zero(t, total, "one citation is noise, not a habit")
	require.Empty(t, docs)

	svc.RecordAnswerSources(ctx, ref)
	docs, total, err = svc.ListDocuments(ctx, 10, 0)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, docs, 1)
	require.Equal(t, "排班手册", docs[0].Title)
	require.Equal(t, 2, docs[0].Hits)
	require.Equal(t, []string{"doc-1"}, svc.FamiliarKnowledgeIDs(ctx))
}

func TestListDocumentsDoesNotLeakAcrossPeople(t *testing.T) {
	svc, _, tenantRepo := newMemoryHarness(t)
	alice := enabledCtx(t, tenantRepo, 1, "alice")
	bob := enabledCtx(t, tenantRepo, 1, "bob")
	ref := []types.MemoryDocAffinity{{KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1", Title: "排班手册"}}
	svc.RecordAnswerSources(alice, ref)
	svc.RecordAnswerSources(alice, ref)

	docs, total, err := svc.ListDocuments(bob, 10, 0)
	require.NoError(t, err)
	require.Zero(t, total)
	require.Empty(t, docs)
	require.Empty(t, svc.FamiliarKnowledgeIDs(bob))
}

func TestDeleteDocumentStopsPersonalizingRetrieval(t *testing.T) {
	svc, _, tenantRepo := newMemoryHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	ref := []types.MemoryDocAffinity{{KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1", Title: "排班手册"}}
	svc.RecordAnswerSources(ctx, ref)
	svc.RecordAnswerSources(ctx, ref)

	docs, _, err := svc.ListDocuments(ctx, 10, 0)
	require.NoError(t, err)
	require.Len(t, docs, 1)
	require.NoError(t, svc.DeleteDocument(ctx, docs[0].ID))

	left, total, err := svc.ListDocuments(ctx, 10, 0)
	require.NoError(t, err)
	require.Zero(t, total)
	require.Empty(t, left)
	require.Empty(t, svc.DocumentAffinity(ctx, []string{"doc-1"}))
}

func TestClearDropsDocumentAffinity(t *testing.T) {
	svc, _, tenantRepo := newMemoryHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	ref := []types.MemoryDocAffinity{{KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1", Title: "排班手册"}}
	svc.RecordAnswerSources(ctx, ref)
	svc.RecordAnswerSources(ctx, ref)

	_, err := svc.Clear(ctx)
	require.NoError(t, err)
	docs, total, err := svc.ListDocuments(ctx, 10, 0)
	require.NoError(t, err)
	require.Zero(t, total)
	require.Empty(t, docs)
}

type affinityChecker func(context.Context, string, string) (bool, error)

func (f affinityChecker) Check(ctx context.Context, kb, id string) (bool, error) {
	return f(ctx, kb, id)
}

func TestDocumentAffinityRevocationFiltersEverythingAndKeepsVisiblePagination(t *testing.T) {
	svc, _, tenants := newMemoryHarness(t)
	ctx := enabledCtx(t, tenants, 1, "alice")
	allowFirst := true
	svc.documentACL = affinityChecker(func(_ context.Context, kb, id string) (bool, error) {
		if id == "error" {
			return false, errors.New("fixture unavailable")
		}
		return kb == "kb" && (id == "second" || id == "first" && allowFirst), nil
	})
	refs := []types.MemoryDocAffinity{
		{KnowledgeBaseID: "kb", KnowledgeID: "first", Title: "first"},
		{KnowledgeBaseID: "kb", KnowledgeID: "second", Title: "second"},
		{KnowledgeBaseID: "kb", KnowledgeID: "error", Title: "lookup failed"},
		{KnowledgeID: "unbound", Title: "legacy unbound"},
	}
	for i := 0; i < 3; i++ {
		svc.RecordAnswerSources(ctx, refs)
	}
	scope := scopeFor(t, ctx)
	stored, err := svc.repo.TopDocAffinity(ctx, scope, 10)
	require.NoError(t, err)
	require.Len(t, stored, 2, "unbound and failed lookups must not be stored")
	page, total, err := svc.ListDocuments(ctx, 1, 1)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.EqualValues(t, 2, total)
	allowFirst = false
	page, total, err = svc.ListDocuments(ctx, 1, 0)
	require.NoError(t, err)
	require.Len(t, page, 1)
	require.Equal(t, "second", page[0].KnowledgeID)
	require.EqualValues(t, 1, total)
	require.Equal(t, []string{"second"}, svc.FamiliarKnowledgeIDs(ctx))
	require.Equal(t, map[string]int{"second": 3}, svc.DocumentAffinity(ctx, []string{"first", "second"}))
	background := svc.RetrievalContextFor(ctx)
	require.Equal(t, []string{"second"}, background.Documents)
	require.Equal(
		t,
		[]types.ToolDocumentSource{{KnowledgeBaseID: "kb", KnowledgeID: "second"}},
		background.DocumentSources,
	)
	allowFirst = true
	require.ElementsMatch(t, []string{"first", "second"}, svc.FamiliarKnowledgeIDs(ctx))
}

func TestFamiliarDocumentTitlesFillSlotsAfterRevocation(t *testing.T) {
	svc, _, tenants := newMemoryHarness(t)
	ctx := enabledCtx(t, tenants, 1, "alice")
	refs := make([]types.MemoryDocAffinity, 0, 6)
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("revoked-%d", i)
		refs = append(refs, types.MemoryDocAffinity{KnowledgeBaseID: "kb", KnowledgeID: id, Title: id})
	}
	for i := 0; i < 3; i++ {
		svc.RecordAnswerSources(ctx, refs)
	}
	for i := 0; i < 2; i++ {
		svc.RecordAnswerSources(
			ctx,
			[]types.MemoryDocAffinity{{KnowledgeBaseID: "kb", KnowledgeID: "visible", Title: "visible title"}},
		)
	}
	svc.documentACL = affinityChecker(func(_ context.Context, _ string, id string) (bool, error) {
		return id == "visible", nil
	})
	require.Equal(t, []string{"visible title"}, svc.RetrievalContextFor(ctx).Documents)
}

func TestNativeMemoryKeepsDocumentAffinityWithoutACLMetadata(t *testing.T) {
	for _, mode := range []string{"native_constructor", "verified_sqlite"} {
		t.Run(mode, func(t *testing.T) {
			harness, db, tenants := newMemoryHarness(t)
			svc := NewMemoryService(harness.repo, tenants, nil, nil, nil, nil)
			if mode == "verified_sqlite" {
				nativeDB, err := documentaclstore.ForNativeSQLite(db)
				require.NoError(t, err)
				authorizer := documentaclservice.New(documentaclstore.New(nativeDB), time.Now)
				checker := documentaclnative.NewContentAccess(nil, authorizer, nil)
				svc = NewMemoryServiceWithDocumentACL(harness.repo, tenants, nil, nil, nil, nil, checker)
			}
			ctx := enabledCtx(t, tenants, 1, "alice")
			refs := []types.MemoryDocAffinity{{KnowledgeID: "legacy-doc", Title: "Operating guide"}}
			svc.RecordAnswerSources(ctx, refs)
			svc.RecordAnswerSources(ctx, refs)

			docs, total, err := svc.ListDocuments(ctx, 1, 0)
			require.NoError(t, err)
			require.EqualValues(t, 1, total)
			require.Len(t, docs, 1)
			require.Equal(t, "legacy-doc", docs[0].KnowledgeID)
			require.Equal(t, []string{"legacy-doc"}, svc.FamiliarKnowledgeIDs(ctx))
			require.Equal(t, map[string]int{"legacy-doc": 2}, svc.DocumentAffinity(ctx, []string{"legacy-doc"}))
			require.Equal(t, []string{"Operating guide"}, svc.RetrievalContextFor(ctx).Documents)
			require.NoError(t, svc.DeleteDocument(ctx, docs[0].ID))
		})
	}
}
