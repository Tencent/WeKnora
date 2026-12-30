package access

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type fileCatalog struct{ resource *types.StoredResource }

func (c fileCatalog) ResolvePath(_ context.Context, ref string) (string, *types.StoredResource, error) {
	if c.resource == nil {
		return ref, nil, nil
	}
	return c.resource.PhysicalPath, c.resource, nil
}

type fileBinding struct {
	allowed bool
	err     error
	kb      string
	tenant  uint64
}

func (b *fileBinding) IsReferencedByKnowledgeBase(_ context.Context, tenant uint64, kb, _ string) (bool, error) {
	b.kb, b.tenant = kb, tenant
	return b.allowed, b.err
}

type fileMessages struct {
	message *types.Message
	tenant  uint64
}

func (m *fileMessages) GetMessage(ctx context.Context, _, _ string) (*types.Message, error) {
	m.tenant = types.MustTenantIDFromContext(ctx)
	return m.message, nil
}

func TestKBFilesRequireExactGrantAndBinding(t *testing.T) {
	base := callerContext()
	grant := &KBAccess{
		Caller:            types.CallerFromContext(base),
		KnowledgeBase:     &types.KnowledgeBase{ID: "kb", TenantID: 2},
		EffectiveTenantID: 2,
		Permission:        types.OrgRoleViewer,
	}
	ctx := grant.Context(base)
	bindings := &fileBinding{allowed: true}
	const ref = "resource://AbCdEfGhIjKlMnOpQrStUv"
	catalog := fileCatalog{
		&types.StoredResource{TenantID: 2, PhysicalPath: "local://2/exports/a.png", OriginalName: "a.png"},
	}
	file, err := ResolveKBFile(ctx, grant, "kb", ref, catalog, bindings)
	require.NoError(t, err)
	require.Equal(t, uint64(2), file.OwnerTenantID)
	require.Equal(t, "kb", bindings.kb)
	require.Equal(t, uint64(2), bindings.tenant)
	bindings.allowed = false
	_, err = ResolveKBFile(ctx, grant, "kb", ref, catalog, bindings)
	require.ErrorIs(t, err, ErrForbidden, "a same-tenant file still needs an exact KB binding")
	bindings.allowed = true
	_, err = ResolveKBFile(ctx, grant, "another", ref, catalog, bindings)
	require.ErrorIs(t, err, ErrForbidden)
	_, err = ResolveKBFile(ctx, nil, "kb", ref, catalog, bindings)
	require.ErrorIs(t, err, ErrForbidden, "execution tenant alone is not a grant")
	bindings.err = errors.New("database unavailable")
	_, err = ResolveKBFile(ctx, grant, "kb", ref, catalog, bindings)
	require.ErrorIs(t, err, bindings.err)
}

func TestMessageFilesRequireReferenceAndRecheckRevocation(t *testing.T) {
	const ref = "resource://AbCdEfGhIjKlMnOpQrStUv"
	messages := &fileMessages{
		message: &types.Message{ID: "message", AgentID: "agent", AgentTenantID: 2, Role: "assistant"},
	}
	agents := &agentLookup{agent: &types.CustomAgent{ID: "agent", TenantID: 2}}
	catalog := artifactFileCatalog{
		fileCatalog{&types.StoredResource{TenantID: 2, PhysicalPath: "local://2/exports/a.png"}},
	}
	ctx := types.WithExecutionTenant(callerContext(), 2)
	_, err := ResolveMessageFile(ctx, "session", "message", ref, messages, agents, catalog, MessageKBShareAuthorizer{})
	require.ErrorIs(t, err, ErrForbidden)
	messages.message.Content = "![image](" + ref + "x)"
	_, err = ResolveMessageFile(ctx, "session", "message", ref, messages, agents, catalog, MessageKBShareAuthorizer{})
	require.ErrorIs(t, err, ErrForbidden, "a longer handle is not the requested handle")
	messages.message.Content = "![image](" + ref + ")"
	_, err = ResolveMessageFile(ctx, "session", "message", ref, messages, agents, catalog, MessageKBShareAuthorizer{})
	require.NoError(t, err)
	require.Equal(t, uint64(1), messages.tenant, "session lookup must use the caller")
	agents.agent = nil
	_, err = ResolveMessageFile(ctx, "session", "message", ref, messages, agents, catalog, MessageKBShareAuthorizer{})
	require.ErrorIs(t, err, ErrForbidden, "historical references cannot bypass share revocation")
}

