package router

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const memberTestResource = "resource://AbCdEfGhIjKlMnOpQrStUv"
const memberTestPhysical = "local://42/exports/shared.png"

type testMemberFilePolicy struct{}

func (testMemberFilePolicy) CheckMemberKB(_ context.Context, kbID string, caller types.Caller) (types.OrgMemberRole, bool, error) {
	if kbID != "protected" {
		return "", false, nil
	}
	if caller.UserID == "recipient" {
		return types.OrgRoleViewer, true, nil
	}
	return "", true, nil
}

type testMemberFileBindings struct {
	*stubResourceCatalog
	t *testing.T
}

func (b testMemberFileBindings) GetMessageFileBindings(_ context.Context, owner uint64, ref, messageID string) (*types.MessageFileBindings, error) {
	b.t.Helper()
	require.Empty(b.t, messageID)
	require.EqualValues(b.t, 42, owner)
	origins := &types.MessageFileBindings{}
	switch ref {
	case memberTestResource, memberTestPhysical:
		origins.KnowledgeBaseIDs = []string{"protected"}
	case "local://42/exports/legacy.png":
		origins.KnowledgeBaseIDs = []string{"legacy"}
	}
	return origins, nil
}

func TestMemberRawAndEmbedFileOrigins(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("STORAGE_TYPE", "local")
	t.Setenv("LOCAL_STORAGE_BASE_DIR", t.TempDir())
	catalog := testMemberFileBindings{
		t:                   t,
		stubResourceCatalog: &stubResourceCatalog{resource: &types.StoredResource{TenantID: 42, PhysicalPath: memberTestPhysical}},
	}
	policy := memberFilePolicy{lookup: testMemberFilePolicy{}, bindings: catalog}
	server := gin.New()
	opened := 0
	storage := &stubFileService{getFile: func(_ context.Context, _ string) (io.ReadCloser, error) {
		opened++
		return io.NopCloser(strings.NewReader("file")), nil
	}}
	serveFilesWithResources(server, storage, nil, catalog, policy)
	server.GET("/embed/files", newFileServeHandler(storage, nil, catalog, policy, false))
	for _, tc := range []struct {
		path, ref, user string
		status          int
	}{
		{"/files", memberTestResource, "outsider", http.StatusForbidden},
		{"/files", memberTestPhysical, "outsider", http.StatusForbidden},
		{"/files", "local://42//exports/shared.png", "outsider", http.StatusForbidden},
		{"/files", memberTestResource, "recipient", http.StatusOK},
		{"/embed/files", memberTestPhysical, "recipient", http.StatusForbidden},
		{"/embed/files", "local://42/exports/legacy.png", "", http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path+"?file_path="+url.QueryEscape(tc.ref), nil)
		ctx := context.WithValue(req.Context(), types.TenantInfoContextKey, &types.Tenant{ID: 42})
		ctx = types.WithCaller(ctx, types.Caller{TenantID: 42, UserID: tc.user, Role: types.TenantRoleAdmin})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, req.WithContext(ctx))
		require.Equal(t, tc.status, response.Code, response.Body.String())
		require.Contains(t, response.Header().Get("Cache-Control"), "no-store")
	}
	require.Equal(t, 2, opened)
}

func TestMemberSignedFileChecksCurrentOriginsForGetAndHead(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("SYSTEM_AES_KEY", "weknora-test-aes-key-32bytes!!!")
	baseDir := t.TempDir()
	physical := writeTestFile(t, baseDir, "42/exports/shared.png", "private")
	legacy := writeTestFile(t, baseDir, "42/exports/legacy.png", "legacy")
	tenant := &types.Tenant{ID: 42, StorageEngineConfig: &types.StorageEngineConfig{
		DefaultProvider: "local", Local: &types.LocalEngineConfig{},
	}}
	tenants := &stubTenantService{get: func(context.Context, uint64) (*types.Tenant, error) { return tenant, nil }}
	server := gin.New()
	h := presignedFileHandlerWithPolicy(tenants, baseDir, nil,
		memberFilePolicy{lookup: testMemberFilePolicy{}, bindings: testMemberFileBindings{t: t}})
	server.GET("/api/v1/files/presigned", h)
	server.HEAD("/api/v1/files/presigned", h)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, invalid := range []string{"local://42//exports/shared.png", filepath.Join(baseDir, "42/exports/shared.png")} {
			_, err := secutils.SignFileURL("https://example.test", invalid, 42, time.Hour)
			require.Error(t, err)
		}

		for _, path := range []string{physical, legacy} {
			signatureURL, err := secutils.SignFileURL("https://example.test", path, 42, time.Hour)
			require.NoError(t, err)
			parsed, err := url.Parse(signatureURL)
			require.NoError(t, err)
			response := httptest.NewRecorder()
			server.ServeHTTP(response, httptest.NewRequest(method, parsed.RequestURI(), nil))
			if path != legacy {
				require.Equal(t, http.StatusForbidden, response.Code)
			} else {
				require.Equal(t, http.StatusOK, response.Code)
				require.Contains(t, response.Header().Get("Cache-Control"), "no-store")
			}
		}
	}
}
