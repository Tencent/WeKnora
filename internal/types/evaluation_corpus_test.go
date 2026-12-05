package types

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestEvaluationCorpusGuardUsesExactInternalScope(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "evaluation.db")), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	for _, statement := range []string{
		"CREATE TABLE knowledge_bases(id TEXT PRIMARY KEY,tenant_id INTEGER,type TEXT)",
		"CREATE TABLE feishu_private_kbs(kb_id TEXT PRIMARY KEY,owner_id TEXT)",
		"CREATE TABLE evaluation_runs(tenant_id INTEGER,kb_id TEXT)",
		"CREATE TABLE chunks(id TEXT PRIMARY KEY,knowledge_base_id TEXT)",
		"INSERT INTO knowledge_bases VALUES('public',1,'document'),('new',1,'evaluation')," +
			"('retained',1,'document'),('other',2,'evaluation'),('unrelated',1,'document')",
		"INSERT INTO evaluation_runs VALUES(1,'retained'),(2,'unrelated')",
		"INSERT INTO chunks VALUES('public-c','public'),('new-c','new'),('retained-c','retained')",
	} {
		require.NoError(t, db.Exec(statement).Error)
	}
	db = EnablePrivateKBGuards(db)
	ctx := context.WithValue(context.Background(), TenantIDContextKey, uint64(1))
	for _, test := range []struct {
		name string
		ctx  context.Context
		want []string
	}{
		{"ordinary", ctx, []string{"public", "unrelated"}},
		{"exact-new", WithEvaluationCorpusAccess(ctx, 1, "new"), []string{"new", "public", "unrelated"}},
		{"exact-history", WithEvaluationCorpusAccess(ctx, 1, "retained"), []string{"public", "retained", "unrelated"}},
		{"wrong-tenant", WithEvaluationCorpusAccess(ctx, 2, "other"), []string{"public", "unrelated"}},
		{"wrong-kb", WithEvaluationCorpusAccess(ctx, 1, "missing"), []string{"public", "unrelated"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, table := range []string{"knowledge_bases", "knowledge_bases AS kb", "knowledge_bases kb"} {
				var ids []string
				require.NoError(t, db.WithContext(test.ctx).Table(table).Order("id").Pluck("id", &ids).Error)
				require.Equal(t, test.want, ids)
			}
			for _, id := range []string{"new", "retained", "other"} {
				err := CheckEvaluationCorpusRead(db.WithContext(test.ctx), id)
				if CanReadEvaluationCorpus(test.ctx, 1, id) && id != "other" {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, ErrPrivateKnowledgeBase)
				}
			}
		})
	}
	var ids []string
	require.NoError(t, db.WithContext(ctx).Table("chunks AS c").Order("id").Pluck("id", &ids).Error)
	require.Equal(t, []string{"public-c"}, ids)
}

func TestEvaluationCorpusScopeDoesNotFollowTenantSwitch(t *testing.T) {
	ctx := context.WithValue(context.Background(), TenantIDContextKey, uint64(1))
	scoped := WithEvaluationCorpusAccess(ctx, 1, "kb")
	require.True(t, CanReadEvaluationCorpus(scoped, 1, "kb"))
	require.False(t, CanReadEvaluationCorpus(scoped, 1, "other"))
	switched := context.WithValue(scoped, TenantIDContextKey, uint64(2))
	require.False(t, CanReadEvaluationCorpus(switched, 1, "kb"))
	require.False(t, EvaluationCorpusCreationAllowed(switched))
	require.True(t, EvaluationCorpusCreationAllowed(WithEvaluationCorpusCreation(ctx, 1)))
	require.False(t, EvaluationCorpusCreationAllowed(WithEvaluationCorpusCreation(ctx, 2)))
}

func TestEvaluationCorpusExternalScopeAndSchemaFailures(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "external.db")), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	_, err = EnableEvaluationCorpusGuards(db)
	require.Error(t, err, "missing migrations cannot disable isolation")
	require.NoError(t, db.Exec("CREATE TABLE knowledge_bases(id TEXT,tenant_id INTEGER,type TEXT)").Error)
	require.NoError(t, db.Exec("ALTER TABLE knowledge_bases ADD COLUMN deleted_at DATETIME").Error)
	require.NoError(t, db.Exec("CREATE TABLE evaluation_runs(tenant_id INTEGER,kb_id TEXT)").Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases(id,tenant_id,type) VALUES
 ('public',1,'document'),('private',1,'evaluation'),('foreign',2,'document'),('deleted',1,'document')`).Error)
	require.NoError(t, db.Exec("UPDATE knowledge_bases SET deleted_at=CURRENT_TIMESTAMP WHERE id='deleted'").Error)
	require.NoError(t, db.Exec("CREATE TABLE knowledges(id TEXT,knowledge_base_id TEXT)").Error)
	require.NoError(t, db.Exec("INSERT INTO knowledges VALUES('doc','public')").Error)
	db, err = EnableEvaluationCorpusGuards(db)
	require.NoError(t, err, "evaluation isolation must not depend on Feishu tables")
	require.False(t, PrivateKBGuardsEnabled(db))
	ctx := WithExecutionTenant(t.Context(), 1)
	unscoped, err := FilterEvaluationCorpora(ctx, db, RetrieveParams{})
	require.NoError(t, err)
	require.Equal(t, []string{"public"}, unscoped.KnowledgeBaseIDs,
		"default scope cannot disclose other tenants' IDs or include soft-deleted libraries")
	_, err = FilterEvaluationCorpora(t.Context(), db, RetrieveParams{})
	require.ErrorIs(t, err, ErrPrivateKnowledgeBase, "missing tenant cannot become a global remote query")
	explicit, err := FilterEvaluationCorpora(ctx, db, RetrieveParams{
		KnowledgeBaseIDs: []string{"foreign", "deleted", "public"},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"foreign", "public"}, explicit.KnowledgeBaseIDs,
		"explicit cross-space scopes retain their existing authorization path")
	for _, ids := range [][]string{nil, {"public", "private"}} {
		filtered, err := FilterEvaluationCorpora(ctx, db, RetrieveParams{
			KnowledgeBaseIDs: ids, KnowledgeIDs: []string{"doc"},
		})
		require.NoError(t, err)
		require.Equal(t, []string{"public"}, filtered.KnowledgeBaseIDs)
		require.Equal(t, []string{"doc"}, filtered.KnowledgeIDs)
	}
	_, err = FilterEvaluationCorpora(ctx, db, RetrieveParams{KnowledgeBaseIDs: []string{"private"}})
	require.ErrorIs(t, err, ErrPrivateKnowledgeBase, "empty allowed scope cannot turn into an unbounded remote search")
	scoped := WithEvaluationCorpusAccess(ctx, 1, "private")
	filtered, err := FilterEvaluationCorpora(scoped, db, RetrieveParams{KnowledgeBaseIDs: []string{"private"}})
	require.NoError(t, err)
	require.Equal(t, []string{"private"}, filtered.KnowledgeBaseIDs)
	require.NoError(t, db.Exec("DROP TABLE evaluation_runs").Error)
	_, err = FilterEvaluationCorpora(ctx, db, RetrieveParams{})
	require.Error(t, err, "lost metadata cannot silently become an unrestricted search")
}
