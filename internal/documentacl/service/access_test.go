package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
)

type fakeRepository struct {
	state          store.State
	lookupErr      error
	identities     []policy.Identity
	identityErr    error
	calls          int
	documents      []store.DocumentState
	identityTenant int64
}

func (r *fakeRepository) Lookup(_ context.Context, _ int64, _ string) (store.State, error) {
	r.calls++
	return r.state, r.lookupErr
}

func (r *fakeRepository) LookupInKnowledgeBase(ctx context.Context, tenant int64, id, _ string) (store.State, error) {
	return r.Lookup(ctx, tenant, id)
}

func (r *fakeRepository) Identities(_ context.Context, tenant int64, _ string, _ time.Time) ([]policy.Identity, error) {
	r.identityTenant = tenant
	return r.identities, r.identityErr
}

func (r *fakeRepository) ListForKnowledgeBase(_ context.Context, _ int64, _ string) ([]store.DocumentState, error) {
	return r.documents, r.lookupErr
}

func (r *fakeRepository) ListForReadScope(ctx context.Context, tenant int64, kb string) ([]store.DocumentState, error) {
	return r.ListForKnowledgeBase(ctx, tenant, kb)
}

func TestCheckAccess(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	principal := policy.Principal{TenantID: 1, Kind: policy.User, ID: "alice"}
	request := Request{TenantID: 1, KnowledgeID: "doc-a", NativeAllowed: true, Principal: principal}
	r := &fakeRepository{identityErr: errors.New("identity store unavailable")}
	a := New(r, func() time.Time { return now })
	allowed, err := a.CheckAccess(ctx, request)
	if err != nil || !allowed {
		t.Fatalf("inherit: %v, %v", allowed, err)
	}
	r.state = store.State{
		Protected: true,
		Policy: &policy.Policy{
			Mode:   policy.Restricted,
			Status: policy.Active,
			Grants: []policy.Subject{{Type: policy.ExternalGroup, ID: "team", Namespace: "corp"}},
		},
	}
	r.state.Policy.Grants = append(r.state.Policy.Grants, policy.Subject{Type: policy.User, ID: "alice"})
	allowed, err = a.CheckAccess(ctx, request)
	if err != nil || !allowed {
		t.Fatalf("direct grant with unavailable identity store: %v, %v", allowed, err)
	}
	r.state.Policy.Grants = r.state.Policy.Grants[:1]
	r.identityErr = nil
	r.identities = []policy.Identity{{Type: policy.ExternalGroup, ID: "team", Namespace: "corp", Verified: true}}
	allowed, err = a.CheckAccess(ctx, request)
	if err != nil || !allowed {
		t.Fatalf("mapped group: %v, %v", allowed, err)
	}
	r.identities = nil
	allowed, err = a.CheckAccess(ctx, request)
	if err != nil || allowed {
		t.Fatalf("revoked group: %v, %v", allowed, err)
	}
	r.identityErr = errors.New("identity store unavailable")
	allowed, err = a.CheckAccess(ctx, request)
	if err == nil || allowed {
		t.Fatalf("identity error: %v, %v", allowed, err)
	}
	r.identityErr = nil
	r.lookupErr = errors.New("policy store unavailable")
	allowed, err = a.CheckAccess(ctx, request)
	if err == nil || allowed {
		t.Fatalf("policy error: %v, %v", allowed, err)
	}
	before := r.calls
	request.NativeAllowed = false
	allowed, err = a.CheckAccess(ctx, request)
	if err != nil || allowed || r.calls != before {
		t.Fatalf("native denied: %v, %v, calls=%d", allowed, err, r.calls)
	}
	request.NativeAllowed = true
	request.Principal.TenantID = 0
	allowed, err = a.CheckAccess(ctx, request)
	if err == nil || allowed || r.calls != before {
		t.Fatalf("missing identity tenant: %v, %v, calls=%d", allowed, err, r.calls)
	}
}

