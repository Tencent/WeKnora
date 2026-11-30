package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestWikiPhysicalModelFingerprintTracksEffectiveRuntime(t *testing.T) {
	before := modelruntime.SnapshotCurrent()
	t.Cleanup(func() { modelruntime.RestoreSnapshot(before) })
	model := &types.Model{
		ID:         "synthetic-runtime-model",
		TenantID:   1,
		Name:       "gpt-4o-mini",
		Source:     types.ModelSourceRemote,
		Type:       types.ModelTypeKnowledgeQA,
		Parameters: types.ModelParameters{Provider: "openai", APIKey: "synthetic-only"},
	}
	original := physicalModelFingerprint(model)
	if len(original) != 64 {
		t.Fatal("effective configuration fingerprint missing")
	}
	if err := modelruntime.Reload(
		[]byte(`{"providers":{"openai":{"headers":{"X-Deployment":"changed-synthetic-generation"}}}}`),
		"",
	); err != nil {
		t.Fatal(err)
	}
	changed := physicalModelFingerprint(model)
	if len(changed) != 64 || original == changed {
		t.Fatal("runtime-only configuration changes must invalidate a saved model result")
	}
	modelruntime.RestoreSnapshot(before)
	if physicalModelFingerprint(model) != original {
		t.Fatal("restoring the exact effective configuration must restore its identity")
	}
}

type physicalRecorderFixture struct {
	mu     sync.Mutex
	starts []physicalcall.Started
	ends   []physicalcall.Finished
}

func (r *physicalRecorderFixture) RequestWritten(context.Context, string, time.Time, string) error {
	return nil
}

func (r *physicalRecorderFixture) ResponseHeaders(context.Context, physicalcall.Headers) error {
	return nil
}

func (r *physicalRecorderFixture) Start(_ context.Context, s physicalcall.Started) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.starts = append(r.starts, s)
	return nil
}

func (r *physicalRecorderFixture) Finish(_ context.Context, s physicalcall.Finished) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ends = append(r.ends, s)
	return nil
}

type physicalChatFixture struct{ call func(context.Context) error }

func (c physicalChatFixture) Chat(
	ctx context.Context,
	_ []chat.Message,
	_ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	if err := c.call(ctx); err != nil {
		return nil, err
	}
	return &types.ChatResponse{}, nil
}

func (physicalChatFixture) ChatStream(
	context.Context,
	[]chat.Message,
	*chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	return nil, errors.New("unused synthetic stream")
}
func (physicalChatFixture) GetModelName() string { return "synthetic" }
func (physicalChatFixture) GetModelID() string   { return "synthetic" }

func TestWikiPhysicalLogicalWrapperCarriesActualRequestHashes(t *testing.T) {
	t.Setenv("KNOWHUB_WIKI_PHYSICAL_CALLS", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"usage":{"input_tokens":13,"output_tokens":2}}`)
	}))
	defer server.Close()
	recorder := &physicalRecorderFixture{}
	inner := physicalChatFixture{call: func(ctx context.Context) error {
		req, _ := http.NewRequestWithContext(
			ctx,
			"POST",
			server.URL,
			strings.NewReader("synthetic request body"),
		)
		client := &http.Client{Transport: physicalcall.Transport{Base: server.Client().Transport}}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		_, err = io.ReadAll(resp.Body)
		return err
	}}
	wrapper := &usageRecordingChat{
		inner:            inner,
		physicalRecorder: recorder,
		modelID:          "model-one",
		modelFingerprint: physicalDigest("resolved config"),
	}
	ctx := physicalcall.WithScope(
		context.Background(),
		nil,
		physicalcall.Metadata{
			TenantID:           1,
			LogicalOperationID: "logical-one",
			TaskID:             "task-one",
			DocumentIDs:        []string{"source-one"},
			WikiPageID:         "page-one",
			WikiPageSlug:       "concept/synthetic",
		},
	)
	ctx = withWikiPhysicalPrompt(
		ctx,
		"synthetic prompt v1",
		map[string]string{"ExistingContent": "synthetic old body"},
	)
	for _, body := range []string{"synthetic prompt one", "synthetic prompt two"} {
		if _, err := wrapper.Chat(
			physicalcall.WithAttempt(
				ctx,
				2,
				1,
			),
			[]chat.Message{{
				Role:    "user",
				Content: body,
			}},
			nil,
		); err != nil {
			t.Fatal(err)
		}
	}
	if len(recorder.starts) != 2 || len(recorder.ends) != 2 {
		t.Fatal("logical wrapper lost physical events")
	}
	a, b := recorder.starts[0].Metadata, recorder.starts[1].Metadata
	if len(a.PromptHash) != 64 || a.PromptHash == b.PromptHash || a.ContextHash != b.ContextHash ||
		a.ModelID != "model-one" ||
		a.ModelConfigFingerprint != wrapper.modelFingerprint ||
		a.TaskID != "task-one" ||
		a.AttemptNo != 2 ||
		a.ContinuationNo != 1 {
		t.Fatal("request correlation/hash mismatch")
	}
}

func TestWikiPhysicalLedgerUnavailablePreventsDispatch(t *testing.T) {
	t.Setenv("KNOWHUB_WIKI_PHYSICAL_CALLS", "1")
	called := false
	wrapper := &usageRecordingChat{
		inner: physicalChatFixture{call: func(context.Context) error { called = true; return nil }},
	}
	ctx := physicalcall.WithScope(
		context.Background(),
		nil,
		physicalcall.Metadata{TenantID: 1, LogicalOperationID: "logical-one"},
	)
	if _, err := wrapper.Chat(ctx, nil, nil); !errors.Is(err, physicalcall.ErrLedgerUnavailable) || called {
		t.Fatal("unrecordable request was dispatched")
	}
}

func TestWikiPhysicalFlagOffPreservesExistingPath(t *testing.T) {
	t.Setenv("KNOWHUB_WIKI_PHYSICAL_CALLS", "0")
	called := false
	wrapper := &usageRecordingChat{
		inner: physicalChatFixture{call: func(context.Context) error { called = true; return nil }},
	}
	ctx := physicalcall.WithScope(
		context.Background(),
		nil,
		physicalcall.Metadata{TenantID: 1, LogicalOperationID: "logical-one"},
	)
	if _, err := wrapper.Chat(ctx, nil, nil); err != nil || !called {
		t.Fatal("default path changed")
	}
}
