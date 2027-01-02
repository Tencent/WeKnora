package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type roleUpgradeOrgService struct {
	interfaces.OrganizationService
	err error
}

func (s *roleUpgradeOrgService) RequestRoleUpgrade(
	context.Context, string, string, uint64, types.OrgMemberRole, string,
) (*types.OrganizationJoinRequest, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &types.OrganizationJoinRequest{ID: "request", Status: types.JoinRequestStatusPending}, nil
}

func TestRequestRoleUpgradeErrorMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name    string
		err     error
		status  int
		code    apperrors.ErrorCode
		message string
	}{
		{
			"already admin", service.ErrAlreadyAdmin, http.StatusBadRequest,
			apperrors.ErrValidation, "You are already an admin",
		},
		{
			"not a member", service.ErrTenantNotInOrg, http.StatusBadRequest,
			apperrors.ErrValidation, "You are not a member of this organization",
		},
		{
			"wrapped not a member", fmt.Errorf("role upgrade: %w", service.ErrTenantNotInOrg), http.StatusBadRequest,
			apperrors.ErrValidation, "You are not a member of this organization",
		},
		{
			"same or lower role", service.ErrCannotUpgradeToSameRole, http.StatusBadRequest,
			apperrors.ErrValidation, "Cannot request upgrade to same or lower role",
		},
		{
			"pending request", service.ErrPendingRequestExists, http.StatusBadRequest,
			apperrors.ErrValidation, "You already have a pending upgrade request",
		},
		{
			"unexpected error", errors.New("database unavailable"), http.StatusInternalServerError,
			apperrors.ErrInternalServer, "Failed to submit upgrade request",
		},
		{"success", nil, http.StatusOK, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &OrganizationHandler{orgService: &roleUpgradeOrgService{err: tc.err}}
			router := gin.New()
			router.Use(middleware.ErrorHandler())
			router.Use(func(c *gin.Context) {
				c.Set(types.UserIDContextKey.String(), "user")
				c.Set(types.TenantIDContextKey.String(), uint64(7))
				c.Next()
			})
			router.POST("/organizations/:id/request-upgrade", h.RequestRoleUpgrade)
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(
				http.MethodPost, "/organizations/org/request-upgrade", strings.NewReader(`{"requested_role":"editor"}`),
			)
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(recorder, request)

			require.Equal(t, tc.status, recorder.Code, recorder.Body.String())
			var response struct {
				Success bool                           `json:"success"`
				Error   *apperrors.AppError            `json:"error"`
				Data    *types.OrganizationJoinRequest `json:"data"`
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
			if tc.err == nil {
				require.True(t, response.Success)
				require.Nil(t, response.Error)
				require.NotNil(t, response.Data)
				require.Equal(t, "request", response.Data.ID)
				require.Equal(t, types.JoinRequestStatusPending, response.Data.Status)
				return
			}
			require.False(t, response.Success)
			require.NotNil(t, response.Error)
			require.Equal(t, tc.code, response.Error.Code)
			require.Equal(t, tc.message, response.Error.Message)
		})
	}
}
