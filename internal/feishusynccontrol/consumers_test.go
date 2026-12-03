package feishusynccontrol

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func startProbeConsumer(t *testing.T, client *redis.Client) {
	t.Helper()
	server := asynq.NewServer(asynq.RedisClientOpt{Addr: client.Options().Addr, DB: client.Options().DB}, asynq.Config{
		Concurrency: 1, Queues: map[string]int{"sync": 1, ApprovedSyncQueue: 1},
		ShutdownTimeout: time.Second,
	})
	require.NoError(t, server.Start(asynq.NewServeMux()))
	t.Cleanup(server.Shutdown)
	// Asynq writes the server ZSET before its metadata Lua script. Cardinality
	// alone can expose a registered consumer whose payload is not ready yet.
	// Wait only during fixture startup; the actual canceled-context assertion
	// below still probes once with its original production deadline.
	require.Eventually(t, func() bool {
		keys, err := client.ZRange(context.Background(), "asynq:servers", 0, -1).Result()
		if err != nil || len(keys) != 1 {
			return false
		}
		return client.Get(context.Background(), keys[0]).Err() == nil
	}, 3*time.Second, time.Millisecond)
}

func TestConsumerProbeDoesNotBorrowAnUnrelatedControllerDeadline(t *testing.T) {
	f := newRecoveryFixture(t)
	startProbeConsumer(t, f.r)
	require.Eventually(t, func() bool {
		return f.r.ZCard(context.Background(), "asynq:servers").Val() == 1
	}, time.Second, time.Millisecond)
	client, transport := NewControlClient(f.r)
	t.Cleanup(func() { _ = client.Close() })
	step, cancelStep := context.WithCancel(context.Background())
	cancelStep()
	transport.begin(step)
	defer transport.finish()
	// A canceled controller cycle must not replace the still-live source's
	// inspection deadline, including Asynq's internal Background GETs.
	source, cancelSource := context.WithTimeout(context.Background(), time.Second)
	defer cancelSource()
	ids, err := ApprovedConsumers(client)(source)
	require.NoError(t, err)
	host, err := os.Hostname()
	require.NoError(t, err)
	require.Equal(t, []string{fmt.Sprintf("%s:%d", host, os.Getpid())}, ids)
}

type consumerReadFailureHook struct{ cause error }

func (h consumerReadFailureHook) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		return next(ctx, network, address)
	}
}

func (h consumerReadFailureHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (h consumerReadFailureHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "get" && strings.HasPrefix(fmt.Sprint(cmd.Args()[1]), "asynq:servers:") {
			return h.cause
		}
		return next(ctx, cmd)
	}
}

func TestConsumerProbePreservesSkippedMetadataReadFailures(t *testing.T) {
	f := newRecoveryFixture(t)
	startProbeConsumer(t, f.r)
	require.Eventually(t, func() bool {
		return f.r.ZCard(context.Background(), "asynq:servers").Val() == 1
	}, time.Second, time.Millisecond)
	failed := errors.New("synthetic metadata transport failure")
	f.r.AddHook(consumerReadFailureHook{cause: failed})
	_, err := ApprovedConsumers(f.r)(context.Background())
	require.ErrorIs(t, err, failed)
	require.NotErrorIs(t, err, errConsumerAbsent)
}

type workerPayloadUnavailableHook struct{}

func (workerPayloadUnavailableHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (workerPayloadUnavailableHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (workerPayloadUnavailableHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "hvals" || cmd.Name() == "eval" || cmd.Name() == "evalsha" {
			return errors.New("task payload inspection and registry cleanup unavailable")
		}
		return next(ctx, cmd)
	}
}

func TestConsumerProbeDoesNotReadTaskPayloadsOrCleanRegistries(t *testing.T) {
	f := newRecoveryFixture(t)
	startProbeConsumer(t, f.r)
	ctx := context.Background()
	require.Eventually(t, func() bool {
		return f.r.ZCard(ctx, "asynq:servers").Val() == 1
	}, time.Second, time.Millisecond)
	// A busy Wiki worker lane must not add work to the subscription probe.
	require.NoError(t, f.r.ZAdd(ctx, "asynq:workers", redis.Z{
		Score: float64(time.Now().Add(time.Minute).Unix()), Member: "asynq:workers:{busy-wiki}",
	}).Err())
	const stale = "asynq:servers:{retired}"
	require.NoError(t, f.r.ZAdd(ctx, "asynq:servers", redis.Z{
		Score: float64(time.Now().Add(-time.Minute).Unix()), Member: stale,
	}).Err())
	f.r.AddHook(workerPayloadUnavailableHook{})
	ids, err := ApprovedConsumers(f.r)(ctx)
	require.NoError(t, err)
	require.Len(t, ids, 1)
	_, err = f.r.ZScore(ctx, "asynq:servers", stale).Result()
	require.NoError(t, err, "health inspection must not delete historical registry entries")
}

func TestConsumerProbeRejectsOversizedActiveRegistry(t *testing.T) {
	f := newRecoveryFixture(t)
	ctx := context.Background()
	for i := 0; i <= consumerEvidenceLimit; i++ {
		require.NoError(t, f.r.ZAdd(ctx, "asynq:servers", redis.Z{
			Score: float64(time.Now().Add(time.Minute).Unix()), Member: fmt.Sprintf("asynq:servers:{%d}", i),
		}).Err())
	}
	var evidence *consumerEvidence
	ctx = context.WithValue(ctx, consumerEvidenceKey{}, &evidence)
	_, err := ApprovedConsumers(f.r)(ctx)
	require.ErrorIs(t, err, ErrNotReady)
	require.NotNil(t, evidence)
	require.True(t, evidence.Truncated)
}
