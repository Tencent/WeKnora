package retriever

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockEngineService is a minimal mock for testing registry operations.
// Only EngineType() is meaningful; all other methods are no-ops.
type mockEngineService struct {
	engineType types.RetrieverEngineType
}

func (m *mockEngineService) EngineType() types.RetrieverEngineType { return m.engineType }
func (m *mockEngineService) Retrieve(_ context.Context, _ types.RetrieveParams) ([]*types.RetrieveResult, error) {
	return nil, nil
}
func (m *mockEngineService) Support() []types.RetrieverType { return nil }
func (m *mockEngineService) Index(_ context.Context, _ embedding.Embedder, _ *types.IndexInfo, _ []types.RetrieverType) error {
	return nil
}
func (m *mockEngineService) BatchIndex(_ context.Context, _ embedding.Embedder, _ []*types.IndexInfo, _ []types.RetrieverType) error {
	return nil
}
func (m *mockEngineService) EstimateStorageSize(_ context.Context, _ embedding.Embedder, _ []*types.IndexInfo, _ []types.RetrieverType) int64 {
	return 0
}
func (m *mockEngineService) CopyIndices(_ context.Context, _ string, _ map[string]string, _ map[string]string, _ string, _ int, _ string) error {
	return nil
}
func (m *mockEngineService) DeleteByChunkIDList(_ context.Context, _ []string, _ int, _ string) error {
	return nil
}
func (m *mockEngineService) DeleteBySourceIDList(_ context.Context, _ []string, _ int, _ string) error {
	return nil
}
func (m *mockEngineService) DeleteByKnowledgeIDList(_ context.Context, _ []string, _ int, _ string) error {
	return nil
}
func (m *mockEngineService) BatchUpdateChunkEnabledStatus(_ context.Context, _ map[string]bool) error {
	return nil
}
func (m *mockEngineService) BatchUpdateChunkTagID(_ context.Context, _ map[string]string) error {
	return nil
}

func newMock(engineType types.RetrieverEngineType) interfaces.RetrieveEngineService {
	return &mockEngineService{engineType: engineType}
}

// --- Register (byEngineType) tests ---

func TestRegistry_Register(t *testing.T) {
	reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)

	t.Run("success", func(t *testing.T) {
		err := reg.Register(newMock(types.PostgresRetrieverEngineType))
		assert.NoError(t, err)
	})

	t.Run("duplicate engine type returns error", func(t *testing.T) {
		err := reg.Register(newMock(types.PostgresRetrieverEngineType))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "already registered")
	})
}

func TestRegistry_GetRetrieveEngineService(t *testing.T) {
	reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
	_ = reg.Register(newMock(types.PostgresRetrieverEngineType))

	t.Run("found", func(t *testing.T) {
		svc, err := reg.GetRetrieveEngineService(types.PostgresRetrieverEngineType)
		assert.NoError(t, err)
		assert.NotNil(t, svc)
	})

	t.Run("not found", func(t *testing.T) {
		_, err := reg.GetRetrieveEngineService(types.QdrantRetrieverEngineType)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})
}

func TestRegistry_GetAllRetrieveEngineServices(t *testing.T) {
	reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
	_ = reg.Register(newMock(types.PostgresRetrieverEngineType))
	_ = reg.Register(newMock(types.ElasticsearchRetrieverEngineType))

	t.Run("returns all byEngineType entries", func(t *testing.T) {
		all := reg.GetAllRetrieveEngineServices()
		assert.Len(t, all, 2)
	})

	t.Run("returns copy - modifying result does not affect registry", func(t *testing.T) {
		all := reg.GetAllRetrieveEngineServices()
		all = append(all, newMock(types.QdrantRetrieverEngineType))
		assert.Len(t, reg.GetAllRetrieveEngineServices(), 2)
	})
}

// --- RegisterWithStoreID (byStoreID) tests ---

