package chunkid

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestNewFormatAndRoundTrip(t *testing.T) {
	cases := []uint64{0, 1, 7, 10000, 0xabcdef, maxTenantID}
	for _, tenantID := range cases {
		id := New(tenantID)
		require.Len(t, id, IDLength)
		require.Regexp(t, `^[0-9a-f]{36}$`, id)
		require.Equal(t, tenantID, mustParse(t, id))
		got, ok := TenantID(id)
		require.True(t, ok)
		require.Equal(t, tenantID, got)
	}
}

func TestNewBeyondEncodableRangeFallsBackToPrimary(t *testing.T) {
	id := New(maxTenantID + 1)
	require.Len(t, id, IDLength)
	require.Equal(t, uint64(0), mustParse(t, id))
}

func TestLegacyUUIDResolvesToPrimary(t *testing.T) {
	for i := 0; i < 20; i++ {
		id := uuid.NewString()
		got, ok := TenantID(id)
		require.False(t, ok, "legacy UUID %s must not be treated as routed", id)
		require.Zero(t, got)
	}
}

func TestTenantIDRejectsMalformedIDs(t *testing.T) {
	cases := []string{
		"",
		"0",
		strings.Repeat("0", IDLength-1),
		strings.Repeat("0", IDLength+1),
		strings.ToUpper(New(42)),
		New(42)[:8] + "-" + New(42)[8:],
		"000000002a-" + strings.Repeat("a", 25),
	}
	for _, id := range cases {
		got, ok := TenantID(id)
		require.False(t, ok, "unexpected routed ID: %q", id)
		require.Zero(t, got)
	}
}

func TestNewIsUniqueWithinTenant(t *testing.T) {
	seen := make(map[string]struct{}, 5000)
	for i := 0; i < 5000; i++ {
		id := New(42)
		_, duplicate := seen[id]
		require.False(t, duplicate, "duplicate chunk ID %s", id)
		seen[id] = struct{}{}
	}
	// Different tenant prefixes must be distinguishable even if the random
	// suffix happened to match.
	a, b := New(1), New(2)
	require.NotEqual(t, a, b)
	require.NotEqual(t, a[:tenantHexDigits], b[:tenantHexDigits])
	require.Equal(t, "0000000001", a[:tenantHexDigits])
	require.Equal(t, "0000000002", b[:tenantHexDigits])
}

func TestPrefixWidthMatchesVarchar36(t *testing.T) {
	// chunks.id is varchar(36); the routed format must not exceed it.
	require.Equal(t, 36, IDLength)
	require.Len(t, uuid.NewString(), IDLength)
}

func mustParse(t *testing.T, id string) uint64 {
	t.Helper()
	got, ok := TenantID(id)
	require.True(t, ok, "expected routed ID, got %q", id)
	return got
}
