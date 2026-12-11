package sessioncmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	"github.com/Tencent/WeKnora/cli/internal/iostreams"
	"github.com/Tencent/WeKnora/cli/internal/sse"
	sdk "github.com/Tencent/WeKnora/client"
)

// scriptedAskSvc serves a canned stream of agent events to runAsk.
type scriptedAskSvc struct {
	createResp *sdk.Session
	createErr  error
	events     []*sdk.AgentStreamResponse
	streamErr  error
	got        struct {
		sessionID string
		req       *sdk.AgentQARequest
	}
}

func (s *scriptedAskSvc) CreateSession(_ context.Context, req *sdk.CreateSessionRequest) (*sdk.Session, error) {
	if s.createResp == nil && s.createErr == nil {
		return &sdk.Session{ID: "sess_auto", Title: req.Title}, nil
	}
	return s.createResp, s.createErr
}

func (s *scriptedAskSvc) AgentQAStreamWithRequest(_ context.Context, sessionID string, req *sdk.AgentQARequest, cb sdk.AgentEventCallback, opts ...sdk.ResourceURLOptions) error {
	s.got.sessionID = sessionID
	s.got.req = req
	for _, e := range s.events {
		if err := cb(e); err != nil {
			return err
		}
	}
	return s.streamErr
}

func answerEvent(content string) *sdk.AgentStreamResponse {
	return &sdk.AgentStreamResponse{ResponseType: sdk.AgentResponseTypeAnswer, Content: content}
}

// doneEvent is the stream's terminal frame. The real server ends an agent
// stream with a `complete` event (it also sets Done=true on intermediate
// frames), so the terminal is modeled as complete, not a bare answer+done.
func doneEvent() *sdk.AgentStreamResponse {
	return &sdk.AgentStreamResponse{ResponseType: sdk.AgentResponseTypeComplete, Done: true}
}
func toolCallEvent(id, name string) *sdk.AgentStreamResponse {
	return &sdk.AgentStreamResponse{
		ResponseType: sdk.AgentResponseTypeToolCall,
		ID:           id,
		Content:      name,
	}
}
func referencesEvent(refs []*sdk.SearchResult) *sdk.AgentStreamResponse {
	return &sdk.AgentStreamResponse{
		ResponseType:        sdk.AgentResponseTypeReferences,
		KnowledgeReferences: refs,
	}
}

// textOpts returns a FormatOptions configured for the text render path —
// the most common shape under test.
func textOpts() *cmdutil.FormatOptions {
	return &cmdutil.FormatOptions{Mode: cmdutil.FormatText}
}

// ndjsonOpts returns a FormatOptions for the NDJSON event-stream path
// (--format ndjson: raw SDK agent events, one per line).
func ndjsonOpts() *cmdutil.FormatOptions {
	return &cmdutil.FormatOptions{Mode: cmdutil.FormatNDJSON}
}

// jsonOpts returns a FormatOptions configured for the JSON object path
// (--format json: one accumulated {ok,data} envelope).
func jsonOpts() *cmdutil.FormatOptions {
	return &cmdutil.FormatOptions{Mode: cmdutil.FormatJSON}
}

