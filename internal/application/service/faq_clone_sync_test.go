package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestFAQCloneStatusSyncPreservesContentAndIndexState(t *testing.T) {
	for _, change := range []string{"enabled", "tag", "recommended", "answer_strategy"} {
		t.Run(change, func(t *testing.T) {
			f := newFAQWriteFixture(t)
			const body = "Restart the worker to reload the configuration."
			require.NoError(t, f.db.Model(&types.Chunk{}).Where("id IN ?", []string{"one", "two"}).
				Updates(map[string]any{
					"content": body, "status": int(types.ChunkStatusIndexed),
					"tag_id": "", "flags": 0, "metadata": types.JSON(`{"answer_strategy":"all"}`),
				}).Error)
			fields := map[string]any{}
			switch change {
			case "enabled":
				fields["is_enabled"] = false
			case "tag":
				fields["tag_id"] = "foreign"
			case "recommended":
				fields["flags"] = int(types.ChunkFlagRecommended)
			case "answer_strategy":
				fields["metadata"] = types.JSON(`{"answer_strategy":"random"}`)
			}
			require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "two").Updates(fields).Error)
			pairs := []types.FAQChunkSyncPair{{SrcChunkID: "two", DstChunkID: "one"}}
			resolve := func(string) string { return "tag" }
			plan, err := f.svc.buildFAQStatusSyncPlan(f.ctx, 7, 7, pairs, resolve)
			require.NoError(t, err)
			require.Len(t, plan.Pairs, 1)
			err = f.svc.syncFAQChunkStatusBatch(f.ctx, f.kb, plan.Pairs, plan.SrcByID, plan.DstByID, resolve)
			require.NoError(t, err)
			chunk, err := f.chunks.GetChunkByID(f.ctx, 7, "one")
			require.NoError(t, err)
			require.Equal(t, body, chunk.Content)
			require.Equal(t, int(types.ChunkStatusIndexed), chunk.Status)
			plan, err = f.svc.buildFAQStatusSyncPlan(f.ctx, 7, 7, pairs, resolve)
			require.NoError(t, err)
			require.Empty(t, plan.Pairs, "the requested status changes must still be applied")
		})
	}
}

// Seed historical states directly: normal FAQ edits reject duplicate questions.
// Keep the actual transfer checks, SQL diff, SQLite index and task progress.
func newFAQCloneFixture(t *testing.T, src, dst []*types.Chunk) *reparseE2EHarness {
	t.Helper()
	h := newReparseE2EHarness(t)
	require.NoError(t, h.db.AutoMigrate(&types.KnowledgeTag{}))
	h.searchSvc.repo = repository.NewKnowledgeBaseRepository(h.db)
	h.svc.kbService = h.searchSvc
	h.svc.tagRepo = repository.NewKnowledgeTagRepository(h.db)
	ctx := types.WithExecutionTenant(context.Background(), h.tenant.ID)
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, h.tenant)
	for _, side := range []struct {
		id     string
		chunks []*types.Chunk
	}{{"src", src}, {"dst", dst}} {
		kb := &types.KnowledgeBase{
			ID: side.id, TenantID: h.tenant.ID, Name: side.id,
			Type: types.KnowledgeBaseTypeFAQ, EmbeddingModelID: "embed-4d",
		}
		kb.EnsureDefaults()
		doc := &types.Knowledge{
			ID: side.id + "-doc", TenantID: h.tenant.ID, KnowledgeBaseID: kb.ID,
			Type: types.KnowledgeTypeFAQ, EmbeddingModelID: kb.EmbeddingModelID,
		}
		require.NoError(t, h.db.Create(kb).Error)
		require.NoError(t, h.db.Create(doc).Error)
		var indexed []*types.Chunk
		for i, c := range side.chunks {
			c.ID = fmt.Sprintf("%s-%d", side.id, i)
			c.TenantID, c.KnowledgeBaseID, c.KnowledgeID = h.tenant.ID, kb.ID, doc.ID
			if c.Status == int(types.ChunkStatusIndexed) {
				indexed = append(indexed, c)
			}
		}
		require.NoError(t, h.svc.chunkRepo.CreateChunks(ctx, side.chunks))
		require.NoError(t, h.svc.indexFAQChunks(ctx, kb, doc, indexed, h.models.models["embed-4d"], false, false))
	}
	return h
}

