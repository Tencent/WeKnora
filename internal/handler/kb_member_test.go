package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// stubKBMemberService lets each handler test override exactly the service
// methods it exercises. Embedding the interface keeps the fixture small: an
// unset method nil-panics if the handler unexpectedly reaches it.
type stubKBMemberService struct {
	interfaces.KBMemberService
	list    func(ctx context.Context, kbID string, query types.KBMemberListQuery) (*types.KBMemberPage, error)
	add     func(ctx context.Context, kbID string, req *types.AddKBMemberRequest) (*types.KBMemberView, error)
	update  func(ctx context.Context, kbID, userID string, req *types.UpdateKBMemberRoleRequest) (*types.KBMemberView, error) //nolint:lll
	remove  func(ctx context.Context, kbID, userID string) error
	visible func(ctx context.Context, kbID string, visibility types.KBVisibility) (*types.KnowledgeBase, []types.KBVisibilityWarning, error) //nolint:lll
}

func (s *stubKBMemberService) ListMembers(
	ctx context.Context, kbID string, query types.KBMemberListQuery,
) (*types.KBMemberPage, error) {
	return s.list(ctx, kbID, query)
}

func (s *stubKBMemberService) AddMember(
	ctx context.Context, kbID string, req *types.AddKBMemberRequest,
) (*types.KBMemberView, error) {
	return s.add(ctx, kbID, req)
}

func (s *stubKBMemberService) UpdateMemberRole(
	ctx context.Context, kbID, userID string, req *types.UpdateKBMemberRoleRequest,
) (*types.KBMemberView, error) {
	return s.update(ctx, kbID, userID, req)
}

func (s *stubKBMemberService) RemoveMember(ctx context.Context, kbID, userID string) error {
	return s.remove(ctx, kbID, userID)
}

func (s *stubKBMemberService) SetVisibility(
	ctx context.Context, kbID string, visibility types.KBVisibility,
) (*types.KnowledgeBase, []types.KBVisibilityWarning, error) {
	return s.visible(ctx, kbID, visibility)
}

// kbMemberTestErrorWriter mirrors middleware.ErrorHandler so the tests assert
// the real API envelope (success/error.code/message/details) rather than just
// an HTTP status.
func kbMemberTestErrorWriter() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if len(c.Errors) == 0 {
			return
		}
		err := c.Errors.Last().Err
		if appErr, ok := apperrors.IsAppError(err); ok {
			c.JSON(appErr.HTTPCode, gin.H{
				"success": false,
				"error": gin.H{
					"code":    appErr.Code,
					"message": appErr.Message,
					"details": appErr.Details,
				},
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false})
	}
}

// newKBMemberTestRouter mounts the five endpoints on a router with the error
// envelope middleware and a caller context. RBAC/KBAccess guards are exercised
// by the router tests; here the handler contract is under test.
func newKBMemberTestRouter(t *testing.T, svc interfaces.KBMemberService) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(kbMemberTestErrorWriter())
	caller := types.Caller{TenantID: 7, UserID: "workspace-admin", Role: types.TenantRoleAdmin}
	r.Use(func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), caller)
		ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(7))
		c.Request = c.Request.WithContext(ctx)
	})
	h := NewKBMemberHandler(svc)
	kb := r.Group("/knowledge-bases/:id")
	kb.GET("/members", h.ListMembers)
	kb.POST("/members", h.AddMember)
	kb.PUT("/members/:user_id", h.UpdateMemberRole)
	kb.DELETE("/members/:user_id", h.RemoveMember)
	kb.PUT("/visibility", h.UpdateVisibility)
	return r
}

func doKBMemberRequest(
	t *testing.T, r *gin.Engine, method, path string, body any,
) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body == nil {
		reader = strings.NewReader("")
	} else {
		encoded, err := json.Marshal(body)
		require.NoError(t, err)
		reader = strings.NewReader(string(encoded))
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func decodeKBMemberBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), "body=%s", rec.Body.String())
	return body
}

