package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type completionEventRecorder struct {
	interfaces.StreamManager
	events []interfaces.StreamEvent
}

func (s *completionEventRecorder) AppendEvent(_ context.Context, _, _ string, e interfaces.StreamEvent) error {
	s.events = append(s.events, e)
	return nil
}

type completionHistory struct{ previous []types.MessageArtifact }

func (s completionHistory) KnownArtifacts(context.Context, string) ([]types.MessageArtifact, error) {
	return s.previous, nil
}

func (s completionHistory) RecordRestoredMtime(context.Context, string, string, time.Time, string) error {
	return nil
}

// completionSandboxSource serves pre-programmed sandbox output entries so a
// completion can collect a real this-turn artifact without a live sandbox.
type completionSandboxSource struct {
	entries  []sandbox.RemoteDirEntry
	contents map[string][]byte
}

func (s *completionSandboxSource) ListSessionFiles(
	context.Context, string, string,
) ([]sandbox.RemoteDirEntry, error) {
	return s.entries, nil
}

func (s *completionSandboxSource) ReadSessionFile(_ context.Context, _, path string) ([]byte, error) {
	if data, ok := s.contents[path]; ok {
		return data, nil
	}
	return nil, errors.New("completion sandbox: not found: " + path)
}

// completionFileService hands out pre-programmed resource:// URLs for the
// files the collector uploads, modelling a resource-catalog-backed
// deployment. Only SaveBytes is on the collect path; the embedded interface
// stays nil so a regression that starts calling other methods fails loudly.
type completionFileService struct {
	interfaces.FileService
	urls []string
	seq  int
}

func (f *completionFileService) SaveBytes(
	context.Context, []byte, uint64, string, bool,
) (string, error) {
	if f.seq >= len(f.urls) {
		return "", errors.New("completion file service: no URL left")
	}
	url := f.urls[f.seq]
	f.seq++
	return url, nil
}

func TestCompletionPublishesReconciledArtifactContent(t *testing.T) {
	old := types.MessageArtifact{URL: "resource://dHZ_fFslfs0GgJGaJZGjGA", FileName: "deck.pptx", SourcePath: "/workspace/output/deck.pptx"}
	next := old
	next.URL = "resource://4N1nAo-FZZoDEExDQz2yoA"
	stream := &completionEventRecorder{}
	message := &types.Message{ID: "m", Content: "![deck](" + old.URL + ")", Artifacts: types.MessageArtifacts{next}}
	handler := NewAgentStreamHandler(
		context.Background(), "s", "m", "req", 1, next.CreatedAt,
		message, stream, nil,
		service.NewArtifactCollector(
			nil, nil, completionHistory{[]types.MessageArtifact{old}}, nil, service.ArtifactCollectorConfig{},
		),
		nil, nil,
	)
	err := handler.handleComplete(context.Background(), event.Event{Data: event.AgentCompleteData{MessageID: "m"}})
	require.NoError(t, err)
	require.NoError(t, handler.publishCompletion(context.Background()))
	last := stream.events[len(stream.events)-1]
	require.Equal(t, types.ResponseTypeComplete, last.Type)
	require.Equal(t, message.Content, last.Data["final_content"])
	require.Contains(t, message.Content, old.URL)
	require.Contains(t, message.Content, next.URL)
	response := buildStreamResponse(last, "req")
	require.Equal(t, message.Content, response.Data["final_content"])
}

// A turn that re-references a file it did not regenerate must still resolve the
// name. ArtifactCollector de-duplicates identical content, so this turn's
// `artifacts` is empty — and the rewrite used to be gated on it, leaving the
// body's `sandbox:<name>` unnormalized and rendering as a missing file.
//
// The first turn after a session fork is exactly this: the sandbox is rolled
// back to the fork point, so every file carried over from before the fork is
// skipped as unchanged.
func TestCompletionResolvesReferencesWhenNothingWasPersisted(t *testing.T) {
	existing := types.MessageArtifact{
		URL:        types.BuildResourcePath(strings.Repeat("a", types.ResourceHandleLength)),
		FileName:   "report.pptx",
		SourcePath: "/workspace/output/report.pptx",
	}
	stream := &completionEventRecorder{}
	message := &types.Message{ID: "m", Content: "已生成 ![报告](sandbox:report.pptx)"}
	handler := NewAgentStreamHandler(context.Background(), "s", "m", "req", 1, time.Time{},
		message, stream, nil,
		service.NewArtifactCollector(nil, nil, completionHistory{[]types.MessageArtifact{existing}}, nil, service.ArtifactCollectorConfig{}),
		nil, nil)

	err := handler.handleComplete(context.Background(), event.Event{Data: event.AgentCompleteData{MessageID: "m"}})
	require.NoError(t, err)
	require.NoError(t, handler.publishCompletion(context.Background()))

	require.Len(t, message.Artifacts, 1, "the referenced file must be attached to this message")
	require.Equal(t, existing.URL, message.Artifacts[0].URL)
	require.Contains(t, message.Content, existing.URL)
	require.NotContains(t, message.Content, "sandbox:")

	last := stream.events[len(stream.events)-1]
	require.Equal(t, types.ResponseTypeComplete, last.Type)
	require.Equal(t, message.Content, last.Data["final_content"])
}