func faqCloneRow(t *testing.T, answers ...string) *types.Chunk {
	t.Helper()
	m := &types.FAQChunkMetadata{StandardQuestion: "contact", Answers: answers}
	c := &types.Chunk{
		ChunkType: types.ChunkTypeFAQ, Status: int(types.ChunkStatusIndexed),
		Content:   buildFAQChunkContent(m, types.FAQIndexModeQuestionAnswer),
		IsEnabled: true, Flags: types.ChunkFlagRecommended,
	}
	require.NoError(t, c.SetFAQMetadata(m))
	return c
}

func processFAQClone(t *testing.T, h *reparseE2EHarness, taskID string, want int) {
	t.Helper()
	ctx := context.Background()
	raw, err := json.Marshal(types.KBClonePayload{
		TaskID: taskID, TenantID: h.tenant.ID, SourceID: "src", TargetID: "dst",
	})
	require.NoError(t, err)
	cloneErr := h.svc.ProcessKBClone(ctx, asynq.NewTask(types.TypeKBClone, raw))
	p, err := h.svc.GetKBCloneProgress(ctx, taskID)
	require.NoError(t, err)
	if want < 0 {
		require.Error(t, cloneErr)
		require.Equal(t, types.KBCloneStatusFailed, p.Status)
		require.NotEmpty(t, p.Error)
		require.NotContains(t, p.Error, "Email")
		return
	}
	require.NoError(t, cloneErr)
	require.Equal(t, types.KBCloneStatusCompleted, p.Status)
	require.Equal(t, want, p.Total)
	require.Equal(t, want, p.Processed)
}

func TestFAQClonePairsEveryOccurrence(t *testing.T) {
	a := func() *types.Chunk { return faqCloneRow(t, "Email,Phone") }
	b := func() *types.Chunk { return faqCloneRow(t, "Email", "Phone") }
	stored := func() *types.Chunk {
		c := a()
		c.Status = int(types.ChunkStatusStored)
		return c
	}
	empty := func() *types.Chunk {
		c := a()
		c.ContentHash = ""
		return c
	}
	disabled := func() *types.Chunk {
		c := a()
		c.IsEnabled = false
		return c
	}
	for _, tc := range []struct {
		name     string
		src, dst []*types.Chunk
		ops      int
		keep     []string
	}{
		{"keep second collision", []*types.Chunk{b()}, []*types.Chunk{a(), b()}, 1, []string{"dst-1"}},
		{"reverse", []*types.Chunk{a(), b()}, []*types.Chunk{b(), a()}, 0, []string{"dst-0", "dst-1"}},
		{"add missing", []*types.Chunk{a(), b()}, []*types.Chunk{a()}, 1, []string{"dst-0"}},
		{"extra duplicate", []*types.Chunk{a()}, []*types.Chunk{a(), a()}, 1, []string{"dst-0"}},
		{
			"same content different states",
			[]*types.Chunk{disabled(), a()},
			[]*types.Chunk{a(), disabled()},
			0,
			[]string{"dst-0", "dst-1"},
		},
		{"reserve exact status", []*types.Chunk{disabled(), a()}, []*types.Chunk{a()}, 1, []string{"dst-0"}},
		{"empty hash duplicates", []*types.Chunk{empty()}, []*types.Chunk{empty(), empty()}, 1, []string{"dst-0"}},
		{"empty hash equivalent", []*types.Chunk{a()}, []*types.Chunk{empty()}, 0, []string{"dst-0"}},
		{"empty hash changed", []*types.Chunk{empty()}, []*types.Chunk{b()}, 2, nil},
		{"prefer indexed", []*types.Chunk{a()}, []*types.Chunk{stored(), a()}, 1, []string{"dst-1"}},
		{"retry unchanged", []*types.Chunk{a()}, []*types.Chunk{stored()}, 2, nil},
		{"retry split", []*types.Chunk{b()}, []*types.Chunk{stored()}, 2, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFAQCloneFixture(t, tc.src, tc.dst)
			type state struct {
				Metadata  string
				IsEnabled bool
			}
			var expected []state
			for _, c := range tc.src {
				expected = append(expected, state{string(c.Metadata), c.IsEnabled})
			}
			var prior []int64
			for i, want := range []int{tc.ops, 0} {
				processFAQClone(t, h, fmt.Sprintf("sync-%d", i), want)
				var chunks []types.Chunk
				require.NoError(t, h.db.Where("knowledge_base_id = ?", "dst").Order("id").Find(&chunks).Error)
				var got []state
				var kept []string
				for _, c := range chunks {
					require.Equal(t, int(types.ChunkStatusIndexed), c.Status)
					got = append(got, state{string(c.Metadata), c.IsEnabled})
					if strings.HasPrefix(c.ID, "dst-") {
						kept = append(kept, c.ID)
					}
				}
				require.ElementsMatch(t, expected, got)
				require.Equal(t, tc.keep, kept)
				var ids []int64
				require.NoError(t, h.db.Raw(
					"SELECT id FROM lite_embeddings WHERE knowledge_base_id = 'dst' ORDER BY id",
				).Scan(&ids).Error)
				require.Len(t, ids, len(expected))
				if i > 0 {
					require.Equal(t, prior, ids)
				}
				prior = ids
			}
		})
	}
}