func TestMessageArtifactsKeepSessionOwnershipSeparateFromAgentOutput(t *testing.T) {
	const ref = "resource://AbCdEfGhIjKlMnOpQrStUv"
	message := &types.Message{
		AgentID:       "agent",
		AgentTenantID: 2,
		Artifacts:     types.MessageArtifacts{{URL: ref, FileName: "report.pdf"}},
	}
	catalog := fileCatalog{&types.StoredResource{TenantID: 1, PhysicalPath: "local://1/exports/report.pdf"}}
	file, err := ResolveMessageArtifact(callerContext(), message, 0, nil, catalog, MessageKBShareAuthorizer{})
	require.NoError(t, err)
	require.Equal(t, uint64(1), file.OwnerTenantID)
	catalog.resource.TenantID = 2
	catalog.resource.PhysicalPath = "local://2/exports/report.pdf"
	_, err = ResolveMessageArtifact(callerContext(), message, 0, nil, catalog, MessageKBShareAuthorizer{})
	require.ErrorIs(t, err, ErrForbidden)
}

type messageFileKBs struct{ kb *types.KnowledgeBase }

func (k messageFileKBs) GetKnowledgeBasesByIDsOnly(context.Context, []string) ([]*types.KnowledgeBase, error) {
	return []*types.KnowledgeBase{k.kb}, nil
}

func TestMessageSharedKBFilesRequireLiveBinding(t *testing.T) {
	const ref = "resource://AbCdEfGhIjKlMnOpQrStUv"
	message := &types.Message{
		AgentTenantID: 1, Role: "assistant",
		KnowledgeReferences: types.References{{KnowledgeBaseID: "shared", Content: ref}},
	}
	catalog := fileCatalog{&types.StoredResource{
		Handle: "AbCdEfGhIjKlMnOpQrStUv", TenantID: 2, PhysicalPath: "local://2/exports/a.png",
	}}
	binding := &fileBinding{allowed: true}
	shares := &shareLookup{permission: types.OrgRoleViewer}
	authorizer := MessageKBShareAuthorizer{
		ShareGuard: shares, KBs: messageFileKBs{kb: &types.KnowledgeBase{ID: "shared", TenantID: 2}}, Bindings: binding,
	}
	_, err := AuthorizeMessageFile(callerContext(), message, ref, nil, catalog, authorizer)
	require.NoError(t, err)
	require.Equal(t, "shared", binding.kb)
	require.Equal(t, uint64(2), binding.tenant)
	binding.allowed = false
	_, err = AuthorizeMessageFile(callerContext(), message, ref, nil, catalog, authorizer)
	require.ErrorIs(t, err, ErrForbidden, "retrieval text alone must not authorize an unrelated same-tenant resource")
	binding.allowed = true
	binding.err = errors.New("binding lookup unavailable")
	_, err = AuthorizeMessageFile(callerContext(), message, ref, nil, catalog, authorizer)
	require.ErrorIs(t, err, ErrForbidden)
	binding.err = nil
	authorizer.Bindings = nil
	_, err = AuthorizeMessageFile(callerContext(), message, ref, nil, catalog, authorizer)
	require.ErrorIs(t, err, ErrForbidden, "missing live lookup must fail closed")
}

// This fixture represents a catalog claim made by the artifact collector.
type artifactFileCatalog struct{ fileCatalog }

func (artifactFileCatalog) GetMessageFileBindings(
	_ context.Context,
	_ uint64,
	_, messageID string,
) (*types.MessageFileBindings, error) {
	return &types.MessageFileBindings{MessageArtifact: messageID == "message"}, nil
}

// Deleting a generated file does not rewrite the answer that produced it, so
// its handle stays in message.Content. The message-scoped file proxy must not
// treat that leftover text as permission to keep serving the file — including
// when the bytes survived because a knowledge entry still holds them, and
// including for a shared-agent visitor who never had delete rights.
func TestDeletedArtifactIsNotServedFromTheAnswerText(t *testing.T) {
	const ref = "resource://AbCdEfGhIjKlMnOpQrStUv"
	deletedAt := time.Now()
	messages := &fileMessages{message: &types.Message{
		ID: "message", AgentID: "agent", AgentTenantID: 2, Role: "assistant",
		Content:   "![report](" + ref + ")",
		Artifacts: types.MessageArtifacts{{URL: ref, FileName: "report.pdf"}},
	}}
	agents := &agentLookup{agent: &types.CustomAgent{ID: "agent", TenantID: 2}}
	catalog := artifactFileCatalog{
		fileCatalog{&types.StoredResource{TenantID: 2, PhysicalPath: "local://2/exports/report.pdf"}},
	}
	ctx := types.WithExecutionTenant(callerContext(), 2)

	_, err := ResolveMessageFile(ctx, "session", "message", ref, messages, agents, catalog, MessageKBShareAuthorizer{})
	require.NoError(t, err, "a live artifact is served as before")

	messages.message.Artifacts[0].DeletedAt = &deletedAt
	_, err = ResolveMessageFile(ctx, "session", "message", ref, messages, agents, catalog, MessageKBShareAuthorizer{})
	require.ErrorIs(t, err, ErrForbidden, "the handle left in the answer text must not re-authorize a deleted file")

	// The index-addressed artifact download agrees.
	_, err = ResolveMessageArtifact(ctx, messages.message, 0, agents, catalog, MessageKBShareAuthorizer{})
	require.ErrorIs(t, err, ErrNotFound)
}

