package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// contentWriteKBLookup is the KBLookup stub for the content-write guard tests.
type contentWriteKBLookup struct {
	kbs    map[string]*types.KnowledgeBase
	getErr error
	calls  int
}

func (s *contentWriteKBLookup) GetKnowledgeBaseByID(
	_ context.Context, id string,
) (*types.KnowledgeBase, error) {
	s.calls++
	if s.getErr != nil {
		return nil, s.getErr
	}
	if kb, ok := s.kbs[id]; ok {
		return kb, nil
	}
	return nil, apprepo.ErrKnowledgeBaseNotFound
}

// contentWriteMemberLookup is the KBMemberLookup stub for the guard tests.
type contentWriteMemberLookup struct {
	acls    map[string]*types.KBAccessRecord
	roles   map[string]types.OrgMemberRole // "kbID|userID" -> stored KB role
	aclErr  error
	roleErr error
}

func (m *contentWriteMemberLookup) LoadKBACL(
	_ context.Context, kbID string,
) (*types.KBAccessRecord, error) {
	if m.aclErr != nil {
		return nil, m.aclErr
	}
	if acl, ok := m.acls[kbID]; ok {
		return acl, nil
	}
	return nil, access.ErrNotFound
}

func (m *contentWriteMemberLookup) MemberRole(
	_ context.Context, kbID, userID string,
) (types.OrgMemberRole, error) {
	if m.roleErr != nil {
		return "", m.roleErr
	}
	return m.roles[kbID+"|"+userID], nil
}

func (m *contentWriteMemberLookup) MemberKBIDs(
	_ context.Context, _ uint64, _ string,
) ([]string, error) {
	return nil, nil
}

type contentWriteCase struct {
	name   string
	kb     *types.KnowledgeBase
	member *contentWriteMemberLookup
	// caller identity
	role   types.TenantRole
	userID string
	// apiKey makes the request a machine principal.
	apiKey bool
	// rbacEnabled controls the EnableRBAC rollout switch.
	rbacEnabled bool
	// kbErr makes the KB lookup fail.
	kbErr      error
	wantStatus int
}