func TestFAQCloneRejectsInvalidMetadataBeforeWrites(t *testing.T) {
	for _, side := range []string{"src", "dst"} {
		for name, bad := range map[string]string{
			"empty": "", "null": "null", "missing": "{}", "malformed": "{",
			"wrong type":  `{"standard_question":"contact","answers":"Email"}`,
			"no question": `{"standard_question":" ","answers":["Email"]}`,
			"no answers":  `{"standard_question":"contact","answers":[" "]}`,
		} {
			t.Run(side+"/"+name, func(t *testing.T) {
				h := newFAQCloneFixture(t,
					[]*types.Chunk{faqCloneRow(t, "Email"), faqCloneRow(t, "New")},
					[]*types.Chunk{faqCloneRow(t, "Email"), faqCloneRow(t, "Old")},
				)
				require.NoError(t, h.db.Exec("UPDATE chunks SET metadata=? WHERE id=?", bad, side+"-0").Error)
				// A matched row with a tag would create a target tag if validation ran late.
				require.NoError(t, h.db.Create(&types.KnowledgeTag{
					ID: "new", TenantID: h.tenant.ID, KnowledgeBaseID: "src", Name: "new",
				}).Error)
				require.NoError(t, h.db.Exec("UPDATE chunks SET tag_id='new' WHERE id='src-0'").Error)
				processFAQClone(t, h, "invalid", -1)
				var ids []string
				require.NoError(t, h.db.Raw(
					"SELECT id FROM chunks WHERE knowledge_base_id='dst' AND deleted_at IS NULL ORDER BY id",
				).Scan(&ids).Error)
				require.Equal(t, []string{"dst-0", "dst-1"}, ids)
				var indexed []string
				require.NoError(t, h.db.Raw(
					"SELECT chunk_id FROM lite_embeddings WHERE knowledge_base_id='dst' ORDER BY chunk_id",
				).Scan(&indexed).Error)
				require.Equal(t, ids, indexed)
				var tags int64
				require.NoError(t, h.db.Model(&types.KnowledgeTag{}).
					Where("knowledge_base_id='dst'").Count(&tags).Error)
				require.Zero(t, tags)
			})
		}
	}
}

func TestFAQCloneContentKey(t *testing.T) {
	base := types.FAQChunkMetadata{
		StandardQuestion: "聯絡 ＡＢＣ？", SimilarQuestions: []string{"Phone,Mail", "Web"},
		NegativeQuestions: []string{"A,B", "C"}, Answers: []string{"Email,Phone", "Web"},
	}
	for _, tc := range []struct {
		name   string
		change func(*types.FAQChunkMetadata)
		equal  bool
	}{
		{"normalization", func(m *types.FAQChunkMetadata) {
			m.StandardQuestion = "联络abc"
			m.SimilarQuestions = []string{"Web", "phone,mail?", "web", ""}
			m.NegativeQuestions = []string{" c ", "A,B"}
			m.Answers = []string{" Web ", "Email,Phone", "Web", " "}
			m.Version = 20
			m.Source = "other"
			m.AnswerStrategy = types.AnswerStrategyRandom
		}, true},
		{"question", func(m *types.FAQChunkMetadata) { m.StandardQuestion = "new question" }, false},
		{"similar", func(m *types.FAQChunkMetadata) { m.SimilarQuestions = []string{"Phone", "Mail,Web"} }, false},
		{"negative", func(m *types.FAQChunkMetadata) { m.NegativeQuestions = []string{"A", "B,C"} }, false},
		{"answers", func(m *types.FAQChunkMetadata) { m.Answers = []string{"Email", "Phone,Web"} }, false},
		{"case sensitive", func(m *types.FAQChunkMetadata) { m.Answers = []string{"email,Phone", "Web"} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := base
			tc.change(&changed)
			original, err := json.Marshal(base)
			require.NoError(t, err)
			updated, err := json.Marshal(changed)
			require.NoError(t, err)
			chunks := map[string]*types.Chunk{"a": {Metadata: original}, "b": {Metadata: updated}}
			before := string(updated)
			keys, err := faqCloneKeys("source", chunks, nil)
			require.NoError(t, err)
			require.Equal(t, tc.equal, keys["a"].content == keys["b"].content)
			require.Equal(t, before, string(chunks["b"].Metadata))
		})
	}
	// Both inputs used to flatten to contact|a|b||Email.
	keys, err := faqCloneKeys("source", map[string]*types.Chunk{
		"a": {Metadata: types.JSON(`{"standard_question":"contact|a","similar_questions":["b"],"answers":["Email"]}`)},
		"b": {Metadata: types.JSON(`{"standard_question":"contact","similar_questions":["a|b"],"answers":["Email"]}`)},
	}, nil)
	require.NoError(t, err)
	require.NotEqual(t, keys["a"].content, keys["b"].content)
}

