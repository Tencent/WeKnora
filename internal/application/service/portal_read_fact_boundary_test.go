package service

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPortalReadPhaseFactsRejectChangesBeforeConsumer(t *testing.T) {
	for _, scenario := range []string{
		"unchanged", "inactive", "private-conversion", "key-revoked", "body-changed", "portal-withdrawn",
	} {
		t.Run(scenario, func(t *testing.T) {
			f := fixture.New(t)
			f.PreparePublished(t)
			require.NoError(t, f.DB.Exec("CREATE TABLE IF NOT EXISTS feishu_private_kbs("+
				"kb_id TEXT PRIMARY KEY,owner_id TEXT)").Error)
			f.DB = types.EnablePrivateKBGuards(f.DB)
			s := publishedServiceM7(t, f)
			var accountReads atomic.Int32
			require.NoError(t, f.DB.Callback().Query().Before("gorm:query").Register(
				"read-fact-account-read-count", func(db *gorm.DB) {
					if db.Statement.Table == "users" {
						accountReads.Add(1)
					}
				},
			))
			var chunk types.Chunk
			require.NoError(t, f.DB.Where("knowledge_id=? AND chunk_type=?", "public-doc", types.ChunkTypeText).
				First(&chunk).Error)
			var once sync.Once
			var consumed atomic.Int32
			s.Consumers = append(s.Consumers, func(context.Context, []PortalMCPHit) error {
				consumed.Add(1)
				return nil
			})
			s.Embed = func(context.Context, access.PortalKBDescriptor, string) ([]float32, error) {
				return []float32{1}, nil
			}
			s.Engine = func(context.Context, access.PortalKBDescriptor) (access.DocumentRetriever, error) {
				return portalV1Driver{f: func(
					candidateCtx context.Context, _ types.RetrieveParams,
				) ([]*types.RetrieveResult, error) {
					once.Do(func() {
						if scenario == "unchanged" {
							before := accountReads.Load()
							verifier := &repository.KnowHubPersonalUserVerifier{DB: f.DB}
							for range 2 {
								active, err := verifier.IsEnterpriseEmployee(candidateCtx, "A")
								require.NoError(t, err)
								require.True(t, active)
							}
							require.LessOrEqual(t, accountReads.Load()-before, int32(1),
								"ordinary Hybrid candidate work must already reuse account facts")
						}
						var statement string
						switch scenario {
						case "inactive":
							statement = "UPDATE users SET is_active=false WHERE id='A'"
						case "private-conversion":
							statement = "INSERT INTO feishu_private_kbs(kb_id,owner_id) VALUES('public-kb','B')"
						case "key-revoked":
							statement = "UPDATE tenant_api_keys SET revoked_at=CURRENT_TIMESTAMP WHERE id=1"
						case "body-changed":
							statement = "UPDATE chunks SET content='CHANGED_SOURCE' WHERE knowledge_id='public-doc'"
						case "portal-withdrawn":
							statement = "UPDATE tenant_portal_configs SET status='archived' WHERE tenant_id=99"
						}
						if statement != "" {
							require.NoError(t, f.DB.Exec(statement).Error)
						}
					})
					return []*types.RetrieveResult{{Results: []*types.IndexWithScore{{
						KnowledgeID: chunk.KnowledgeID, KnowledgeBaseID: chunk.KnowledgeBaseID,
						ChunkID: chunk.ID, Content: chunk.Content, SourceType: types.ChunkSourceType,
					}}}}, nil
				}}, nil
			}
			ctx := fixture.Key("A", 1, 1, true)
			result, err := s.Search(ctx, []string{"public-kb"}, "query", "hybrid", 10)
			if scenario == "unchanged" {
				require.NoError(t, err)
				require.Len(t, result.Results, 1)
				require.EqualValues(t, 1, consumed.Load())
			} else {
				require.Error(t, err)
				require.Nil(t, result)
				require.Zero(t, consumed.Load())
			}
		})
	}
}
