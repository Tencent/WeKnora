package native_test

import (
	"context"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestReadableDocumentCountPostgres(t *testing.T) {
	dsn := os.Getenv("WEKNORA_ACL_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/test-document-acl.sh")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	defer conn.Close()
	tx := db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	require.NoError(t, tx.Exec(`ALTER TABLE knowledges ADD COLUMN IF NOT EXISTS parse_status text DEFAULT 'completed';
 INSERT INTO knowledges(id,tenant_id,knowledge_base_id,parse_status) VALUES
 ('count-a',1,'count-kb','completed'),('count-b',1,'count-kb','completed'),('count-deleting',1,'count-kb','deleting')`).Error)
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "reader")
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "reader"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	repo := repository.NewKnowledgeRepositoryWithACL(tx, nil)
	check := func(want int64) {
		t.Helper()
		got, err := repo.CountReadableKnowledgeByKnowledgeBaseID(ctx, 1, "count-kb")
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	check(2)
	for i, id := range []string{"count-a", "count-b"} {
		_, err := store.New(tx).ReplaceLocal(ctx, 1, id, 0, policy.Restricted, []policy.Subject{{Type: policy.User, ID: "other"}}, "manager")
		require.NoError(t, err)
		check(int64(1 - i))
	}
	_, err = repo.CountReadableKnowledgeByKnowledgeBaseID(t.Context(), 1, "count-kb")
	require.Error(t, err)
	total, err := repo.CountKnowledgeByKnowledgeBaseID(ctx, 1, "count-kb")
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
}