// serveContentWriteGuard wires RequireKBContentWrite exactly as a route does and
// records the response through a no-op handler.
func serveContentWriteGuard(t *testing.T, tc contentWriteCase) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)

	enabled := tc.rbacEnabled
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}
	kbLookup := &contentWriteKBLookup{kbs: map[string]*types.KnowledgeBase{}}
	if tc.kb != nil {
		kbLookup.kbs[tc.kb.ID] = tc.kb
	}
	kbLookup.getErr = tc.kbErr
	members := tc.member
	if members == nil {
		members = &contentWriteMemberLookup{
			acls:  map[string]*types.KBAccessRecord{},
			roles: map[string]types.OrgMemberRole{},
		}
	}
	creatorLookup := func(c *gin.Context) (string, error) {
		kb, ok := kbLookup.kbs[c.Param("id")]
		if !ok {
			return "", ErrResourceNotFound
		}
		return kb.CreatorID, nil
	}

	guard := RequireKBContentWrite(
		KBIDFromParam("id"), kbLookup, members, creatorLookup, cfg,
	)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 42, UserID: tc.userID, Role: tc.role,
		})
		if tc.apiKey {
			ctx = types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{FullAccess: true})
		}
		c.Request = c.Request.WithContext(types.WithExecutionTenant(ctx, 42))
		c.Next()
	})
	r.POST("/kb/:id/tags", guard, func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	req := httptest.NewRequest(http.MethodPost, "/kb/kb/tags", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if tc.apiKey {
		require.Zero(t, kbLookup.calls, "%s: machine principals must short-circuit the ACL lookup", tc.name)
	} else {
		require.Equal(t, 1, kbLookup.calls, "%s: expected exactly one authoritative KB read", tc.name)
	}
	return w
}

func tenantKB(creatorID string) *types.KnowledgeBase {
	return &types.KnowledgeBase{
		ID: "kb", TenantID: 42, CreatorID: creatorID,
		Visibility: types.KBVisibilityTenant, ACLLoaded: true,
	}
}

func membersKB(creatorID string) *types.KnowledgeBase {
	return &types.KnowledgeBase{
		ID: "kb", TenantID: 42, CreatorID: creatorID,
		Visibility: types.KBVisibilityMembers, ACLLoaded: true,
	}
}

func contentWriteMembers(roles map[string]types.OrgMemberRole) *contentWriteMemberLookup {
	return &contentWriteMemberLookup{
		acls:  map[string]*types.KBAccessRecord{},
		roles: roles,
	}
}

// TestRequireKBContentWriteMatrix locks the 15-row acceptance matrix of design
// §2.2 (P0-2). Rows 1-6 are the tenant-visibility legacy protection (which the
// state-aware guard must NOT widen), rows 7-15 are the members-only additions.
func TestRequireKBContentWriteMatrix(t *testing.T) {
	role := func(kbRole types.OrgMemberRole, userID string) map[string]types.OrgMemberRole {
		return map[string]types.OrgMemberRole{"kb|" + userID: kbRole}
	}
	for _, tc := range []contentWriteCase{
		// 1: tenant KB, creator with Contributor.
		{
			name: "1_tenant_creator_contributor", kb: tenantKB("u"), role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: true, wantStatus: http.StatusOK,
		},
		// 2: tenant KB, non-creator Contributor. Must stay 403: ResolveKB reports
		// Admin for same-tenant tenant KBs, so a permission-only guard would
		// wrongly let this through (review P0-2).
		{
			name: "2_tenant_noncreator_contributor", kb: tenantKB("owner"), role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: true, wantStatus: http.StatusForbidden,
		},
		// 3: tenant KB, non-creator Viewer.
		{
			name: "3_tenant_noncreator_viewer", kb: tenantKB("owner"), role: types.TenantRoleViewer,
			userID: "u", rbacEnabled: true, wantStatus: http.StatusForbidden,
		},
		// 4: tenant KB, creator demoted to Viewer -> CreatorRoleFloor lost.
		{
			name: "4_tenant_demoted_creator", kb: tenantKB("u"), role: types.TenantRoleViewer,
			userID: "u", rbacEnabled: true, wantStatus: http.StatusForbidden,
		},
		// 5: tenant KB, workspace Admin.
		{
			name: "5_tenant_admin", kb: tenantKB("owner"), role: types.TenantRoleAdmin,
			userID: "u", rbacEnabled: true, wantStatus: http.StatusOK,
		},
		// 6: EnableRBAC=false keeps the dormant rollout behaviour.
		{
			name: "6_tenant_rollout_off_noncreator_contributor", kb: tenantKB("owner"),
			role: types.TenantRoleContributor, userID: "u", rbacEnabled: false, wantStatus: http.StatusOK,
		},
		// 7: members-only KB, creator with Contributor.
		{
			name: "7_members_creator_contributor", kb: membersKB("u"), role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: true, wantStatus: http.StatusOK,
		},
		// 8: members-only KB, KB editor member with Contributor.
		{
			name: "8_members_editor_member_contributor", kb: membersKB("owner"), role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: true, member: contentWriteMembers(role(types.OrgRoleEditor, "u")),
			wantStatus: http.StatusOK,
		},
		// 9: members-only KB, KB editor member demoted to workspace Viewer -> 3-D cap.
		{
			name: "9_members_editor_member_viewer", kb: membersKB("owner"), role: types.TenantRoleViewer,
			userID: "u", rbacEnabled: true, member: contentWriteMembers(role(types.OrgRoleEditor, "u")),
			wantStatus: http.StatusForbidden,
		},
		// 10: members-only KB, KB admin member with Contributor (effective editor).
		{
			name: "10_members_admin_member_contributor", kb: membersKB("owner"), role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: true, member: contentWriteMembers(role(types.OrgRoleAdmin, "u")),
			wantStatus: http.StatusOK,
		},
		// 11: members-only KB, KB viewer member.
		{
			name: "11_members_viewer_member_contributor", kb: membersKB("owner"), role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: true, member: contentWriteMembers(role(types.OrgRoleViewer, "u")),
			wantStatus: http.StatusForbidden,
		},
		// 12: members-only KB, non-member Contributor -> 404 (D9).
		{
			name: "12_members_nonmember_contributor", kb: membersKB("owner"), role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: true, wantStatus: http.StatusNotFound,
		},
		// 13a: EnableRBAC=false must NOT reopen a members-only KB: editor member allowed even
		// though the rollout switch is off.
		{
			name: "13a_members_rollout_off_editor_member", kb: membersKB("owner"), role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: false, member: contentWriteMembers(role(types.OrgRoleEditor, "u")),
			wantStatus: http.StatusOK,
		},
		// 13b: ... and a KB viewer member still gets 403 under the same switch.
		{
			name: "13b_members_rollout_off_viewer_member", kb: membersKB("owner"), role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: false, member: contentWriteMembers(role(types.OrgRoleViewer, "u")),
			wantStatus: http.StatusForbidden,
		},
		// 14: members-only KB, workspace Admin who is not a member.
		{
			name: "14_members_admin_nonmember", kb: membersKB("owner"), role: types.TenantRoleAdmin,
			userID: "admin", rbacEnabled: true, wantStatus: http.StatusOK,
		},
		// 15: machine principal (API-key gate authorized the capability).
		{
			name: "15_members_api_key", kb: membersKB("owner"), role: types.TenantRoleViewer,
			userID: "system-42", apiKey: true, rbacEnabled: true,
			wantStatus: http.StatusOK,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := serveContentWriteGuard(t, tc)
			require.Equal(t, tc.wantStatus, w.Code, "body=%s", w.Body.String())
		})
	}
}

