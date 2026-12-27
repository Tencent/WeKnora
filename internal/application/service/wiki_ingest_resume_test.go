package service

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type wikiResumeChunks struct{ wikiPageRetryChunks }

func (c *wikiResumeChunks) ListChunksByKnowledgeIDAndTypes(
	ctx context.Context, tenant uint64, kid string, kinds []types.ChunkType,
) ([]*types.Chunk, error) {
	parts, err := c.wikiPageRetryChunks.ListChunksByKnowledgeIDAndTypes(ctx, tenant, kid, kinds)
	parts[0].KnowledgeBaseID = wikiIngestProgressTestKB
	parts[0].ID = "chunk-" + kid
	if kid == "slow" {
		parts[0].Content = strings.Repeat("长文档的分段抽取。\n", 9000)
	}
	return parts, err
}

// Use the real batch entry point and rebuild the service after every timeout.
// Only the last segment stalls. A sibling must be published before the parent
// deadline, even if the last segment never responds.
func TestWikiMapDeadlineIsolatesSiblingsAndResumesSegments(t *testing.T) {
	for _, tc := range []struct {
		name        string
		parallel    int
		recoverSlow bool
	}{{"resume", 2, true}, {"slow-first-serial", 1, true}, {"exhausted", 2, false}} {
		recoverSlow := tc.recoverSlow
		t.Run(tc.name, func(t *testing.T) {
			forWikiIngestProgressDBs(t, func(t *testing.T, db *gorm.DB) {
				if db.Name() == "postgres" {
					const sourceRefsDDL = "ALTER TABLE wiki_pages ALTER COLUMN source_refs " +
						"TYPE JSONB USING source_refs::jsonb"
					require.NoError(t, db.Exec(sourceRefsDDL).Error)
					require.NoError(t, db.Exec("CREATE EXTENSION IF NOT EXISTS pg_trgm").Error)
				}
				addr := os.Getenv("WEKNORA_TEST_REDIS_ADDR")
				if addr == "" {
					addr = miniredis.RunT(t).Addr()
				}
				rdb := redis.NewClient(&redis.Options{Addr: addr})
				t.Cleanup(func() { _ = rdb.Close() })
				var stalls atomic.Int32
				m := newWikiPageRetryModel()
				m.respond = func(ctx context.Context, purpose, prompt string, _ int) (string, error) {
					if purpose == "wiki_candidate_slug" && strings.Contains(prompt, "[Document Part 3 of 3]") {
						if stalls.Add(1) == 1 || !recoverSlow {
							<-ctx.Done()
							return "", ctx.Err()
						}
					}
					switch purpose {
					case "wiki_summary_segment", "wiki_summary_merge":
						return "SUMMARY: 分段\n\n保留尾段证据。", nil
					default:
						return wikiCostFixtureResponse(purpose, 2)
					}
				}
				runner := func() *wikiIngestService {
					s := newWikiIngestProgressService(t, db)
					s.kbService.(*wikiLookupKBService).kb.WikiConfig = &types.WikiConfig{IngestMapParallel: tc.parallel}
					s.redisClient = rdb
					s.chunkRepo = &wikiResumeChunks{}
					s.modelService = wikiPageRetryModelService{model: m}
					return s
				}
				for _, id := range []string{"slow", "fast"} {
					enqueueWikiIngestProgressDoc(t, runner(), db, id)
				}
				require.NoError(t, db.Exec("UPDATE knowledges SET pending_subtasks_count=1").Error)
				timeout := 2 * time.Second
				if db.Name() == "postgres" {
					timeout = 4 * time.Second
				}
				for round := 1; round <= 3; round++ {
					ctx, cancel := context.WithTimeout(t.Context(), timeout)
					err := runProgressPublishTask(ctx, runner())
					cancel()
					require.NoError(t, err)
					var fast, slow types.WikiIngestResult
					require.NoError(t, db.First(&fast, "knowledge_id=?", "fast").Error)
					require.NoError(t, db.First(&slow, "knowledge_id=?", "slow").Error)
					t.Logf("delivery %d, fast=%s, slow=%s, extraction calls=%d, fast model calls=%d",
						round, fast.Status, slow.Status, m.count("wiki_candidate_slug"), fast.ModelCalls)
					require.Equal(t, "completed", fast.Status)
					require.Equal(t, 1, fast.Attempts)
					require.Zero(t, wikiSettlementSlots(t, db, "fast"))
					require.Equal(t, 1, m.count("wiki_summary"))
					require.Equal(t, 3+round, m.count("wiki_candidate_slug"))
					require.Zero(t, rdb.ZCard(t.Context(), wikiInflightPrefix+wikiIngestProgressTestKB).Val())
					if recoverSlow && round == 2 {
						require.Equal(t, "completed", slow.Status)
						break
					}
					if round == 3 {
						require.Equal(t, "failed", slow.Status)
					}
				}
				require.Zero(t, wikiSettlementSlots(t, db, "slow"))
			})
		})
	}
}

func TestWikiSettlementDeadlineProtectsCommittedPages(t *testing.T) {
	forWikiIngestProgressDBs(t, func(t *testing.T, db *gorm.DB) {
		f := newWikiSettlementFixture(t, db, map[string][]string{"doc": {"summary/page"}})
		f.apply(t, "summary/page")
		delivery, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		defer cancel()
		settlement, stop := wikiSettlementContext(delivery)
		defer stop()
		<-delivery.Done()
		require.ErrorIs(t, delivery.Err(), context.DeadlineExceeded)
		end, _ := delivery.Deadline()
		grace, ok := settlement.Deadline()
		require.True(t, ok)
		require.Equal(t, end.Add(wikiIngestCleanupTimeout), grace)
		require.NoError(t, f.c.completeSlug(settlement, "summary/page"))
		require.True(t, f.c.isSettled(f.id("doc")))
		require.Equal(t, 1, wikiSettlementSlots(t, db, "doc"))
		require.NoError(t, f.c.settleReady(settlement))
		require.Equal(t, 1, wikiSettlementSlots(t, db, "doc"))
	})

	shutdown, cancel := context.WithTimeout(t.Context(), time.Minute)
	settlement, stop := wikiSettlementContext(shutdown)
	defer stop()
	cancel()
	select {
	case <-settlement.Done():
		require.ErrorIs(t, settlement.Err(), context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("explicit shutdown must cancel the cleanup grace")
	}
}
