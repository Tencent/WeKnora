package tools

import (
	"context"
	"io"
	"testing"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type dataAnalysisStorageResolver struct {
	interfaces.StorageBackendResolver
	service interfaces.FileService
	calls   int
}

func (r *dataAnalysisStorageResolver) ResolveFileService(
	_ context.Context, _ *types.Tenant, _, _, _ string,
) (interfaces.FileService, string, error) {
	r.calls++
	return r.service, "local", nil
}

func TestDataAnalysisRemoteStorageFailureIsLoud(t *testing.T) {
	// Regression test for #4212: a file stored in minio with no usable
	// minio config used to fall back to the local driver, which then
	// failed with a misleading "no such file" under /data/files/minio:/...
	// It must now fail loudly naming the remote provider.
	ctx := context.WithValue(context.Background(), types.TenantInfoContextKey, &types.Tenant{ID: 7})

	newTool := func(kb *types.KnowledgeBase) *DataAnalysisTool {
		return NewDataAnalysisTool(
			&stubKnowledgeBaseService{kb: kb},
			nil, nil, filesvc.NewLocalFileService(t.TempDir(), ""), nil, "storage-test", nil,
		)
	}

	t.Run("kb provider minio without tenant config errors", func(t *testing.T) {
		tool := newTool(&types.KnowledgeBase{
			ID: "kb", TenantID: 7,
			StorageProviderConfig: &types.StorageProviderConfig{Provider: "minio"},
		})
		knowledge := &types.Knowledge{ID: "doc", KnowledgeBaseID: "kb", FilePath: "minio://weknora/10000/doc.xls"}
		_, err := tool.resolveFileServiceForKnowledge(ctx, knowledge)
		require.Error(t, err)
		require.Contains(t, err.Error(), "minio")
		require.Contains(t, err.Error(), "not local storage")
	})

	t.Run("provider inferred from file path errors", func(t *testing.T) {
		tool := newTool(&types.KnowledgeBase{ID: "kb", TenantID: 7})
		knowledge := &types.Knowledge{ID: "doc", KnowledgeBaseID: "kb", FilePath: "minio://weknora/10000/doc.xls"}
		_, err := tool.resolveFileServiceForKnowledge(ctx, knowledge)
		require.Error(t, err)
		require.Contains(t, err.Error(), "minio")
	})

	t.Run("local file still falls back to the default service", func(t *testing.T) {
		tool := newTool(&types.KnowledgeBase{ID: "kb", TenantID: 7})
		knowledge := &types.Knowledge{ID: "doc", KnowledgeBaseID: "kb", FilePath: "local://data.csv"}
		svc, err := tool.resolveFileServiceForKnowledge(ctx, knowledge)
		require.NoError(t, err)
		require.NotNil(t, svc)
	})
}

func TestDataAnalysisResolvesWorkspaceStorage(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		name := "workspace_default"
		if explicit {
			name = "explicit_backend"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			backendID := "workspace-storage"
			workspaceFiles := filesvc.NewLocalFileService(t.TempDir(), "")
			filePath, err := workspaceFiles.SaveBytes(ctx, []byte("amount\n42\n"), 7, "data.csv", false)
			require.NoError(t, err)
			if explicit {
				filePath = "storage://" + backendID + "/" + filePath
			}
			resolver := &dataAnalysisStorageResolver{
				service: filesvc.NewBackendScopedFileService(backendID, workspaceFiles),
			}
			tool := NewDataAnalysisTool(
				&stubKnowledgeBaseService{kb: &types.KnowledgeBase{ID: "kb", TenantID: 7}},
				nil, nil, filesvc.NewLocalFileService(t.TempDir(), ""), nil, "storage-test", resolver,
			)
			ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{
				ID: 7, DefaultStorageBackendID: &backendID,
			})
			knowledge := &types.Knowledge{ID: "document", KnowledgeBaseID: "kb", FilePath: filePath}
			fileSvc, err := tool.resolveFileServiceForKnowledge(ctx, knowledge)
			require.NoError(t, err)
			reader, err := fileSvc.GetFile(ctx, filePath)
			require.NoError(t, err)
			defer func() { _ = reader.Close() }()
			data, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.Equal(t, "amount\n42\n", string(data))
			require.Equal(t, 1, resolver.calls)
		})
	}
}