// TestRequireKBContentWriteTenantIgnoresMemberRows is the R7 regression: KB
// member rows do not widen a tenant-visibility KB. A non-creator Contributor who
// happens to be a KB editor member must still get 403 on tenant KB content.
func TestRequireKBContentWriteTenantIgnoresMemberRows(t *testing.T) {
	w := serveContentWriteGuard(t, contentWriteCase{
		name: "tenant_editor_member_not_widened", kb: tenantKB("owner"),
		role: types.TenantRoleContributor, userID: "u", rbacEnabled: true,
		member:     contentWriteMembers(map[string]types.OrgMemberRole{"kb|u": types.OrgRoleEditor}),
		wantStatus: http.StatusForbidden,
	})
	require.Equal(t, http.StatusForbidden, w.Code, "body=%s", w.Body.String())
}

// TestRequireKBContentWriteCreatorFloorOnMembers is the members-态 counterpart of
// row 4: the creator is not uncapped for writes. A demoted creator loses the
// write path even on their own members-only KB.
func TestRequireKBContentWriteCreatorFloorOnMembers(t *testing.T) {
	w := serveContentWriteGuard(t, contentWriteCase{
		name: "members_demoted_creator", kb: membersKB("u"), role: types.TenantRoleViewer,
		userID: "u", rbacEnabled: true, wantStatus: http.StatusForbidden,
	})
	require.Equal(t, http.StatusForbidden, w.Code, "body=%s", w.Body.String())
}

