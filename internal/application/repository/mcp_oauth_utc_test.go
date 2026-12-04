package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// Adapted from upstream #4207; keep local principal-scoped storage and hooks.
func TestMCPOAuthRepositoryStoresTokenTimesInUTC(t *testing.T) {
	repo := newMCPOAuthTestRepo(t)
	pool, err := repo.db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	expiresAt := time.Date(2026, 10, 12, 21, 3, 32, 0, time.FixedZone("UTC+9", 9*60*60))
	principal := types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:external-u1"}
	require.NoError(t, repo.SaveTokenForPrincipal(context.Background(), &types.MCPOAuthToken{
		TenantID: 7, PrincipalType: principal.Type, PrincipalID: principal.ID, ServiceID: "svc1",
		AccessToken: "synthetic-token", TokenType: "Bearer", ExpiresAt: expiresAt,
	}))
	loaded, err := repo.GetTokenForPrincipal(context.Background(), 7, principal, "svc1")
	require.NoError(t, err)
	require.NotNil(t, loaded)
	require.True(t, loaded.ExpiresAt.Equal(expiresAt))
	require.Equal(t, time.UTC, loaded.ExpiresAt.Location())
	require.Equal(t, time.UTC, loaded.UpdatedAt.Location())
}
