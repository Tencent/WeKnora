package native

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	pgdriver "github.com/Tencent/WeKnora/internal/application/repository/retriever/postgres"
	nativretriever "github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/service"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type actualDocumentReader struct{ db *gorm.DB }

func (r actualDocumentReader) GetKnowledgeByIDOnly(ctx context.Context, id string) (*types.Knowledge, error) {
	var document types.Knowledge
	err := r.db.WithContext(ctx).
		Table("knowledges").
		Select("id,tenant_id,knowledge_base_id,deleted_at").
		Where("id = ?", id).
		Take(&document).
		Error
	return &document, err
}

type predicateOnlyACL struct{ *service.Authorizer }

func (predicateOnlyACL) BuildScope(context.Context, service.ScopeRequest) (service.Scope, error) {
	return service.Scope{}, errors.New("unexpected document ID enumeration")
}

func (predicateOnlyACL) CheckAccess(context.Context, service.Request) (bool, error) {
	return false, errors.New("unexpected individual result recheck")
}

type afterRecallEngine struct {
	interfaces.RetrieveEngineService
	after func([]*types.RetrieveResult) error
}

func (e afterRecallEngine) Retrieve(ctx context.Context, params types.RetrieveParams) ([]*types.RetrieveResult, error) {
	sets, err := e.RetrieveEngineService.Retrieve(ctx, params)
	if err != nil {
		return nil, err
	}
	return sets, e.after(sets)
}

