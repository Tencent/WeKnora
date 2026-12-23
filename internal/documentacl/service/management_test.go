package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"gorm.io/gorm"
)

type fakeManagerStore struct {
	writes    int
	actor, kb string
}

func (s *fakeManagerStore) LookupInKnowledgeBase(context.Context, int64, string, string) (store.State, error) {
	return store.State{Version: 4}, nil
}

func (s *fakeManagerStore) ReplaceLocalForKnowledgeBaseAudited(
	_ context.Context,
	_ int64,
	_ string,
	kb string,
	_ int64,
	_ policy.Mode,
	_ []policy.Subject,
	actor string,
	audit store.AuditWriter,
) (int64, error) {
	if audit == nil {
		return 0, errors.New("missing audit")
	}
	s.writes++
	s.actor = actor
	s.kb = kb
	return 5, nil
}

type fakeGate struct {
	actor string
	err   error
}

func (g fakeGate) Authorize(context.Context, int64, string, string) (string, error) {
	return g.actor, g.err
}

func TestManagementRequiresAuthorizationAndAudit(t *testing.T) {
	s := &fakeManagerStore{}
	audit := func(context.Context, string) (store.AuditWriter, error) {
		return func(*gorm.DB, store.Change) error { return nil }, nil
	}
	request := ManageUpdate{
		TenantID:        1,
		KnowledgeBaseID: "kb",
		KnowledgeID:     "doc",
		ExpectedVersion: 4,
		Mode:            policy.Restricted,
		Grants:          []policy.Subject{{Type: policy.User, ID: "alice"}},
	}
	manager := NewManager(s, fakeGate{actor: "trusted-user"}, audit)
	version, err := manager.Update(context.Background(), request)
	if err != nil || version != 5 || s.writes != 1 || s.actor != "trusted-user" || s.kb != "kb" {
		t.Fatalf("update: version=%d store=%#v err=%v", version, s, err)
	}
	denied := NewManager(s, fakeGate{err: ErrManagementDenied}, audit)
	if _, err := denied.Update(context.Background(), request); !errors.Is(err, ErrManagementDenied) || s.writes != 1 {
		t.Fatalf("denied update: %v %#v", err, s)
	}
	noAudit := NewManager(s, fakeGate{actor: "trusted-user"}, nil)
	if _, err := noAudit.Update(context.Background(), request); err == nil || s.writes != 1 {
		t.Fatalf("unaudited update: %v %#v", err, s)
	}
	state, err := manager.Read(context.Background(), 1, "kb", "doc")
	if err != nil || state.Version != 4 {
		t.Fatalf("authorized read: %#v %v", state, err)
	}
	if _, err := denied.Read(context.Background(), 1, "kb", "doc"); !errors.Is(err, ErrManagementDenied) {
		t.Fatalf("denied read: %v", err)
	}
}
