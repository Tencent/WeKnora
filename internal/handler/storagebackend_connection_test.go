package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type connectionTestRepo struct {
	interfaces.StorageBackendRepository
	backend *types.StorageBackend
}

func (r *connectionTestRepo) GetByID(_ context.Context, tenantID uint64, id string) (*types.StorageBackend, error) {
	if tenantID != r.backend.TenantID || id != r.backend.ID {
		return nil, nil
	}
	return r.backend, nil
}

type connectionTestService struct {
	interfaces.StorageBackendService
	tested *types.StorageBackend
}

func (s *connectionTestService) Test(_ context.Context, backend *types.StorageBackend) error {
	candidate := *backend
	s.tested = &candidate
	return nil
}

func TestStorageBackendConnectionUsesEditedConfig(t *testing.T) {
	for _, mode := range []string{
		"saved", "empty body", "new credentials", "masked secret", "different location", "other tenant", "invalid JSON",
	} {
		t.Run(mode, func(t *testing.T) {
			stored := &types.StorageBackend{
				ID: "backend", TenantID: 7, Name: "Documents", Provider: "s3",
				Config: types.StorageBackendConfig{
					Endpoint: "https://storage.example.com", Region: "region", BucketName: "documents",
					AccessKeyID: "old-key", SecretAccessKey: "old-secret",
				},
			}
			original := *stored
			config := stored.Config
			config.AccessKeyID, config.SecretAccessKey = "new-key", "new-secret"
			if mode == "masked secret" {
				config.SecretAccessKey = types.RedactedSecretPlaceholder
			}
			if mode == "different location" {
				config.Endpoint = "https://different.example.com"
			}
			payload, err := json.Marshal(map[string]interface{}{"config": config})
			require.NoError(t, err)
			body := string(payload)
			switch mode {
			case "saved":
				body = "{}"
			case "empty body":
				body = ""
			case "invalid JSON":
				body = "{"
			}
			service := &connectionTestService{}
			handler := NewStorageBackendHandler(&connectionTestRepo{backend: stored}, service)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(
				http.MethodPost, "/storage-backends/backend/test", strings.NewReader(body))
			ctx.Params = gin.Params{{Key: "id", Value: "backend"}}
			tenantID := uint64(7)
			if mode == "other tenant" {
				tenantID = 8
			}
			ctx.Set(types.TenantIDContextKey.String(), tenantID)
			handler.TestByID(ctx)
			require.Equal(t, original, *stored, "testing must never mutate the saved configuration")
			if mode == "different location" || mode == "other tenant" || mode == "invalid JSON" {
				require.NotEmpty(t, ctx.Errors)
				require.Nil(t, service.tested)
				return
			}
			require.Empty(t, ctx.Errors)
			require.NotNil(t, service.tested)
			expected := config
			switch mode {
			case "saved", "empty body":
				expected = original.Config
			case "masked secret":
				expected.SecretAccessKey = original.Config.SecretAccessKey
			}
			require.Equal(t, expected, service.tested.Config)
		})
	}
}
