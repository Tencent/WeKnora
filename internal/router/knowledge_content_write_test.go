package router

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type contentWriteKB struct {
	interfaces.KnowledgeBaseService
	kb *types.KnowledgeBase
}

func (s *contentWriteKB) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

type contentWriteKnowledge struct {
	interfaces.KnowledgeService
	t      *testing.T
	kb     *types.KnowledgeBase
	actors []string
}

func (s *contentWriteKnowledge) CreateKnowledgeFromFile(ctx context.Context, kbID string,
	file *multipart.FileHeader, _ map[string]string, _ *bool, name string, _ []string,
	_ string, _ *types.KnowledgeProcessOverrides,
) (*types.Knowledge, error) {
	require.NoError(s.t, access.RequireKBWrite(ctx, s.kb))
	require.Equal(s.t, s.kb.ID, kbID)
	s.actors = append(s.actors, types.CallerFromContext(ctx).UserID)
	return &types.Knowledge{ID: "uploaded", KnowledgeBaseID: kbID, FileName: file.Filename}, nil
}

// These requests use the registered production routes and real middleware and
// handler. Only persistence/parsing is stubbed; this is not parser acceptance.
func TestKnowledgeContentWriteHTTPMatrix(t *testing.T) {
	for _, tt := range []struct {
		name             string
		role             types.TenantRole
		creator, private string
		tenant           uint64
		share            types.OrgMemberRole
		want             int
	}{
		{"editor noncreator", types.TenantRoleContributor, "someone-else", "", 1, "", 200},
		{"editor creator", types.TenantRoleContributor, "actor", "", 1, "", 200},
		{"viewer noncreator", types.TenantRoleViewer, "someone-else", "", 1, "", 403},
		{"demoted creator", types.TenantRoleViewer, "actor", "", 1, "", 403},
		{"unshared other space", types.TenantRoleContributor, "actor", "", 2, "", 403},
		{"shared editor", types.TenantRoleContributor, "other", "", 2, types.OrgRoleEditor, 200},
		{"shared viewer", types.TenantRoleContributor, "other", "", 2, types.OrgRoleViewer, 403},
		{"private nonowner admin", types.TenantRoleAdmin, "actor", "private-owner", 1, "", 403},
		{"private owner editor", types.TenantRoleContributor, "actor", "actor", 1, "", 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			on := true
			cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &on}}
			kb := &contentWriteKB{kb: &types.KnowledgeBase{ID: "kb", TenantID: tt.tenant, CreatorID: tt.creator, PrivateOwnerID: tt.private}}
			kg := &contentWriteKnowledge{t: t, kb: kb.kb}
			var shares interfaces.KBShareService
			if tt.share != "" {
				shares = &downloadKBShareStub{permission: tt.share, source: tt.tenant}
			}
			h := handler.NewKnowledgeHandler(cfg, kg, kb, shares, nil, nil, nil, nil, nil, nil, nil)
			g := &rbacGuards{cfg: cfg, kbService: kb, kbShareService: shares,
				kbCreator: func(*gin.Context) (string, error) { return kb.kb.CreatorID, nil },
			}
			r := gin.New()
			r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
				ctx := types.WithCaller(c.Request.Context(), types.Caller{TenantID: 1, UserID: "actor", Role: tt.role})
				c.Request = c.Request.WithContext(ctx)
				c.Next()
			})
			RegisterKnowledgeRoutes(r.Group("/api/v1"), h, g)
			probe := httptest.NewRecorder()
			r.ServeHTTP(probe, httptest.NewRequest("GET", "/api/v1/knowledge-bases/kb/knowledge/content-write-access", nil))
			require.Equal(t, tt.want, probe.Code, probe.Body.String())
			for _, name := range []string{"sample.pdf", "sample.docx", "sample.md", "sample.xlsx"} {
				for _, folder := range []string{"", "business/nested/"} {
					var body bytes.Buffer
					w := multipart.NewWriter(&body)
					part, err := w.CreateFormFile("file", name)
					require.NoError(t, err)
					_, err = part.Write([]byte("authorization-fixture"))
					require.NoError(t, err)
					require.NoError(t, w.WriteField("fileName", folder+name))
					require.NoError(t, w.Close())
					req := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-bases/kb/knowledge/file", &body)
					req.Header.Set("Content-Type", w.FormDataContentType())
					rec := httptest.NewRecorder()
					r.ServeHTTP(rec, req)
					require.Equal(t, tt.want, rec.Code, rec.Body.String())
				}
			}
			if tt.want == 200 {
				require.Equal(t, []string{"actor", "actor", "actor", "actor", "actor", "actor", "actor", "actor"}, kg.actors)
				if tt.creator != "actor" && tt.role == types.TenantRoleContributor {
					// Content admission does not authorize the retained folder deletion policy.
					denied := httptest.NewRecorder()
					r.ServeHTTP(denied, httptest.NewRequest("DELETE", "/api/v1/knowledge-bases/kb/knowledge/folders/empty", nil))
					require.Equal(t, 403, denied.Code, denied.Body.String())
				}
				// A previously admitted page/queue does not carry a durable write grant.
				tt.role = types.TenantRoleViewer
				denied := httptest.NewRecorder()
				r.ServeHTTP(denied, httptest.NewRequest("POST", "/api/v1/knowledge-bases/kb/knowledge/file", nil))
				require.Equal(t, 403, denied.Code, denied.Body.String())
				require.Len(t, kg.actors, 8, "revoked caller must not reach file persistence")
			} else {
				require.Empty(t, kg.actors)
			}
		})
	}
}