func TestRegistry_RegisterWithStoreID(t *testing.T) {
	reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)

	t.Run("success", func(t *testing.T) {
		reg.RegisterWithStoreID("store-1", newMock(types.PostgresRetrieverEngineType))
		svc, err := reg.GetByStoreID("store-1")
		assert.NoError(t, err)
		assert.NotNil(t, svc)
	})

	t.Run("upsert overwrites existing", func(t *testing.T) {
		newSvc := newMock(types.ElasticsearchRetrieverEngineType)
		reg.RegisterWithStoreID("store-1", newSvc)
		svc, err := reg.GetByStoreID("store-1")
		assert.NoError(t, err)
		assert.Equal(t, types.ElasticsearchRetrieverEngineType, svc.EngineType())
	})

	t.Run("same engine type different store IDs", func(t *testing.T) {
		reg.RegisterWithStoreID("es-hot", newMock(types.ElasticsearchRetrieverEngineType))
		reg.RegisterWithStoreID("es-warm", newMock(types.ElasticsearchRetrieverEngineType))

		svc1, err1 := reg.GetByStoreID("es-hot")
		svc2, err2 := reg.GetByStoreID("es-warm")
		assert.NoError(t, err1)
		assert.NoError(t, err2)
		assert.NotSame(t, svc1, svc2)
	})
}

func TestRegistry_GetByStoreID(t *testing.T) {
	reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
	reg.RegisterWithStoreID("store-1", newMock(types.PostgresRetrieverEngineType))

	t.Run("found", func(t *testing.T) {
		svc, err := reg.GetByStoreID("store-1")
		assert.NoError(t, err)
		assert.NotNil(t, svc)
	})

	t.Run("not found", func(t *testing.T) {
		_, err := reg.GetByStoreID("nonexistent")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})
}

func TestRegistry_UnregisterByStoreID(t *testing.T) {
	reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
	reg.RegisterWithStoreID("store-1", newMock(types.PostgresRetrieverEngineType))

	t.Run("removes registered store", func(t *testing.T) {
		reg.UnregisterByStoreID("store-1")
		_, err := reg.GetByStoreID("store-1")
		assert.Error(t, err)
	})

	t.Run("idempotent on nonexistent store", func(t *testing.T) {
		reg.UnregisterByStoreID("nonexistent") // should not panic
	})
}

// --- Dual map isolation tests ---

func TestRegistry_DualMapIsolation(t *testing.T) {
	reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)

	_ = reg.Register(newMock(types.PostgresRetrieverEngineType))
	reg.RegisterWithStoreID("store-pg", newMock(types.PostgresRetrieverEngineType))
	reg.RegisterWithStoreID("store-es", newMock(types.ElasticsearchRetrieverEngineType))

	t.Run("GetAllRetrieveEngineServices returns only byEngineType", func(t *testing.T) {
		all := reg.GetAllRetrieveEngineServices()
		assert.Len(t, all, 1)
	})

	t.Run("byStoreID does not affect byEngineType lookup", func(t *testing.T) {
		_, err := reg.GetRetrieveEngineService(types.ElasticsearchRetrieverEngineType)
		assert.Error(t, err) // ES is only in byStoreID, not byEngineType
	})

	t.Run("unregister byStoreID does not affect byEngineType", func(t *testing.T) {
		reg.UnregisterByStoreID("store-pg")
		svc, err := reg.GetRetrieveEngineService(types.PostgresRetrieverEngineType)
		assert.NoError(t, err)
		assert.NotNil(t, svc)
	})
}

// --- Concurrency test ---

func TestRegistry_ConcurrentAccess(t *testing.T) {
	reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
	const goroutines = 10

	var wg sync.WaitGroup
	wg.Add(goroutines * 3)

	for i := 0; i < goroutines; i++ {
		storeID := fmt.Sprintf("store-%d", i)
		go func() {
			defer wg.Done()
			reg.RegisterWithStoreID(storeID, newMock(types.PostgresRetrieverEngineType))
		}()
		go func() {
			defer wg.Done()
			_, _ = reg.GetByStoreID(storeID)
		}()
		go func() {
			defer wg.Done()
			reg.UnregisterByStoreID(storeID)
		}()
	}

	wg.Wait()
}

// --- Interface compliance ---

func TestRegistry_ImplementsStoreRegistry(t *testing.T) {
	reg := NewRetrieveEngineRegistry(nil, nil)
	concreteReg, ok := reg.(*RetrieveEngineRegistry)
	require.True(t, ok)

	var _ interfaces.StoreRegistry = concreteReg
}

func TestEnvEngineRetrySharesConcurrentRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
		kind := types.OpenSearchRetrieverEngineType
		engine := newMock(kind)
		release := make(chan struct{})
		var calls atomic.Int32
		var buildCanceled atomic.Bool
		reg.RetryEnvEngineOnLookup(kind, nil, func(buildCtx context.Context) (interfaces.RetrieveEngineService, error) {
			calls.Add(1)
			select {
			case <-release:
				return engine, nil
			case <-buildCtx.Done():
				buildCanceled.Store(true)
				return nil, buildCtx.Err()
			}
		})

		// An async job and interactive requests must share the same rebuild.
		engines := []types.RetrieverEngineParams{
			{RetrieverEngineType: kind, RetrieverType: types.KeywordsRetrieverType},
		}
		firstCtx, cancelFirst := context.WithTimeout(context.Background(), time.Second)
		defer cancelFirst()
		firstErrCh := make(chan error, 1)
		go func() {
			_, err := CreateRetrieveEngineFromPayload(firstCtx, reg, nil, 1, engines, nil)
			firstErrCh <- err
		}()
		synctest.Wait()

		// Concurrent callers join the same in-flight recovery.
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				got, err := reg.getRetrieveEngineService(context.Background(), kind)
				assert.Same(t, engine, got)
				assert.NoError(t, err)
			})
		}
		synctest.Wait()

		// Let the initiating caller expire; it must stop waiting without
		// aborting the shared build for the remaining callers.
		time.Sleep(time.Second)
		synctest.Wait()
		require.ErrorIs(t, <-firstErrCh, context.DeadlineExceeded)
		require.False(t, buildCanceled.Load(), "caller timeout must not cancel shared recovery")

		close(release)
		wg.Wait()
		require.EqualValues(t, 1, calls.Load())

		got, err := reg.GetRetrieveEngineService(kind)
		require.NoError(t, err)
		require.Same(t, engine, got)
		require.EqualValues(t, 1, calls.Load())
	})
}

func TestEnvEngineRetryThrottlesFailedLookups(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
		kind := types.OpenSearchRetrieverEngineType
		var calls int
		delays := []int{2, 5, 10, 30, 30}
		reg.RetryEnvEngineOnLookup(kind, nil, func(context.Context) (interfaces.RetrieveEngineService, error) {
			calls++
			if calls > len(delays) {
				return newMock(kind), nil
			}
			return nil, fmt.Errorf("OpenSearch unavailable")
		})
		// The first lookup is immediate. Lookups during backoff neither start
		// another build nor postpone the next attempt.
		for i, seconds := range delays {
			_, err := reg.GetRetrieveEngineService(kind)
			require.ErrorIs(t, err, ErrVectorStoreUnavailable)
			require.Equal(t, i+1, calls)
			time.Sleep(time.Duration(seconds)*time.Second - time.Nanosecond)
			_, err = reg.GetRetrieveEngineService(kind)
			require.ErrorIs(t, err, ErrVectorStoreUnavailable)
			require.Equal(t, i+1, calls)
			time.Sleep(time.Nanosecond)
		}
		_, err := reg.GetRetrieveEngineService(kind)
		require.NoError(t, err)
		require.Equal(t, len(delays)+1, calls)
		require.Empty(t, reg.envRetries)
	})
}

func TestEnvEngineRetryDiscardsReplacedBuild(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("oldBuildFailed=%v", fail), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
				kind := types.OpenSearchRetrieverEngineType
				release := make(chan struct{})
				reg.RetryEnvEngineOnLookup(kind, nil, func(context.Context) (interfaces.RetrieveEngineService, error) {
					<-release
					if fail {
						return nil, fmt.Errorf("old build failed")
					}
					return newMock(kind), nil
				})
				done := make(chan error, 1)
				go func() {
					_, err := reg.GetRetrieveEngineService(kind)
					done <- err
				}()
				synctest.Wait()

				replacement := newMock(kind)
				reg.RetryEnvEngineOnLookup(kind, nil, func(context.Context) (interfaces.RetrieveEngineService, error) {
					return replacement, nil
				})
				close(release)
				require.ErrorIs(t, <-done, ErrVectorStoreUnavailable)
				got, err := reg.GetRetrieveEngineService(kind)
				require.NoError(t, err)
				require.Same(t, replacement, got)
			})
		})
	}
}

