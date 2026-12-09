package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiInputTracePostgresAcknowledgesOnlyCurrentCommittedContribution(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	addWikiSelectionDocument(t, f.DB, "ack-co-source", "web", "completed", "enabled")
	repo := repository.NewWikiPageRepository(f.DB)
	begin := func() context.Context {
		ctx, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
		require.NoError(t, err)
		return repository.WithWikiRecoveryBatch(ctx)
	}
	oldCtx := begin()
	trace, _ := repository.StartWikiInputTrace(oldCtx, "public-two-doc", "ack-co-source")
	page := &types.WikiPage{
		ID:              "ack-page",
		TenantID:        1,
		KnowledgeBaseID: "public-two",
		Slug:            "concept/ack-page",
		Title:           "Verified contribution",
		Content:         "Already committed source-grounded content",
		Status:          "published",
		PageType:        "concept",
		Version:         1,
		LastEditSource:  types.WikiEditSourcePipeline,
		SourceRefs:      types.StringArray{"public-two-doc"},
	}
	require.NoError(t, repo.Create(trace, page))
	data := map[string]string{
		"NewContent":           "Source contribution",
		"SharedSourceContexts": "Verified co-source context",
		"Language":             "English",
	}
	inputFor := func(ctx context.Context) repository.WikiCheckpointInput {
		revision, content, ok := repository.WikiPhysicalSourceFingerprints(ctx, []string{"public-two-doc"})
		require.True(t, ok)
		fullRevision, fullContent, ok := repository.WikiPhysicalSourceFingerprints(ctx, nil)
		require.True(t, ok)
		i := repository.WikiCheckpointInput{
			TenantID:               1,
			KnowledgeBaseID:        "public-two",
			DocumentIDs:            []string{"public-two-doc"},
			SourceRevision:         revision,
			SourceContentHash:      content,
			SourceSetFingerprint:   physicalDigest([]string{fullRevision, fullContent}),
			PageID:                 page.ID,
			PageSlug:               page.Slug,
			PageETag:               page.BodyDependencyETag(),
			PageEditSource:         types.WikiEditSourcePipeline,
			ModelID:                "model",
			ModelConfigFingerprint: strings.Repeat("c", 64),
			PromptVersion:          strings.Repeat("d", 64),
		}
		i.ApplicationKey = repository.WikiCheckpointApplicationKey(i, data)
		return i
	}
	oldInput := inputFor(oldCtx)
	raw, err := json.Marshal(oldInput)
	require.NoError(t, err)
	require.NoError(t, f.DB.Exec(
		`INSERT INTO wiki_generation_checkpoints
 (checkpoint_key,application_key,tenant_id,knowledge_base_id,page_slug,input_fingerprints,
 state,owner_token,batch_token,persisted_page_id,persisted_page_etag)
 VALUES (?,?,1,'public-two',?,?::jsonb,'persisted','original-owner','original-batch',?,?)`,
		strings.Repeat(
			"a",
			64,
		),
		oldInput.ApplicationKey,
		page.Slug,
		string(raw),
		page.ID,
		page.BodyDependencyETag(),
	).Error)
	// A lifecycle/timestamp write advances admission epochs without changing
	// the actual source inputs or any committed page/proof.
	require.NoError(
		t,
		f.DB.Exec("UPDATE knowledges SET updated_at=updated_at + interval '1 second' WHERE "+
			"id='public-two-doc'").Error,
	)
	ctx := begin()
	input := inputFor(ctx)
	require.NotEqual(t, oldInput.SourceRevision, input.SourceRevision)
	require.Equal(t, oldInput.SourceContentHash, input.SourceContentHash)
	matched, err := repository.WikiCheckpointAlreadyPersisted(ctx, repo, input)
	require.NoError(t, err)
	require.False(t, matched)
	matched, err = repository.WikiCheckpointAcknowledgeCurrent(ctx, repo, input, data)
	require.NoError(t, err)
	require.True(t, matched)
	var stored string
	require.NoError(
		t,
		f.DB.Raw("SELECT input_fingerprints::text FROM wiki_generation_checkpoints WHERE checkpoint_key=?",
			strings.Repeat("a", 64)).
			Scan(&stored).
			Error,
	)
	require.JSONEq(t, string(raw), stored, "acknowledgement must not rewrite original input evidence")
	data["NewContent"] = "Different contribution"
	matched, err = repository.WikiCheckpointAcknowledgeCurrent(ctx, repo, input, data)
	require.NoError(t, err)
	require.False(t, matched)
	data["NewContent"] = "Source contribution"
	other := input
	other.ModelConfigFingerprint = strings.Repeat("f", 64)
	matched, err = repository.WikiCheckpointAcknowledgeCurrent(ctx, repo, other, data)
	require.NoError(t, err)
	require.False(t, matched)
	// Direct citations still match, but an actual transitive co-source has
	// changed. Its current full proof must reject acknowledgement.
	require.NoError(
		t,
		f.DB.Exec(
			"UPDATE chunks SET content=content || ' changed co-source facts' WHERE "+
				"knowledge_id='ack-co-source'",
		).Error,
	)
	ctx = begin()
	input = inputFor(ctx)
	matched, err = repository.WikiCheckpointAcknowledgeCurrent(ctx, repo, input, data)
	require.NoError(t, err)
	require.False(t, matched)
	var acknowledged int
	require.NoError(
		t,
		f.DB.Raw("SELECT completed_acknowledgements FROM wiki_generation_checkpoints WHERE checkpoint_key=?",
			strings.Repeat("a", 64)).
			Scan(&acknowledged).
			Error,
	)
	require.Equal(t, 1, acknowledged)
}
