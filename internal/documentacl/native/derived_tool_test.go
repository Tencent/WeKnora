package native

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

type fakeDerivedTool struct{ calls int }

func (*fakeDerivedTool) Name() string                { return "derived" }
func (*fakeDerivedTool) Description() string         { return "test" }
func (*fakeDerivedTool) Parameters() json.RawMessage { return json.RawMessage(`{}`) }
func (f *fakeDerivedTool) Execute(context.Context, json.RawMessage) (*types.ToolResult, error) {
	f.calls++
	return &types.ToolResult{Success: true, Output: "result"}, nil
}

type fakeDerivedCheck struct {
	calls  int
	denyAt int
	err    error
}

func (f *fakeDerivedCheck) CheckDerived(context.Context, string) (bool, error) {
	f.calls++
	return f.denyAt == 0 || f.calls < f.denyAt, f.err
}

func TestDerivedToolRechecksAndFailsClosed(t *testing.T) {
	inner := &fakeDerivedTool{}
	check := &fakeDerivedCheck{}
	tool := NewDerivedTool(inner, []string{"kb"}, check)
	if out, err := tool.Execute(context.Background(), json.RawMessage(`{}`)); err != nil || out == nil ||
		!out.Success ||
		inner.calls != 1 {
		t.Fatalf("allowed: %#v %v", out, err)
	}
	check.calls = 0
	check.denyAt = 1
	if out, err := tool.Execute(context.Background(), nil); err == nil || out != nil || inner.calls != 1 {
		t.Fatal("restricted KB reached tool")
	}
	check.calls = 0
	check.denyAt = 2
	if out, err := tool.Execute(context.Background(), nil); err == nil || out != nil || inner.calls != 2 {
		t.Fatal("revoked result returned")
	}
	check.calls = 0
	check.denyAt = 0
	check.err = errors.New("offline")
	if out, err := tool.Execute(context.Background(), nil); err == nil || out != nil {
		t.Fatal("offline check accepted")
	}
	if out, err := NewDerivedTool(inner, nil, check).Execute(context.Background(), nil); err == nil || out != nil {
		t.Fatal("empty KB scope accepted")
	}
}

type fakeDerivedPolicy struct {
	owner int64
	allow bool
	err   error
}

func (f *fakeDerivedPolicy) KnowledgeBaseUnrestrictedForTransfer(
	_ context.Context,
	tenant int64,
	_ string,
) (bool, error) {
	f.owner = tenant
	return f.allow, f.err
}

func TestDerivedCheckUsesLiveResourceOwner(t *testing.T) {
	policy := &fakeDerivedPolicy{allow: true}
	guard := NewDerivedKnowledgeBaseCheck(fakeKBReader{kb: &types.KnowledgeBase{ID: "kb", TenantID: 9}}, policy)
	if ok, err := guard.CheckDerived(context.Background(), "kb"); err != nil || !ok || policy.owner != 9 {
		t.Fatalf("owner: %v %v %d", ok, err, policy.owner)
	}
	if ok, err := guard.CheckDerived(context.Background(), "other"); err == nil || ok {
		t.Fatal("mismatched KB accepted")
	}
	policy.err = errors.New("offline")
	if ok, err := guard.CheckDerived(context.Background(), "kb"); err == nil || ok {
		t.Fatal("policy failure accepted")
	}
}
