package router

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type memberDocumentShares struct {
	interfaces.KBShareService
	memberMode bool
	permission types.OrgMemberRole
}

func (s memberDocumentShares) CheckMemberKB(
	_ context.Context, kbID string, caller types.Caller,
) (types.OrgMemberRole, bool, error) {
	if kbID != "kb" {
		return "", false, nil
	}
	permission := s.permission
	if permission == types.OrgRoleEditor && !caller.Role.HasPermission(types.TenantRoleContributor) {
		permission = types.OrgRoleViewer
	}
	return permission, s.memberMode, nil
}

func (s memberDocumentShares) CheckTenantKBPermission(
	_ context.Context, _ string, _ uint64, _ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	return s.permission, s.permission.IsValid(), nil
}

type memberDocumentKBs struct {
	interfaces.KnowledgeBaseService
	*stubWikiKBLookup
}

func (s memberDocumentKBs) GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	return s.stubWikiKBLookup.GetKnowledgeBaseByID(ctx, id)
}

type memberDocumentKnowledge struct {
	interfaces.KnowledgeService
	*downloadKnowledgeLookup
	writeCtx context.Context
}

func (s *memberDocumentKnowledge) GetKnowledgeByIDOnly(ctx context.Context, id string) (*types.Knowledge, error) {
	return s.downloadKnowledgeLookup.GetKnowledgeByIDOnly(ctx, id)
}

func (s *memberDocumentKnowledge) GetKnowledgeByID(_ context.Context, _ string) (*types.Knowledge, error) {
	return s.knowledge, nil
}

func (s *memberDocumentKnowledge) CreateKnowledgeFromFile(
	ctx context.Context, _ string, _ *multipart.FileHeader, _ map[string]string, _ *bool,
	_ string, _ []string, _ string, _ *types.KnowledgeProcessOverrides,
) (*types.Knowledge, error) {
	s.writeCtx = ctx
	return s.knowledge, nil
}

func (s *memberDocumentKnowledge) CreateKnowledgeFromURL(
	ctx context.Context, _, _, _ string, _ string, _ *bool, _ string,
	_ []string, _ string, _ *types.KnowledgeProcessOverrides,
) (*types.Knowledge, error) {
	s.writeCtx = ctx
	return s.knowledge, nil
}

func (s *memberDocumentKnowledge) CreateKnowledgeFromManual(
	ctx context.Context, _ string, _ *types.ManualKnowledgePayload, _ string,
) (*types.Knowledge, error) {
	s.writeCtx = ctx
	return s.knowledge, nil
}

func (s *memberDocumentKnowledge) UpdateKnowledge(ctx context.Context, _ *types.Knowledge) error {
	s.writeCtx = ctx
	return nil
}

func (s *memberDocumentKnowledge) UpdateManualKnowledge(
	ctx context.Context, _ string, _ *types.ManualKnowledgePayload,
) (*types.Knowledge, error) {
	s.writeCtx = ctx
	return s.knowledge, nil
}

func (s *memberDocumentKnowledge) WithDocumentWriteTenantInfo(
	ctx context.Context, kb *types.KnowledgeBase,
) (context.Context, error) {
	if err := access.RequireKBWrite(ctx, kb); err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: kb.TenantID}), nil
}

func (s *memberDocumentKnowledge) ReparseKnowledge(
	ctx context.Context, _ string, _ *types.KnowledgeProcessOverrides,
) (*types.Knowledge, error) {
	s.writeCtx = ctx
	return s.knowledge, nil
}

