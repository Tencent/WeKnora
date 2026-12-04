package mcp

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestTokenStatusReportsExpiryInUTC(t *testing.T) {
	now := time.Now()
	expiresAt := now.Add(time.Hour).In(time.FixedZone("UTC+9", 9*60*60))
	status := tokenStatus(&types.MCPOAuthToken{AccessToken: "synthetic-access", ExpiresAt: expiresAt}, now)
	require.True(t, status.Authorized)
	require.NotNil(t, status.ExpiresAt)
	require.True(t, status.ExpiresAt.Equal(expiresAt))
	require.Equal(t, time.UTC, status.ExpiresAt.Location())
}
