package session

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type purgeMessageService struct {
	interfaces.MessageService
	page  *types.ArtifactPurgePage
	err   error
	after types.ArtifactPurgeCursor
	live  bool
}

func (s *purgeMessageService) HasLiveArtifactReferences(context.Context, ...string) (bool, error) {
	return s.live, nil
}

func (s *purgeMessageService) PrepareDeletedEmbedArtifacts(
	_ context.Context, _ string, after types.ArtifactPurgeCursor,
) (*types.ArtifactPurgePage, error) {
	s.after = after
	return s.page, s.err
}

type purgeFiles struct {
	deletingFileService
	err error
}

type purgeCatalog struct {
	deleteCatalogStub
	err error
}

func (s *purgeCatalog) ResolvePath(context.Context, string) (string, *types.StoredResource, error) {
	return "", nil, s.err
}

func TestPurgeArtifactBlobDistinguishesMissingResourcesFromCatalogOutages(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{{service.ErrResourceNotFound, "retained"}, {errors.New("database unavailable"), "failed"}} {
		h := &Handler{resourceCatalog: &purgeCatalog{err: tc.err}}
		outcome := h.purgeArtifactBlob(context.Background(), 42, types.ArtifactPurgeCandidate{
			ArtifactBlobRef: types.ArtifactBlobRef{
				URL: types.BuildResourcePath(strings.Repeat("a", types.ResourceHandleLength)),
			},
		})
		require.Equal(t, tc.want, outcome)
	}
}

func (f *purgeFiles) DeleteFile(_ context.Context, path string) error {
	f.deleted = append(f.deleted, path)
	return f.err
}

func TestPurgeArtifactBlobRequiresBothReferenceGuardsAndVerifiedTenant(t *testing.T) {
	ref := types.BuildResourcePath(strings.Repeat("a", types.ResourceHandleLength))
	for _, tc := range []struct {
		name       string
		tenantID   uint64
		remaining  int64
		canDelete  bool
		releaseErr error
		storageErr error
		liveAlias  bool
		want       string
		deletes    int
	}{
		{name: "unreferenced", tenantID: 42, canDelete: true, want: "removed", deletes: 1},
		{name: "knowledge binding", tenantID: 42, canDelete: true, remaining: 1, want: "retained"},
		{name: "fork row", tenantID: 42, canDelete: false, want: "retained"},
		{name: "legacy provider alias", tenantID: 42, canDelete: true, liveAlias: true, want: "retained"},
		{name: "wrong tenant", tenantID: 7, canDelete: true, want: "retained"},
		{name: "release failure", tenantID: 42, canDelete: true, releaseErr: errors.New("offline"), want: "failed"},
		{
			name: "storage failure", tenantID: 42, canDelete: true,
			storageErr: errors.New("offline"), want: "failed", deletes: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog := &deleteCatalogStub{
				resource:  &types.StoredResource{TenantID: tc.tenantID, PhysicalPath: "local://report.pptx"},
				remaining: tc.remaining, releaseErr: tc.releaseErr,
			}
			files := &purgeFiles{err: tc.storageErr}
			h := &Handler{
				resourceCatalog: catalog, fileService: files, messageService: &purgeMessageService{live: tc.liveAlias},
			}
			got := h.purgeArtifactBlob(context.Background(), 42, types.ArtifactPurgeCandidate{
				ArtifactBlobRef: types.ArtifactBlobRef{URL: ref, MessageIDs: []string{"m1", "m2"}},
				CanDelete:       tc.canDelete,
			})
			require.Equal(t, tc.want, got)
			require.Len(t, files.deleted, tc.deletes)
			if tc.tenantID != 42 {
				require.Empty(t, catalog.released, "verify ownership before changing bindings")
			}
			if !tc.canDelete {
				require.Len(t, catalog.released, 2, "release deleted-owner bindings even when a fork retains bytes")
			}
		})
	}
}

func TestPurgeArtifactBlobKeepsLegacyPathsAndMissingCatalog(t *testing.T) {
	files := &purgeFiles{}
	h := &Handler{fileService: files}
	require.Equal(t, "retained", h.purgeArtifactBlob(context.Background(), 42, types.ArtifactPurgeCandidate{
		ArtifactBlobRef: types.ArtifactBlobRef{URL: "local://42/report.pptx"}, CanDelete: true,
	}))
	require.Empty(t, files.deleted)
}

func TestPurgeDeletedSessionArtifactsReportsRetryAndHidesStoragePaths(t *testing.T) {
	ref := types.BuildResourcePath(strings.Repeat("a", types.ResourceHandleLength))
	svc := &purgeMessageService{page: &types.ArtifactPurgePage{
		Scanned: 2, Next: &types.ArtifactPurgeCursor{MessageID: "m2", Position: 1},
		Candidates: []types.ArtifactPurgeCandidate{{
			ArtifactBlobRef: types.ArtifactBlobRef{URL: ref, MessageIDs: []string{"m1"}}, CanDelete: true,
		}},
	}}
	h := &Handler{
		messageService: svc, fileService: &purgeFiles{err: errors.New("bucket unavailable")},
		resourceCatalog: &deleteCatalogStub{
			resource: &types.StoredResource{TenantID: 42, PhysicalPath: "local://secret"},
		},
	}
	r := newArtifactDeleteRouter(h)
	r.DELETE("/sessions/:id/artifacts", h.PurgeDeletedSessionArtifacts)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/sessions/s/artifacts", nil)
	req = req.WithContext(context.WithValue(req.Context(), types.TenantRoleContextKey, types.TenantRoleAdmin))
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Data struct {
			Failed      int    `json:"failed"`
			NextCursor  string `json:"next_cursor"`
			RetryCursor string `json:"retry_cursor"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, 1, body.Data.Failed)
	require.Contains(t, w.Body.String(), `"retry_cursor":""`)
	require.NotEmpty(t, body.Data.NextCursor)
	require.NotContains(t, w.Body.String(), "resource://")
	require.NotContains(t, w.Body.String(), "secret")
}

func TestPurgeDeletedSessionArtifactsRejectsMalformedCursor(t *testing.T) {
	h := &Handler{}
	r := newArtifactDeleteRouter(h)
	r.DELETE("/sessions/:id/artifacts", h.PurgeDeletedSessionArtifacts)
	for _, cursor := range []string{"!", base64.RawURLEncoding.EncodeToString([]byte(`{"position":-1}`))} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodDelete, "/sessions/s/artifacts?after="+cursor, nil)
		req = req.WithContext(context.WithValue(req.Context(), types.TenantRoleContextKey, types.TenantRoleAdmin))
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
	}
}

func TestPurgeDeletedSessionArtifactsRequiresAdminWithoutRBACMiddleware(t *testing.T) {
	h := &Handler{}
	r := newArtifactDeleteRouter(h)
	r.DELETE("/sessions/:id/artifacts", h.PurgeDeletedSessionArtifacts)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/sessions/s/artifacts", nil))
	require.Equal(t, http.StatusForbidden, w.Code)
}

func TestPolicyEndpointRejectsCompatibilityAdmin(t *testing.T) {
	h := &Handler{}
	r := newArtifactDeleteRouter(h)
	r.Handle(http.MethodDelete, "/sessions/s/artifacts", h.PurgeDeletedSessionArtifacts)
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, Role: types.TenantRoleAdmin})
	ctx = context.WithValue(ctx, types.TenantRoleTrustedContextKey, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/sessions/s/artifacts", nil).WithContext(ctx))
	require.Equal(t, http.StatusForbidden, w.Code)
}