// KnownArtifacts is creation order (oldest first). A name with several
// versions must resolve to the latest recorded file — the one sitting in
// the sandbox at the fork point — not the first time that name appeared.
func TestCompletionResolvesNameToLatestKnownVersion(t *testing.T) {
	old := types.MessageArtifact{
		URL:        types.BuildResourcePath(strings.Repeat("a", types.ResourceHandleLength)),
		FileName:   "report.pptx",
		SourcePath: "/workspace/output/report.pptx",
	}
	latest := types.MessageArtifact{
		URL:        types.BuildResourcePath(strings.Repeat("b", types.ResourceHandleLength)),
		FileName:   "report.pptx",
		SourcePath: "/workspace/output/report.pptx",
	}
	stream := &completionEventRecorder{}
	message := &types.Message{ID: "m", Content: "已生成 ![报告](sandbox:report.pptx)"}
	handler := NewAgentStreamHandler(context.Background(), "s", "m", "req", 1, time.Time{},
		message, stream, nil,
		service.NewArtifactCollector(nil, nil, completionHistory{[]types.MessageArtifact{old, latest}}, nil, service.ArtifactCollectorConfig{}),
		nil, nil)

	err := handler.handleComplete(context.Background(), event.Event{Data: event.AgentCompleteData{MessageID: "m"}})
	require.NoError(t, err)

	require.Len(t, message.Artifacts, 1)
	require.Equal(t, latest.URL, message.Artifacts[0].URL)
	require.Contains(t, message.Content, latest.URL)
	require.NotContains(t, message.Content, old.URL)
	require.NotContains(t, message.Content, "sandbox:")
}

type delegatedArtifactCatalog struct {
	interfaces.ResourceCatalog
	owners map[string]string
}

func (c *delegatedArtifactCatalog) Bind(_ context.Context, ref, _, owner, _ string) error {
	c.owners[ref] = owner
	return nil
}

func TestCompletionAttachesDelegatedFilesWithoutParentSandbox(t *testing.T) {
	for _, withCollector := range []bool{false, true} {
		name := "without_collector"
		if withCollector {
			name = "with_collector"
		}
		t.Run(name, func(t *testing.T) {
			files := types.MessageArtifacts{
				{
					URL: "resource://" + strings.Repeat("a", 22), FileName: "report.md", FileType: ".md",
					SourcePath: "collaboration://child-a/workspace/output/report.md",
				},
				{
					URL: "resource://" + strings.Repeat("b", 22), FileName: "report.md", FileType: ".md",
					SourcePath: "collaboration://child-b/workspace/output/report.md",
				},
			}
			stream := &completionEventRecorder{}
			message := &types.Message{ID: "parent-answer"}
			catalog := &delegatedArtifactCatalog{owners: map[string]string{}}
			var collector *service.ArtifactCollector
			if withCollector {
				collector = service.NewArtifactCollector(
					nil, nil, completionHistory{}, catalog, service.ArtifactCollectorConfig{},
				)
			}
			h := NewAgentStreamHandler(
				context.Background(), "parent", message.ID, "req", 1, time.Now(),
				message, stream, nil, collector, nil, nil,
			)
			answer := "[A](" + files[0].URL + ")\n\n[B](" + files[1].URL + ")"
			require.NoError(t, h.handleComplete(context.Background(), event.Event{
				Data: event.AgentCompleteData{MessageID: message.ID, FinalAnswer: answer, Artifacts: files},
			}))
			require.Equal(t, files, message.Artifacts, "persist both children even when their filenames coincide")
			require.Equal(t, answer, message.Content, "keep each exact reference and the model's prose")
			if withCollector {
				for _, f := range files {
					require.Equal(t, message.ID, catalog.owners[f.URL])
				}
			}
			require.NoError(t, h.publishCompletion(context.Background()))
			last := stream.events[len(stream.events)-1]
			require.Equal(t, answer, last.Data["final_content"])
			require.Equal(t, publicArtifactViews(files), last.Data["artifacts"])
		})
	}
}

