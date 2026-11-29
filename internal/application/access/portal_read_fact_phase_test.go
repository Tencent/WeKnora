package access

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func readFactIdentityContext(user string, key uint64) context.Context {
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 1, UserID: user})
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: user})
	ctx = types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{
		KeyID: key, ScopeType: types.APIKeyScopeUserMCP,
		Capabilities: types.StringArray{string(types.APIKeyCapabilityRetrieve)},
	})
	return ctx
}

func readFactTestContext(user string, key uint64) context.Context {
	return WithPortalSnapshotReads(WithPortalReadFactReuse(readFactIdentityContext(user, key)))
}

func TestPortalReadPhaseFactsRetrievalDefaultAndOperatorControl(t *testing.T) {
	for _, control := range []bool{false, true} {
		ctx := readFactIdentityContext("A", 1)
		if control {
			ctx = WithoutPortalReadFactReuse(ctx)
		}
		ctx = WithPortalSnapshotReads(WithDefaultPortalReadFactReuse(ctx))
		store := new(int)
		var calls int
		load := func() (bool, error) { calls++; return true, nil }
		for range 2 {
			active, err := ReadPortalAccountActive(ctx, store, "A", load)
			require.NoError(t, err)
			require.True(t, active)
		}
		if control {
			require.Equal(t, 2, calls)
		} else {
			require.Equal(t, 1, calls)
		}
		_, err := ReadPortalAccountActive(WithPortalSnapshotReads(WithoutPortalSnapshotReads(ctx)), store, "A", load)
		require.NoError(t, err)
		if control {
			require.Equal(t, 3, calls)
		} else {
			require.Equal(t, 2, calls)
		}
	}
}

func TestPortalReadPhaseFactsFreshOutputAndIdentity(t *testing.T) {
	ctx := readFactTestContext("A", 1)
	store := new(int)
	var calls atomic.Int32
	active := true
	load := func() (bool, error) { calls.Add(1); return active, nil }
	for range 3 {
		ok, err := ReadPortalAccountActive(ctx, store, "A", load)
		require.NoError(t, err)
		require.True(t, ok)
	}
	require.EqualValues(t, 1, calls.Load())
	active = false
	for _, fresh := range []context.Context{
		WithoutPortalSnapshotReads(ctx), WithPortalSnapshotReads(WithoutPortalSnapshotReads(ctx)),
		readFactTestContext("A", 1),
	} {
		ok, err := ReadPortalAccountActive(fresh, store, "A", load)
		require.NoError(t, err)
		require.False(t, ok, "fresh output phases must observe deactivation")
	}
	for _, changed := range []context.Context{
		types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{
			KeyID: 2, ScopeType: types.APIKeyScopeUserMCP,
			Capabilities: types.StringArray{string(types.APIKeyCapabilityRetrieve)},
		}),
		types.WithCaller(ctx, types.Caller{TenantID: 2, UserID: "A"}),
	} {
		ok, err := ReadPortalAccountActive(changed, store, "A", load)
		require.NoError(t, err)
		require.False(t, ok)
	}
	ok, err := ReadPortalAccountActive(ctx, new(int), "A", load)
	require.NoError(t, err)
	require.False(t, ok, "different stores must not reuse facts")
	ordinary := WithPortalSnapshotReads(context.Background())
	active = true
	_, err = ReadPortalAccountActive(ordinary, store, "A", load)
	require.NoError(t, err)
	active = false
	ok, err = ReadPortalAccountActive(ordinary, store, "A", load)
	require.NoError(t, err)
	require.False(t, ok, "unscoped contexts must not share account facts")
}

func TestPortalReadPhaseFactsConcurrencyCancellationAndFailures(t *testing.T) {
	ctx := readFactTestContext("A", 1)
	store := new(int)
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	load := func() (bool, error) { calls.Add(1); close(started); <-release; return true, nil }
	done := make(chan error, 1)
	go func() { _, err := ReadPortalAccountActive(ctx, store, "A", load); done <- err }()
	<-started
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err := ReadPortalAccountActive(canceled, store, "A", load)
	require.ErrorIs(t, err, context.Canceled)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, e := ReadPortalAccountActive(ctx, store, "A", load)
			require.NoError(t, e)
			require.True(t, ok)
		}()
	}
	close(release)
	require.NoError(t, <-done)
	wg.Wait()
	require.EqualValues(t, 1, calls.Load())
	fresh := WithPortalSnapshotReads(WithoutPortalSnapshotReads(ctx))
	for range 2 {
		_, e := ReadPortalAccountActive(fresh, store, "A", func() (bool, error) {
			return false, errors.New("unavailable")
		})
		require.Error(t, e)
	}
	state := false
	negative := func() (bool, error) { return state, nil }
	ok, err := ReadPortalAccountActive(fresh, store, "A", negative)
	require.NoError(t, err)
	require.False(t, ok)
	state = true
	ok, err = ReadPortalAccountActive(fresh, store, "A", negative)
	require.NoError(t, err)
	require.True(t, ok, "inactive/error results must not be retained")
}
