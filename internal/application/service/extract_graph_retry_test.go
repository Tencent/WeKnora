package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/require"
)

type graphWriteRetryRepo struct {
	interfaces.RetrieveGraphRepository
	writes        chan *types.GraphData
	firstWriteErr error
	calls         int
}

func (r *graphWriteRetryRepo) AddGraph(_ context.Context, _ types.NameSpace, graphs []*types.GraphData) error {
	r.calls++
	r.writes <- graphs[0]
	if r.calls == 1 {
		return r.firstWriteErr
	}
	return nil
}

type graphRetryChunkRepo struct {
	interfaces.ChunkRepository
	chunk            atomic.Pointer[types.Chunk]
	beforeRetryWrite func(*types.Chunk)
	retryReads       int
}

func (r *graphRetryChunkRepo) GetChunkByID(ctx context.Context, _ uint64, _ string) (*types.Chunk, error) {
	chunk := r.chunk.Load()
	if retried, _ := asynq.GetRetryCount(ctx); retried > 0 && r.beforeRetryWrite != nil {
		r.retryReads++
		if r.retryReads == 2 {
			updated := *chunk
			r.beforeRetryWrite(&updated)
			r.chunk.Store(&updated)
			return &updated, nil
		}
	}
	return chunk, nil
}

type graphWriteRetryScenario struct {
	name             string
	writeErr         error
	chunkType        types.ChunkType
	betweenAttempts  func(*types.Chunk)
	beforeRetryWrite func(*types.Chunk)
	wantExtractions  int
}

func TestChunkExtractRetryReusesGraphAfterRetryableWriteFailure(t *testing.T) {
	deadlock := &neo4j.Neo4jError{Code: "Neo.TransientError.Transaction.DeadlockDetected"}
	unavailable := &neo4j.Neo4jError{Code: "Neo.TransientError.General.DatabaseUnavailable"}
	refreshQuestions := func(chunk *types.Chunk) {
		chunk.Metadata = types.JSON(`{"generated_questions":[{"id":"q1","question":"Who knows Bob?"}]}`)
		chunk.UpdatedAt = chunk.UpdatedAt.Add(time.Second)
	}
	for _, scenario := range []graphWriteRetryScenario{
		{name: "write timeout", writeErr: context.DeadlineExceeded, wantExtractions: 1},
		{name: "write cancelled", writeErr: context.Canceled, wantExtractions: 2},
		{
			name: "connection lost", wantExtractions: 1,
			writeErr: fmt.Errorf("write nodes: %w", &neo4j.ConnectivityError{Inner: fmt.Errorf("connection lost")}),
		},
		{
			name: "invalid graph", wantExtractions: 2,
			writeErr: &neo4j.Neo4jError{Code: "Neo.ClientError.Statement.TypeError"},
		},
		{name: "same revision", writeErr: deadlock, wantExtractions: 1},
		{
			name: "driver retries exhausted after deadlock",
			writeErr: fmt.Errorf("write graph: %w", &neo4j.TransactionExecutionLimit{
				Cause:  "transaction retry timeout",
				Errors: []error{unavailable, fmt.Errorf("write nodes: %w", deadlock)},
			}),
			wantExtractions: 1,
		},
		{
			name: "driver retries exhausted while unavailable",
			writeErr: &neo4j.TransactionExecutionLimit{
				Cause: "transaction retry timeout", Errors: []error{unavailable},
			},
			wantExtractions: 1,
		},
		{
			name: "generated questions updated between attempts", writeErr: deadlock,
			betweenAttempts: refreshQuestions, wantExtractions: 1,
		},
		{
			name: "generated questions updated before retry write", writeErr: deadlock,
			beforeRetryWrite: refreshQuestions, wantExtractions: 1,
		},
		{
			name: "document chunk edited", writeErr: deadlock, wantExtractions: 2,
			betweenAttempts: func(chunk *types.Chunk) {
				chunk.Content = "Alice and Bob know each other."
				chunk.ContentRevision++
			},
		},
		{
			name: "OCR text refreshed in place", writeErr: deadlock,
			chunkType: types.ChunkTypeImageOCR, wantExtractions: 2,
			betweenAttempts: func(chunk *types.Chunk) {
				chunk.Content = "Alice knows Carol."
				chunk.UpdatedAt = chunk.UpdatedAt.Add(time.Second)
			},
		},
	} {
		t.Run(scenario.name, func(t *testing.T) { testGraphWriteRetry(t, scenario) })
	}
}

