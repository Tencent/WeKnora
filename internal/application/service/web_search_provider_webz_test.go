package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestValidateWebzProviderParameters(t *testing.T) {
	require.True(t, isValidProviderType(types.WebSearchProviderTypeWebz))
	for _, key := range []string{"", " "} {
		err := validateProviderParameters(
			types.WebSearchProviderTypeWebz, types.WebSearchProviderParameters{APIKey: key},
		)
		require.ErrorContains(t, err, "API token")
	}
	require.NoError(t, validateProviderParameters(
		types.WebSearchProviderTypeWebz, types.WebSearchProviderParameters{APIKey: "test-token"},
	))
}
