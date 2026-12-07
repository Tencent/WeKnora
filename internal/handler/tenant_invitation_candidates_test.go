package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubCandidateService struct {
	listFn func(ctx context.Context, tenantID uint64, keyword string, page, pageSize int) ([]types.InvitationCandidate, int64, error)
}

func (s *stubCandidateService) List(
	ctx context.Context, tenantID uint64, keyword string, page, pageSize int,
) ([]types.InvitationCandidate, int64, error) {
	return s.listFn(ctx, tenantID, keyword, page, pageSize)
}

type batchTestUserSvc struct {
	interfaces.UserService
	byID    map[string]*types.User
	byEmail map[string]*types.User
	errByID map[string]error
}

func (s *batchTestUserSvc) GetUserByID(_ context.Context, id string) (*types.User, error) {
	if err, ok := s.errByID[id]; ok {
		return nil, err
	}
	u, ok := s.byID[id]
	if !ok {
		return nil, apprepo.ErrUserNotFound
	}
	return u, nil
}

func (s *batchTestUserSvc) GetUserByEmail(_ context.Context, email string) (*types.User, error) {
	u, ok := s.byEmail[email]
	if !ok {
		return nil, apprepo.ErrUserNotFound
	}
	return u, nil
}

func (s *batchTestUserSvc) UpdateUser(_ context.Context, _ *types.User) error {
	return nil
}

type batchTestInvitationSvc struct {
	interfaces.TenantInvitationService
	mu         sync.Mutex
	members    map[string]bool
	pending    map[string]uint64
	failOnce   map[string]bool
	nextID     uint64
	createSeen []string
}

func (s *batchTestInvitationSvc) Create(
	_ context.Context, tenantID uint64, userID string, role types.TenantRole, _ *string, _ string,
) (*types.TenantInvitation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.createSeen = append(s.createSeen, userID)
	if s.failOnce[userID] {
		delete(s.failOnce, userID)
		return nil, errors.New("transient store failure")
	}
	if s.members[userID] {
		return nil, service.ErrAlreadyMember
	}
	if _, exists := s.pending[userID]; exists {
		return nil, service.ErrPendingInvitationExists
	}
	s.nextID++
	s.pending[userID] = s.nextID
	return &types.TenantInvitation{
		ID:            s.nextID,
		TenantID:      tenantID,
		InviteeUserID: userID,
		Role:          role,
		Status:        types.TenantInvitationStatusPending,
	}, nil
}

func (s *batchTestInvitationSvc) MarkPendingAcceptedIfExists(_ context.Context, _ uint64, _ string) error {
	return nil
}

func newCandidateTestRouter(h *TenantInvitationHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), types.UserIDContextKey, "u-owner"))
	}, errorCapture())
	r.GET("/tenants/:id/invitation-candidates", h.ListInvitationCandidates)
	r.POST("/tenants/:id/invitations", h.CreateInvitation)
	r.POST("/tenants/:id/invitations/batch", h.CreateInvitationsBatch)
	return r
}

