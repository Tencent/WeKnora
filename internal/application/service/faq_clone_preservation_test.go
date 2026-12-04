package service

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	pgorm "gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type faqCloneStatusEngine struct {
	interfaces.RetrieveEngineService
	enabled map[string]bool
	tags    map[string]string
}

func (*faqCloneStatusEngine) EngineType() types.RetrieverEngineType {
	return types.SQLiteRetrieverEngineType
}

func (*faqCloneStatusEngine) Support() []types.RetrieverType {
	return []types.RetrieverType{types.KeywordsRetrieverType}
}

func (e *faqCloneStatusEngine) BatchUpdateChunkEnabledStatus(_ context.Context, changes map[string]bool) error {
	e.enabled = changes
	return nil
}

func (e *faqCloneStatusEngine) BatchUpdateChunkTagID(_ context.Context, changes map[string]string) error {
	e.tags = changes
	return nil
}

type faqCloneStatusRegistry struct {
	interfaces.RetrieveEngineRegistry
	engine *faqCloneStatusEngine
}

func (r faqCloneStatusRegistry) GetRetrieveEngineService(
	types.RetrieverEngineType,
) (interfaces.RetrieveEngineService, error) {
	return r.engine, nil
}

func TestFAQCloneStatusPreservesStoredKnowledge(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			cases := []string{"clear_flags", "disable_and_clear_tag", "foreign_tenant", "exact_document_scope"}
			for _, kind := range cases {
				t.Run(kind, func(t *testing.T) {
					db := faqClonePreservationDB(t, dialect)
					var err error
					require.NoError(t, db.AutoMigrate(&types.Chunk{}))
					stored := types.Chunk{
						ID: "destination", TenantID: 7, KnowledgeBaseID: "kb", KnowledgeID: "document",
						Content: "007 | threshold 3.50% | exact answer", SourceContent: "original evidence",
						ContentHash: "unchanged-hash", Status: int(types.ChunkStatusIndexed), IndexStatus: "ready",
						ContentRevision: 3, ChunkType: types.ChunkTypeFAQ,
						IsEnabled: true, Flags: types.ChunkFlagRecommended, TagID: "old-tag",
						Metadata: types.JSON(`{"answer_strategy":"all"}`),
					}
					require.NoError(t, db.Create(&stored).Error)
					engine := &faqCloneStatusEngine{}
					svc := &knowledgeService{
						chunkRepo:      repository.NewChunkRepository(db),
						retrieveEngine: faqCloneStatusRegistry{engine: engine},
					}
					ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
					params := []types.RetrieverEngineParams{{
						RetrieverEngineType: types.SQLiteRetrieverEngineType,
						RetrieverType:       types.KeywordsRetrieverType,
					}}
					tenant := &types.Tenant{RetrieverEngines: types.RetrieverEngines{Engines: params}}
					ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)
					src := &types.FAQChunkStatus{ID: "source", IsEnabled: true, Flags: 0, TagID: "old-tag"}
					dst := &types.FAQChunkStatus{
						ID: stored.ID, IsEnabled: true, Flags: stored.Flags, TagID: stored.TagID,
					}
					if kind == "disable_and_clear_tag" {
						src.IsEnabled = false
						src.TagID = ""
					}
					if kind == "foreign_tenant" {
						ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(8))
					}
					if kind == "exact_document_scope" {
						ctx, err = types.WithExactDocumentScope(ctx, types.ExactDocumentScope{
							TenantID: 7, KnowledgeID: "document", KBID: "kb",
							Read:   func(context.Context) error { return nil },
							Commit: func(*gorm.DB) error { return nil },
						})
						require.NoError(t, err)
					}
					err = svc.syncFAQChunkStatusBatch(ctx, &types.KnowledgeBase{ID: "kb"},
						[]types.FAQChunkSyncPair{{SrcChunkID: "source", DstChunkID: stored.ID}},
						map[string]*types.FAQChunkStatus{"source": src},
						map[string]*types.FAQChunkStatus{stored.ID: dst},
						func(tag string) string { return tag })
					if kind == "exact_document_scope" {
						require.ErrorIs(t, err, types.ErrExactDocumentScope)
					} else {
						require.NoError(t, err)
					}
					var actual types.Chunk
					require.NoError(t, db.First(&actual, "id = ?", stored.ID).Error)
					require.Equal(t, stored.Content, actual.Content, "status sync must not erase the answer")
					require.Equal(t, stored.Status, actual.Status, "status sync must retain indexing status")
					require.Equal(t, stored.SourceContent, actual.SourceContent)
					require.Equal(t, stored.ContentHash, actual.ContentHash)
					require.Equal(t, stored.ContentRevision, actual.ContentRevision)
					require.JSONEq(t, string(stored.Metadata), string(actual.Metadata))
					if kind == "foreign_tenant" || kind == "exact_document_scope" {
						require.Equal(t, stored.Flags, actual.Flags)
						require.Equal(t, stored.IsEnabled, actual.IsEnabled)
					} else {
						require.Zero(t, actual.Flags, "zero-valued flags must be written")
						require.Equal(t, src.IsEnabled, actual.IsEnabled)
						require.Equal(t, src.TagID, actual.TagID)
					}
					if kind == "disable_and_clear_tag" {
						require.Equal(t, map[string]bool{stored.ID: false}, engine.enabled)
						require.Equal(t, map[string]string{stored.ID: ""}, engine.tags)
					}
				})
			}
		})
	}
}

func faqClonePreservationDB(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	var dialector gorm.Dialector
	if dialect == "postgres" {
		dsn := os.Getenv("WEKNORA_FAQ_CLONE_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("isolated PostgreSQL DSN not supplied")
		}
		raw, err := sql.Open("postgres", dsn)
		require.NoError(t, err)
		raw.SetMaxOpenConns(1)
		t.Cleanup(func() { require.NoError(t, raw.Close()) })
		schema := "faq_clone_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		_, err = raw.Exec("CREATE SCHEMA " + pq.QuoteIdentifier(schema))
		require.NoError(t, err)
		t.Cleanup(func() {
			_, err := raw.Exec("DROP SCHEMA " + pq.QuoteIdentifier(schema) + " CASCADE")
			require.NoError(t, err)
		})
		_, err = raw.Exec("SET search_path TO " + pq.QuoteIdentifier(schema))
		require.NoError(t, err)
		dialector = pgorm.New(pgorm.Config{Conn: raw, DriverName: "postgres"})
	} else {
		dialector = sqlite.Open(filepath.Join(t.TempDir(), "faq.db"))
	}
	db, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	if dialect == "sqlite" {
		raw, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, raw.Close()) })
	}
	return db
}
