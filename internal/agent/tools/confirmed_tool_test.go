package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/approval"
	"github.com/Tencent/WeKnora/internal/agent/operations"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingTool struct {
	BaseTool
	calls []json.RawMessage
}

func (t *countingTool) Execute(_ context.Context, args json.RawMessage) (*types.ToolResult, error) {
	t.calls = append(t.calls, args)
	return &types.ToolResult{Success: true, Output: "done"}, nil
}

func TestConfirmedToolForwardsBackgroundRun(t *testing.T) {
	marks := &recordingMarks{}
	submitter := &fakeSubmitter{response: ShellJobSubmission{
		Result:     interfaces.WorkResult{ID: "sj_0123", State: interfaces.WorkStateRunning},
		Background: true,
	}}
	inner := NewShellExecAsyncTool(submitter, &fakeShellExecutor{}, nil)
	access := operations.Access{Level: types.AssistantAccessAutoWrite}
	wrapped := NewConfirmedTool(inner, operations.RiskWrite, access, nil)

	// The service finds the binder through this optional interface.
	binder, ok := any(wrapped).(interface {
		BindBackgroundRun(interfaces.SessionRef, string, interface{ MarkStarted(string) })
	})
	require.True(t, ok, "wrapped async tool must expose the background run binder")
	ref := interfaces.SessionRef{TenantID: 7, SessionID: "session-1"}
	binder.BindBackgroundRun(ref, "m1", marks)
	require.Equal(t, ref, inner.backgroundRef)
	require.Equal(t, "m1", inner.backgroundRun)

	result, err := wrapped.Execute(asyncTestCtx(), json.RawMessage(`{"command":"make build"}`))
	require.NoError(t, err)
	require.True(t, result.Success)
	require.Equal(t, []string{"sj_0123"}, marks.started)
	require.NoError(t, wrapped.Cleanup(context.Background()))
	require.Equal(t, 1, submitter.ended)
}

func TestConfirmedToolFollowsAccessLevel(t *testing.T) {
	args := json.RawMessage(`{"slug":"guides/setup"}`)
	run := func(
		level types.AssistantAccessLevel, risk operations.Risk, ctx context.Context,
	) (*countingTool, *fakeApprover, *types.ToolResult) {
		inner := &countingTool{BaseTool: NewBaseTool(ToolWikiDeletePage, "d", json.RawMessage(`{}`))}
		gate := &fakeApprover{decision: approval.Decision{Approved: true, PendingID: "p1"}}
		res, err := NewConfirmedTool(inner, risk, operations.Access{Level: level}, gate).Execute(ctx, args)
		require.NoError(t, err)
		return inner, gate, res
	}

	inner, gate, res := run(types.AssistantAccessAutoWrite, operations.RiskWrite, interactiveCtx())
	assert.True(t, res.Success)
	assert.Len(t, inner.calls, 1)
	assert.Empty(t, gate.requests, "auto_write runs a recoverable change directly")

	inner, gate, res = run(types.AssistantAccessAutoWrite, operations.RiskDestructive, interactiveCtx())
	assert.True(t, res.Success)
	assert.Len(t, inner.calls, 1)
	require.Len(t, gate.requests, 1, "deleting always asks")
	assert.Contains(t, gate.requests[0].Description, "guides/setup")
	assert.Equal(t, []string{"p1"}, gate.executed)

	inner, gate, _ = run(types.AssistantAccessConfirm, operations.RiskWrite, interactiveCtx())
	assert.Len(t, gate.requests, 1, "confirm asks before every change")
	assert.Len(t, inner.calls, 1)

	nonInteractive := WithToolExecContext(context.Background(), &ToolExecContext{EventBus: event.NewEventBus()})
	inner, gate, res = run(types.AssistantAccessConfirm, operations.RiskWrite, nonInteractive)
	assert.False(t, res.Success)
	assert.Empty(t, inner.calls, "no way to ask means no change")
	assert.Empty(t, gate.requests)
}

func TestConfirmedToolDeclinedChangeDoesNotRun(t *testing.T) {
	inner := &countingTool{BaseTool: NewBaseTool(ToolWikiWritePage, "d", json.RawMessage(`{}`))}
	gate := &fakeApprover{decision: approval.Decision{Approved: false, Reason: "not now"}}
	tool := NewConfirmedTool(inner, operations.RiskWrite, operations.Access{Level: types.AssistantAccessConfirm}, gate)

	res, err := tool.Execute(interactiveCtx(), json.RawMessage(`{"slug":"a"}`))
	require.NoError(t, err)
	assert.False(t, res.Success)
	assert.Contains(t, res.Error, "not now")
	assert.Empty(t, inner.calls)
}

func TestConfirmedToolHonorsResumedAnswerAtAnyLevel(t *testing.T) {
	inner := &countingTool{BaseTool: NewBaseTool(ToolWikiWritePage, "d", json.RawMessage(`{}`))}
	gate := &fakeApprover{decision: approval.Decision{Approved: false, Reason: "declined earlier"}}
	tool := NewConfirmedTool(inner, operations.RiskWrite,
		operations.Access{Level: types.AssistantAccessAutoWrite}, gate)
	ctx := WithToolExecContext(context.Background(), &ToolExecContext{
		EventBus: event.NewEventBus(),
		Answered: &types.AgentPrompt{Kind: types.AgentPromptKindToolApproval},
	})

	res, err := tool.Execute(ctx, json.RawMessage(`{"slug":"a"}`))
	require.NoError(t, err)
	assert.False(t, res.Success, "a decline given before the level changed still stands")
	assert.Empty(t, inner.calls)
}