// errorReason extracts error.details.reason from the API envelope.
func errorReason(t *testing.T, body map[string]any) string {
	t.Helper()
	errBody, ok := body["error"].(map[string]any)
	require.True(t, ok, "missing error envelope: %v", body)
	details, _ := errBody["details"].(map[string]any)
	reason, _ := details["reason"].(string)
	return reason
}

func TestKBMemberHandlerListMembers(t *testing.T) {
	createdAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var gotQuery types.KBMemberListQuery
	r := newKBMemberTestRouter(t, &stubKBMemberService{
		list: func(_ context.Context, kbID string, query types.KBMemberListQuery) (*types.KBMemberPage, error) {
			require.Equal(t, "kb-1", kbID)
			gotQuery = query
			return &types.KBMemberPage{
				Members: []*types.KBMemberView{
					{UserID: "creator", Role: types.OrgRoleAdmin, Source: types.KBMemberViewSourceCreator},
					{
						UserID: "member-1", Role: types.OrgRoleViewer, Source: types.KBMemberViewSourceMember,
						CreatedBy: "workspace-admin", CreatedAt: createdAt,
					},
				},
				Total:    2,
				Page:     2,
				PageSize: 10,
				Caller: types.KBMemberCaller{
					MyKBRole:         types.OrgRoleAdmin,
					CanManageMembers: true,
				},
			}, nil
		},
	})
	rec := doKBMemberRequest(t, r, http.MethodGet, "/knowledge-bases/kb-1/members?page=2&page_size=10&q=ali", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, 2, gotQuery.Page)
	require.Equal(t, 10, gotQuery.PageSize)
	require.Equal(t, "ali", gotQuery.Search)

	body := decodeKBMemberBody(t, rec)
	require.Equal(t, true, body["success"])
	data := body["data"].(map[string]any)
	require.Equal(t, float64(2), data["total"])
	require.Equal(t, float64(2), data["page"])
	members := data["members"].([]any)
	require.Len(t, members, 2)
	require.Equal(t, "creator", members[0].(map[string]any)["source"])
	caller := data["caller"].(map[string]any)
	require.Equal(t, true, caller["can_manage_members"])
	require.Equal(t, "admin", caller["my_kb_role"])
}

func TestKBMemberHandlerListMembersInvalidPaginationFallsBackToDefaults(t *testing.T) {
	var gotQuery types.KBMemberListQuery
	r := newKBMemberTestRouter(t, &stubKBMemberService{
		list: func(_ context.Context, _ string, query types.KBMemberListQuery) (*types.KBMemberPage, error) {
			gotQuery = query
			return &types.KBMemberPage{
				Members: []*types.KBMemberView{}, Total: 0, Page: 1, PageSize: 20,
				Caller: types.KBMemberCaller{},
			}, nil
		},
	})
	rec := doKBMemberRequest(t, r, http.MethodGet, "/knowledge-bases/kb-1/members?page=abc&page_size=-3", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Zero(t, gotQuery.Page, "invalid page is forwarded as 0 so the service clamps it")
	require.Zero(t, gotQuery.PageSize)
}

func TestKBMemberHandlerListMembersErrors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantReason string
	}{
		{"no authority", service.ErrKBMemberNoAuthority, http.StatusForbidden, "no_manage_authority"},
		{"kb gone", apprepo.ErrKnowledgeBaseNotFound, http.StatusNotFound, "kb_not_found"},
		{"unexpected", errors.New("boom"), http.StatusInternalServerError, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newKBMemberTestRouter(t, &stubKBMemberService{
				list: func(context.Context, string, types.KBMemberListQuery) (*types.KBMemberPage, error) {
					return nil, tc.err
				},
			})
			rec := doKBMemberRequest(t, r, http.MethodGet, "/knowledge-bases/kb-1/members", nil)
			require.Equal(t, tc.wantStatus, rec.Code, rec.Body.String())
			if tc.wantReason != "" {
				require.Equal(t, tc.wantReason, errorReason(t, decodeKBMemberBody(t, rec)))
			}
		})
	}
}

