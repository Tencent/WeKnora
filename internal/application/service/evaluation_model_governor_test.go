package service

import (
	"context"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Emulate only the provider boundary; the evaluator, corpus/metrics and shared
// governor are the real implementation. No model server or business KB is used.
type evaluationGovernedProvider struct {
	active, peak, calls, unmarked atomic.Int32
}

func (p *evaluationGovernedProvider) invoke(ctx context.Context) error {
	if !types.IsBackgroundTask(ctx) {
		p.unmarked.Add(1)
	}
	release := limiter.Gate(ctx, "evaluation-background-governor-fixture")
	defer release()
	if err := ctx.Err(); err != nil {
		return err
	}
	p.calls.Add(1)
	active := p.active.Add(1)
	defer p.active.Add(-1)
	for previous := p.peak.Load(); active > previous; previous = p.peak.Load() {
		if p.peak.CompareAndSwap(previous, active) {
			break
		}
	}
	timer := time.NewTimer(15 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type evaluationGovernedKnowledge struct {
	interfaces.KnowledgeService
	provider *evaluationGovernedProvider
}

func (s evaluationGovernedKnowledge) CreateKnowledgeFromPassageSync(
	ctx context.Context, _ string, _ []string, _ string,
) (*types.Knowledge, error) {
	if err := s.provider.invoke(ctx); err != nil {
		return nil, err
	}
	return &types.Knowledge{ID: "isolated-governor-fixture"}, nil
}

func (evaluationGovernedKnowledge) GetRepository() interfaces.KnowledgeRepository {
	return evaluationKnowledgeRepoStub{}
}

type evaluationGovernedSession struct {
	interfaces.SessionService
	provider *evaluationGovernedProvider
}

func (s evaluationGovernedSession) KnowledgeQAByEvent(
	ctx context.Context, cm *types.ChatManage, _ []types.EventType,
) error {
	if err := s.provider.invoke(ctx); err != nil {
		return err
	}
	cm.ChatResponse = &types.ChatResponse{Content: "fixture answer"}
	return nil
}

func TestEvaluationBackgroundModelGovernorAcrossTasks(t *testing.T) {
	// Non-parallel: this package's default governor is unset. Parallel tests do
	// not run until sequential tests finish; restore the default after this case.
	governor := limiter.NewLocalLimiter()
	if addr := os.Getenv("EVALUATION_GOVERNOR_REDIS_ADDR"); addr != "" {
		host, _, err := net.SplitHostPort(addr)
		require.NoError(t, err)
		require.True(t, host == "localhost" || net.ParseIP(host).IsLoopback(), "isolated loopback Redis only")
		client := redis.NewClient(&redis.Options{Addr: addr, DB: 15, DialTimeout: time.Second})
		t.Cleanup(func() { require.NoError(t, client.Close()) })
		require.NoError(t, client.Ping(t.Context()).Err())
		governor = limiter.NewRedisLimiter(client)
	} else {
		require.NotEqual(t, "1", os.Getenv("REQUIRE_EVALUATION_GOVERNOR_REDIS"), "required Redis fixture missing")
	}
	limiter.SetGovernor(governor, 1)
	t.Cleanup(func() { limiter.SetGovernor(nil, 0) })
	provider := &evaluationGovernedProvider{}
	const questions = 6
	pairs := make([]*types.QAPair, questions)
	for i := range pairs {
		pairs[i] = &types.QAPair{QID: i, Question: "fixture question", PIDs: []int{0}, Passages: []string{"evidence"}}
	}
	storage := newEvaluationMemoryStorage()
	svc := &EvaluationService{
		dataset: evaluationDatasetStub{pairs: pairs}, evaluationMemoryStorage: storage,
		knowledgeBaseService: evaluationKBStub{}, knowledgeService: evaluationGovernedKnowledge{provider: provider},
		sessionService: evaluationGovernedSession{provider: provider},
	}
	ctx, cancel := context.WithTimeout(types.WithExecutionTenant(t.Context(), 7), 5*time.Second)
	defer cancel()
	var group sync.WaitGroup
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, id := range []string{"governor-first", "governor-second"} {
		detail := &types.EvaluationDetail{
			Task: &types.EvaluationTask{ID: id, TenantID: 7, DatasetID: "fixture"}, Params: &types.ChatManage{},
		}
		storage.register(detail)
		group.Go(func() {
			<-start
			results <- svc.EvalDataset(ctx, detail, "isolated-"+detail.Task.ID)
		})
	}
	close(start)
	group.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	require.Equal(t, int32(1), provider.peak.Load(), "two tasks share the existing model cap, not one cap per task")
	require.Zero(t, provider.unmarked.Load(), "both passage indexing and QA must use the background governor")
	require.Equal(t, int32(2*(questions+1)), provider.calls.Load())
	require.False(t, types.IsBackgroundTask(ctx), "the caller's interactive context must remain unchanged")
	for _, id := range []string{"governor-first", "governor-second"} {
		snapshot, err := storage.get(id)
		require.NoError(t, err)
		require.Equal(t, questions, snapshot.Task.Finished)
	}
}
