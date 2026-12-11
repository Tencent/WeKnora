package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type privateDenialLookup struct{ err error }

func (l privateDenialLookup) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return nil, l.err
}

func (l privateDenialLookup) GetKnowledgeBaseAccessMetadata(context.Context, string) (*types.KnowledgeBase, error) {
	return nil, l.err
}

// The private repository guard can reject a read before ResolveKB sees a row.
// A known owner denial must stay a permission response; a real lookup failure
// must remain unavailable, and neither may disclose the underlying message.
func TestRequireKBAccessKnownPrivateDenial(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, role := range []types.OrgMemberRole{types.OrgRoleViewer, types.OrgRoleEditor} {
		for _, enabled := range []bool{true, false} {
			for _, tc := range []struct {
				name string
				err  error
				want int
			}{
				{"private-owner", types.ErrPrivateKnowledgeBase, http.StatusForbidden},
				{
					"wrapped-private-owner",
					fmt.Errorf("lookup: %w", types.ErrPrivateKnowledgeBase), http.StatusForbidden,
				},
				{"database-failure", errors.New("synthetic database unavailable"), http.StatusServiceUnavailable},
			} {
				t.Run(fmt.Sprintf("%s/rbac=%t/%s", role, enabled, tc.name), func(t *testing.T) {
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Params = gin.Params{{Key: "id", Value: "private-kb"}}
					req := httptest.NewRequest(http.MethodGet, "/", nil)
					ctx := context.WithValue(req.Context(), types.TenantIDContextKey, uint64(1))
					c.Request = req.WithContext(ctx)
					RequireKBAccess(
						KBIDFromParam("id"), role, privateDenialLookup{tc.err}, nil, nil, cfgRBAC(enabled),
					)(c)
					require.True(t, c.IsAborted())
					require.NotEmpty(t, c.Errors)
					var public *apperrors.AppError
					require.ErrorAs(t, c.Errors.Last().Err, &public)
					require.Equal(t, tc.want, public.HTTPCode)
					require.NotContains(t, public.Message, tc.err.Error())
				})
			}
		}
	}
}