func TestEnvEngineRetryFinishesAfterCallerTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
		kind := types.OpenSearchRetrieverEngineType
		engine := newMock(kind)
		var calls int
		reg.RetryEnvEngineOnLookup(kind, nil, func(ctx context.Context) (interfaces.RetrieveEngineService, error) {
			calls++
			// Both cluster probes are within the transport timeout, but together
			// they take longer than one lookup is allowed to wait.
			for range 2 {
				select {
				case <-time.After(6 * time.Second):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return engine, nil
		})
		start := time.Now()
		_, err := reg.GetRetrieveEngineService(kind)
		require.ErrorIs(t, err, ErrVectorStoreUnavailable)
		require.Equal(t, EngineBuildTimeout, time.Since(start))
		got, err := reg.GetRetrieveEngineService(kind)
		require.NoError(t, err)
		require.Same(t, engine, got)
		require.Equal(t, 1, calls)
	})
}

func TestEnvEngineRetryBoundsWaitForSlowClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
		kind := types.OpenSearchRetrieverEngineType
		release := make(chan struct{})
		reg.RetryEnvEngineOnLookup(kind, nil, func(context.Context) (interfaces.RetrieveEngineService, error) {
			<-release // Simulates a client constructor that ignores context.
			return nil, context.DeadlineExceeded
		})
		start := time.Now()
		_, err := reg.GetRetrieveEngineService(kind)
		close(release)
		require.ErrorIs(t, err, ErrVectorStoreUnavailable)
		require.Equal(t, EngineBuildTimeout, time.Since(start))
	})
}

func TestEnvEngineRetryRecoversFromPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
		kind := types.OpenSearchRetrieverEngineType
		var calls int
		reg.RetryEnvEngineOnLookup(kind, nil, func(context.Context) (interfaces.RetrieveEngineService, error) {
			calls++
			panic("unexpected client constructor panic")
		})

		_, err := reg.GetRetrieveEngineService(kind)
		require.ErrorIs(t, err, ErrVectorStoreUnavailable)
		_, err = reg.GetRetrieveEngineService(kind)
		require.ErrorIs(t, err, ErrVectorStoreUnavailable)
		require.Equal(t, 1, calls, "panicking build must enter cooldown")
	})
}

func TestEnvEngineRetryEdgeCases(t *testing.T) {
	const kind = types.OpenSearchRetrieverEngineType

	t.Run("pre-canceled context skips build", func(t *testing.T) {
		reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
		var calls int
		reg.RetryEnvEngineOnLookup(kind, nil, func(context.Context) (interfaces.RetrieveEngineService, error) {
			calls++
			return newMock(kind), nil
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := reg.getRetrieveEngineService(ctx, kind)
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, 0, calls)
	})

	t.Run("engine type mismatch enters cooldown and returns unavailable", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
			var calls int
			reg.RetryEnvEngineOnLookup(kind, nil, func(context.Context) (interfaces.RetrieveEngineService, error) {
				calls++
				return newMock(types.PostgresRetrieverEngineType), nil
			})
			_, err := reg.GetRetrieveEngineService(kind)
			require.ErrorIs(t, err, ErrVectorStoreUnavailable)

			tenantCtx := context.WithValue(context.Background(), types.TenantInfoContextKey, &types.Tenant{
				RetrieverEngines: types.RetrieverEngines{
					Engines: []types.RetrieverEngineParams{
						{RetrieverType: types.KeywordsRetrieverType, RetrieverEngineType: kind},
					},
				},
			})
			_, err = CreateRetrieveEngineForKB(tenantCtx, reg, nil, 1, nil)
			require.ErrorIs(t, err, ErrVectorStoreUnavailable)
			require.Equal(t, 1, calls)
		})
	})

	t.Run("nil hook and manual Register clear retry hook", func(t *testing.T) {
		reg := NewRetrieveEngineRegistry(nil, nil).(*RetrieveEngineRegistry)
		var calls int
		reg.RetryEnvEngineOnLookup(kind, nil, func(context.Context) (interfaces.RetrieveEngineService, error) {
			calls++
			return newMock(kind), nil
		})
		reg.RetryEnvEngineOnLookup(kind, nil, nil)
		_, err := reg.GetRetrieveEngineService(kind)
		require.Error(t, err)
		require.Contains(t, err.Error(), "not found")
		require.Equal(t, 0, calls)

		reg.RetryEnvEngineOnLookup(kind, nil, func(context.Context) (interfaces.RetrieveEngineService, error) {
			calls++
			return newMock(kind), nil
		})
		manual := newMock(kind)
		require.NoError(t, reg.Register(manual))
		got, err := reg.GetRetrieveEngineService(kind)
		require.NoError(t, err)
		require.Same(t, manual, got)
		require.Equal(t, 0, calls)
	})
}
