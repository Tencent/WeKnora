package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type captureReceiptListService struct {
	interfaces.KnowledgeService
	filter            types.KnowledgeListFilter
	userID            string
	receiptBase       string
	receiptID         string
	destinationTenant uint64
}

func (s *captureReceiptListService) ListPagedKnowledgeByKnowledgeBaseID(
	ctx context.Context, _ string, page *types.Pagination, filter types.KnowledgeListFilter,
) (*types.PageResult, error) {
	s.filter = filter
	s.userID = types.CaptureUploadUserID(ctx)
	return types.NewPageResult(0, page, []*types.Knowledge{}), nil
}

func (s *captureReceiptListService) CaptureUploadKnowledgeID(ctx context.Context, kbID, uploadID string) (string, error) {
	s.userID = types.CaptureUploadUserID(ctx)
	s.receiptBase, s.receiptID = kbID, uploadID
	if uploadID == "upload-123" {
		return "moved-doc", nil
	}
	return "", nil
}

func (s *captureReceiptListService) GetKnowledgeByIDOnly(_ context.Context, id string) (*types.Knowledge, error) {
	return &types.Knowledge{ID: id, TenantID: s.destinationTenant, KnowledgeBaseID: "destination"}, nil
}

func TestCaptureUploadReceiptListUsesAuthenticatedCaller(t *testing.T) {
	knowledge := &captureReceiptListService{}
	h := &KnowledgeHandler{kgService: knowledge, kbService: &stubKBService{
		get: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: id, TenantID: 7}, nil
		},
	}}
	r := documentHandlerRouter()
	r.GET("/knowledge-bases/:id/knowledge", func(c *gin.Context) {
		ctx := types.WithPrincipal(c.Request.Context(), types.Principal{Type: c.GetHeader("Test-Principal"), ID: "caller"})
		c.Request = c.Request.WithContext(ctx)
	}, h.ListKnowledge)
	request := func(query, principal string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb/knowledge"+query, nil)
		req.Header.Set("Test-Principal", principal)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	w := request("?capture_upload_id=upload-123&user_id=someone-else", types.PrincipalWebUser)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "caller", knowledge.userID)
	require.Equal(t, "upload-123", knowledge.filter.CaptureUploadID)
	var response map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.JSONEq(t, `"upload-123"`, string(response[types.CaptureUploadIDKey]))
	require.JSONEq(t, `[]`, string(response["data"]))

	w = request("?capture_upload_id=contains%20spaces", types.PrincipalWebUser)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	w = request("?capture_upload_id=upload-123", types.PrincipalAPITenant)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	w = request("", types.PrincipalWebUser)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), types.CaptureUploadIDKey)
}

func TestCaptureUploadReceiptFollowsMoveOnlyWithDestinationAccess(t *testing.T) {
	knowledge := &captureReceiptListService{destinationTenant: 7}
	h := &KnowledgeHandler{kgService: knowledge, kbService: &stubKBService{
		get: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
			return &types.KnowledgeBase{ID: id, TenantID: 7}, nil
		},
	}}
	r := documentHandlerRouter()
	r.GET("/knowledge-bases/:id/knowledge", func(c *gin.Context) {
		ctx := types.WithPrincipal(c.Request.Context(), types.Principal{Type: types.PrincipalWebUser, ID: "caller"})
		c.Request = c.Request.WithContext(ctx)
	}, h.ListKnowledge)
	lookup := func(uploadID string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet,
			"/knowledge-bases/original/knowledge?follow_capture_move=true&user_id=someone-else&capture_upload_id="+uploadID, nil))
		return w
	}

	w := lookup("upload-123")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "caller", knowledge.userID)
	require.Equal(t, "original", knowledge.receiptBase)
	require.Equal(t, "upload-123", knowledge.receiptID)
	var response struct {
		UploadID string             `json:"capture_upload_id"`
		Data     []*types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.Equal(t, "upload-123", response.UploadID)
	require.Len(t, response.Data, 1)
	require.Equal(t, "moved-doc", response.Data[0].ID)
	require.Equal(t, "destination", response.Data[0].KnowledgeBaseID)

	w = lookup("no-receipt")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"data":[]`)

	knowledge.destinationTenant = 8
	w = lookup("upload-123")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), "moved-doc")
	require.NotContains(t, w.Body.String(), "destination")
}

func TestCaptureUploadReceiptRouteUsesCurrentDocumentGrant(t *testing.T) {
	knowledge := &captureReceiptListService{destinationTenant: 7}
	h := &KnowledgeHandler{kgService: knowledge, kbService: &stubKBService{
		get: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
			t.Fatalf("receipt must not load the original knowledge base: %s", id)
			return nil, nil
		},
	}}
	router := documentHandlerRouter()
	router.GET("/knowledge-bases/:id/knowledge/receipts/:upload_id", func(c *gin.Context) {
		ctx := types.WithPrincipal(c.Request.Context(), types.Principal{
			Type: c.GetHeader("Test-Principal"), ID: "issuer",
		})
		c.Request = c.Request.WithContext(ctx)
	}, h.GetCaptureUploadReceipt)
	lookup := func(uploadID, principal string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/deleted-source/knowledge/receipts/"+uploadID, nil)
		req.Header.Set("Test-Principal", principal)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	allowed := lookup("upload-123", types.PrincipalWebUser)
	require.Equal(t, http.StatusOK, allowed.Code, allowed.Body.String())
	require.Contains(t, allowed.Body.String(), "moved-doc")
	require.Equal(t, "deleted-source", knowledge.receiptBase)
	require.Equal(t, "issuer", knowledge.userID)

	knowledge.destinationTenant = 8
	denied := lookup("upload-123", types.PrincipalWebUser)
	require.Equal(t, http.StatusForbidden, denied.Code, denied.Body.String())
	require.NotContains(t, denied.Body.String(), "moved-doc")

	empty := lookup("unwritten", types.PrincipalWebUser)
	require.Equal(t, http.StatusOK, empty.Code, empty.Body.String())
	require.Contains(t, empty.Body.String(), `"data":[]`)

	require.Equal(t, http.StatusBadRequest, lookup("bad%20id", types.PrincipalWebUser).Code)
	require.Equal(t, http.StatusForbidden, lookup("upload-123", types.PrincipalAPITenant).Code)
}
