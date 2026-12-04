package embedding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/feishusafety"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/openaiembeddings"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type invalidResultEmbedder struct {
	vectors [][]float32
	err     error
}

func TestScopedEmbeddingLocalFailureIsNotPromotedToGlobal(t *testing.T) {
	for _, failure := range []error{
		feishusafety.ErrSourceValidationUnavailable,
		&feishusafety.BudgetBusyError{Reason: "rpm"},
		feishusafety.ErrEmbeddingTemporarilyUnavailable,
	} {
		model, _, _, g, _ := reservationEmbedder(t, 0, time.Second)
		model.inner = invalidResultEmbedder{err: fmt.Errorf("provider transport: %w", failure)}
		ctx := feishusafety.WithScope(context.Background(), "affected-source")
		vectors, err := model.BatchEmbed(ctx, []string{"one"})
		if vectors != nil || !errors.Is(err, failure) {
			t.Fatalf("local refusal returned vectors or lost its cause: %v", err)
		}
		if g.Check(feishusafety.WithScope(context.Background(), "independent-source")) != nil {
			t.Fatal("local refusal was promoted to a shared provider failure")
		}
	}
}

func TestScopedEmbeddingHeaderTimeoutKeepsIndependentRequestUsable(t *testing.T) {
	model, _, _, g, calls := reservationEmbedder(t, -3, 150*time.Millisecond)
	ctx := feishusafety.WithScope(context.Background(), "affected-source")
	vectors, err := model.BatchEmbed(ctx, []string{"one"})
	if vectors != nil || !errors.Is(err, feishusafety.ErrEmbeddingTemporarilyUnavailable) {
		t.Fatalf("timeout returned vectors or lost its retryable cause: %v", err)
	}
	healthy := feishusafety.WithScope(context.Background(), "independent-source")
	if g.Check(healthy) != nil {
		t.Fatal("protocol wrapper disabled independent sources")
	}
	vectors, err = model.BatchEmbed(healthy, []string{"two"})
	if err != nil || len(vectors) != 1 || calls.Load() != 2 {
		t.Fatalf("independent request did not complete: calls=%d err=%v", calls.Load(), err)
	}
}

func TestScopedEmbeddingSourceWithdrawalIsNotAProviderFailure(t *testing.T) {
	model, _, client, g, _ := reservationEmbedder(t, 0, time.Second)
	model.inner = invalidResultEmbedder{err: feishusafety.ErrSourceAdmissionChanged}
	ctx := feishusafety.WithScope(context.Background(), "source")
	vectors, err := model.BatchEmbed(ctx, []string{"one"})
	if !errors.Is(err, feishusafety.ErrSourceAdmissionChanged) || vectors != nil {
		t.Fatal("withdrawn source result was accepted")
	}
	if client.Exists(ctx, g.PermitKey()).Val() != 1 || g.Check(ctx) != nil {
		t.Fatal("source withdrawal was promoted to a shared embedding outage")
	}
}

func (e invalidResultEmbedder) Embed(context.Context, []string, api.EmbedInputType) ([][]float32, error) {
	return e.vectors, e.err
}