// TestSessionAsk_NDJSON_FirstLineIsInit verifies that the NDJSON path (--format ndjson)
// always injects an "init" line first, carrying session_id and agent_id.
func TestSessionAsk_NDJSON_FirstLineIsInit(t *testing.T) {
	out, errBuf := iostreams.SetForTest(t)
	svc := &scriptedAskSvc{
		events: []*sdk.AgentStreamResponse{
			answerEvent("answer"),
			doneEvent(),
		},
	}
	opts := &AskOptions{AgentID: "ag_x", Query: "ping"}
	if err := runAsk(context.Background(), opts, ndjsonOpts(), svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}

	// NDJSON mode must NOT print the session hint to stderr.
	if errBuf.Len() != 0 {
		t.Errorf("expected empty stderr in NDJSON mode, got %q", errBuf.String())
	}

	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) == 0 {
		t.Fatal("no output")
	}
	var first struct {
		Type      string `json:"type"`
		SessionID string `json:"session_id"`
		AgentID   string `json:"agent_id"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("first line not JSON: %v\n  %s", err, lines[0])
	}
	if first.Type != "init" {
		t.Errorf("first line type: got %q, want init", first.Type)
	}
	if first.SessionID != "sess_auto" {
		t.Errorf("init.session_id: got %q, want sess_auto", first.SessionID)
	}
	if first.AgentID != "ag_x" {
		t.Errorf("init.agent_id: got %q, want ag_x", first.AgentID)
	}
}

// TestSessionAsk_NDJSON_PassthroughEvents verifies init + N SDK events = N+1 total lines.
func TestSessionAsk_NDJSON_PassthroughEvents(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	svc := &scriptedAskSvc{
		events: []*sdk.AgentStreamResponse{
			answerEvent("hello"),
			doneEvent(),
		},
	}
	opts := &AskOptions{AgentID: "ag_x", Query: "hi"}
	if err := runAsk(context.Background(), opts, ndjsonOpts(), svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}

	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	// 1 init + 2 SDK events = 3 lines.
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3:\n%s", len(lines), out.String())
	}
	// Each must be valid JSON.
	for i, line := range lines {
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Errorf("line %d not valid JSON: %v\n  %s", i+1, err, line)
		}
	}
}

// TestSessionAsk_FormatJSON_EmitsSingleEnvelope verifies that default JSON
// keeps answer events only.
func TestSessionAsk_FormatJSON_EmitsSingleEnvelope(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	svc := &scriptedAskSvc{events: []*sdk.AgentStreamResponse{
		// Per-event Done markers are not terminal for the whole agent run.
		{ResponseType: sdk.AgentResponseTypeThinking, Content: "hidden reasoning", Done: true},
		toolCallEvent("call_1", "knowledge_search"),
		referencesEvent([]*sdk.SearchResult{{ID: "c1", Content: "BULKY PASSAGE", KnowledgeTitle: "Doc"}}),
		answerEvent("the answer"),
		{ResponseType: sdk.AgentResponseTypeAnswer, Done: true},
		doneEvent(),
	}}
	opts := &AskOptions{AgentID: "ag_x", Query: "hi"}
	if err := runAsk(context.Background(), opts, &cmdutil.FormatOptions{Mode: cmdutil.FormatJSON}, svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}
	// A single envelope, not multiple NDJSON lines.
	outStr := strings.TrimRight(out.String(), "\n")
	if strings.Contains(outStr, "\n") {
		t.Fatalf("expected single-line envelope, got multiple lines:\n%s", outStr)
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Events    []sse.ProjectedEvent `json:"events"`
			SessionID string               `json:"session_id"`
			AgentID   string               `json:"agent_id"`
			Query     string               `json:"query"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(outStr), &env); err != nil {
		t.Fatalf("envelope not JSON: %v\n%s", err, outStr)
	}
	if !env.OK {
		t.Error("ok=false, want true")
	}
	if len(env.Data.Events) != 2 {
		t.Fatalf("events=%+v, want two answer frames", env.Data.Events)
	}
	for i, event := range env.Data.Events {
		if event.ResponseType != "answer" {
			t.Errorf("events[%d].response_type=%q, want answer", i, event.ResponseType)
		}
	}
	if env.Data.Events[0].Content != "the answer" {
		t.Errorf("answer content=%q", env.Data.Events[0].Content)
	}
	if env.Data.AgentID != "ag_x" || env.Data.Query != "hi" {
		t.Errorf("echo fields: agent_id=%q query=%q", env.Data.AgentID, env.Data.Query)
	}
	if env.Data.SessionID == "" {
		t.Error("session_id empty")
	}
}

