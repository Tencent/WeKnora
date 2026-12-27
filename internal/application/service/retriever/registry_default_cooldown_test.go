package retriever

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultOpenSearchBuildFailureCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const engineType = types.OpenSearchRetrieverEngineType
		registry := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
		engine := &mockEngineService{engineType: engineType}
		var calls atomic.Int32
		release := make(chan struct{})
		registry.SetDefaultOpenSearchRetry(func(ctx context.Context) (interfaces.RetrieveEngineService, error) {
			if calls.Add(1) == 1 {
				return nil, assert.AnError
			}
			select {
			case <-release:
				return engine, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})

		_, err := registry.GetRetrieveEngineService(engineType)
		require.ErrorIs(t, err, ErrVectorStoreUnavailable)
		_, err = registry.GetRetrieveEngineService(engineType)
		require.ErrorIs(t, err, ErrVectorStoreUnavailable)
		require.EqualValues(t, 1, calls.Load())

		time.Sleep(rebuildCooldown - time.Nanosecond)
		_, err = registry.GetRetrieveEngineService(engineType)
		require.ErrorIs(t, err, ErrVectorStoreUnavailable)
		require.EqualValues(t, 1, calls.Load())

		time.Sleep(time.Nanosecond)
		type outcome struct {
			service interfaces.RetrieveEngineService
			err     error
		}
		done := make(chan outcome, 2)
		for i := 0; i < 2; i++ {
			go func() {
				service, err := registry.GetRetrieveEngineService(engineType)
				done <- outcome{service: service, err: err}
			}()
		}
		synctest.Wait()
		require.EqualValues(t, 2, calls.Load())
		require.Empty(t, done)
		close(release)
		synctest.Wait()
		require.Len(t, done, 2)
		for i := 0; i < 2; i++ {
			result := <-done
			require.NoError(t, result.err)
			require.Same(t, engine, result.service)
		}
		cached, err := registry.GetRetrieveEngineService(engineType)
		require.NoError(t, err)
		require.Same(t, engine, cached)
		require.EqualValues(t, 2, calls.Load())
	})
}

func TestDefaultOpenSearchCancelledWaiterDoesNotStartCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const engineType = types.OpenSearchRetrieverEngineType
		registry := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
		engine := &mockEngineService{engineType: engineType}
		var calls atomic.Int32
		release := make(chan struct{})
		registry.SetDefaultOpenSearchRetry(func(ctx context.Context) (interfaces.RetrieveEngineService, error) {
			calls.Add(1)
			select {
			case <-release:
				return engine, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		cancelled := make(chan error, 1)
		go func() {
			_, err := registry.getRetrieveEngineService(ctx, engineType)
			cancelled <- err
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		require.ErrorIs(t, <-cancelled, context.Canceled)

		// The shared build remains active and a caller's cancellation has
		// not established a failure deadline.
		registry.mu.RLock()
		until := registry.defaultOpenSearchFailedUntil
		registry.mu.RUnlock()
		require.True(t, until.IsZero())

		done := make(chan error, 1)
		go func() {
			_, err := registry.GetRetrieveEngineService(engineType)
			done <- err
		}()
		synctest.Wait()
		require.EqualValues(t, 1, calls.Load())
		close(release)
		synctest.Wait()
		require.NoError(t, <-done)
		cached, err := registry.GetRetrieveEngineService(engineType)
		require.NoError(t, err)
		require.Same(t, engine, cached)
		require.EqualValues(t, 1, calls.Load())
	})
}