func TestScopedEmbeddingInvalidResultStopsAtEmbeddingBoundaryP0(t *testing.T) {
	for _, tc := range []struct {
		name    string
		vectors [][]float32
		err     error
	}{
		{name: "business_quota", err: errors.New("embedding business quota rejected")},
		{name: "count", vectors: [][]float32{{1}}},
		{name: "empty", vectors: [][]float32{{}, {}}},
		{name: "width", vectors: [][]float32{{1}, {1, 2}}},
		{name: "nan", vectors: [][]float32{{float32(math.NaN())}, {1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model, _, client, g, _ := reservationEmbedder(t, 0, time.Second)
			model.inner = invalidResultEmbedder{vectors: tc.vectors, err: tc.err}
			ctx := feishusafety.WithScope(context.Background(), "source")
			vectors, err := model.BatchEmbed(ctx, []string{"one", "two"})
			if err == nil || vectors != nil {
				t.Fatal("invalid candidate returned", vectors, err)
			}
			if g.Check(ctx) == nil {
				t.Fatal("embedding response error failed to stop")
			}
			stats, err := g.Snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(stats["trip"].(string), "embedding_") {
				t.Fatal("not embedding-specific cause", stats)
			}
			_ = client
		})
	}
}

func reservationEmbedder(
	t *testing.T,
	failure int,
	timeout time.Duration,
) (*protocolEmbedder, *miniredis.Miniredis, *redis.Client, *feishusafety.Guard, *atomic.Int32) {
	t.Helper()
	return reservationEmbedderWithRetry(t, failure, timeout, api.RetryPolicy{})
}

func reservationEmbedderWithRetry(
	t *testing.T, failure int, timeout time.Duration, retry api.RetryPolicy,
) (*protocolEmbedder, *miniredis.Miniredis, *redis.Client, *feishusafety.Guard, *atomic.Int32) {
	t.Helper()
	allowLoopback(t)
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	var calls atomic.Int32
	clock := time.Now()
	server.SetTime(clock)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		var payload struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		cost := 0
		for _, s := range payload.Input {
			cost += len(s) + 128
		}
		if cost > 30000 || len(payload.Input) > 20 {
			t.Errorf("unsafe wire cost %d/%d", cost, len(payload.Input))
		}
		if failure == -3 && n == 1 {
			<-r.Context().Done()
			return
		}
		if failure == -4 && n == 1 {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte(`{"data":`))
			return
		}
		if failure == n {
			http.Error(w, "injected", http.StatusInternalServerError)
			return
		}
		if failure == -1 && n == 1 {
			w.Header().Set("Retry-After", "0")
			http.Error(w, "busy", http.StatusTooManyRequests)
			return
		}
		if failure == -2 {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "quota exceeded"}})
			return
		}
		var data []any
		for i := len(payload.Input) - 1; i >= 0; i-- {
			prefix := strings.SplitN(payload.Input[i], ":", 2)[0]
			v, _ := strconv.Atoi(prefix)
			data = append(data, map[string]any{"index": i, "embedding": []float32{float32(v)}})
		}
		clock = clock.Add(61 * time.Second)
		server.SetTime(clock)
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	policy := feishusafety.DefaultConfig()
	policy.Namespace = "embedding-reservation"
	policy.EndpointHost = strings.TrimPrefix(srv.URL, "http://")
	policy.RPS = 1000
	policy.RPM = 1000
	g, err := feishusafety.New(client, policy)
	if err != nil {
		t.Fatal(err)
	}
	if err = client.Set(context.Background(), g.PermitKey(), g.Fingerprint(), time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	feishusafety.InstallDefault(g)
	t.Cleanup(func() { feishusafety.InstallDefault(nil) })
	inner := openaiembeddings.New(
		openaiembeddings.Config{
			Retry: retry,
			Endpoint: api.Endpoint{
				BaseURL: srv.URL,
				Model:   "m",
				Client: &http.Client{
					Timeout:   timeout,
					Transport: feishusafety.Transport{Base: http.DefaultTransport, Embedding: true},
				},
			},
		},
	)
	return &protocolEmbedder{
		inner:     inner,
		settings:  api.EmbeddingsSettings{MaxBatchSize: 20},
		modelName: "m",
	}, server, client, g, &calls
}