// The same file can be attached twice at different positions. One of them
// still being live means the message really does still offer it.
func TestOneLiveCopyKeepsTheFileServable(t *testing.T) {
	const ref = "resource://AbCdEfGhIjKlMnOpQrStUv"
	deletedAt := time.Now()
	message := &types.Message{
		ID: "message", AgentTenantID: 1, Role: "assistant",
		Content: "![report](" + ref + ")",
		Artifacts: types.MessageArtifacts{
			{URL: ref, FileName: "report.pdf", DeletedAt: &deletedAt},
			{URL: ref, FileName: "report.pdf"},
		},
	}
	require.True(t, MessageReferencesFile(message, ref))

	message.Artifacts[1].DeletedAt = &deletedAt
	require.False(t, MessageReferencesFile(message, ref), "with every copy deleted the message no longer offers it")
}

// A reference the message never produced as an artifact keeps its old path:
// knowledge-base images and user attachments are authorized by the text.
func TestNonArtifactReferencesStillAuthorizeFromContent(t *testing.T) {
	const kbImage = "resource://ZzZzZzZzZzZzZzZzZzZzZz"
	deletedAt := time.Now()
	message := &types.Message{
		ID: "message", AgentTenantID: 1, Role: "assistant",
		Content:   "![kb](" + kbImage + ")",
		Artifacts: types.MessageArtifacts{{URL: "resource://AbCdEfGhIjKlMnOpQrStUv", DeletedAt: &deletedAt}},
	}
	require.True(t, MessageReferencesFile(message, kbImage))
}

type scopedMessageCatalog struct {
	fileCatalog
	origins *types.MessageFileBindings
}

func (c scopedMessageCatalog) GetMessageFileBindings(
	_ context.Context, owner uint64, ref, id string,
) (*types.MessageFileBindings, error) {
	if owner != 1 || id != "message" || ref == "" {
		return nil, errors.New("wrong message binding")
	}
	return c.origins, nil
}

func TestMessageFileFollowsCurrentKeyScope(t *testing.T) {
	const ref = "resource://AbCdEfGhIjKlMnOpQrStUv"
	message := &types.Message{
		ID: "message", AgentTenantID: 1, Role: "assistant", Content: ref,
		Artifacts: types.MessageArtifacts{{URL: ref, FileName: "file"}},
	}
	catalog := scopedMessageCatalog{
		fileCatalog: fileCatalog{&types.StoredResource{TenantID: 1, PhysicalPath: "local://1/exports/file.png"}},
	}
	scoped := func(kb string) context.Context {
		return types.WithTenantAPIKeyScope(callerContext(), types.TenantAPIKeyScope{
			KnowledgeBaseIDs: types.StringArray{kb},
		})
	}
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		origins *types.MessageFileBindings
		allowed bool
	}{
		{"unrestricted", callerContext(), nil, true},
		{"authorized", scoped("a"), &types.MessageFileBindings{KnowledgeBaseIDs: []string{"a"}}, true},
		{"narrowed", scoped("b"), &types.MessageFileBindings{KnowledgeBaseIDs: []string{"a"}}, false},
		{"unbound", scoped("b"), &types.MessageFileBindings{}, false},
		{"missing origins", scoped("b"), nil, false},
		{"shared blob", scoped("b"), &types.MessageFileBindings{KnowledgeBaseIDs: []string{"a", "b"}}, true},
		{"owned artifact", scoped("b"), &types.MessageFileBindings{MessageArtifact: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog.origins = tc.origins
			_, err := AuthorizeMessageFile(tc.ctx, message, ref, nil, catalog, MessageKBShareAuthorizer{})
			_, artifactErr := ResolveMessageArtifact(tc.ctx, message, 0, nil, catalog, MessageKBShareAuthorizer{})
			for _, got := range []error{err, artifactErr} {
				if tc.allowed {
					require.NoError(t, got)
				} else {
					require.ErrorIs(t, got, ErrForbidden)
				}
			}
		})
	}
}