// TestRequireKBContentWriteFailClosed covers the three failure modes: transient
// KB lookup, transient member-role lookup and an unloadable ACL all answer 503
// rather than letting the write through.
func TestRequireKBContentWriteFailClosed(t *testing.T) {
	t.Run("kb_lookup_error", func(t *testing.T) {
		w := serveContentWriteGuard(t, contentWriteCase{
			name: "kb_lookup_error", kb: tenantKB("owner"), role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: true, kbErr: errors.New("db down"),
			wantStatus: http.StatusServiceUnavailable,
		})
		require.Equal(t, http.StatusServiceUnavailable, w.Code)
	})
	t.Run("member_role_error", func(t *testing.T) {
		members := contentWriteMembers(nil)
		members.roleErr = errors.New("db down")
		w := serveContentWriteGuard(t, contentWriteCase{
			name: "member_role_error", kb: membersKB("owner"), role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: true, member: members,
			wantStatus: http.StatusServiceUnavailable,
		})
		require.Equal(t, http.StatusServiceUnavailable, w.Code)
	})
	t.Run("acl_error", func(t *testing.T) {
		// A bare row (no ACLLoaded marker) forces the authoritative lookup; its
		// failure must fail closed.
		kb := membersKB("owner")
		kb.ACLLoaded = false
		members := contentWriteMembers(nil)
		members.aclErr = errors.New("db down")
		w := serveContentWriteGuard(t, contentWriteCase{
			name: "acl_error", kb: kb, role: types.TenantRoleContributor,
			userID: "u", rbacEnabled: true, member: members,
			wantStatus: http.StatusServiceUnavailable,
		})
		require.Equal(t, http.StatusServiceUnavailable, w.Code)
	})
}

// TestRequireKBContentWriteBareRowUsesAuthoritativeACL locks review P1-2 for the
// new guard: a handler-built row without the ACLLoaded marker must not be read as
// "tenant" — the guard resolves the authoritative visibility through the lookup.
func TestRequireKBContentWriteBareRowUsesAuthoritativeACL(t *testing.T) {
	kb := membersKB("owner")
	kb.ACLLoaded = false
	members := contentWriteMembers(map[string]types.OrgMemberRole{"kb|u": types.OrgRoleEditor})
	members.acls["kb"] = &types.KBAccessRecord{
		ID: "kb", TenantID: 42, CreatorID: "owner", Visibility: types.KBVisibilityMembers,
	}
	w := serveContentWriteGuard(t, contentWriteCase{
		name: "bare_row_members_editor", kb: kb, role: types.TenantRoleContributor,
		userID: "u", rbacEnabled: true, member: members, wantStatus: http.StatusOK,
	})
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
}

// TestRequireKBContentWriteUnknownKBPassesThrough keeps the
// RequireOwnershipOrRole contract: a missing row is the handler's 404, not a
// middleware 403 that would hide "wrong URL" failures.
func TestRequireKBContentWriteUnknownKBPassesThrough(t *testing.T) {
	w := serveContentWriteGuard(t, contentWriteCase{
		name: "unknown_kb", kb: nil, role: types.TenantRoleContributor,
		userID: "u", rbacEnabled: true, wantStatus: http.StatusOK,
	})
	require.Equal(t, http.StatusOK, w.Code)
}

// TestRequireKBContentWriteNotAppliedToSettings is the guard-level half of the
// "settings must not be relaxed" rule: on a members-only KB an editor member
// does not pass the old OwnedKBOrAdmin guard, which settings routes still use.
func TestRequireKBContentWriteNotAppliedToSettings(t *testing.T) {
	gin.SetMode(gin.TestMode)
	enabled := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}
	lookup := func(*gin.Context) (string, error) { return "owner", nil }
	settingsGuard := RequireOwnershipOrRole(types.TenantRoleAdmin, lookup, cfg)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 42, UserID: "u", Role: types.TenantRoleContributor,
		})
		c.Request = c.Request.WithContext(types.WithExecutionTenant(ctx, 42))
		c.Next()
	})
	r.POST("/kb/:id/settings", settingsGuard, func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/kb/kb/settings", nil))
	require.Equal(t, http.StatusForbidden, w.Code,
		"settings routes keep OwnedKBOrAdmin: KB editor members must not pass")
}