func TestReservedEmbeddingProductionRetryNeverReusesTicket(t *testing.T) {
	for _, failure := range []int{-3, -4} {
		t.Run(fmt.Sprint(failure), func(t *testing.T) {
			model, _, client, guard, calls := reservationEmbedderWithRetry(
				t, failure, 150*time.Millisecond, api.DefaultRetryPolicy(),
			)
			guard.SetProviderFailureIsolation(true)
			ctx := feishusafety.WithScope(context.Background(), "affected")
			vectors, err := model.BatchEmbed(ctx, []string{"one"})
			if err == nil || vectors != nil || calls.Load() != 1 {
				t.Fatalf("unknown wire result replayed: calls=%d err=%v", calls.Load(), err)
			}
			if client.Exists(ctx, "feishu:safety:{embedding-reservation}:trip").Val() != 0 {
				t.Fatal("request-local failure tripped independent sources")
			}
			other := feishusafety.WithScope(context.Background(), "independent")
			if guard.Check(other) != nil {
				t.Fatal("independent source lost authority")
			}
			vectors, err = model.BatchEmbed(other, []string{"two"})
			if err != nil || len(vectors) != 1 || calls.Load() != 2 {
				t.Fatalf("independent source failed: calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

func TestReservedChineseBatchesP0(t *testing.T) {
	for _, n := range []int{20, 21, 100} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			model, _, _, _, calls := reservationEmbedder(t, 0, time.Second)
			inputs := make([]string, n)
			for i := range inputs {
				inputs[i] = fmt.Sprintf("%d:%s", i, strings.Repeat("知", 512))
			}
			vectors, err := model.BatchEmbed(feishusafety.WithScope(context.Background(), "source"), inputs)
			if err != nil {
				t.Fatal(err)
			}
			if len(vectors) != n {
				t.Fatal("missing results")
			}
			for i, v := range vectors {
				if v[0] != float32(i) {
					t.Fatal("order changed", i, v)
				}
			}
			if calls.Load() < 2 {
				t.Fatal("large Chinese batch not split")
			}
		})
	}
}

func TestReservedMiddleBatchFailureP0(t *testing.T) {
	model, _, _, _, _ := reservationEmbedder(t, 2, time.Second)
	inputs := make([]string, 20)
	for i := range inputs {
		inputs[i] = strings.Repeat("知", 512)
	}
	vectors, err := model.BatchEmbed(feishusafety.WithScope(context.Background(), "source"), inputs)
	if err == nil || vectors != nil {
		t.Fatal("partial embeddings published", err)
	}
}

func TestReservationWaitOutsideHTTPTimeoutP0(t *testing.T) {
	model, server, _, _, _ := reservationEmbedder(t, 0, 50*time.Millisecond)
	ctx := feishusafety.WithScope(context.Background(), "source")
	_, release, err := feishusafety.ReserveEmbedding(ctx, []string{strings.Repeat("a", 29000)})
	if err != nil {
		t.Fatal(err)
	}
	release()
	done := make(chan struct{})
	go func() {
		time.Sleep(150 * time.Millisecond)
		server.SetTime(time.Now().Add(61 * time.Second))
		close(done)
	}()
	defer func() { <-done }()
	vectors, err := model.BatchEmbed(ctx, []string{strings.Repeat("b", 2000)})
	if err != nil || len(vectors) != 1 {
		t.Fatal("local budget wait consumed HTTP timeout", err)
	}
}

func TestSafetyKnownBudgetBusyReturnsNoVectorsP0(t *testing.T) {
	model, _, client, _, calls := reservationEmbedder(t, 0, time.Second)
	policy := feishusafety.DefaultConfig()
	policy.Namespace = "known-budget-protocol"
	policy.WaitBudgetDuration = 10 * time.Millisecond
	guard, err := feishusafety.New(client, policy)
	if err != nil {
		t.Fatal(err)
	}
	ctx := feishusafety.WithScope(context.Background(), "source")
	if err = client.Set(ctx, guard.PermitKey(), guard.Fingerprint(), time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	feishusafety.InstallDefault(guard)
	_, release, err := feishusafety.ReserveEmbedding(ctx, []string{"first"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	vectors, err := model.BatchEmbed(ctx, []string{"next"})
	if !errors.Is(err, feishusafety.ErrBudgetBusy) || vectors != nil || calls.Load() != 0 {
		t.Fatalf("budget refusal reached the wire or returned partial vectors: %v", err)
	}
	if guard.Check(ctx) != nil {
		t.Fatal("protocol escalated known backpressure into a global stop")
	}
}

func TestReserved429FreshWireBudgetP0(t *testing.T) {
	model, _, client, g, calls := reservationEmbedder(t, -1, 100*time.Millisecond)
	ctx := feishusafety.WithScope(context.Background(), "source")
	vectors, err := model.BatchEmbed(ctx, []string{"0:abc"})
	if err != nil || len(vectors) != 1 || calls.Load() != 2 {
		t.Fatal("bounded retry failed", err, calls.Load())
	}
	stats, err := g.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = client
	if stats["inflight"].(int64) != 0 {
		t.Fatal("leaked retry slot", stats)
	}
}

func TestEmbeddingHTTP200BusinessQuotaStopsP0(t *testing.T) {
	model, _, _, guard, calls := reservationEmbedder(t, -2, time.Second)
	ctx := feishusafety.WithScope(context.Background(), "source")
	vectors, err := model.BatchEmbed(ctx, []string{"0:quota"})
	if err == nil || vectors != nil || calls.Load() != 1 {
		t.Fatal("HTTP200 business rejection not propagated", err, calls.Load())
	}
	stats, err := guard.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats["trip"] != "embedding_response_invalid_or_business_error" {
		t.Fatal("HTTP200 business rejection did not close embedding boundary", stats)
	}
}