func TestBuildScope(t *testing.T) {
	r := &fakeRepository{identityErr: errors.New("identity store unavailable"), documents: []store.DocumentState{
		{KnowledgeID: "ordinary"},
		{KnowledgeID: "missing", State: store.State{Protected: true}},
		{
			KnowledgeID: "allowed",
			State: store.State{
				Protected: true,
				Policy: &policy.Policy{
					Mode:   policy.Restricted,
					Status: policy.Active,
					Grants: []policy.Subject{
						{Type: policy.User, ID: "alice"},
						{Type: policy.ExternalGroup, ID: "team", Namespace: "corp"},
					},
				},
			},
		},
		{
			KnowledgeID: "denied",
			State: store.State{
				Protected: true,
				Policy:    &policy.Policy{Mode: policy.Restricted, Status: policy.Active},
			},
		},
	}}
	a := New(r, time.Now)
	req := ScopeRequest{
		TenantID:        1,
		KnowledgeBaseID: "kb",
		NativeAllowed:   true,
		Principal:       policy.Principal{TenantID: 1, Kind: policy.User, ID: "alice"},
	}
	scope, err := a.BuildScope(context.Background(), req)
	if err != nil || len(scope.KnowledgeIDs) != 2 || scope.KnowledgeIDs[0] != "ordinary" ||
		scope.KnowledgeIDs[1] != "allowed" {
		t.Fatalf("scope: %#v, %v", scope, err)
	}
	r.documents[3].Policy.Grants = []policy.Subject{{Type: policy.ExternalGroup, ID: "team", Namespace: "corp"}}
	scope, err = a.BuildScope(context.Background(), req)
	if err == nil || len(scope.KnowledgeIDs) != 0 {
		t.Fatalf("external identity failure opened scope: %#v, %v", scope, err)
	}
	r.lookupErr = errors.New("store failure")
	scope, err = a.BuildScope(context.Background(), req)
	if err == nil || len(scope.KnowledgeIDs) != 0 {
		t.Fatalf("failure opened scope: %#v, %v", scope, err)
	}
	req.NativeAllowed = false
	scope, err = a.BuildScope(context.Background(), req)
	if err != nil || len(scope.KnowledgeIDs) != 0 {
		t.Fatalf("native denied scope: %#v, %v", scope, err)
	}
}

func TestUserCannotInjectMappedIdentities(t *testing.T) {
	r := &fakeRepository{
		state: store.State{
			Protected: true,
			Policy: &policy.Policy{
				Mode:   policy.Restricted,
				Status: policy.Active,
				Grants: []policy.Subject{{Type: policy.ExternalGroup, ID: "team", Namespace: "corp"}},
			},
		},
	}
	p := policy.Principal{
		TenantID:   1,
		Kind:       policy.User,
		ID:         "alice",
		Identities: []policy.Identity{{Type: policy.ExternalGroup, ID: "team", Namespace: "corp", Verified: true}},
	}
	allowed, err := New(
		r,
		time.Now,
	).CheckAccess(context.Background(), Request{TenantID: 1, KnowledgeID: "doc-a", NativeAllowed: true, Principal: p})
	if err != nil || allowed {
		t.Fatalf("injected mapping: %v, %v", allowed, err)
	}
}

func TestSharedKnowledgeUsesResourceTenantForMappings(t *testing.T) {
	r := &fakeRepository{
		state: store.State{
			Protected: true,
			Policy: &policy.Policy{
				Mode:   policy.Restricted,
				Status: policy.Active,
				Grants: []policy.Subject{{Type: policy.ExternalGroup, ID: "team", Namespace: "corp"}},
			},
		},
		identities: []policy.Identity{{Type: policy.ExternalGroup, ID: "team", Namespace: "corp", Verified: true}},
	}
	request := Request{
		TenantID:      1,
		KnowledgeID:   "doc-a",
		NativeAllowed: true,
		Principal:     policy.Principal{TenantID: 2, Kind: policy.User, ID: "alice"},
	}
	allowed, err := New(r, time.Now).CheckAccess(context.Background(), request)
	if err != nil || !allowed || r.identityTenant != 1 {
		t.Fatalf("shared resource: allowed=%v identity tenant=%d err=%v", allowed, r.identityTenant, err)
	}
}

