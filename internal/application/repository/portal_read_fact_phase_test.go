package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func localReadFactContext(user string, key uint64) context.Context {
	ctx := context.WithValue(context.Background(), types.UserIDContextKey, user)
	ctx = types.WithCaller(ctx, types.Caller{TenantID: 1, UserID: user})
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: user})
	ctx = types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{
		KeyID: key, ScopeType: types.APIKeyScopeUserMCP,
		Capabilities: types.StringArray{string(types.APIKeyCapabilityRetrieve)},
	})
	return access.WithPortalSnapshotReads(access.WithPortalReadFactReuse(ctx))
}

func TestPortalReadPhaseFactsPersistedOwnerAndAccountChanges(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			db := syncdb.Open(t, backend)
			require.NoError(t, db.AutoMigrate(&types.User{}))
			require.NoError(t, db.Create(&types.Tenant{ID: 1, Name: "Read facts", Status: "active"}).Error)
			require.NoError(t, db.Exec("CREATE TABLE feishu_private_kbs(kb_id TEXT PRIMARY KEY,owner_id TEXT)").Error)
			db = types.EnablePrivateKBGuards(db)
			require.NoError(t, db.Create(&types.User{
				ID: "A", Username: "synthetic", Email: "a@example.invalid", IsActive: true, TenantID: 1,
			}).Error)
			ctx := localReadFactContext("A", 1)
			v := &KnowHubPersonalUserVerifier{DB: db}
			active, err := v.IsEnterpriseEmployee(ctx, "A")
			require.NoError(t, err)
			require.True(t, active)
			require.NoError(t, db.Model(&types.User{}).Where("id=?", "A").Update("is_active", false).Error)
			active, err = v.IsEnterpriseEmployee(access.WithoutPortalSnapshotReads(ctx), "A")
			require.NoError(t, err)
			require.False(t, active)
			_, err = v.IsEnterpriseEmployee(types.WithCaller(ctx, types.Caller{UserID: "B"}), "A")
			require.Error(t, err, "cached local facts must not bypass principal/caller checks")
			other := syncdb.Open(t, backend)
			require.NoError(t, other.AutoMigrate(&types.User{}))
			require.NoError(t, other.Create(&types.Tenant{ID: 1, Name: "Other facts", Status: "active"}).Error)
			require.NoError(t, other.Create(&types.User{
				ID: "A", Username: "other", Email: "other@example.invalid", IsActive: false, TenantID: 1,
			}).Error)
			// User creation has an active-by-default model tag; persist the
			// inactive state explicitly before testing cross-database isolation.
			require.NoError(t, other.Model(&types.User{}).Where("id=?", "A").Update("is_active", false).Error)
			v.DB = other
			active, err = v.IsEnterpriseEmployee(ctx, "A")
			require.NoError(t, err)
			require.False(t, active, "changing a verifier's database must not reuse the old database fact")
			owner, err := types.PrivateKBOwner(db.WithContext(ctx), "kb")
			require.NoError(t, err)
			require.Empty(t, owner)
			require.NoError(t, db.Exec("INSERT INTO feishu_private_kbs VALUES('kb','B')").Error)
			fresh := access.WithPortalSnapshotReads(access.WithoutPortalSnapshotReads(ctx))
			require.ErrorIs(t, types.CheckPrivateKBRead(db.WithContext(fresh), "", "kb"), types.ErrPrivateKnowledgeBase)
			b := localReadFactContext("B", 2)
			require.NoError(t, types.CheckPrivateKBRead(db.WithContext(b), "", "kb"))
			require.NoError(t, db.Exec("UPDATE feishu_private_kbs SET owner_id='A' WHERE kb_id='kb'").Error)
			require.ErrorIs(t, types.CheckPrivateKBRead(db.WithContext(b), "", "kb"), types.ErrPrivateKnowledgeBase,
				"nonempty private owners are not retained, including within one phase")
		})
	}
}
