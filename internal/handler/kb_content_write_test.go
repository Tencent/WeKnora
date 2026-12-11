package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/config"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// bodyContentWriteKBStub serves authoritative KB rows to the body-scoped
// content-write gate.
type bodyContentWriteKBStub struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (s *bodyContentWriteKBStub) GetKnowledgeBaseByID(
	_ context.Context, id string,
) (*types.KnowledgeBase, error) {
	if kb, ok := s.kbs[id]; ok {
		return kb, nil
	}
	return nil, repository.ErrKnowledgeBaseNotFound
}

// bodyContentWriteMemberStub is the KBMemberLookup stub for the handler tests.
type bodyContentWriteMemberStub struct {
	roles map[string]types.OrgMemberRole // "kbID|userID" -> stored KB role
}

func (s *bodyContentWriteMemberStub) LoadKBACL(
	context.Context, string,
) (*types.KBAccessRecord, error) {
	return nil, nil
}

func (s *bodyContentWriteMemberStub) MemberRole(
	_ context.Context, kbID, userID string,
) (types.OrgMemberRole, error) {
	return s.roles[kbID+"|"+userID], nil
}

func (s *bodyContentWriteMemberStub) MemberKBIDs(
	context.Context, uint64, string,
) ([]string, error) {
	return nil, nil
}

// newBodyContentWriteHandler wires just the dependencies requireKnowledgeWriteAccess
// touches (kbService + kbMemberService + cfg). The real handler entry points call
// exactly this helper, so the matrix asserted here is the one the batch routes
// (batch-reparse, batch-delete, tag batch, folder move) apply.
func newBodyContentWriteHandler(
	enabled bool, kbs map[string]*types.KnowledgeBase, roles map[string]types.OrgMemberRole,
) *KnowledgeHandler {
	return &KnowledgeHandler{
		cfg:             &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}},
		kbService:       &bodyContentWriteKBStub{kbs: kbs},
		kbMemberService: &bodyContentWriteMemberStub{roles: roles},
	}
}

func bodyContentWriteContext(userID string, role types.TenantRole) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/knowledge/tags", nil)
	ctx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 7, UserID: userID, Role: role,
	})
	c.Request = c.Request.WithContext(types.WithExecutionTenant(ctx, 7))
	return c
}

func tenantRow(creatorID string) *types.KnowledgeBase {
	return &types.KnowledgeBase{
		ID: "kb", TenantID: 7, CreatorID: creatorID,
		Visibility: types.KBVisibilityTenant, ACLLoaded: true,
	}
}

func membersRow(creatorID string) *types.KnowledgeBase {
	return &types.KnowledgeBase{
		ID: "kb", TenantID: 7, CreatorID: creatorID,
		Visibility: types.KBVisibilityMembers, ACLLoaded: true,
	}
}

func requireAppHTTPCode(t *testing.T, err error, want int) {
	t.Helper()
	require.Error(t, err)
	appErr, ok := apperrors.IsAppError(err)
	require.Truef(t, ok, "expected an AppError, got %v", err)
	require.Equalf(t, want, appErr.HTTPCode, "unexpected status for %v", err)
}

