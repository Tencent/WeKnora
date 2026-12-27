package service

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestEmbedSessionGrantIntegrity(t *testing.T) {
	const signingKey = "deployment-test-key-for-embed-grants"
	t.Setenv("SYSTEM_SIGNING_KEY", signingKey)
	t.Setenv("SYSTEM_AES_KEY", "")
	ctx := context.Background()
	cache := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	svc := &embedChannelService{redis: client}

	token, ttl, err := svc.IssueSessionToken(ctx, "channel-one", "visitor-one")
	require.NoError(t, err)
	require.Equal(t, int(embedSessionTTL.Seconds()), ttl)
	key := embedGrantKey(token)
	require.NotContains(t, key, token)
	require.Equal(t, embedSessionTTL, cache.TTL(key))
	raw, err := cache.Get(key)
	require.NoError(t, err)
	require.NotContains(t, raw, token)
	grant, err := svc.ResolveSessionToken(ctx, token)
	require.NoError(t, err)
	require.Equal(t, "channel-one", grant.ChannelID)
	require.Equal(t, "visitor-one", grant.VisitorID)

	other, _, err := svc.IssueSessionToken(ctx, "channel-two", "")
	require.NoError(t, err)
	anonymous, err := svc.ResolveSessionToken(ctx, other)
	require.NoError(t, err)
	require.Empty(t, anonymous.VisitorID)
	require.NoError(t, cache.Set(embedGrantKey(other), raw))
	_, err = svc.ResolveSessionToken(ctx, other)
	require.ErrorIs(t, err, ErrEmbedTokenInvalid)

	expired := `{"channel_id":"channel-one","expires_at":1}`
	tag := base64.RawURLEncoding.EncodeToString(embedGrantMAC([]byte(signingKey), key, expired))
	for name, value := range map[string]string{
		"legacy":   "channel-one",
		"unsigned": `{"channel_id":"channel-one"}`,
		"channel":  strings.Replace(raw, "channel-one", "channel-two", 1),
		"visitor":  strings.Replace(raw, "visitor-one", "visitor-two", 1),
		"expired":  tag + "." + expired,
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, cache.Set(key, value))
			cache.SetTTL(key, time.Hour)
			got, err := svc.ResolveSessionToken(ctx, token)
			require.ErrorIs(t, err, ErrEmbedTokenInvalid)
			require.Nil(t, got)
		})
	}
	require.NoError(t, cache.Set(key, raw))
	t.Setenv("SYSTEM_SIGNING_KEY", "different-deployment-test-key")
	_, err = svc.ResolveSessionToken(ctx, token)
	require.ErrorIs(t, err, ErrEmbedTokenInvalid)
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	_, err = svc.ResolveSessionToken(ctx, token)
	require.ErrorIs(t, err, ErrEmbedSessionUnavailable)
	_, _, err = svc.IssueSessionToken(ctx, "channel-one", "")
	require.ErrorIs(t, err, ErrEmbedSessionUnavailable)
}