// The model copies an earlier turn's res:// alias when citing the file this
// turn generated. Decode restores the alias to the historical handle, so the
// raw answer links the old file under the new file's name. The completion
// must re-point the reference at the file the label names and must not bind
// the historical artifact to this message — no wrong bubble link, no
// duplicate panel entry.
func TestCompletionRebindsStaleAliasToThisTurnsFile(t *testing.T) {
	old := types.MessageArtifact{
		URL:         types.BuildResourcePath(strings.Repeat("a", types.ResourceHandleLength)),
		FileName:    "report-v1.md",
		SourcePath:  "/workspace/output/report-v1.md",
		ContentHash: "v1",
	}
	freshURL := types.BuildResourcePath(strings.Repeat("b", types.ResourceHandleLength))
	source := &completionSandboxSource{
		entries: []sandbox.RemoteDirEntry{{
			Path:    "/workspace/output/report-v2.md",
			Name:    "report-v2.md",
			Type:    sandbox.RemoteEntryFile,
			Size:    2,
			ModTime: time.Now(),
		}},
		contents: map[string][]byte{"/workspace/output/report-v2.md": []byte("v2")},
	}
	files := &completionFileService{urls: []string{freshURL}}
	stream := &completionEventRecorder{}
	message := &types.Message{ID: "m", Content: "本轮报告：![report-v2.md](" + old.URL + ")"}
	handler := NewAgentStreamHandler(
		context.Background(), "s", "m", "req", 1, time.Time{},
		message, stream, nil,
		service.NewArtifactCollector(
			source, files, completionHistory{[]types.MessageArtifact{old}}, nil, service.ArtifactCollectorConfig{},
		),
		nil, nil,
	)

	require.NoError(t, handler.handleComplete(context.Background(), event.Event{
		Data: event.AgentCompleteData{MessageID: message.ID},
	}))
	require.NoError(t, handler.publishCompletion(context.Background()))

	require.Contains(t, message.Content, freshURL, "the answer must link the file its label names")
	require.NotContains(t, message.Content, old.URL, "the stale handle must be gone from the persisted answer")
	require.Len(t, message.Artifacts, 1, "only this turn's file may be attached")
	require.Equal(t, freshURL, message.Artifacts[0].URL)

	last := stream.events[len(stream.events)-1]
	require.Equal(t, types.ResponseTypeComplete, last.Type)
	require.Equal(t, message.Content, last.Data["final_content"])
}

// An intentional cross-turn reference keeps binding the historical file even
// when the turn also produced a new one: the label names the old file itself,
// so the stale-alias mismatch guard does not fire.
func TestCompletionKeepsIntentionalCrossTurnReference(t *testing.T) {
	old := types.MessageArtifact{
		URL:         types.BuildResourcePath(strings.Repeat("a", types.ResourceHandleLength)),
		FileName:    "report-v1.md",
		SourcePath:  "/workspace/output/report-v1.md",
		ContentHash: "v1",
	}
	freshURL := types.BuildResourcePath(strings.Repeat("b", types.ResourceHandleLength))
	source := &completionSandboxSource{
		entries: []sandbox.RemoteDirEntry{{
			Path:    "/workspace/output/report-v2.md",
			Name:    "report-v2.md",
			Type:    sandbox.RemoteEntryFile,
			Size:    2,
			ModTime: time.Now(),
		}},
		contents: map[string][]byte{"/workspace/output/report-v2.md": []byte("v2")},
	}
	files := &completionFileService{urls: []string{freshURL}}
	stream := &completionEventRecorder{}
	message := &types.Message{ID: "m", Content: "上一轮的报告：![report-v1.md](" + old.URL + ")"}
	handler := NewAgentStreamHandler(
		context.Background(), "s", "m", "req", 1, time.Time{},
		message, stream, nil,
		service.NewArtifactCollector(
			source, files, completionHistory{[]types.MessageArtifact{old}}, nil, service.ArtifactCollectorConfig{},
		),
		nil, nil,
	)

	require.NoError(t, handler.handleComplete(context.Background(), event.Event{
		Data: event.AgentCompleteData{MessageID: message.ID},
	}))
	require.NoError(t, handler.publishCompletion(context.Background()))

	require.Contains(t, message.Content, old.URL, "the cross-turn reference must keep its handle")
	require.Len(t, message.Artifacts, 2, "this turn's file and the referenced old file must both attach")
	require.Equal(t, freshURL, message.Artifacts[0].URL)
	require.Equal(t, old.URL, message.Artifacts[1].URL)
}