func TestAssembledPostgresVectorAndBM25(t *testing.T) {
	t.Setenv("AUTO_MIGRATE", "false")
	dsn := os.Getenv("WEKNORA_ACL_TEST_DSN")
	if dsn == "" {
		t.Skip("requires assembled PostgreSQL integration fixture")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	for _, statement := range []string{
		"INSERT INTO knowledges " +
			"(id,tenant_id,knowledge_base_id) VALUES ('native-secret',1,'native-kb'), ('native-allowed',1,'native-kb')",
		"INSERT INTO users (id) VALUES ('native-user')",
		"CREATE SCHEMA acl_native_retrieval",
		"SET LOCAL search_path = acl_native_retrieval, public",
		`CREATE TABLE embeddings (id serial PRIMARY KEY, source_id text NOT NULL, source_type int NOT NULL, chunk_id ` +
			`text, knowledge_id text, knowledge_base_id ` +
			`text, tag_id text, content text, dimension int, embedding halfvec(3), is_enabled boolean)`,
		`CREATE INDEX embeddings_bm25_idx ` +
			`ON embeddings USING bm25 (id, content, knowledge_id, knowledge_base_id) WITH (key_field='id')`,
		`INSERT INTO embeddings(source_id,source_type,chunk_id,knowledge_id,knowledge_base_id,content,dimension,` +
			`embedding,is_enabled) VALUES ('secret',0,'s','native-secret','native-kb','ubuntu ubuntu ubuntu ubuntu',` +
			`3,'[1,0,0]',true), ('allowed',0,'a','native-allowed','native-kb','ubuntu guide',3,'[0.9,0.1,0]',true)`,
		`INSERT INTO embeddings(source_id,source_type,chunk_id,knowledge_id,knowledge_base_id,` +
			`content,dimension,embedding,is_enabled)
		 SELECT 'dense-' || n,0,'dense-' || n,'native-secret','native-kb','excluded fixture',3,'[1,0,0]',true
		 FROM generate_series(1,1000) n`,
		`CREATE INDEX idx_embeddings_embedding_3 ` +
			`ON embeddings USING hnsw ((embedding::halfvec(3)) halfvec_cosine_ops) WHERE dimension=3`,
		`CREATE TABLE chunks (id text PRIMARY KEY, deleted_at timestamptz)`,
		`INSERT INTO chunks (id) SELECT chunk_id FROM embeddings`,
		`ANALYZE embeddings`,
		`SET LOCAL enable_seqscan=off; SET LOCAL hnsw.max_scan_tuples=1`,
	} {
		if err := tx.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "native-user")
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "native-user"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	repository := store.New(tx)
	nativeAccess := NewResourceAccess(
		fakeKBReader{&types.KnowledgeBase{ID: "native-kb", TenantID: 1}},
		actualDocumentReader{tx},
		nil,
	)
	legacyEngine := &fakeEngine{engine: types.SQLiteRetrieverEngineType, rows: []*types.IndexWithScore{
		{KnowledgeID: "native-allowed", KnowledgeBaseID: "native-kb", Score: 1},
	}}
	legacyGuard := NewGuardedEngine(
		legacyEngine,
		NewRetrievalAuthorization(nativeAccess, service.New(repository, time.Now), nil),
	)
	legacyParams := types.RetrieveParams{
		KnowledgeBaseIDs: []string{"native-kb"}, RetrieverType: types.VectorRetrieverType, TopK: 1,
	}
	t.Run("unrestricted_non_postgres_engine", func(t *testing.T) {
		got, err := legacyGuard.Retrieve(ctx, legacyParams)
		if err != nil || len(got) != 1 || len(got[0].Results) != 1 ||
			got[0].Results[0].KnowledgeID != "native-allowed" {
			t.Fatalf("ordinary knowledge base: %v %v", got, err)
		}
	})
	if _, err := repository.ReplaceLocal(ctx, 1, "native-secret", 0, policy.Restricted, []policy.Subject{
		{Type: policy.User, ID: "someone-else"},
	}, "manager"); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.ReplaceLocal(ctx, 1, "native-allowed", 0, policy.Restricted, []policy.Subject{
		{Type: policy.User, ID: "native-user"},
	}, "manager"); err != nil {
		t.Fatal(err)
	}
	t.Run("restricted_non_postgres_engine", func(t *testing.T) {
		got, err := legacyGuard.Retrieve(ctx, legacyParams)
		if !errors.Is(err, ErrRetrievalUnavailable) || len(got) != 0 || legacyEngine.calls != 1 {
			t.Fatalf("restricted knowledge base: %v %v calls=%d", got, err, legacyEngine.calls)
		}
	})
	authorizer := NewRetrievalAuthorization(nativeAccess, predicateOnlyACL{service.New(repository, time.Now)}, nil)
	engine := nativretriever.NewKVHybridRetrieveEngine(
		pgdriver.NewPostgresRetrieveEngineRepository(tx),
		types.PostgresRetrieverEngineType,
	)
	guarded := NewGuardedEngine(engine, authorizer)
	for _, kind := range []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType} {
		t.Run(string(kind), func(t *testing.T) {
			params := types.RetrieveParams{
				RetrieverType:    kind,
				Query:            "ubuntu",
				Embedding:        []float32{1, 0, 0},
				TopK:             1,
				KnowledgeBaseIDs: []string{"native-kb"},
			}
			baseline, err := engine.Retrieve(ctx, params)
			if err != nil || len(baseline) != 1 || len(baseline[0].Results) != 1 ||
				baseline[0].Results[0].KnowledgeID != "native-secret" {
				t.Fatalf("baseline: %#v %v", baseline, err)
			}
			got, err := guarded.Retrieve(ctx, params)
			if err != nil || len(got) != 1 || len(got[0].Results) != 1 ||
				got[0].Results[0].KnowledgeID != "native-allowed" {
				t.Fatalf("guarded: %#v %v", got, err)
			}
		})
	}
	byDocument, err := guarded.Retrieve(
		ctx,
		types.RetrieveParams{
			RetrieverType: types.VectorRetrieverType,
			Embedding:     []float32{1, 0, 0},
			TopK:          1,
			KnowledgeIDs:  []string{"native-allowed"},
		},
	)
	if err != nil || len(byDocument) != 1 || len(byDocument[0].Results) != 1 ||
		byDocument[0].Results[0].KnowledgeID != "native-allowed" {
		t.Fatalf("document-only retrieval: %#v %v", byDocument, err)
	}
	revokingEngine := afterRecallEngine{RetrieveEngineService: engine, after: func(sets []*types.RetrieveResult) error {
		if len(sets) != 1 || len(sets[0].Results) != 1 || sets[0].Results[0].KnowledgeID != "native-allowed" {
			return errors.New("expected candidate before revocation")
		}
		_, err := repository.ReplaceLocal(ctx, 1, "native-allowed", 1, policy.Restricted, nil, "manager")
		return err
	}}
	revoked, err := NewGuardedEngine(revokingEngine, authorizer).Retrieve(ctx, types.RetrieveParams{
		RetrieverType: types.VectorRetrieverType, Embedding: []float32{1, 0, 0},
		TopK: 1, KnowledgeBaseIDs: []string{"native-kb"},
	})
	if err != nil || len(revoked) != 1 || len(revoked[0].Results) != 0 {
		t.Fatalf("revoked between recall and batch recheck: %#v %v", revoked, err)
	}
	for _, kind := range []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType} {
		got, err := guarded.Retrieve(
			ctx,
			types.RetrieveParams{
				RetrieverType:    kind,
				Query:            "ubuntu",
				Embedding:        []float32{1, 0, 0},
				TopK:             1,
				KnowledgeBaseIDs: []string{"native-kb"},
			},
		)
		if err != nil {
			t.Fatalf("empty scope for %s: %v", kind, err)
		}
		for _, result := range got {
			if len(result.Results) != 0 {
				t.Fatalf("empty scope for %s returned %+v", kind, result.Results)
			}
		}
	}
	// The bounded candidate probe must defer to full retrieval when it
	// cannot enumerate all candidates. Only one inherited document has a vector.
	if err := tx.Exec(`INSERT INTO knowledges (id,tenant_id,knowledge_base_id)
		SELECT 'native-inherited-' || n,1,'native-kb' FROM generate_series(1,300) n;
		INSERT INTO chunks (id) VALUES ('i');
		INSERT INTO embeddings(source_id,source_type,chunk_id,knowledge_id,knowledge_base_id,` +
		`content,dimension,embedding,is_enabled)
		VALUES ('inherited',0,'i','native-inherited-300','native-kb','ubuntu inherited fixture',` +
		`3,'[0.9,0.1,0]',true)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Exec("SET LOCAL plan_cache_mode = force_generic_plan").Error; err != nil {
		t.Fatal(err)
	}
	t.Run("im_user_inherits_only", func(t *testing.T) {
		imContext := context.WithValue(ctx, types.UserIDContextKey, "system-1")
		imContext = types.WithPrincipal(
			imContext,
			types.Principal{Type: types.PrincipalIMUser, ID: "1:native-channel:wecom:sender"},
		)
		imContext = types.WithPrincipalAuthSource(imContext, types.AuthSourceIM)
		for _, kind := range []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType} {
			got, err := guarded.Retrieve(imContext, types.RetrieveParams{
				RetrieverType: kind, Query: "ubuntu", Embedding: []float32{1, 0, 0},
				TopK: 2, KnowledgeBaseIDs: []string{"native-kb"},
			})
			if err != nil || len(got) != 1 || len(got[0].Results) != 1 ||
				got[0].Results[0].KnowledgeID != "native-inherited-300" {
				t.Fatalf("IM lookup for %s: %#v %v", kind, got, err)
			}
		}
	})
	dense, err := guarded.Retrieve(
		ctx,
		types.RetrieveParams{
			RetrieverType:    types.VectorRetrieverType,
			Embedding:        []float32{1, 0, 0},
			TopK:             2,
			KnowledgeBaseIDs: []string{"native-kb"},
		},
	)
	if err != nil || len(dense) != 1 || len(dense[0].Results) != 1 ||
		dense[0].Results[0].KnowledgeID != "native-inherited-300" {
		t.Fatalf("dense candidate fallback: %#v %v", dense, err)
	}
}
