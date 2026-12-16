package access

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

const messageKBBindingRef = "resource://AbCdEfGhIjKlMnOpQrStUv"

// kbBindingCatalog is a resource catalog that resolves message-file bindings.
type kbBindingCatalog struct {
	fileCatalog
	origins *types.MessageFileBindings
	err     error
}

func (c kbBindingCatalog) IsReferencedByKnowledgeBase(
	context.Context, uint64, string, string,
) (bool, error) {
	return true, nil
}

func (c kbBindingCatalog) GetMessageFileBindings(
	context.Context, uint64, string, string,
) (*types.MessageFileBindings, error) {
	if c.err != nil {
		return nil, c.err
	}
	return c.origins, nil
}

// messageFileMembers answers ACL questions for the message-file tests.
type messageFileMembers struct {
	membersOnly map[string]bool
	roles       map[string]types.OrgMemberRole
	err         error
}

func (m *messageFileMembers) LoadKBACL(_ context.Context, kbID string) (*types.KBAccessRecord, error) {
	if m.err != nil {
		return nil, m.err
	}
	visibility := types.KBVisibilityTenant
	if m.membersOnly[kbID] {
		visibility = types.KBVisibilityMembers
	}
	return &types.KBAccessRecord{ID: kbID, TenantID: 1, Visibility: visibility}, nil
}

func (m *messageFileMembers) MemberRole(_ context.Context, kbID, _ string) (types.OrgMemberRole, error) {
	if m.err != nil {
		return "", m.err
	}
	return m.roles[kbID], nil
}

func (m *messageFileMembers) MemberKBIDs(context.Context, uint64, string) ([]string, error) {
	return nil, nil
}

func sameTenantMessage() *types.Message {
	return &types.Message{
		ID: "message", Role: "assistant", AgentTenantID: 1,
		Content: "![chart](" + messageKBBindingRef + ")",
	}
}

func sameTenantMessageFileCatalog(origins *types.MessageFileBindings) kbBindingCatalog {
	return kbBindingCatalog{
		fileCatalog: fileCatalog{&types.StoredResource{
			TenantID: 1, PhysicalPath: "local://1/exports/chart.png",
		}},
		origins: origins,
	}
}

func TestMessageFileSameTenantKBBindingRequiresCurrentReadAccess(t *testing.T) {
	ctx := callerContext()
	members := &messageFileMembers{membersOnly: map[string]bool{"members-kb": true}}

	// A file bound into a members-only KB the caller cannot read: the old
	// message must stop serving it after the member is removed (P1-5).
	catalog := sameTenantMessageFileCatalog(&types.MessageFileBindings{
		KnowledgeBaseIDs: []string{"members-kb"},
	})
	authorizer := MessageKBShareAuthorizer{Members: members}
	_, err := AuthorizeMessageFile(ctx, sameTenantMessage(), messageKBBindingRef, nil, catalog, authorizer)
	require.ErrorIs(t, err, ErrForbidden)

	// Still a member: allowed.
	members.roles = map[string]types.OrgMemberRole{"members-kb": types.OrgRoleViewer}
	file, err := AuthorizeMessageFile(ctx, sameTenantMessage(), messageKBBindingRef, nil, catalog, authorizer)
	require.NoError(t, err)
	require.Equal(t, uint64(1), file.OwnerTenantID)

	// A tenant-visibility KB keeps the pre-ACL behaviour.
	tenantCatalog := sameTenantMessageFileCatalog(&types.MessageFileBindings{
		KnowledgeBaseIDs: []string{"open-kb"},
	})
	_, err = AuthorizeMessageFile(ctx, sameTenantMessage(), messageKBBindingRef, nil, tenantCatalog, authorizer)
	require.NoError(t, err)
}