func testGraphWriteRetry(t *testing.T, scenario graphWriteRetryScenario) {
	t.Helper()
	redis := miniredis.RunT(t)
	opts := asynq.RedisClientOpt{Addr: redis.Addr()}
	client := asynq.NewClient(opts)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	inspector := asynq.NewInspector(opts)
	t.Cleanup(func() { require.NoError(t, inspector.Close()) })

	var extractions atomic.Int32
	model := supersedingGraphChat{
		graphReplyChat: graphReplyChat{resp: &types.ChatResponse{
			Content: `[
				{"entity":"Alice","entity_attributes":["person"]},
				{"entity":"Bob","entity_attributes":["person"]},
				{"entity1":"Alice","entity2":"Bob","relation":"knows"}
			]`,
			FinishReason: "stop",
		}},
		duringCall: func() { extractions.Add(1) },
	}
	graphRepo := &graphWriteRetryRepo{writes: make(chan *types.GraphData, 2), firstWriteErr: scenario.writeErr}
	chunkType := scenario.chunkType
	if chunkType == "" {
		chunkType = types.ChunkTypeText
	}
	chunk := types.Chunk{
		ID: "chunk", TenantID: 1, KnowledgeID: "doc", KnowledgeBaseID: "kb", Content: "Alice knows Bob.",
		ChunkType: chunkType, UpdatedAt: time.Unix(42, 0),
	}
	chunks := &graphRetryChunkRepo{beforeRetryWrite: scenario.beforeRetryWrite}
	chunks.chunk.Store(&chunk)
	service := &ChunkExtractService{
		template:     &types.PromptTemplateStructured{Description: "extract"},
		modelService: &stubModelService{chatModel: model},
		knowledgeBaseRepo: graphKBRepo{kb: &types.KnowledgeBase{
			ID: "kb", ExtractConfig: &types.ExtractConfig{Enabled: true},
		}},
		chunkRepo:     chunks,
		graphEngine:   graphRepo,
		taskInspector: inspector,
	}

	server := asynq.NewServer(opts, asynq.Config{
		Concurrency: 1, Queues: map[string]int{types.QueueGraph: 1},
		TaskCheckInterval: 10 * time.Millisecond, ShutdownTimeout: time.Second,
		RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return time.Hour },
		LogLevel:       asynq.ErrorLevel,
	})
	require.NoError(t, server.Start(asynq.HandlerFunc(service.Handle)))
	t.Cleanup(server.Shutdown)

	payload, err := json.Marshal(types.ExtractChunkPayload{
		TenantID: 1, ChunkID: "chunk", KnowledgeID: "doc", ModelID: "model", Attempt: 1,
	})
	require.NoError(t, err)
	info, err := client.Enqueue(asynq.NewTask(types.TypeChunkExtract, payload),
		asynq.Queue(types.QueueGraph), asynq.MaxRetry(1), asynq.Retention(time.Minute))
	require.NoError(t, err)
	waitForState := func(want asynq.TaskState) {
		t.Helper()
		var state asynq.TaskState
		require.Eventually(t, func() bool {
			task, err := inspector.GetTaskInfo(types.QueueGraph, info.ID)
			if err != nil {
				return false
			}
			state = task.State
			return state == want || state == asynq.TaskStateArchived
		}, 5*time.Second, 10*time.Millisecond)
		require.Equal(t, want, state)
	}

	waitForState(asynq.TaskStateRetry)
	if scenario.betweenAttempts != nil {
		edited := chunk
		scenario.betweenAttempts(&edited)
		chunks.chunk.Store(&edited)
	}
	require.NoError(t, inspector.RunTask(types.QueueGraph, info.ID))
	waitForState(asynq.TaskStateCompleted)
	require.EqualValues(t, scenario.wantExtractions, extractions.Load())
	require.Len(t, graphRepo.writes, 2)
	first, second := <-graphRepo.writes, <-graphRepo.writes
	require.Equal(t, first, second)
	require.Len(t, second.Node, 2)
	require.Len(t, second.Relation, 1)
	require.Equal(t, []string{"chunk"}, second.Node[0].Chunks)
}