func TestMemberDocumentWriteRoutes(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "documents.example")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)

	gin.SetMode(gin.TestMode)

	type endpoint struct {
		method, path, body string
		status             int
	}
	documentWrites := []endpoint{
		{http.MethodPost, "/knowledge-bases/kb/knowledge/file", "", http.StatusOK},
		{http.MethodPost, "/knowledge-bases/kb/knowledge/url", `{"url":"https://documents.example/article"}`, http.StatusCreated},
		{http.MethodPost, "/knowledge-bases/kb/knowledge/manual", `{"content":"Note"}`, http.StatusOK},
		{http.MethodPut, "/knowledge/doc", `{"title":"Updated"}`, http.StatusOK},
		{http.MethodPut, "/knowledge/manual/doc", `{"content":"Updated"}`, http.StatusOK},
		{http.MethodPost, "/knowledge/doc/reparse", "", http.StatusOK},
	}
	restricted := []endpoint{
		{http.MethodDelete, "/knowledge/doc", "", http.StatusForbidden},
		{http.MethodPost, "/knowledge/doc/cancel-parse", "", http.StatusForbidden},
		{http.MethodDelete, "/knowledge-bases/kb/knowledge", "", http.StatusForbidden},
		{http.MethodPut, "/knowledge-bases/kb", "", http.StatusForbidden},
		{http.MethodPut, "/initialization/config/kb", "", http.StatusForbidden},
		{http.MethodPost, "/initialization/initialize/kb", "", http.StatusForbidden},
		{http.MethodPost, "/knowledge-bases/kb/rebuild-index", "", http.StatusForbidden},
		{http.MethodPut, "/chunks/doc/chunk", "", http.StatusForbidden},
		{http.MethodDelete, "/knowledge-bases/kb/faq/entries", "", http.StatusForbidden},
		{http.MethodPost, "/knowledge-bases/kb/tags", "", http.StatusForbidden},
		{http.MethodPost, "/knowledge/batch-delete", `{"kb_id":"kb","ids":["doc"]}`, http.StatusForbidden},
		{http.MethodPost, "/knowledge/batch-reparse", `{"kb_id":"kb","ids":["doc"]}`, http.StatusForbidden},
		{http.MethodPost, "/knowledge/folder", `{"kb_id":"kb","knowledge_ids":["doc"]}`, http.StatusForbidden},
		{http.MethodPost, "/knowledge/move", `{"source_kb_id":"kb","target_kb_id":"other","knowledge_ids":["doc"],"mode":"reparse"}`, http.StatusForbidden},
		{http.MethodPost, "/knowledge/move", `{"source_kb_id":"other","target_kb_id":"kb","knowledge_ids":["doc"],"mode":"reparse"}`, http.StatusForbidden},
		{http.MethodPut, "/knowledge/tags", `{"kb_id":"kb","updates":{"doc":[]}}`, http.StatusForbidden},
		{http.MethodPut, "/knowledge/tags", `{"updates":{"doc":[]}}`, http.StatusForbidden},
	}

	cases := []struct {
		name       string
		caller     types.Caller
		shares     memberDocumentShares
		enforce    bool
		endpoints  []endpoint
		allowWrite bool
	}{
		{"member editor cross workspace", types.Caller{TenantID: 1, UserID: "member", Role: types.TenantRoleContributor}, memberDocumentShares{memberMode: true, permission: types.OrgRoleEditor}, true, documentWrites, true},
		{"member editor same workspace", types.Caller{TenantID: 7, UserID: "member", Role: types.TenantRoleContributor}, memberDocumentShares{memberMode: true, permission: types.OrgRoleEditor}, true, documentWrites, true},
		{"member viewer", types.Caller{TenantID: 1, UserID: "member", Role: types.TenantRoleAdmin}, memberDocumentShares{memberMode: true, permission: types.OrgRoleViewer}, true, documentWrites, false},
		{"member editor capped by viewer with RBAC off", types.Caller{TenantID: 1, UserID: "member", Role: types.TenantRoleViewer}, memberDocumentShares{memberMode: true, permission: types.OrgRoleEditor}, false, documentWrites, false},
		{"member editor cannot use generic writes with RBAC off", types.Caller{TenantID: 7, UserID: "member", Role: types.TenantRoleAdmin}, memberDocumentShares{memberMode: true, permission: types.OrgRoleEditor}, false, restricted, false},
		{"member owner", types.Caller{TenantID: 7, UserID: "owner", Role: types.TenantRoleContributor}, memberDocumentShares{memberMode: true, permission: types.OrgRoleAdmin}, true, documentWrites, true},
		{"workspace creator", types.Caller{TenantID: 7, UserID: "owner", Role: types.TenantRoleContributor}, memberDocumentShares{}, true, documentWrites, true},
		{"workspace noncreator", types.Caller{TenantID: 7, UserID: "other", Role: types.TenantRoleContributor}, memberDocumentShares{}, true, documentWrites, false},
		{"org editor", types.Caller{TenantID: 1, UserID: "org-editor", Role: types.TenantRoleContributor}, memberDocumentShares{permission: types.OrgRoleEditor}, true, documentWrites, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kb := &types.KnowledgeBase{ID: "kb", TenantID: 7, CreatorID: "owner", MemberSharingEnabled: tc.shares.memberMode}
			kbs := memberDocumentKBs{stubWikiKBLookup: &stubWikiKBLookup{kbs: map[string]*types.KnowledgeBase{
				"kb": kb, "other": {ID: "other", TenantID: kb.TenantID},
			}}}
			docs := &memberDocumentKnowledge{downloadKnowledgeLookup: &downloadKnowledgeLookup{
				knowledge: &types.Knowledge{ID: "doc", TenantID: 7, KnowledgeBaseID: kb.ID},
			}}
			cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &tc.enforce}}
			h := handler.NewKnowledgeHandler(cfg, docs, kbs, tc.shares, nil, nil, nil, nil, nil, nil, nil)
			creator := func(c *gin.Context) (string, error) {
				tenantID, _ := types.TenantIDFromContext(c.Request.Context())
				require.Equal(t, tc.caller.TenantID, tenantID)
				if tenantID != kb.TenantID {
					return "", middleware.ErrResourceNotFound
				}
				return kb.CreatorID, nil
			}
			g := &rbacGuards{
				cfg: cfg, kbService: kbs, kbShareService: tc.shares, knowledgeService: docs,
				kbCreator: creator, knowledgeKBCreator: creator, kbCreatorFromKbIDParam: creator, chunkKBCreator: creator,
			}
			engine := gin.New()
			engine.Use(middleware.ErrorHandler(), func(c *gin.Context) {
				ctx := types.WithExecutionTenant(types.WithCaller(c.Request.Context(), tc.caller), tc.caller.TenantID)
				ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: tc.caller.TenantID})
				c.Request = c.Request.WithContext(ctx)
				c.Set(types.TenantIDContextKey.String(), tc.caller.TenantID)
				c.Next()
			})
			v1 := engine.Group("/api/v1")
			RegisterKnowledgeRoutes(v1, h, g)
			RegisterKnowledgeBaseRoutes(v1, &handler.KnowledgeBaseHandler{}, g)
			RegisterInitializationRoutes(v1, &handler.InitializationHandler{}, g)
			RegisterChunkRoutes(v1, &handler.ChunkHandler{}, g)
			RegisterFAQRoutes(v1, &handler.FAQHandler{}, g)
			RegisterKnowledgeTagRoutes(v1, &handler.TagHandler{}, g)

			for _, ep := range tc.endpoints {
				t.Run(ep.method+" "+ep.path+" "+ep.body, func(t *testing.T) {
					docs.writeCtx = nil
					req := httptest.NewRequest(ep.method, "/api/v1"+ep.path, strings.NewReader(ep.body))
					req.Header.Set("Content-Type", "application/json")
					if strings.HasSuffix(ep.path, "/file") {
						var body bytes.Buffer
						form := multipart.NewWriter(&body)
						part, err := form.CreateFormFile("file", "example.txt")
						require.NoError(t, err)
						_, err = part.Write([]byte("example"))
						require.NoError(t, err)
						require.NoError(t, form.Close())
						req = httptest.NewRequest(ep.method, "/api/v1"+ep.path, &body)
						req.Header.Set("Content-Type", form.FormDataContentType())
					}
					rec := httptest.NewRecorder()
					engine.ServeHTTP(rec, req)
					if !tc.allowWrite {
						require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
						require.Nil(t, docs.writeCtx)
						return
					}
					require.Equal(t, ep.status, rec.Code, rec.Body.String())
					require.NotNil(t, docs.writeCtx)
					require.Equal(t, tc.caller, types.CallerFromContext(docs.writeCtx))
					require.Equal(t, kb.TenantID, types.MustTenantIDFromContext(docs.writeCtx))
					require.NoError(t, access.RequireKBWrite(docs.writeCtx, kb))
					if strings.HasPrefix(ep.path, "/knowledge/") {
						tenant, ok := types.TenantInfoFromContext(docs.writeCtx)
						require.True(t, ok)
						require.Equal(t, kb.TenantID, tenant.ID)
					}
				})
			}
		})
	}
}
