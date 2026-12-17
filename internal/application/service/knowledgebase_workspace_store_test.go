package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// workspaceStoreRegistry answers the optional workspace-store resolver; embedding
// fakeRegistry keeps it a complete RetrieveEngineRegistry.
type workspaceStoreRegistry struct {
	fakeRegistry
	svc interfaces.RetrieveEngineService
	ok  bool
	err error
}

func (r *workspaceStoreRegistry) WorkspaceStoreEngine(
	context.Context, uint64,
) (interfaces.RetrieveEngineService, bool, error) {
	return r.svc, r.ok, r.err
}

// An unbound KB must be rejected at creation time when its workspace's store
// cannot host the retrieval index; otherwise every search would fail later,
// after documents had already been ingested.
func TestValidateWorkspaceStoreRetrieval(t *testing.T) {
	engine := &mockEngineService{}
	outage := errors.New("connection refused")

	cases := map[string]struct {
		registry interfaces.RetrieveEngineRegistry
		wantCode apperrors.ErrorCode
		wantHint string
	}{
		"store hosts the index":  {&workspaceStoreRegistry{ok: true, svc: engine}, 0, ""},
		"workspace has no store": {&workspaceStoreRegistry{}, 0, ""},
		"registry cannot host":   {&fakeRegistry{}, 0, ""},
		"store lacks retrieval schema": {
			&workspaceStoreRegistry{err: retriever.ErrWorkspaceStoreIndexMissing},
			apperrors.ErrVectorStoreBindingInvalid, "检索索引",
		},
		"store unreachable": {
			&workspaceStoreRegistry{err: outage},
			apperrors.ErrVectorStoreUnavailable, "",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			svc := &knowledgeBaseService{retrieveEngine: tc.registry}
			err := svc.validateWorkspaceStoreRetrieval(context.Background(), 7)
			if tc.wantCode == 0 {
				require.NoError(t, err)
				return
			}
			app, ok := apperrors.IsAppError(err)
			require.True(t, ok, "expected AppError, got %T", err)
			require.Equal(t, tc.wantCode, app.Code)
			if tc.wantHint != "" {
				require.Contains(t, app.Message, tc.wantHint)
			}
		})
	}
}