func TestKBMemberHandlerAddMember(t *testing.T) {
	r := newKBMemberTestRouter(t, &stubKBMemberService{
		add: func(_ context.Context, kbID string, req *types.AddKBMemberRequest) (*types.KBMemberView, error) {
			require.Equal(t, "kb-1", kbID)
			require.Equal(t, "member-1", req.UserID)
			require.Equal(t, types.OrgRoleEditor, req.Role)
			return &types.KBMemberView{
				UserID: "member-1", Role: types.OrgRoleEditor,
				Source: types.KBMemberViewSourceMember, TenantRole: types.TenantRoleContributor,
			}, nil
		},
	})
	rec := doKBMemberRequest(t, r, http.MethodPost, "/knowledge-bases/kb-1/members", map[string]any{
		"user_id": "member-1", "role": "editor",
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	body := decodeKBMemberBody(t, rec)
	data := body["data"].(map[string]any)
	require.Equal(t, "member-1", data["user_id"])
	require.Equal(t, "editor", data["role"])
	require.Equal(t, "member", data["source"])
}

func TestKBMemberHandlerAddMemberBindingAndRoleValidation(t *testing.T) {
	called := false
	r := newKBMemberTestRouter(t, &stubKBMemberService{
		add: func(context.Context, string, *types.AddKBMemberRequest) (*types.KBMemberView, error) {
			called = true
			return &types.KBMemberView{}, nil
		},
	})
	// Missing user_id fails binding before the service is reached.
	rec := doKBMemberRequest(t, r, http.MethodPost, "/knowledge-bases/kb-1/members", map[string]any{
		"role": "editor",
	})
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Equal(t, "invalid_role", errorReason(t, decodeKBMemberBody(t, rec)))

	// Unknown role string is rejected by the handler's validity check.
	rec = doKBMemberRequest(t, r, http.MethodPost, "/knowledge-bases/kb-1/members", map[string]any{
		"user_id": "member-1", "role": "superuser",
	})
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Equal(t, "invalid_role", errorReason(t, decodeKBMemberBody(t, rec)))
	require.False(t, called)
}

func TestKBMemberHandlerAddMemberErrorMapping(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantReason string
	}{
		{"duplicate", apprepo.ErrKBMemberExists, http.StatusConflict, "member_exists"},
		{"creator", service.ErrKBMemberCreatorProtected, http.StatusConflict, "creator_protected"},
		{"no authority", service.ErrKBMemberNoAuthority, http.StatusForbidden, "no_manage_authority"},
		{"tenant cap", service.ErrKBMemberRoleExceedsTenantCap, http.StatusBadRequest, "role_exceeds_tenant_cap"},
		{"grantor cap", service.ErrKBMemberRoleExceedsGrantor, http.StatusBadRequest, "role_exceeds_grantor"},
		{"not in workspace", service.ErrKBMemberNotInWorkspace, http.StatusNotFound, "user_not_in_workspace"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newKBMemberTestRouter(t, &stubKBMemberService{
				add: func(context.Context, string, *types.AddKBMemberRequest) (*types.KBMemberView, error) {
					return nil, tc.err
				},
			})
			rec := doKBMemberRequest(t, r, http.MethodPost, "/knowledge-bases/kb-1/members", map[string]any{
				"user_id": "member-1", "role": "editor",
			})
			require.Equal(t, tc.wantStatus, rec.Code, rec.Body.String())
			require.Equal(t, tc.wantReason, errorReason(t, decodeKBMemberBody(t, rec)))
		})
	}
}

