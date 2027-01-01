package kb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	sdk "github.com/Tencent/WeKnora/client"
)

type fakeStatusSvc struct {
	kb     *sdk.KnowledgeBase
	getErr error
}

func (f *fakeStatusSvc) GetKnowledgeBase(_ context.Context, id string) (*sdk.KnowledgeBase, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.kb, nil
}

func TestRunStatus_ShallowFields(t *testing.T) {
	svc := &fakeStatusSvc{kb: &sdk.KnowledgeBase{
		ID:               "kb_x",
		KnowledgeCount:   42,
		ChunkCount:       100,
		IsProcessing:     true,
		ProcessingCount:  3,
		EmbeddingModelID: "emb_1",
	}}
	res, err := runStatus(context.Background(), svc, "kb_x")
	if err != nil {
		t.Fatalf("runStatus: %v", err)
	}
	if !res.Reachable {
		t.Error("Reachable=false, want true")
	}
	if res.KnowledgeCount != 42 || res.ChunkCount != 100 || res.ProcessingCount != 3 || !res.IsProcessing {
		t.Errorf("got %+v", res)
	}
	if !res.RetrievalReady {
		t.Error("RetrievalReady=false, want true when an embedding model is bound")
	}
}

// A KB with no embedding model can never retrieve — the health probe must say
// so (retrieval_ready=false), not report a silent all-green status.
func TestRunStatus_RetrievalNotReadyWithoutEmbeddingModel(t *testing.T) {
	svc := &fakeStatusSvc{kb: &sdk.KnowledgeBase{ID: "kb_x", KnowledgeCount: 1}}
	res, err := runStatus(context.Background(), svc, "kb_x")
	if err != nil {
		t.Fatalf("runStatus: %v", err)
	}
	if res.RetrievalReady {
		t.Error("RetrievalReady=true, want false when no embedding model is bound")
	}
}

func TestRunStatus_Unreachable(t *testing.T) {
	svc := &fakeStatusSvc{getErr: fmt.Errorf("404 not found")}
	res, err := runStatus(context.Background(), svc, "kb_x")
	if err != nil {
		t.Fatalf("runStatus should not return err on unreachable; got %v", err)
	}
	if res.Reachable {
		t.Error("Reachable=true, want false")
	}
	if res.ID != "kb_x" {
		t.Errorf("ID=%q, want kb_x (echoed even when unreachable)", res.ID)
	}
}

func TestEmitStatus_JSON(t *testing.T) {
	var buf bytes.Buffer
	res := &StatusResult{ID: "kb_x", Reachable: true, KnowledgeCount: 5}
	fopts := &cmdutil.FormatOptions{Mode: cmdutil.FormatJSON}
	if err := emitStatus(res, fopts, &buf); err != nil {
		t.Fatalf("emitStatus: %v", err)
	}
	var env struct {
		OK   bool         `json:"ok"`
		Data StatusResult `json:"data"`
	}
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, buf.String())
	}
	got := env.Data
	if got.ID != "kb_x" || got.KnowledgeCount != 5 {
		t.Errorf("got %+v", got)
	}
}

func TestEmitStatus_Text(t *testing.T) {
	var buf bytes.Buffer
	res := &StatusResult{ID: "kb_x", Reachable: true, KnowledgeCount: 5, ChunkCount: 20, IsProcessing: true, ProcessingCount: 1}
	fopts := &cmdutil.FormatOptions{Mode: cmdutil.FormatText}
	if err := emitStatus(res, fopts, &buf); err != nil {
		t.Fatalf("emitStatus: %v", err)
	}
	for _, want := range []string{"kb_x", "5", "20", "true"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("output missing %q:\n%s", want, buf.String())
		}
	}
}

func TestChunkCountDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		count int64
		want  string
	}{
		{"document", 0, "not reported"}, {"faq", 0, "0"}, {"document", 5, "5"},
	} {
		var out bytes.Buffer
		if err := writeChunkCount(&out, tc.kind, tc.count); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), tc.want) {
			t.Errorf("%s: got %q, want %q", tc.kind, out.String(), tc.want)
		}
	}
}

func TestKBHealthReportsInterruptedProbe(t *testing.T) {
	for _, command := range []struct {
		name string
		run  func(context.Context, error) error
	}{
		{"status", func(ctx context.Context, err error) error {
			_, failure := runStatus(ctx, &fakeStatusSvc{getErr: err}, "kb_x")
			return failure
		}},
		{"check", func(ctx context.Context, err error) error {
			_, failure := runCheck(ctx, &fakeCheckSvc{getErr: err}, "kb_x")
			return failure
		}},
		{"check during document count", func(ctx context.Context, err error) error {
			svc := &fakeCheckSvc{kb: &sdk.KnowledgeBase{ID: "kb_x"}, listErr: err}
			_, failure := runCheck(ctx, svc, "kb_x")
			return failure
		}},
	} {
		for _, interruption := range []struct {
			cause error
			code  cmdutil.ErrorCode
		}{
			{context.Canceled, cmdutil.CodeOperationCancelled},
			{context.DeadlineExceeded, cmdutil.CodeOperationTimeout},
		} {
			t.Run(command.name+"/"+string(interruption.code), func(t *testing.T) {
				failure := command.run(context.Background(), fmt.Errorf("request interrupted: %w", interruption.cause))
				var typed *cmdutil.Error
				if !errors.As(failure, &typed) {
					t.Fatalf("got %v, want typed error %s", failure, interruption.code)
				}
				if typed.Code != interruption.code || !errors.Is(failure, interruption.cause) {
					t.Errorf("got %v with code %s, want %s wrapping %v",
						failure, typed.Code, interruption.code, interruption.cause)
				}
			})
		}
	}
}