func TestSessionAsk_FormatJSON_VerboseAndReferenceIncludeBothDetailClasses(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	svc := &scriptedAskSvc{events: []*sdk.AgentStreamResponse{
		{ID: "think", ResponseType: sdk.AgentResponseTypeThinking, Content: "reasoning", Done: true},
		toolCallEvent("call_1", "knowledge_search"),
		referencesEvent([]*sdk.SearchResult{{ID: "c1", KnowledgeBaseID: "kb1", ParentChunkID: "p1", Content: "BULK"}}),
		answerEvent("answer [chunk:c1]"),
		doneEvent(),
	}}
	opts := &AskOptions{AgentID: "ag_x", Query: "hi", Verbose: true, Reference: true}
	if err := runAsk(context.Background(), opts, &cmdutil.FormatOptions{Mode: cmdutil.FormatJSON}, svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}
	var env struct {
		Data struct {
			Events []sse.ProjectedEvent `json:"events"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	want := []string{"thinking", "tool_call", "references", "answer", "complete"}
	if len(env.Data.Events) != len(want) {
		t.Fatalf("events=%+v", env.Data.Events)
	}
	for i, responseType := range want {
		if env.Data.Events[i].ResponseType != responseType {
			t.Errorf("events[%d]=%q, want %q", i, env.Data.Events[i].ResponseType, responseType)
		}
	}
	refs := env.Data.Events[2].KnowledgeReferences
	if len(refs) != 1 || refs[0].KBID != "kb1" || refs[0].ChunkID != "c1" || refs[0].ParentChunkID != "p1" {
		t.Errorf("reference indexes=%+v", refs)
	}
}

// TestSessionAsk_Text_VerboseIncludesThinking verifies the --format text path
// honors --verbose: the agent's thinking streams inline with the answer.
// (Regresses the original bug: runAskText ignored opts.Verbose entirely, so
// thinking never appeared in text mode under any flag.)
func TestSessionAsk_Text_VerboseIncludesThinking(t *testing.T) {
	out, _ := iostreams.SetForTestWithTTY(t)
	svc := &scriptedAskSvc{events: []*sdk.AgentStreamResponse{
		{ResponseType: sdk.AgentResponseTypeThinking, Content: "REASONING"},
		answerEvent("answer"),
		doneEvent(),
	}}
	opts := &AskOptions{AgentID: "ag_x", Query: "hi", Verbose: true}
	if err := runAsk(context.Background(), opts, textOpts(), svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}
	if !strings.Contains(out.String(), "REASONING") {
		t.Errorf("verbose text output missing thinking: %q", out.String())
	}
	if !strings.Contains(out.String(), "answer") {
		t.Errorf("answer body missing: %q", out.String())
	}
}

func TestSessionAsk_Text_NonTTYVerboseIncludesThinking(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	svc := &scriptedAskSvc{events: []*sdk.AgentStreamResponse{
		{ResponseType: sdk.AgentResponseTypeThinking, Content: "REASONING", Done: true},
		answerEvent("answer"),
		doneEvent(),
	}}
	opts := &AskOptions{AgentID: "ag_x", Query: "hi", Verbose: true}
	if err := runAsk(context.Background(), opts, textOpts(), svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}
	if got := out.String(); !strings.Contains(got, "REASONING") || !strings.Contains(got, "answer") {
		t.Errorf("non-TTY verbose output missing thinking or answer: %q", got)
	}
}

// TestSessionAsk_Text_HidesThinkingByDefault: without --verbose the text path
// must NOT stream the reasoning pass, only the answer.
func TestSessionAsk_Text_HidesThinkingByDefault(t *testing.T) {
	out, _ := iostreams.SetForTestWithTTY(t)
	svc := &scriptedAskSvc{events: []*sdk.AgentStreamResponse{
		{ResponseType: sdk.AgentResponseTypeThinking, Content: "REASONING"},
		answerEvent("answer"),
		doneEvent(),
	}}
	opts := &AskOptions{AgentID: "ag_x", Query: "hi"}
	if err := runAsk(context.Background(), opts, textOpts(), svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}
	if strings.Contains(out.String(), "REASONING") {
		t.Errorf("non-verbose text output leaked thinking: %q", out.String())
	}
	if !strings.Contains(out.String(), "answer") {
		t.Errorf("answer body missing: %q", out.String())
	}
}

// TestSessionAsk_AutoCreatedSessionID_PassedAsAgentRequest checks the session id
// flows from auto-create through to the SDK stream call.
func TestSessionAsk_AutoCreatedSessionID_PassedAsAgentRequest(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	svc := &scriptedAskSvc{events: []*sdk.AgentStreamResponse{doneEvent()}}
	opts := &AskOptions{AgentID: "ag_42", Query: "x"}
	if err := runAsk(context.Background(), opts, ndjsonOpts(), svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}
	if svc.got.sessionID != "sess_auto" {
		t.Errorf("agent-chat got sessionID=%q, want sess_auto", svc.got.sessionID)
	}
	if svc.got.req == nil || svc.got.req.AgentID != "ag_42" {
		t.Errorf("AgentID not forwarded: %+v", svc.got.req)
	}
	if !svc.got.req.AgentEnabled {
		t.Error("AgentEnabled must be true for session ask")
	}
}

func TestSessionAsk_ExistingSessionID_SkipsCreate(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	created := false
	svc := &scriptedAskSvc{events: []*sdk.AgentStreamResponse{doneEvent()}}
	// Wrap CreateSession to detect call.
	svc.createResp = &sdk.Session{ID: "should_not_be_used"}
	wrapped := &createSessionTracker{AskService: svc, called: &created}
	opts := &AskOptions{AgentID: "ag", Query: "x", SessionID: "sess_existing"}
	if err := runAsk(context.Background(), opts, ndjsonOpts(), wrapped); err != nil {
		t.Fatalf("runAsk: %v", err)
	}
	if created {
		t.Error("CreateSession should not be called when --session is set")
	}
	if svc.got.sessionID != "sess_existing" {
		t.Errorf("agent-chat got sessionID=%q, want sess_existing", svc.got.sessionID)
	}
}

type createSessionTracker struct {
	AskService
	called *bool
}

func (c *createSessionTracker) CreateSession(ctx context.Context, req *sdk.CreateSessionRequest) (*sdk.Session, error) {
	*c.called = true
	return c.AskService.CreateSession(ctx, req)
}

// TestSessionAsk_EmptyQuery_Rejected checks validation fires before any SDK call.
func TestSessionAsk_EmptyQuery_Rejected(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	svc := &scriptedAskSvc{}
	opts := &AskOptions{AgentID: "ag", Query: ""}
	err := runAsk(context.Background(), opts, textOpts(), svc)
	if err == nil {
		t.Fatal("expected input.invalid_argument, got nil")
	}
	var typed *cmdutil.Error
	if !errors.As(err, &typed) || typed.Code != cmdutil.CodeInputInvalidArgument {
		t.Errorf("expected input.invalid_argument, got %v", err)
	}
}

func TestSessionAsk_StreamAbortBeforeDone_MapsToSSEStreamAborted(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	svc := &scriptedAskSvc{
		events: []*sdk.AgentStreamResponse{
			answerEvent("partial"),
		},
		streamErr: errors.New("connection reset"),
	}
	opts := &AskOptions{AgentID: "ag", Query: "x"}
	err := runAsk(context.Background(), opts, textOpts(), svc)
	if err == nil {
		t.Fatal("expected stream-aborted error")
	}
	var typed *cmdutil.Error
	if !errors.As(err, &typed) || typed.Code != cmdutil.CodeSSEStreamAborted {
		t.Errorf("expected local.sse_stream_aborted, got %v", err)
	}
}

func TestSessionAsk_NoDoneEvent_MapsToSSEStreamAborted(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	svc := &scriptedAskSvc{events: []*sdk.AgentStreamResponse{answerEvent("incomplete")}}
	opts := &AskOptions{AgentID: "ag", Query: "x"}
	err := runAsk(context.Background(), opts, textOpts(), svc)
	if err == nil {
		t.Fatal("expected stream-aborted error")
	}
	var typed *cmdutil.Error
	if !errors.As(err, &typed) || typed.Code != cmdutil.CodeSSEStreamAborted {
		t.Errorf("expected local.sse_stream_aborted, got %v", err)
	}
}

func TestSessionAsk_NDJSON_EOFWithoutComplete(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	partial := answerEvent("partial answer")
	partial.Done = true // This finishes an answer event, not the overall run.
	svc := &scriptedAskSvc{events: []*sdk.AgentStreamResponse{partial}}
	opts := &AskOptions{AgentID: "ag", Query: "x"}

	err := runAsk(context.Background(), opts, ndjsonOpts(), svc)
	var typed *cmdutil.Error
	if !errors.As(err, &typed) || typed.Code != cmdutil.CodeSSEStreamAborted {
		t.Errorf("expected local.sse_stream_aborted, got %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d NDJSON lines, want init and the partial answer: %s", len(lines), out.String())
	}
	var got sdk.AgentStreamResponse
	if err := json.Unmarshal([]byte(lines[1]), &got); err != nil {
		t.Fatalf("decode partial answer: %v", err)
	}
	if got.ResponseType != partial.ResponseType || got.Content != partial.Content || !got.Done {
		t.Errorf("partial answer was not passed through: %+v", got)
	}
}

func TestSessionAsk_FormatJSON_StreamErrorIncludesSessionDetail(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	svc := &scriptedAskSvc{streamErr: errors.New("connection reset")}
	err := runAsk(
		context.Background(),
		&AskOptions{AgentID: "ag", Query: "x"},
		jsonOpts(),
		svc,
	)
	var typed *cmdutil.Error
	if !errors.As(err, &typed) {
		t.Fatalf("expected *cmdutil.Error, got %v", err)
	}
	detail, ok := typed.Detail.(map[string]any)
	if !ok || detail["session_id"] != "sess_auto" {
		t.Errorf("error detail=%v, want auto-created session_id", typed.Detail)
	}
}

func TestSessionAsk_CreateSessionFails_MapsToSessionCreateFailed(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	svc := &scriptedAskSvc{createErr: errors.New("connection refused")}
	opts := &AskOptions{AgentID: "ag", Query: "x"}
	err := runAsk(context.Background(), opts, textOpts(), svc)
	if err == nil {
		t.Fatal("expected session_create_failed")
	}
	var typed *cmdutil.Error
	if !errors.As(err, &typed) || typed.Code != cmdutil.CodeSessionCreateFailed {
		t.Errorf("expected server.session_create_failed, got %v", err)
	}
}

func TestSessionAsk_Cancellation_MapsToOperationCancelled(t *testing.T) {
	_, _ = iostreams.SetForTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // pre-cancel
	svc := &scriptedAskSvc{streamErr: context.Canceled}
	opts := &AskOptions{AgentID: "ag", Query: "x"}
	// NDJSON path also handles cancellation correctly.
	err := runAsk(ctx, opts, ndjsonOpts(), svc)
	if err == nil {
		t.Fatal("expected operation.cancelled")
	}
	var typed *cmdutil.Error
	if !errors.As(err, &typed) || typed.Code != cmdutil.CodeOperationCancelled {
		t.Errorf("expected operation.cancelled, got %v", err)
	}
}

// Default text writes answer events but filters tool events.
func TestSessionAsk_Text_DefaultHidesTools(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	svc := &scriptedAskSvc{events: []*sdk.AgentStreamResponse{
		answerEvent("hello"),
		toolCallEvent("c1", "knowledge_search"),
		doneEvent(),
	}}
	opts := &AskOptions{AgentID: "ag", Query: "x"}
	if err := runAsk(context.Background(), opts, textOpts(), svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "hello") {
		t.Errorf("answer body missing: %q", got)
	}
	if strings.Contains(got, "tool_call") || strings.Contains(got, "knowledge_search") {
		t.Errorf("default text output leaked tool event: %q", got)
	}
}

// TestSessionAsk_FormatNDJSON_PassthroughsSDKEvents verifies:
// 1 init line + N SDK events = N+1 total lines; first is init, rest are SDK events.
func TestSessionAsk_FormatNDJSON_PassthroughsSDKEvents(t *testing.T) {
	// Fake stream emits 3 events: tool_call, answer, done.
	// With the init injection, total output is 4 lines (1 init + 3 SDK events).
	svc := &scriptedAskSvc{
		events: []*sdk.AgentStreamResponse{
			toolCallEvent("call_1", "knowledge_search"),
			answerEvent("hello"),
			doneEvent(),
		},
	}

	out, _ := iostreams.SetForTest(t)

	opts := &AskOptions{AgentID: "ag_x", Query: "hi"}
	fopts := &cmdutil.FormatOptions{Mode: cmdutil.FormatNDJSON}
	if err := runAsk(context.Background(), opts, fopts, svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}

	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	// 1 init + 3 SDK events = 4 lines.
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want 4:\n%s", len(lines), out.String())
	}
	// Each line must be valid JSON.
	for i, line := range lines {
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Fatalf("line %d not valid JSON: %v\n  %s", i+1, err, line)
		}
	}

	// First line: CLI-injected init event.
	var initLine map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &initLine); err != nil {
		t.Fatalf("line 1 (init) not JSON: %v", err)
	}
	if initLine["type"] != "init" {
		t.Errorf("first line type=%v, want init", initLine["type"])
	}
	if initLine["agent_id"] != "ag_x" {
		t.Errorf("first line agent_id=%v, want ag_x", initLine["agent_id"])
	}

	// Second line: tool_call event (SDK passthrough).
	var second map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil {
		t.Fatalf("line 2 not JSON: %v", err)
	}
	if second["response_type"] != string(sdk.AgentResponseTypeToolCall) {
		t.Errorf("second event response_type=%v, want %s", second["response_type"], sdk.AgentResponseTypeToolCall)
	}
	// Third line: answer event.
	var third map[string]any
	if err := json.Unmarshal([]byte(lines[2]), &third); err != nil {
		t.Fatalf("line 3 not JSON: %v", err)
	}
	if third["response_type"] != string(sdk.AgentResponseTypeAnswer) {
		t.Errorf("third event response_type=%v, want %s", third["response_type"], sdk.AgentResponseTypeAnswer)
	}
	// Fourth line: done event.
	var fourth map[string]any
	if err := json.Unmarshal([]byte(lines[3]), &fourth); err != nil {
		t.Fatalf("line 4 not JSON: %v", err)
	}
	if fourth["done"] != true {
		t.Errorf("fourth event done=%v, want true", fourth["done"])
	}
}

func TestSessionAsk_RequiresAgentFlag(t *testing.T) {
	// Build the real cobra command with a nil factory — flag parsing happens
	// before RunE so the factory is never dereferenced for this test.
	f := &cmdutil.Factory{}
	cmd := NewCmdAsk(f)
	// Redirect output to discard cobra error messages.
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	// Execute without --agent: cobra should refuse with exit-code 2.
	cmd.SetArgs([]string{"some question"})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error when --agent is missing, got nil")
	}
	// Cobra wraps required-flag errors; the message should mention the flag.
	if !strings.Contains(err.Error(), "agent") {
		t.Errorf("error should mention 'agent' flag, got: %v", err)
	}
}

// TestSessionAsk_NDJSON_IncludesReferencesViaSDKEvent verifies that references
// emitted by the SDK appear as passthrough NDJSON lines (not lost).
func TestSessionAsk_NDJSON_IncludesReferencesViaSDKEvent(t *testing.T) {
	out, _ := iostreams.SetForTest(t)
	svc := &scriptedAskSvc{
		events: []*sdk.AgentStreamResponse{
			answerEvent("Hello world."),
			referencesEvent([]*sdk.SearchResult{{KnowledgeID: "k1", KnowledgeTitle: "Doc 1"}}),
			doneEvent(),
		},
	}
	opts := &AskOptions{AgentID: "ag_x", Query: "ping"}
	if err := runAsk(context.Background(), opts, ndjsonOpts(), svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}

	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	// 1 init + 3 SDK events = 4 lines.
	if len(lines) != 4 {
		t.Fatalf("got %d NDJSON lines, want 4:\n%s", len(lines), out.String())
	}
	// init line.
	var init map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &init); err != nil {
		t.Fatalf("line 0 not JSON: %v", err)
	}
	if init["type"] != "init" {
		t.Errorf("line 0 type: got %v, want init", init["type"])
	}
	// references line is the third SDK event (lines[3] = index 3).
	var refsLine map[string]any
	if err := json.Unmarshal([]byte(lines[2]), &refsLine); err != nil {
		t.Fatalf("references line not JSON: %v", err)
	}
	if refsLine["response_type"] != string(sdk.AgentResponseTypeReferences) {
		t.Errorf("expected references event at line 3, got response_type=%v", refsLine["response_type"])
	}
}

func TestSessionAsk_NDJSON_PreservesReferencesAndThinking(t *testing.T) {
	// NDJSON is the raw protocol surface: reasoning and full reference payloads
	// pass through unchanged. Index projection is limited to JSON/text/MCP.
	svc := &scriptedAskSvc{
		events: []*sdk.AgentStreamResponse{
			{ResponseType: sdk.AgentResponseTypeThinking, Content: "reasoning"},
			referencesEvent([]*sdk.SearchResult{{ID: "c1", Content: "BULKY PASSAGE", KnowledgeTitle: "Doc"}}),
			answerEvent("hello"),
			doneEvent(),
		},
	}
	out, _ := iostreams.SetForTest(t)

	opts := &AskOptions{AgentID: "ag_x", Query: "hi"}
	if err := runAsk(context.Background(), opts, ndjsonOpts(), svc); err != nil {
		t.Fatalf("runAsk: %v", err)
	}

	var refsLine map[string]any
	sawThinking := false
	for _, line := range strings.Split(strings.TrimRight(out.String(), "\n"), "\n") {
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev["response_type"] == "thinking" {
			sawThinking = true
		}
		if ev["response_type"] == "references" {
			refsLine = ev
		}
	}
	if !sawThinking {
		t.Error("thinking event was filtered from raw NDJSON output")
	}
	if refsLine == nil {
		t.Fatal("references event not emitted")
	}
	refs, _ := refsLine["knowledge_references"].([]any)
	if len(refs) != 1 {
		t.Fatalf("knowledge_references=%d, want 1", len(refs))
	}
	first, _ := refs[0].(map[string]any)
	if first["content"] != "BULKY PASSAGE" {
		t.Errorf("references[0].content=%v, want original content", first["content"])
	}
	if first["id"] != "c1" {
		t.Errorf("references[0].id=%v, want c1", first["id"])
	}
}