func TestKBMemberHandlerUpdateMemberRole(t *testing.T) {
	r := newKBMemberTestRouter(t, &stubKBMemberService{
		update: func(_ context.Context, kbID, userID string, req *types.UpdateKBMemberRoleRequest) (*types.KBMemberView, error) { //nolint:lll
			require.Equal(t, "kb-1", kbID)
			require.Equal(t, "member-1", userID)
			require.Equal(t, types.OrgRoleAdmin, req.Role)
			return &types.KBMemberView{UserID: userID, Role: req.Role, Source: types.KBMemberViewSourceMember}, nil
		},
	})
	rec := doKBMemberRequest(t, r, http.MethodPut, "/knowledge-bases/kb-1/members/member-1", map[string]any{
		"role": "admin",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	data := decodeKBMemberBody(t, rec)["data"].(map[string]any)
	require.Equal(t, "admin", data["role"])
}

func TestKBMemberHandlerUpdateMemberRoleErrors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantReason string
	}{
		{"missing", apprepo.ErrKBMemberNotFound, http.StatusNotFound, "member_not_found"},
		{"creator", service.ErrKBMemberCreatorProtected, http.StatusConflict, "creator_protected"},
		{"tenant cap", service.ErrKBMemberRoleExceedsTenantCap, http.StatusBadRequest, "role_exceeds_tenant_cap"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newKBMemberTestRouter(t, &stubKBMemberService{
				update: func(context.Context, string, string, *types.UpdateKBMemberRoleRequest) (*types.KBMemberView, error) { //nolint:lll
					return nil, tc.err
				},
			})
			rec := doKBMemberRequest(t, r, http.MethodPut, "/knowledge-bases/kb-1/members/member-1", map[string]any{
				"role": "admin",
			})
			require.Equal(t, tc.wantStatus, rec.Code, rec.Body.String())
			require.Equal(t, tc.wantReason, errorReason(t, decodeKBMemberBody(t, rec)))
		})
	}
}

func TestKBMemberHandlerRemoveMember(t *testing.T) {
	removed := ""
	r := newKBMemberTestRouter(t, &stubKBMemberService{
		remove: func(_ context.Context, kbID, userID string) error {
			require.Equal(t, "kb-1", kbID)
			removed = userID
			return nil
		},
	})
	rec := doKBMemberRequest(t, r, http.MethodDelete, "/knowledge-bases/kb-1/members/member-1", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "member-1", removed)
	require.Equal(t, true, decodeKBMemberBody(t, rec)["success"])
}

func TestKBMemberHandlerRemoveMemberErrors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantReason string
	}{
		{"missing", apprepo.ErrKBMemberNotFound, http.StatusNotFound, "member_not_found"},
		{"creator", service.ErrKBMemberCreatorProtected, http.StatusConflict, "creator_protected"},
		{"no authority", service.ErrKBMemberNoAuthority, http.StatusForbidden, "no_manage_authority"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newKBMemberTestRouter(t, &stubKBMemberService{
				remove: func(context.Context, string, string) error { return tc.err },
			})
			rec := doKBMemberRequest(t, r, http.MethodDelete, "/knowledge-bases/kb-1/members/member-1", nil)
			require.Equal(t, tc.wantStatus, rec.Code, rec.Body.String())
			require.Equal(t, tc.wantReason, errorReason(t, decodeKBMemberBody(t, rec)))
		})
	}
}

