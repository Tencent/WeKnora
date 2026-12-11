package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// contentWriteRouteKB serves the KB rows the content-write route test needs.
type contentWriteRouteKB struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (s *contentWriteRouteKB) GetKnowledgeBaseByID(
	_ context.Context, id string,
) (*types.KnowledgeBase, error) {
	if kb, ok := s.kbs[id]; ok {
		return kb, nil
	}
	return nil, apprepo.ErrKnowledgeBaseNotFound
}

// contentWriteRouteMembers is the KBMemberLookup stub for the route test.
type contentWriteRouteMembers struct {
	roles map[string]types.OrgMemberRole // "kbID|userID" -> stored KB role
}

func (m *contentWriteRouteMembers) LoadKBACL(
	context.Context, string,
) (*types.KBAccessRecord, error) {
	return nil, nil
}

func (m *contentWriteRouteMembers) MemberRole(
	_ context.Context, kbID, userID string,
) (types.OrgMemberRole, error) {
	return m.roles[kbID+"|"+userID], nil
}

func (m *contentWriteRouteMembers) MemberKBIDs(
	context.Context, uint64, string,
) ([]string, error) {
	return nil, nil
}

// contentWriteRouteTags records the successful tag writes the handler performs.
type contentWriteRouteTags struct {
	interfaces.KnowledgeTagService
	created []string
}

func (s *contentWriteRouteTags) CreateTag(
	_ context.Context, kbID, name, color string, sortOrder int,
) (*types.KnowledgeTag, error) {
	s.created = append(s.created, kbID)
	return &types.KnowledgeTag{ID: "tag", KnowledgeBaseID: kbID, Name: name, Color: color, SortOrder: sortOrder}, nil
}

// serveTagCreate drives the real registered route
// POST /knowledge-bases/:id/tags (a KB content write) end to end through the
// state-aware guard.
func serveTagCreate(
	t *testing.T, kb *types.KnowledgeBase, role types.TenantRole, userID string,
	rbacEnabled bool, storedRoles map[string]types.OrgMemberRole,
) (*httptest.ResponseRecorder, []string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	enabled := rbacEnabled
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}
	kbService := &contentWriteRouteKB{kbs: map[string]*types.KnowledgeBase{kb.ID: kb}}
	members := &contentWriteRouteMembers{roles: storedRoles}
	tagService := &contentWriteRouteTags{}
	tagHandler := handler.NewTagHandler(tagService, nil, nil)

	creatorFor := func(c *gin.Context) (string, error) {
		row, err := kbService.GetKnowledgeBaseByID(c.Request.Context(), c.Param("id"))
		if err != nil {
			return "", middleware.ErrResourceNotFound
		}
		return row.CreatorID, nil
	}
	g := &rbacGuards{
		cfg:              cfg,
		apiKeyAuthorizer: middleware.NewAPIKeyRouteAuthorizer(),
		kbService:        kbService,
		kbMemberService:  members,
		kbCreator:        creatorFor,
	}

	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: kb.TenantID, UserID: userID, Role: role,
		})
		c.Request = c.Request.WithContext(types.WithExecutionTenant(ctx, kb.TenantID))
		c.Next()
	})
	v1 := r.Group("/api/v1", g.apiKeyAuthorizer.Middleware())
	RegisterKnowledgeTagRoutes(v1, tagHandler, g)

	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/knowledge-bases/"+kb.ID+"/tags", strings.NewReader(`{"name":"t"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec, tagService.created
}

// TestKBContentWriteRouteMatrix drives a real content-write route through the
// registered guard chain. It proves the HTTP-level contract of PR-C (design
// §2.2): tenant KBs keep the creator/Admin+ protection, members-only KBs admit
// KB editor+ members, and the rollout switch never reopens a members-only KB.
func TestKBContentWriteRouteMatrix(t *testing.T) {
	tenantKB := &types.KnowledgeBase{
		ID: "kb", TenantID: 42, CreatorID: "owner",
		Visibility: types.KBVisibilityTenant, ACLLoaded: true,
	}
	membersKB := &types.KnowledgeBase{
		ID: "kb", TenantID: 42, CreatorID: "owner",
		Visibility: types.KBVisibilityMembers, ACLLoaded: true,
	}
	roles := func(role types.OrgMemberRole) map[string]types.OrgMemberRole {
		return map[string]types.OrgMemberRole{"kb|u": role}
	}

	for _, tc := range []struct {
		name        string
		kb          *types.KnowledgeBase
		role        types.TenantRole
		userID      string
		rbacEnabled bool
		storedRoles map[string]types.OrgMemberRole
		wantStatus  int
	}{
		{
			// Tenant regression: a non-creator Contributor must stay 403 even
			// though ResolveKB reports Admin for same-tenant tenant KBs.
			name: "tenant_noncreator_contributor", kb: tenantKB,
			role: types.TenantRoleContributor, userID: "u", rbacEnabled: true,
			wantStatus: http.StatusForbidden,
		},
		{
			name: "tenant_creator_contributor", kb: tenantKB,
			role: types.TenantRoleContributor, userID: "owner", rbacEnabled: true,
			wantStatus: http.StatusOK,
		},
		{
			name: "tenant_rollout_off_noncreator_contributor", kb: tenantKB,
			role: types.TenantRoleContributor, userID: "u", rbacEnabled: false,
			wantStatus: http.StatusOK,
		},
		{
			name: "members_editor_member_contributor", kb: membersKB,
			role: types.TenantRoleContributor, userID: "u", rbacEnabled: true,
			storedRoles: roles(types.OrgRoleEditor), wantStatus: http.StatusOK,
		},
		{
			name: "members_viewer_member_contributor", kb: membersKB,
			role: types.TenantRoleContributor, userID: "u", rbacEnabled: true,
			storedRoles: roles(types.OrgRoleViewer), wantStatus: http.StatusForbidden,
		},
		{
			name: "members_nonmember_contributor", kb: membersKB,
			role: types.TenantRoleContributor, userID: "u", rbacEnabled: true,
			wantStatus: http.StatusNotFound,
		},
		{
			name: "members_rollout_off_viewer_member", kb: membersKB,
			role: types.TenantRoleContributor, userID: "u", rbacEnabled: false,
			storedRoles: roles(types.OrgRoleViewer), wantStatus: http.StatusForbidden,
		},
		{
			name: "members_tenant_admin", kb: membersKB,
			role: types.TenantRoleAdmin, userID: "admin", rbacEnabled: true,
			wantStatus: http.StatusOK,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, created := serveTagCreate(t, tc.kb, tc.role, tc.userID, tc.rbacEnabled, tc.storedRoles)
			require.Equalf(t, tc.wantStatus, rec.Code, "body=%s", rec.Body.String())
			if tc.wantStatus == http.StatusOK {
				require.Equal(t, []string{tc.kb.ID}, created,
					"the handler must only run after the content-write guard admits the caller")
			} else {
				require.Empty(t, created, "a rejected content write must not reach the handler")
			}
		})
	}
}