// TestKnowledgeBodyContentWriteMatrix locks the state-aware gate on the
// body-scoped batch writes (design §2.2 / review P0-2): a members-only KB admits
// a KB editor member, while a tenant-visibility KB keeps the old
// "creator OR Admin+" protection and is never widened to every Contributor.
// EnableRBAC=false must keep the legacy tenant behaviour but must not reopen a
// members-only KB.
func TestKnowledgeBodyContentWriteMatrix(t *testing.T) {
	role := func(role types.OrgMemberRole, userID string) map[string]types.OrgMemberRole {
		return map[string]types.OrgMemberRole{"kb|" + userID: role}
	}
	for _, tc := range []struct {
		name        string
		kb          *types.KnowledgeBase
		roles       map[string]types.OrgMemberRole
		userID      string
		role        types.TenantRole
		rbacEnabled bool
		wantHTTP    int // 0 == allowed
	}{
		{
			name: "tenant_creator_contributor", kb: tenantRow("u"), userID: "u",
			role: types.TenantRoleContributor, rbacEnabled: true,
		},
		{
			name: "tenant_noncreator_contributor", kb: tenantRow("owner"), userID: "u",
			role: types.TenantRoleContributor, rbacEnabled: true, wantHTTP: http.StatusForbidden,
		},
		{
			name: "tenant_admin", kb: tenantRow("owner"), userID: "admin",
			role: types.TenantRoleAdmin, rbacEnabled: true,
		},
		{
			name: "tenant_rollout_off_noncreator_contributor", kb: tenantRow("owner"), userID: "u",
			role: types.TenantRoleContributor, rbacEnabled: false,
		},
		{
			name: "tenant_member_row_does_not_widen", kb: tenantRow("owner"),
			roles: role(types.OrgRoleEditor, "u"), userID: "u",
			role: types.TenantRoleContributor, rbacEnabled: true, wantHTTP: http.StatusForbidden,
		},
		{
			name: "members_creator_contributor", kb: membersRow("u"), userID: "u",
			role: types.TenantRoleContributor, rbacEnabled: true,
		},
		{
			name: "members_editor_member_contributor", kb: membersRow("owner"),
			roles: role(types.OrgRoleEditor, "u"), userID: "u",
			role: types.TenantRoleContributor, rbacEnabled: true,
		},
		{
			name: "members_admin_member_contributor", kb: membersRow("owner"),
			roles: role(types.OrgRoleAdmin, "u"), userID: "u",
			role: types.TenantRoleContributor, rbacEnabled: true,
		},
		{
			name: "members_viewer_member_contributor", kb: membersRow("owner"),
			roles: role(types.OrgRoleViewer, "u"), userID: "u",
			role: types.TenantRoleContributor, rbacEnabled: true, wantHTTP: http.StatusForbidden,
		},
		{
			name: "members_editor_member_viewer", kb: membersRow("owner"),
			roles: role(types.OrgRoleEditor, "u"), userID: "u",
			role: types.TenantRoleViewer, rbacEnabled: true, wantHTTP: http.StatusForbidden,
		},
		{
			name: "members_nonmember_contributor", kb: membersRow("owner"), userID: "u",
			role: types.TenantRoleContributor, rbacEnabled: true, wantHTTP: http.StatusNotFound,
		},
		{
			name: "members_rollout_off_editor_member", kb: membersRow("owner"),
			roles: role(types.OrgRoleEditor, "u"), userID: "u",
			role: types.TenantRoleContributor, rbacEnabled: false,
		},
		{
			name: "members_rollout_off_nonmember", kb: membersRow("owner"), userID: "u",
			role: types.TenantRoleContributor, rbacEnabled: false, wantHTTP: http.StatusNotFound,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newBodyContentWriteHandler(tc.rbacEnabled,
				map[string]*types.KnowledgeBase{"kb": tc.kb}, tc.roles)
			c := bodyContentWriteContext(tc.userID, tc.role)
			_, _, err := h.requireKnowledgeWriteAccess(c, "kb")
			if tc.wantHTTP == 0 {
				require.NoError(t, err)
				return
			}
			requireAppHTTPCode(t, err, tc.wantHTTP)
		})
	}
}

// TestKnowledgeBodyContentWriteUnknownKB keeps the not-found mapping the existing
// body handlers relied on: a KB the caller cannot resolve stays 404.
func TestKnowledgeBodyContentWriteUnknownKB(t *testing.T) {
	h := newBodyContentWriteHandler(true, map[string]*types.KnowledgeBase{}, nil)
	c := bodyContentWriteContext("u", types.TenantRoleContributor)
	_, _, err := h.requireKnowledgeWriteAccess(c, "missing")
	requireAppHTTPCode(t, err, http.StatusNotFound)

	// requireKBContentWrite itself keeps the same mapping for callers that
	// already loaded the row.
	err = h.requireKBContentWrite(c, nil, "missing")
	requireAppHTTPCode(t, err, http.StatusNotFound)
}