func TestFAQCloneValidatesDiffBeforeResolvingTags(t *testing.T) {
	src := map[string]*types.Chunk{"s": faqCloneRow(t, "Email")}
	dst := map[string]*types.Chunk{"d": faqCloneRow(t, "Email")}
	src["s"].TagID = "src-tag"
	for _, diff := range []types.FAQChunkDiffResult{
		{ChunksToAdd: []string{"other"}, ChunksToDelete: []string{"d"}},
		{ChunksToAdd: []string{"s"}, ChunksToDelete: []string{"other"}},
		{MatchedPairs: []types.FAQChunkSyncPair{{SrcChunkID: "s", DstChunkID: "other"}}},
		{MatchedPairs: []types.FAQChunkSyncPair{{SrcChunkID: "other", DstChunkID: "d"}}},
		{ChunksToDelete: []string{"d"}},
		{ChunksToAdd: []string{"s"}},
	} {
		_, err := reconcileFAQCloneDiff(&diff, src, dst, func(string) string {
			t.Fatal("created tag before validating clone scope")
			return ""
		})
		require.Error(t, err)
	}
}

func TestFAQCloneValidatesUnexpectedChunkBeforeDeletion(t *testing.T) {
	h := newFAQCloneFixture(t, []*types.Chunk{faqCloneRow(t, "Email")}, []*types.Chunk{faqCloneRow(t, "Old")})
	// The KB-wide diff can see an orphan that was not in the document preflight.
	orphan := faqCloneRow(t, "Unexpected")
	orphan.ID, orphan.TenantID, orphan.KnowledgeBaseID, orphan.KnowledgeID = "orphan", h.tenant.ID, "src", "missing"
	require.NoError(t, h.svc.chunkRepo.CreateChunks(context.Background(), []*types.Chunk{orphan}))
	processFAQClone(t, h, "orphan", -1)
	c, err := h.svc.chunkRepo.GetChunkByID(context.Background(), h.tenant.ID, "dst-0")
	require.NoError(t, err)
	require.Equal(t, faqCloneRow(t, "Old").Metadata, c.Metadata)
}

func TestFAQCloneStatusOnlyRetainsLegacyHash(t *testing.T) {
	src, dst := faqCloneRow(t, "Email"), faqCloneRow(t, "Email")
	dst.ContentHash = ""
	h := newFAQCloneFixture(t, []*types.Chunk{src}, []*types.Chunk{dst})
	require.NoError(t, h.db.Create(&types.KnowledgeTag{
		ID: "support", TenantID: h.tenant.ID, KnowledgeBaseID: "src", Name: "Support",
	}).Error)
	require.NoError(t, h.db.Exec(
		"UPDATE chunks SET tag_id='support', is_enabled=false, flags=0 WHERE id='src-0'",
	).Error)
	var indexID int64
	require.NoError(t, h.db.Raw("SELECT id FROM lite_embeddings WHERE chunk_id='dst-0'").Scan(&indexID).Error)
	require.Positive(t, indexID)
	for i, want := range []int{1, 0} {
		processFAQClone(t, h, fmt.Sprintf("sync-%d", i), want)
		c, err := h.svc.chunkRepo.GetChunkByID(context.Background(), h.tenant.ID, "dst-0")
		require.NoError(t, err)
		require.Equal(t, dst.Metadata, c.Metadata)
		require.Empty(t, c.ContentHash)
		require.False(t, c.IsEnabled)
		require.Zero(t, c.Flags)
		require.NotEmpty(t, c.TagID)
		require.NotEqual(t, "support", c.TagID)
		var count int64
		require.NoError(t, h.db.Raw(`SELECT count(*) FROM lite_embeddings e JOIN knowledge_tags t ON e.tag_id=t.id
            WHERE e.id=? AND e.tag_id=? AND e.is_enabled=false AND t.knowledge_base_id='dst' AND t.name='Support'`,
			indexID, c.TagID).Scan(&count).Error)
		require.EqualValues(t, 1, count)
	}
}
