package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWebzProviderMetadata(t *testing.T) {
	for _, provider := range GetWebSearchProviderTypes() {
		if provider.ID == "webz" {
			require.Equal(t, "Webz.io News Search", provider.Name)
			require.True(t, provider.RequiresAPIKey)
			require.True(t, provider.SupportsProxy)
			require.False(t, provider.RequiresBaseURL)
			return
		}
	}
	t.Fatal("Webz.io cannot be selected in Web Search settings")
}
