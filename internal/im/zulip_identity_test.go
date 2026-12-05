package im

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestZulipBotIdentityIsStableAcrossCredentialRotation(t *testing.T) {
	identity := func(site, email, key string) string {
		data, err := json.Marshal(map[string]string{"site_url": site, "bot_email": email, "api_key": key})
		require.NoError(t, err)
		channel := &IMChannel{Platform: "zulip", Credentials: data}
		return channel.computeBotIdentity()
	}
	first := identity("https://example.zulipchat.com", "bot@example.com", "first-secret")
	require.Equal(t, first, identity("https://EXAMPLE.zulipchat.com/", "BOT@example.com", "new-secret"))
	require.NotEqual(t, first, identity("https://other.zulipchat.com", "bot@example.com", "first-secret"))
	require.NotContains(t, first, "secret")
	require.NotContains(t, first, "bot@example.com")
}
