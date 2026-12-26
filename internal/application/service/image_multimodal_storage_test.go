package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/hibiken/asynq"
	"github.com/minio/minio-go/v7"
	"github.com/stretchr/testify/require"
)

type imageStorageReader struct {
	interfaces.FileService
	open func(context.Context) (io.ReadCloser, error)
}

func (r imageStorageReader) GetFile(ctx context.Context, _ string) (io.ReadCloser, error) {
	return r.open(ctx)
}

func TestImageMultimodalHandleStorageReadFailure(t *testing.T) {
	// GetObject returns a lazy reader; the SDK interprets these responses on Read.
	minioOpen := func(t *testing.T, status int, body string) func(context.Context) (io.ReadCloser, error) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/images/gone.png" {
				t.Errorf("unexpected storage request: %s %s", r.Method, r.URL)
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(server.Close)
		client, err := minio.New(strings.TrimPrefix(server.URL, "http://"), &minio.Options{
			Region: "us-east-1", MaxRetries: 1,
		})
		require.NoError(t, err)
		return func(ctx context.Context) (io.ReadCloser, error) {
			return client.GetObject(ctx, "images", "gone.png", minio.GetObjectOptions{})
		}
	}
	const missingKey = "<Error><Code>NoSuchKey</Code></Error>"
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		openErr    error
		terminal   bool
		resolution string
	}{
		{name: "missing MinIO object", status: 404, body: missingKey, terminal: true},
		{name: "missing MinIO bucket", status: 404, body: "<Error><Code>NoSuchBucket</Code></Error>", terminal: true},
		{name: "workspace resolution failed", status: 404, body: missingKey, resolution: "resolver error"},
		{name: "tenant lookup failed", status: 404, body: missingKey, resolution: "tenant error"},
		{name: "resource lookup failed", status: 404, body: missingKey, resolution: "catalog error"},
		{name: "unbound resource", status: 404, body: missingKey, resolution: "unbound"},
		{name: "unscoped provider URL", status: 404, body: missingKey, resolution: "provider URL"},
		{name: "backend-scoped URL", status: 404, body: missingKey, resolution: "scoped URL", terminal: true},
		{name: "empty 404", status: 404},
		{name: "proxy 404", status: 404, body: "<html>Not Found</html>"},
		{name: "generic storage 404", status: 404, body: "<Error><Code>NotFound</Code></Error>"},
		{name: "denied", status: 403, body: "<Error><Code>AccessDenied</Code></Error>"},
		{name: "retryable server error", status: 503, body: "<Error><Code>ServiceUnavailable</Code></Error>"},
		{name: "mismatched status", status: 503, body: missingKey},
		{name: "unidentified filesystem error", openErr: os.ErrNotExist},
		{name: "other SDK", openErr: &s3types.NoSuchKey{}},
		{name: "cancelled", openErr: context.Canceled},
		{name: "timeout", openErr: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open := func(context.Context) (io.ReadCloser, error) { return nil, tc.openErr }
			if tc.openErr == nil {
				open = minioOpen(t, tc.status, tc.body)
			}
			payload := liteImagePayload(t.Name(), 0)
			payload.ImageURL = types.BuildResourcePath(strings.Repeat("a", types.ResourceHandleLength))
			liteMultimodalSet(useLiteCounter(t, payload.KnowledgeID), 1)
			model := &attrsFakeVLM{}
			enqueuer := &orphanTaskEnqueuer{}
			tenantRepo := &kbDeleteTenantRepoStub{
				tenants: map[uint64]*types.Tenant{payload.TenantID: {ID: payload.TenantID}},
			}
			backendID := "workspace-minio"
			switch tc.resolution {
			case "unbound":
				backendID = ""
			case "provider URL":
				backendID = ""
				payload.ImageURL = "minio://images/gone.png"
			case "scoped URL":
				payload.ImageURL = types.BuildStorageBackendPath(backendID, "minio://images/gone.png")
			}
			catalog := &fakeBindCatalog{resources: map[string]*types.StoredResource{
				payload.ImageURL: {StorageBackendID: backendID, Provider: "minio"},
			}}
			var readFrom string
			reader := func(source string) imageStorageReader {
				return imageStorageReader{open: func(ctx context.Context) (io.ReadCloser, error) {
					readFrom = source
					return open(ctx)
				}}
			}
			resolved := reader("resolved")
			resolver := &multiBackendResolverStub{backends: map[string]interfaces.FileService{backendID: resolved}}
			wantSource := "resolved"
			switch tc.resolution {
			case "resolver error":
				resolver.resolveErr = map[string]error{backendID: context.DeadlineExceeded}
				wantSource = "fallback"
			case "tenant error":
				tenantRepo.getErrByID = map[uint64]error{payload.TenantID: context.DeadlineExceeded}
				wantSource = "fallback"
			case "catalog error":
				catalog.resources = nil
				resolver.backends = map[string]interfaces.FileService{"": resolved}
			}
			s := ImageMultimodalService{
				fileSvc:         reader("fallback"),
				tenantRepo:      tenantRepo,
				storageResolver: resolver,
				resourceCatalog: catalog,
				kbService: resolveVLMTestKnowledgeBaseService{kb: &types.KnowledgeBase{
					VLMConfig: types.VLMConfig{Enabled: true, ModelID: "test"},
				}},
				modelService: &resolveVLMTestModelService{models: map[string]vlm.VLM{"test": model}},
				taskEnqueuer: enqueuer,
			}
			ctx := types.WithTaskRetryMetadata(context.Background(), 0, 3)
			err := s.Handle(ctx, imageMultimodalTask(t, payload))
			require.Equal(t, wantSource, readFrom)
			require.Error(t, err)
			require.Empty(t, model.calls)
			if tc.terminal {
				require.ErrorIs(t, err, asynq.SkipRetry)
				require.Len(t, postProcessPayloads(t, enqueuer.enqueued), 1)
			} else {
				require.NotErrorIs(t, err, asynq.SkipRetry)
				require.Empty(t, enqueuer.enqueued)
				n, ok := liteCounter(payload.KnowledgeID)
				require.True(t, ok)
				require.EqualValues(t, 1, n)

				// A retryable read failure still settles the last slot on exhaustion.
				final := types.WithTaskRetryMetadata(context.Background(), 3, 3)
				err = s.Handle(final, imageMultimodalTask(t, payload))
				require.Error(t, err)
				require.NotErrorIs(t, err, asynq.SkipRetry)
				require.Len(t, postProcessPayloads(t, enqueuer.enqueued), 1)
				require.Empty(t, model.calls)
			}
		})
	}
}