type optionalContractTool struct {
	countingTool
	cleaned     int
	seenBudget  int
	outputLimit int
	timeout     time.Duration
	validateErr error
	output      string
}

func (t *optionalContractTool) Cleanup(context.Context) { t.cleaned++ }

func (t *optionalContractTool) OutputLimitChars(json.RawMessage) int { return t.outputLimit }

func (t *optionalContractTool) ExecutionTimeout() time.Duration { return t.timeout }

func (t *optionalContractTool) ValidateArguments(json.RawMessage) error { return t.validateErr }

func (t *optionalContractTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	t.seenBudget = OutputBudget(ctx)
	t.calls = append(t.calls, args)
	return &types.ToolResult{Success: true, Output: t.output}, nil
}

type errorCleanableCountingTool struct {
	countingTool
	cleaned    int
	cleanupErr error
}

func (t *errorCleanableCountingTool) Cleanup(context.Context) error {
	t.cleaned++
	return t.cleanupErr
}

func TestConfirmedToolForwardsOptionalInterfacesAndBudget(t *testing.T) {
	const customBudget = 32000
	longOutput := strings.Repeat("x", 30000)

	inner := &optionalContractTool{
		countingTool: countingTool{BaseTool: NewBaseTool("custom_tool", "d", json.RawMessage(`{"type":"object"}`))},
		outputLimit:  customBudget,
		timeout:      5 * time.Minute,
		validateErr:  errors.New("bad input"),
		output:       longOutput,
	}
	errClean := &errorCleanableCountingTool{
		countingTool: countingTool{BaseTool: NewBaseTool("async_tool", "d", json.RawMessage(`{"type":"object"}`))},
		cleanupErr:   errors.New("cursor flush failed"),
	}
	plain := &countingTool{BaseTool: NewBaseTool("plain_tool", "d", json.RawMessage(`{"type":"object"}`))}

	gate := &fakeApprover{decision: approval.Decision{Approved: true, PendingID: "p1"}}
	reg := NewToolRegistry()
	reg.RegisterTool(inner)
	reg.RegisterTool(errClean)
	reg.RegisterTool(plain)

	access := operations.Access{Level: types.AssistantAccessConfirm}
	require.NoError(t, reg.RequireConfirmation("custom_tool", operations.RiskWrite, access, gate))
	require.NoError(t, reg.RequireConfirmation("async_tool", operations.RiskWrite, access, gate))
	require.NoError(t, reg.RequireConfirmation("plain_tool", operations.RiskWrite, access, gate))

	wrappedCustom, err := reg.GetTool("custom_tool")
	require.NoError(t, err)
	timed, ok := wrappedCustom.(interface{ ExecutionTimeout() time.Duration })
	require.True(t, ok)
	assert.Equal(t, 5*time.Minute, timed.ExecutionTimeout())

	wrappedPlain, err := reg.GetTool("plain_tool")
	require.NoError(t, err)
	plainTimed, ok := wrappedPlain.(interface{ ExecutionTimeout() time.Duration })
	require.True(t, ok)
	assert.Zero(t, plainTimed.ExecutionTimeout())

	execCtx := WithToolExecContext(context.Background(), &ToolExecContext{
		SessionID:   "s1",
		UserID:      "web_user:u1",
		ToolCallID:  "call-1",
		EventBus:    event.NewEventBus(),
		ApprovalCtx: context.Background(),
		ExecTimeout: 30 * time.Second,
		Mode:        types.RunModeAttended,
	})

	// Custom validation must run before asking the user for approval.
	res, err := reg.ExecuteTool(execCtx, "custom_tool", json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.False(t, res.Success)
	assert.Contains(t, res.Error, "bad input")
	assert.Empty(t, gate.requests)
	assert.Empty(t, inner.calls)

	// Once valid and approved, OutputLimitChars and OutputBudget(ctx) must survive
	// approval re-derivation from meta.ApprovalCtx.
	inner.validateErr = nil
	res, err = reg.ExecuteTool(execCtx, "custom_tool", json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.True(t, res.Success)
	assert.Len(t, gate.requests, 1)
	assert.Equal(t, customBudget, inner.seenBudget)
	assert.Len(t, res.Output, len(longOutput))

	// ToolRegistry.Cleanup must reach both types.Cleanable and errorCleanable tools.
	reg.Cleanup(context.Background())
	assert.Equal(t, 1, inner.cleaned)
	assert.Equal(t, 1, errClean.cleaned)

	// Direct Cleanup on ConfirmedTool also propagates errors from errorCleanable.
	wrappedAsync, err := reg.GetTool("async_tool")
	require.NoError(t, err)
	assert.ErrorIs(t, wrappedAsync.(*ConfirmedTool).Cleanup(context.Background()), errClean.cleanupErr)
	assert.Equal(t, 2, errClean.cleaned)
}

func TestConfirmedToolKeepsSchemaValidationWithoutCustomValidator(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"slug":{"type":"string"}},"required":["slug"]}`)
	inner := &countingTool{BaseTool: NewBaseTool(ToolWikiWritePage, "d", schema)}
	gate := &fakeApprover{decision: approval.Decision{Approved: true, PendingID: "p1"}}

	reg := NewToolRegistry()
	reg.RegisterTool(inner)
	require.NoError(t, reg.RequireConfirmation(
		ToolWikiWritePage, operations.RiskWrite, operations.Access{Level: types.AssistantAccessConfirm}, gate,
	))

	res, err := reg.ExecuteTool(interactiveCtx(), ToolWikiWritePage, json.RawMessage(`{}`))
	require.NoError(t, err)
	assert.False(t, res.Success)
	assert.Empty(t, gate.requests, "schema validation should fail before prompting for approval")
	assert.Empty(t, inner.calls)
}