func TestKBMemberHandlerUpdateVisibility(t *testing.T) {
	r := newKBMemberTestRouter(t, &stubKBMemberService{
		visible: func(_ context.Context, kbID string, visibility types.KBVisibility) (*types.KnowledgeBase, []types.KBVisibilityWarning, error) { //nolint:lll
			require.Equal(t, "kb-1", kbID)
			require.Equal(t, types.KBVisibilityMembers, visibility)
			kb := &types.KnowledgeBase{ID: kbID, TenantID: 7, Visibility: types.KBVisibilityMembers}
			kb.MyKBRole = types.OrgRoleAdmin
			kb.MemberCount = 2
			return kb, []types.KBVisibilityWarning{
				{Reason: types.KBVisibilityWarningSharedAgentAllScope, AgentID: "agent-1"},
			}, nil
		},
	})
	rec := doKBMemberRequest(t, r, http.MethodPut, "/knowledge-bases/kb-1/visibility", map[string]any{
		"visibility": "members",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body := decodeKBMemberBody(t, rec)
	data := body["data"].(map[string]any)
	require.Equal(t, "members", data["visibility"])
	require.Equal(t, "admin", data["my_kb_role"])
	require.Equal(t, float64(2), data["member_count"])
	warnings := body["warnings"].([]any)
	require.Len(t, warnings, 1)
	require.Equal(t, "shared_agent_all_scope", warnings[0].(map[string]any)["reason"])
}

func TestKBMemberHandlerUpdateVisibilityValidation(t *testing.T) {
	r := newKBMemberTestRouter(t, &stubKBMemberService{
		visible: func(context.Context, string, types.KBVisibility) (*types.KnowledgeBase, []types.KBVisibilityWarning, error) { //nolint:lll
			t.Fatal("service must not be called for an invalid visibility")
			return nil, nil, nil
		},
	})
	for _, body := range []map[string]any{{}, {"visibility": "public"}, {"visibility": ""}} {
		rec := doKBMemberRequest(t, r, http.MethodPut, "/knowledge-bases/kb-1/visibility", body)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		require.Equal(t, "invalid_visibility", errorReason(t, decodeKBMemberBody(t, rec)))
	}
}

func TestKBMemberHandlerUpdateVisibilityConflicts(t *testing.T) {
	conflict := &service.KBVisibilityConflictError{
		Reasons: []string{"kb_shared_to_org", "shared_agent_conflict"},
		Refs: &types.KBSharedSurfaceRefs{
			OrgShares:    1,
			SharedAgents: []string{"agent-1"},
		},
	}
	r := newKBMemberTestRouter(t, &stubKBMemberService{
		visible: func(context.Context, string, types.KBVisibility) (*types.KnowledgeBase, []types.KBVisibilityWarning, error) { //nolint:lll
			return nil, nil, conflict
		},
	})
	rec := doKBMemberRequest(t, r, http.MethodPut, "/knowledge-bases/kb-1/visibility", map[string]any{
		"visibility": "members",
	})
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	body := decodeKBMemberBody(t, rec)
	require.Equal(t, "kb_shared_to_org", errorReason(t, body))
	errBody := body["error"].(map[string]any)
	details := errBody["details"].(map[string]any)
	reasons := details["reasons"].([]any)
	require.Len(t, reasons, 2)
	conflicts := details["conflicts"].(map[string]any)
	require.Equal(t, float64(1), conflicts["org_shares"])
	require.Equal(t, []any{"agent-1"}, conflicts["shared_agents"])
}

func TestKBMemberHandlerUpdateVisibilityErrors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantReason string
	}{
		{"no authority", service.ErrKBMemberNoAuthority, http.StatusForbidden, "no_manage_authority"},
		{"invalid visibility", service.ErrKBMemberInvalidVisibility, http.StatusBadRequest, "invalid_visibility"},
		{"probe failed", service.ErrKBVisibilityProbeFailed, http.StatusServiceUnavailable, ""},
		{"kb gone", apprepo.ErrKnowledgeBaseNotFound, http.StatusNotFound, "kb_not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newKBMemberTestRouter(t, &stubKBMemberService{
				visible: func(context.Context, string, types.KBVisibility) (*types.KnowledgeBase, []types.KBVisibilityWarning, error) { //nolint:lll
					return nil, nil, tc.err
				},
			})
			rec := doKBMemberRequest(t, r, http.MethodPut, "/knowledge-bases/kb-1/visibility", map[string]any{
				"visibility": "members",
			})
			require.Equal(t, tc.wantStatus, rec.Code, rec.Body.String())
			if tc.wantReason != "" {
				require.Equal(t, tc.wantReason, errorReason(t, decodeKBMemberBody(t, rec)))
			}
		})
	}
}