func TestMessageFileSameTenantKBBindingFailClosedPaths(t *testing.T) {
	ctx := callerContext()
	members := &messageFileMembers{membersOnly: map[string]bool{"members-kb": true}}

	// Binding lookup error: deny rather than serve an unverified file.
	catalog := sameTenantMessageFileCatalog(nil)
	catalog.err = errors.New("binding store unavailable")
	_, err := AuthorizeMessageFile(ctx, sameTenantMessage(), messageKBBindingRef, nil, catalog,
		MessageKBShareAuthorizer{Members: members})
	require.ErrorIs(t, err, ErrForbidden)

	// No knowledge binding at all: message-owned file, allowed as before.
	emptyCatalog := sameTenantMessageFileCatalog(&types.MessageFileBindings{})
	_, err = AuthorizeMessageFile(ctx, sameTenantMessage(), messageKBBindingRef, nil, emptyCatalog,
		MessageKBShareAuthorizer{Members: members})
	require.NoError(t, err)

	// A catalog without the binding lookup keeps legacy behaviour (logged).
	legacyCatalog := fileCatalog{&types.StoredResource{
		TenantID: 1, PhysicalPath: "local://1/exports/chart.png",
	}}
	_, err = AuthorizeMessageFile(ctx, sameTenantMessage(), messageKBBindingRef, nil, legacyCatalog,
		MessageKBShareAuthorizer{Members: members})
	require.NoError(t, err)

	// ACL lookup error inside the KB check: deny.
	catalog = sameTenantMessageFileCatalog(&types.MessageFileBindings{KnowledgeBaseIDs: []string{"members-kb"}})
	_, err = AuthorizeMessageFile(ctx, sameTenantMessage(), messageKBBindingRef, nil, catalog,
		MessageKBShareAuthorizer{Members: &messageFileMembers{err: errors.New("acl down")}})
	require.ErrorIs(t, err, ErrForbidden)
}

func TestMessageArtifactSameTenantKBBindingRequiresCurrentReadAccess(t *testing.T) {
	message := &types.Message{
		ID: "message", Role: "assistant", AgentTenantID: 1,
		Artifacts: types.MessageArtifacts{{URL: messageKBBindingRef, FileName: "chart.png"}},
	}
	members := &messageFileMembers{membersOnly: map[string]bool{"members-kb": true}}
	catalog := sameTenantMessageFileCatalog(&types.MessageFileBindings{
		KnowledgeBaseIDs: []string{"members-kb"},
	})
	authorizer := MessageKBShareAuthorizer{Members: members}
	_, err := ResolveMessageArtifact(callerContext(), message, 0, nil, catalog, authorizer)
	require.ErrorIs(t, err, ErrForbidden)

	members.roles = map[string]types.OrgMemberRole{"members-kb": types.OrgRoleViewer}
	file, err := ResolveMessageArtifact(callerContext(), message, 0, nil, catalog, authorizer)
	require.NoError(t, err)
	require.Equal(t, uint64(1), file.OwnerTenantID)
}

func TestSharedAgentMessageFileSkipsMembersOnlyKBBinding(t *testing.T) {
	message := &types.Message{
		ID: "message", Role: "assistant", AgentID: "agent", AgentTenantID: 2,
		Content: "![chart](" + messageKBBindingRef + ")",
	}
	catalog := kbBindingCatalog{
		fileCatalog: fileCatalog{&types.StoredResource{
			TenantID: 2, PhysicalPath: "local://2/exports/chart.png",
		}},
		origins: &types.MessageFileBindings{KnowledgeBaseIDs: []string{"members-kb"}},
	}
	agent := &agentLookup{}
	agent.agent = &types.CustomAgent{
		ID: "agent", TenantID: 2,
		Config: types.CustomAgentConfig{KBSelectionMode: "selected", KnowledgeBases: []string{"members-kb"}},
	}

	// A stale share still names the members-only KB: the file proxy must skip
	// it (D10) and deny.
	_, err := AuthorizeMessageFile(
		callerContext(), message, messageKBBindingRef, agent, catalog,
		MessageKBShareAuthorizer{Members: &messageFileMembers{membersOnly: map[string]bool{"members-kb": true}}})
	require.ErrorIs(t, err, ErrForbidden)

	// Without the ACL lookup the legacy behaviour is preserved.
	_, err = AuthorizeMessageFile(
		callerContext(), message, messageKBBindingRef, agent, catalog, MessageKBShareAuthorizer{})
	require.NoError(t, err)
}
