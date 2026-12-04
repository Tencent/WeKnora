package feishusynccontrol

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestAutomaticAdmissionWaitIsBoundedAndDoesNotClassifyPermission(t *testing.T) {
	for _, age := range []time.Duration{0, time.Minute, time.Hour, 23 * time.Hour} {
		wait := AutomaticSourceWaitFor(ErrNotReady, age, "source")
		require.NotNil(t, wait)
		require.ErrorIs(t, wait, ErrNotReady)
		require.GreaterOrEqual(t, wait.Delay, 30*time.Second)
		require.Less(t, wait.Delay, 305*time.Second)
	}
	require.Nil(t, AutomaticSourceWaitFor(ErrNotReady, AutomaticSourceWaitLimit, "source"))
	require.Nil(t, AutomaticSourceWaitFor(errors.New("permission denied"), 0, "source"))
	require.Nil(t, AutomaticSourceWaitFor(errors.Join(ErrNotReady, ErrRecoveryRejected), 0, "source"))
}

func TestSystemSourceAdmissionReportsAtomicFailureCondition(t *testing.T) {
	for _, condition := range []string{"STATE", "TRIP", "PERMIT_EXPIRED", "PERMIT_MISMATCH"} {
		t.Run(condition, func(t *testing.T) {
			server := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: server.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			state := `{"phase":"normal","epoch":"epoch"}`
			require.NoError(t, server.Set("state", state))
			require.NoError(t, server.Set("permit", "fingerprint"))
			server.SetTTL("permit", 750*time.Millisecond)
			switch condition {
			case "STATE":
				require.NoError(t, server.Set("state", "changed"))
			case "TRIP":
				require.NoError(t, server.Set("trip", "preserved stop"))
			case "PERMIT_EXPIRED":
				server.Del("permit")
			case "PERMIT_MISMATCH":
				require.NoError(t, server.Set("permit", "other"))
				server.SetTTL("permit", 750*time.Millisecond)
			}
			err := registerSystemSource.Run(context.Background(), client,
				[]string{"state", "sources", "trip", "permit", "journal", "backoff"},
				state, "source", "run", `{"epoch":"epoch","source_id":"source"}`, "fingerprint").Err()
			require.ErrorContains(t, err, "SYSTEM_SOURCE_NOT_READY_"+condition)
			require.ErrorIs(t, automaticSourceAdmissionError(err), ErrNotReady)
			require.False(t, server.Exists("sources"), "failed admission cannot bind source execution")
		})
	}
}
