package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type transferHandlerKnowledge struct {
	interfaces.KnowledgeService
	document *types.Knowledge
	progress *types.KnowledgeMoveProgress
}

func (*transferHandlerKnowledge) SaveKBCloneProgress(context.Context, *types.KBCloneProgress) error {
	return nil
}

func (s *transferHandlerKnowledge) SaveKnowledgeMoveProgress(_ context.Context, p *types.KnowledgeMoveProgress) error {
	s.progress = p
	return nil
}

func (s *transferHandlerKnowledge) GetKnowledgeMoveProgress(_ context.Context, id string) (*types.KnowledgeMoveProgress, error) {
	if s.progress == nil || s.progress.TaskID != id {
		return nil, errors.NewNotFoundError("move task not found")
	}
	return s.progress, nil
}

func (s *transferHandlerKnowledge) GetKnowledgeByID(_ context.Context, id string) (*types.Knowledge, error) {
	if s.document != nil {
		return s.document, nil
	}
	return &types.Knowledge{
		ID:              id,
		TenantID:        7,
		KnowledgeBaseID: "source",
		ParseStatus:     types.ParseStatusCompleted,
	}, nil
}

func transferHandlerRouter(scope *types.TenantAPIKeyScope) *gin.Engine {
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		ctx := types.WithCaller(
			c.Request.Context(),
			types.Caller{TenantID: 7, UserID: "user", Role: types.TenantRoleContributor},
		)
		ctx = types.WithExecutionTenant(ctx, 7)
		if scope != nil {
			ctx = types.WithTenantAPIKeyScope(ctx, *scope)
		}
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	return r
}

func transferHandlerConfig() *config.Config {
	enabled := true
	return &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enabled}}
}

func transferHandlerKB() *stubKBService {
	return &stubKBService{get: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{ID: id, TenantID: 7, CreatorID: "user"}, nil
	}}
}

func transferRequest(r *gin.Engine, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/transfer", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestCopyAdmissionReservesDestinationAndPreservesCreator(t *testing.T) {
	q := &documentDeleteEnqueuer{}
	h := &KnowledgeBaseHandler{
		cfg:              transferHandlerConfig(),
		service:          transferHandlerKB(),
		knowledgeService: &transferHandlerKnowledge{},
		asynqClient:      q,
	}
	r := transferHandlerRouter(nil)
	r.POST("/transfer", h.CopyKnowledgeBase)
	w := transferRequest(r, `{"source_id":"source"}`)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NotNil(t, q.task)
	var payload types.KBClonePayload
	require.NoError(t, json.Unmarshal(q.task.Payload(), &payload))
	require.NotEmpty(t, payload.TargetID)
	require.NotEqual(t, "source", payload.TargetID)
	require.True(t, payload.CreateTarget)
	require.Equal(t, "user", payload.CreatorID)
	require.Equal(t, uint64(7), payload.TenantID)
	require.Contains(t, w.Body.String(), payload.TargetID)
}

func TestCopyAdmissionRequiresExistingDestinationOwnership(t *testing.T) {
	q := &documentDeleteEnqueuer{}
	kb := &stubKBService{get: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{ID: id, TenantID: 7, CreatorID: "someone-else"}, nil
	}}
	h := &KnowledgeBaseHandler{
		cfg:              transferHandlerConfig(),
		service:          kb,
		knowledgeService: &transferHandlerKnowledge{},
		asynqClient:      q,
	}
	r := transferHandlerRouter(nil)
	r.POST("/transfer", h.CopyKnowledgeBase)
	w := transferRequest(r, `{"source_id":"source","target_id":"target"}`)
	require.Equal(t, 403, w.Code, w.Body.String())
	require.Nil(t, q.task)
}

func TestCopyAdmissionKeepsManageCapabilityForNewDestination(t *testing.T) {
	for _, capability := range []string{"manage_kbs", "ingest"} {
		t.Run(capability, func(t *testing.T) {
			q := &documentDeleteEnqueuer{}
			h := &KnowledgeBaseHandler{
				cfg:              transferHandlerConfig(),
				service:          transferHandlerKB(),
				knowledgeService: &transferHandlerKnowledge{},
				asynqClient:      q,
			}
			r := transferHandlerRouter(
				&types.TenantAPIKeyScope{
					Capabilities:     types.StringArray{capability},
					KnowledgeBaseIDs: types.StringArray{"source"},
				},
			)
			r.POST("/transfer", h.CopyKnowledgeBase)
			w := transferRequest(r, `{"source_id":"source"}`)
			if capability == "manage_kbs" {
				require.Equal(t, 200, w.Code, w.Body.String())
				require.NotNil(t, q.task)
			} else {
				require.Equal(t, 403, w.Code, w.Body.String())
				require.Nil(t, q.task)
			}
		})
	}
}

func TestMoveAdmissionDeduplicatesIDsAndRequiresBothKBs(t *testing.T) {
	for _, both := range []bool{true, false} {
		ids := types.StringArray{"source"}
		if both {
			ids = append(ids, "target")
		}
		q := &documentDeleteEnqueuer{}
		h := &KnowledgeHandler{
			cfg:         transferHandlerConfig(),
			kbService:   transferHandlerKB(),
			kgService:   &transferHandlerKnowledge{},
			asynqClient: q,
		}
		r := transferHandlerRouter(
			&types.TenantAPIKeyScope{Capabilities: types.StringArray{"ingest"}, KnowledgeBaseIDs: ids},
		)
		r.POST("/transfer", h.MoveKnowledge)
		w := transferRequest(
			r,
			`{"source_kb_id":"source","target_kb_id":"target","knowledge_ids":["doc","doc"],"mode":"reuse_vectors"}`,
		)
		if !both {
			require.Equal(t, 403, w.Code, w.Body.String())
			require.Nil(t, q.task)
			continue
		}
		require.Equal(t, 200, w.Code, w.Body.String())
		var payload types.KnowledgeMovePayload
		require.NoError(t, json.Unmarshal(q.task.Payload(), &payload))
		require.Equal(t, []string{"doc"}, payload.KnowledgeIDs)
	}
}

func TestMoveReceiptSurvivesACompletedMoveAndRejectsStaleVersions(t *testing.T) {
	version := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	k := &transferHandlerKnowledge{document: &types.Knowledge{
		ID: "doc", TenantID: 7, KnowledgeBaseID: "source", UpdatedAt: version, ParseStatus: types.ParseStatusCompleted,
	}}
	q := &documentDeleteEnqueuer{}
	h := &KnowledgeHandler{cfg: transferHandlerConfig(), kbService: transferHandlerKB(), kgService: k, asynqClient: q}
	r := transferHandlerRouter(nil)
	r.POST("/transfer", h.MoveKnowledge)
	body := `{"source_kb_id":"source","target_kb_id":"target","knowledge_ids":["doc"],"mode":"reuse_vectors",` +
		`"request_id":"1796168167000-movefirst","source_version":"2026-12-02T00:00:00Z"}`
	first := transferRequest(r, body)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.NotNil(t, q.task)

	k.document.KnowledgeBaseID = "target"
	k.document.UpdatedAt = version.Add(time.Second)
	k.progress.Status = types.KBCloneStatusCompleted
	q.task = nil
	replay := transferRequest(r, body)
	require.Equal(t, http.StatusOK, replay.Code, replay.Body.String())
	require.JSONEq(t, first.Body.String(), replay.Body.String())
	require.Nil(t, q.task)

	stale := transferRequest(r, strings.Replace(body, "movefirst", "othertask", 1))
	require.Equal(t, http.StatusConflict, stale.Code, stale.Body.String())
	require.Nil(t, q.task)
}