func TestUnrestrictedForTransfer(t *testing.T) {
	repo := &fakeRepository{}
	a := New(repo, time.Now)
	cases := []struct {
		name    string
		state   store.State
		allowed bool
	}{
		{"ordinary", store.State{}, true},
		{"inherit", store.State{Policy: &policy.Policy{Mode: policy.Inherit, Status: policy.Active}}, true},
		{
			"restricted",
			store.State{Protected: true, Policy: &policy.Policy{Mode: policy.Restricted, Status: policy.Active}},
			false,
		},
		{
			"external",
			store.State{Protected: true, Policy: &policy.Policy{Mode: policy.External, Status: policy.Active}},
			false,
		},
		{"missing protected policy", store.State{Protected: true}, false},
		{"inactive inherit", store.State{Policy: &policy.Policy{Mode: policy.Inherit, Status: policy.Pending}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo.state = tc.state
			ok, err := a.UnrestrictedForTransfer(context.Background(), 1, "kb", "doc")
			if err != nil || ok != tc.allowed {
				t.Fatalf("got %v, %v", ok, err)
			}
		})
	}
	repo.lookupErr = errors.New("offline")
	if ok, err := a.UnrestrictedForTransfer(context.Background(), 1, "kb", "doc"); err == nil || ok {
		t.Fatal("store failure accepted")
	}
}

func TestKnowledgeBaseUnrestrictedForTransfer(t *testing.T) {
	repo := &fakeRepository{
		documents: []store.DocumentState{
			{KnowledgeID: "normal"},
			{
				KnowledgeID: "secret",
				State: store.State{
					Protected: true,
					Policy:    &policy.Policy{Mode: policy.Restricted, Status: policy.Active},
				},
			},
		},
	}
	a := New(repo, time.Now)
	if ok, err := a.KnowledgeBaseUnrestrictedForTransfer(context.Background(), 1, "kb"); err != nil || ok {
		t.Fatal("protected document accepted")
	}
	repo.documents = repo.documents[:1]
	if ok, err := a.KnowledgeBaseUnrestrictedForTransfer(context.Background(), 1, "kb"); err != nil || !ok {
		t.Fatal("ordinary knowledge base rejected")
	}
	repo.lookupErr = errors.New("offline")
	if ok, err := a.KnowledgeBaseUnrestrictedForTransfer(context.Background(), 1, "kb"); err == nil || ok {
		t.Fatal("lookup failure accepted")
	}
}

func TestFolderUnrestrictedForTransfer(t *testing.T) {
	repo := &fakeRepository{documents: []store.DocumentState{
		{KnowledgeID: "open", FolderPath: "ordinary"},
		{KnowledgeID: "nested", FolderPath: "secret/child", State: store.State{Protected: true}},
		{KnowledgeID: "other", FolderPath: "secretary", State: store.State{Protected: true}},
	}}
	a := New(repo, time.Now)
	if ok, err := a.FolderUnrestrictedForTransfer(context.Background(), 1, "kb", "ordinary"); err != nil || !ok {
		t.Fatal("unrelated restricted documents blocked folder")
	}
	if ok, err := a.FolderUnrestrictedForTransfer(context.Background(), 1, "kb", "secret"); err != nil || ok {
		t.Fatal("restricted child accepted")
	}
	repo.documents = []store.DocumentState{
		{KnowledgeID: "similar", FolderPath: "secretary", State: store.State{Protected: true}},
	}
	if ok, err := a.FolderUnrestrictedForTransfer(context.Background(), 1, "kb", "secret"); err != nil || !ok {
		t.Fatal("similar sibling path was treated as a descendant")
	}
	if ok, err := a.FolderUnrestrictedForTransfer(context.Background(), 1, "kb", ""); err == nil || ok {
		t.Fatal("empty source accepted")
	}
	repo.lookupErr = errors.New("offline")
	if ok, err := a.FolderUnrestrictedForTransfer(context.Background(), 1, "kb", "ordinary"); err == nil || ok {
		t.Fatal("failed lookup accepted")
	}
}
