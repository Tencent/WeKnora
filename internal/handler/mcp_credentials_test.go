package handler

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type credentialTestService struct {
	interfaces.MCPServiceService
	err error
}

func (s credentialTestService) UpdateMCPCredentials(
	context.Context, uint64, string, *string, *string, *string,
) (*types.MCPService, error) {
	return &types.MCPService{AuthConfig: &types.MCPAuthConfig{APIKey: "stored-secret"}}, s.err
}

func (s credentialTestService) ClearMCPCredential(context.Context, uint64, string, string) error {
	return s.err
}

func TestMCPCredentialRequestsUseTheSameOwnershipChecks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
	}{
		{"workspace", nil, http.StatusOK},
		{"built-in", types.ErrMCPServiceBuiltin, http.StatusForbidden},
		{"missing", types.ErrMCPServiceNotFound, http.StatusNotFound},
		{"storage failure", errors.New("internal storage diagnostic"), http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := credentialTestService{err: tc.err}
			router := mcpMutationRouter(svc)
			h := NewMCPCredentialsHandler(svc)
			router.PUT("/mcp-services/:id/credentials", h.Put)
			router.DELETE("/mcp-services/:id/credentials/:field", h.DeleteField)

			for _, body := range []string{`{}`, `{"api_key":"replacement"}`} {
				w := mcpMutationRequest(t, router, http.MethodPut, "/mcp-services/svc/credentials", body)
				require.Equal(t, tc.status, w.Code, w.Body.String())
				require.NotContains(t, w.Body.String(), "stored-secret")
				require.NotContains(t, w.Body.String(), "internal storage diagnostic")
				if tc.err == nil {
					require.Contains(t, w.Body.String(), `"configured":true`)
				} else {
					require.NotContains(t, w.Body.String(), "configured")
				}
			}
			deleteStatus := tc.status
			if tc.err == nil {
				deleteStatus = http.StatusNoContent
			}
			w := mcpMutationRequest(t, router, http.MethodDelete, "/mcp-services/svc/credentials/api_key", "")
			require.Equal(t, deleteStatus, w.Code, w.Body.String())
			require.NotContains(t, w.Body.String(), "internal storage diagnostic")
		})
	}
}