func TestListInvitationCandidates_HandlerContract(t *testing.T) {
	var gotTenant uint64
	var gotKeyword string
	var gotPage, gotSize int
	h := &TenantInvitationHandler{
		candidateService: &stubCandidateService{
			listFn: func(_ context.Context, tenantID uint64, keyword string, page, pageSize int) ([]types.InvitationCandidate, int64, error) {
				gotTenant, gotKeyword, gotPage, gotSize = tenantID, keyword, page, pageSize
				if keyword == strings.Repeat("a", 129) {
					return nil, 0, service.ErrInvitationCandidateKeywordTooLong
				}
				return []types.InvitationCandidate{
					{UserID: "u-2", Name: "李四", Username: "lisi", EmployeeNo: "002", Email: "lisi@corp.test", Status: types.InvitationCandidateStatusAvailable},
				}, 1, nil
			},
		},
	}
	r := newCandidateTestRouter(h)

	// Empty keyword lists candidates with private cache headers (page_size=100 clamped to 50).
	req := httptest.NewRequest(http.MethodGet, "/tenants/7/invitation-candidates?page=2&page_size=100", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "no-store, private", w.Header().Get("Cache-Control"))
	require.Equal(t, uint64(7), gotTenant)
	require.Equal(t, "", gotKeyword)
	require.Equal(t, 2, gotPage)
	require.Equal(t, service.InvitationCandidateMaxPageSize, gotSize)

	// Out-of-range page_size (> 100) returns 400 validation error.
	req = httptest.NewRequest(http.MethodGet, "/tenants/7/invitation-candidates?page_size=200", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Oversize q returns 400 validation error.
	req = httptest.NewRequest(http.MethodGet, "/tenants/7/invitation-candidates?q="+strings.Repeat("a", 129), nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCreateInvitation_UserIDAndLegacyEmailCompatibility(t *testing.T) {
	users := &batchTestUserSvc{
		byID: map[string]*types.User{
			"u-active":   {ID: "u-active", Username: "active", Email: "active@corp.test", IsActive: true},
			"u-disabled": {ID: "u-disabled", Username: "disabled", Email: "disabled@corp.test", IsActive: false},
		},
		byEmail: map[string]*types.User{
			"legacy@corp.test": {ID: "u-legacy", Username: "legacy", Email: "legacy@corp.test", IsActive: true},
		},
	}
	invites := &batchTestInvitationSvc{
		members: map[string]bool{},
		pending: map[string]uint64{},
	}
	h := &TenantInvitationHandler{
		invitationService: invites,
		userService:       users,
		systemSettingSvc:  &autoAcceptSettingSvc{enabled: false},
	}
	r := newCandidateTestRouter(h)

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/tenants/7/invitations", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// Legacy email path continues to work.
	w := post(`{"email":"legacy@corp.test","role":"contributor"}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	// New user_id path works.
	w = post(`{"user_id":"u-active","role":"viewer"}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	// Disabled user rejected on user_id path.
	w = post(`{"user_id":"u-disabled","role":"viewer"}`)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	// Missing user rejected with 404.
	w = post(`{"user_id":"u-missing","role":"viewer"}`)
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())

	// Both or neither identifier rejected with 400.
	w = post(`{"role":"viewer"}`)
	require.Equal(t, http.StatusBadRequest, w.Code)
	w = post(`{"email":"legacy@corp.test","user_id":"u-active","role":"viewer"}`)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCreateInvitationsBatch_MixedOutcomesRetryAndAutoAccept(t *testing.T) {
	users := &batchTestUserSvc{
		byID: map[string]*types.User{
			"u-ok":       {ID: "u-ok", Username: "ok", Email: "ok@corp.test", IsActive: true},
			"u-member":   {ID: "u-member", Username: "member", Email: "member@corp.test", IsActive: true},
			"u-pending":  {ID: "u-pending", Username: "pending", Email: "pending@corp.test", IsActive: true},
			"u-disabled": {ID: "u-disabled", Username: "disabled", Email: "disabled@corp.test", IsActive: false},
			"u-flaky":    {ID: "u-flaky", Username: "flaky", Email: "flaky@corp.test", IsActive: true},
		},
	}
	invites := &batchTestInvitationSvc{
		members:  map[string]bool{"u-member": true},
		pending:  map[string]uint64{"u-pending": 99},
		failOnce: map[string]bool{"u-flaky": true},
	}
	h := &TenantInvitationHandler{
		invitationService: invites,
		userService:       users,
		systemSettingSvc:  &autoAcceptSettingSvc{enabled: false},
	}
	r := newCandidateTestRouter(h)

	postBatch := func(ids []string) (int, struct {
		Success bool `json:"success"`
		Data    struct {
			Results    []types.InvitationBatchResult `json:"results"`
			Summary    types.InvitationBatchSummary  `json:"summary"`
			AutoAccept bool                          `json:"auto_accept"`
		} `json:"data"`
	}) {
		raw, _ := json.Marshal(map[string]any{"user_ids": ids, "role": "contributor"})
		req := httptest.NewRequest(http.MethodPost, "/tenants/7/invitations/batch", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out struct {
			Success bool `json:"success"`
			Data    struct {
				Results    []types.InvitationBatchResult `json:"results"`
				Summary    types.InvitationBatchSummary  `json:"summary"`
				AutoAccept bool                          `json:"auto_accept"`
			} `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	// Empty and >100 batches rejected with 400.
	code, _ := postBatch([]string{})
	require.Equal(t, http.StatusBadRequest, code)
	tooMany := make([]string, 101)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("u-%d", i)
	}
	code, _ = postBatch(tooMany)
	require.Equal(t, http.StatusBadRequest, code)

	// Mixed batch deduplicates u-ok and classifies every outcome.
	code, out := postBatch([]string{"u-ok", "u-ok", "u-member", "u-pending", "u-missing", "u-disabled", "u-flaky"})
	require.Equal(t, http.StatusOK, code)
	require.False(t, out.Data.AutoAccept)
	require.Equal(t, 6, out.Data.Summary.Total)
	require.Equal(t, 1, out.Data.Summary.Succeeded)
	require.Equal(t, 2, out.Data.Summary.Duplicate)
	require.Equal(t, 3, out.Data.Summary.Failed)

	byUser := map[string]types.InvitationBatchResult{}
	for _, item := range out.Data.Results {
		byUser[item.UserID] = item
	}
	require.Equal(t, types.InvitationBatchStatusInvited, byUser["u-ok"].Status)
	require.Equal(t, types.InvitationBatchStatusAlreadyMember, byUser["u-member"].Status)
	require.Equal(t, types.InvitationBatchStatusAlreadyInvited, byUser["u-pending"].Status)
	require.Equal(t, types.InvitationBatchStatusNotFound, byUser["u-missing"].Status)
	require.False(t, byUser["u-missing"].Retryable)
	require.Equal(t, types.InvitationBatchStatusIneligible, byUser["u-disabled"].Status)
	require.False(t, byUser["u-disabled"].Retryable)
	require.Equal(t, types.InvitationBatchStatusFailed, byUser["u-flaky"].Status)
	require.True(t, byUser["u-flaky"].Retryable)

	// Retry only the retryable failure.
	code, retryOut := postBatch([]string{"u-flaky"})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, 1, retryOut.Data.Summary.Succeeded)
	require.Equal(t, types.InvitationBatchStatusInvited, retryOut.Data.Results[0].Status)

	// Re-submitting u-ok is idempotent duplicate, not a second invite.
	code, dupOut := postBatch([]string{"u-ok"})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, types.InvitationBatchStatusAlreadyInvited, dupOut.Data.Results[0].Status)

	// Auto-accept mode adds directly and maps ErrMembershipAlreadyExists.
	hAuto := &TenantInvitationHandler{
		invitationService: invites,
		userService:       users,
		memberService: &autoAcceptMemberSvc{
			addErr: nil,
		},
		systemSettingSvc: &autoAcceptSettingSvc{enabled: true},
	}
	rAuto := newCandidateTestRouter(hAuto)
	raw, _ := json.Marshal(map[string]any{"user_ids": []string{"u-ok", "u-disabled"}, "role": "contributor"})
	req := httptest.NewRequest(http.MethodPost, "/tenants/7/invitations/batch", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	rAuto.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	var autoResp struct {
		Data struct {
			Results    []types.InvitationBatchResult `json:"results"`
			AutoAccept bool                          `json:"auto_accept"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &autoResp))
	require.True(t, autoResp.Data.AutoAccept)
	require.Equal(t, types.InvitationBatchStatusAdded, autoResp.Data.Results[0].Status)
	require.Equal(t, types.InvitationBatchStatusIneligible, autoResp.Data.Results[1].Status)
}

func TestCreateInvitationsBatch_ConcurrentSameUserOnlySucceedsOnce(t *testing.T) {
	users := &batchTestUserSvc{
		byID: map[string]*types.User{
			"u-race": {ID: "u-race", Username: "race", Email: "race@corp.test", IsActive: true},
		},
	}
	invites := &batchTestInvitationSvc{
		members: map[string]bool{},
		pending: map[string]uint64{},
	}
	h := &TenantInvitationHandler{
		invitationService: invites,
		userService:       users,
		systemSettingSvc:  &autoAcceptSettingSvc{enabled: false},
	}
	r := newCandidateTestRouter(h)

	const workers = 6
	var wg sync.WaitGroup
	statuses := make([]string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/tenants/7/invitations/batch", bytes.NewBufferString(`{"user_ids":["u-race"],"role":"contributor"}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			var out struct {
				Data struct {
					Results []types.InvitationBatchResult `json:"results"`
				} `json:"data"`
			}
			_ = json.Unmarshal(w.Body.Bytes(), &out)
			if len(out.Data.Results) == 1 {
				statuses[idx] = out.Data.Results[0].Status
			}
		}(i)
	}
	wg.Wait()

	invitedCount, dupCount := 0, 0
	for _, st := range statuses {
		switch st {
		case types.InvitationBatchStatusInvited:
			invitedCount++
		case types.InvitationBatchStatusAlreadyInvited:
			dupCount++
		default:
			t.Fatalf("unexpected concurrent status: %q", st)
		}
	}
	require.Equal(t, 1, invitedCount)
	require.Equal(t, workers-1, dupCount)
}
