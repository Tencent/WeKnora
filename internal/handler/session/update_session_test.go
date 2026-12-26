package session

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type sessionUpdateStore struct {
	interfaces.SessionService
	session   *types.Session
	lookupErr error
	writes    int
}

func (s *sessionUpdateStore) GetSession(context.Context, string) (*types.Session, error) {
	if s.lookupErr != nil {
		return nil, s.lookupErr
	}
	stored := *s.session
	return &stored, nil
}

func (s *sessionUpdateStore) UpdateSession(_ context.Context, value *types.Session) error {
	s.writes++
	s.session.Title, s.session.Description = value.Title, value.Description
	return nil
}

func requestSessionUpdate(t *testing.T, store *sessionUpdateStore, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Request = c.Request.WithContext(types.WithCaller(c.Request.Context(),
			types.Caller{TenantID: 7, UserID: "owner", Role: types.TenantRoleAdmin}))
	})
	h := &Handler{sessionService: store}
	r.PUT("/sessions/:id", h.UpdateSession)
	req := httptest.NewRequest(http.MethodPut, "/sessions/session", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestUpdateSessionPreservesOmittedFields(t *testing.T) {
	for _, tc := range []struct {
		name        string
		body        string
		title       string
		description string
	}{
		{"title only", `{"title":"Renamed"}`, "Renamed", "Original description"},
		{"description only", `{"description":"Revised"}`, "Original title", "Revised"},
		{"empty object", `{}`, "Original title", "Original description"},
		{"both fields", `{"title":"Renamed","description":"Revised"}`, "Renamed", "Revised"},
		{"explicit empty title", `{"title":""}`, "", "Original description"},
		{"explicit empty description", `{"description":""}`, "Original title", ""},
		{"explicit clear", `{"title":"","description":""}`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &sessionUpdateStore{session: &types.Session{
				ID: "session", TenantID: 7, Title: "Original title", Description: "Original description",
			}}
			rec := requestSessionUpdate(t, store, tc.body)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, tc.title, store.session.Title)
			require.Equal(t, tc.description, store.session.Description)
			var response struct{ Data types.Session }
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
			require.Equal(t, tc.title, response.Data.Title)
			require.Equal(t, tc.description, response.Data.Description)
		})
	}
}

func TestUpdateSessionLookupFailureDoesNotWrite(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
	}{
		{"missing session", apperrors.ErrSessionNotFound, http.StatusNotFound},
		{"storage error", errors.New("synthetic storage failure"), http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &sessionUpdateStore{lookupErr: tc.err}
			rec := requestSessionUpdate(t, store, `{"title":"Renamed"}`)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			require.Zero(t, store.writes)
		})
	}
}
