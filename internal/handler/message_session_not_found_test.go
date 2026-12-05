package handler

import (
	"context"
	"encoding/base64"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// stubMessageService satisfies just the four MessageService methods this
// file exercises. Embedding the interface keeps the rest nil-panicky on
// purpose: any test that reaches an un-stubbed method should fail loudly
// rather than silently returning zero-values.
type stubMessageService struct {
	interfaces.MessageService
	getHistoryPage func(context.Context, string, types.MessageHistoryOptions) (*types.MessageHistoryPage, error)
	getRecent      func(ctx context.Context, sessionID string, limit int) ([]*types.Message, error)
	getBeforeTime  func(context.Context, string, time.Time, int) ([]*types.Message, error)
	deleteMessage  func(ctx context.Context, sessionID, id string) error
}

func (s *stubMessageService) GetHistoryPage(ctx context.Context, sessionID string,
	options types.MessageHistoryOptions,
) (*types.MessageHistoryPage, error) {
	if s.getHistoryPage != nil {
		return s.getHistoryPage(ctx, sessionID, options)
	}
	var messages []*types.Message
	var err error
	if options.BeforeTime != nil {
		messages, err = s.getBeforeTime(ctx, sessionID, *options.BeforeTime, options.Limit)
	} else {
		messages, err = s.getRecent(ctx, sessionID, options.Limit)
	}
	return &types.MessageHistoryPage{Messages: messages}, err
}

func (s *stubMessageService) GetRecentMessagesBySession(
	ctx context.Context, sessionID string, limit int,
) ([]*types.Message, error) {
	return s.getRecent(ctx, sessionID, limit)
}

func (s *stubMessageService) GetMessagesBySessionBeforeTime(
	ctx context.Context, sessionID string, beforeTime time.Time, limit int,
) ([]*types.Message, error) {
	return s.getBeforeTime(ctx, sessionID, beforeTime, limit)
}

func (s *stubMessageService) DeleteMessage(ctx context.Context, sessionID, id string) error {
	return s.deleteMessage(ctx, sessionID, id)
}

// newMessageTestRouter mounts the standard ErrorHandler middleware so
// c.Error(NewNotFoundError(...)) renders as a real 404 envelope —
// matching production routing exactly.
func newMessageTestRouter(svc interfaces.MessageService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	h := &MessageHandler{MessageService: svc}
	r.GET("/messages/:session_id/load", h.LoadMessages)
	r.DELETE("/messages/:session_id/:id", h.DeleteMessage)
	return r
}

// TestLoadMessagesMapsErrSessionNotFoundToNotFound pins the fix for
// PR #1309's surfacing gap: when message-service ops can't see the
// owning session (non-owner / wrong tenant), the handler used to
// surface a 500 because ErrSessionNotFound flowed through the generic
// error branch. We now map it to 404 so clients can tell "wrong URL"
// from a real 5xx.
func TestLoadMessagesMapsErrSessionNotFoundToNotFound(t *testing.T) {
	svc := &stubMessageService{
		getRecent: func(_ context.Context, _ string, _ int) ([]*types.Message, error) {
			return nil, apperrors.ErrSessionNotFound
		},
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/messages/sess1/load?limit=20", nil)
	newMessageTestRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("ErrSessionNotFound must map to 404, got %d body=%s", w.Code, w.Body.String())
	}
}

// TestLoadMessagesBeforeTimeMapsErrSessionNotFoundToNotFound covers the
// second branch of LoadMessages (the `before_time` path), which has its
// own error-handling block.
func TestLoadMessagesBeforeTimeMapsErrSessionNotFoundToNotFound(t *testing.T) {
	svc := &stubMessageService{
		getBeforeTime: func(_ context.Context, _ string, _ time.Time, _ int) ([]*types.Message, error) {
			return nil, apperrors.ErrSessionNotFound
		},
	}
	w := httptest.NewRecorder()
	url := "/messages/sess1/load?limit=20&before_time=" + time.Now().UTC().Format(time.RFC3339Nano)
	req := httptest.NewRequest(http.MethodGet, url, nil)
	newMessageTestRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("ErrSessionNotFound on before-time path must map to 404, got %d body=%s",
			w.Code, w.Body.String())
	}
}

// TestLoadMessagesAcceptsRFC3339BeforeTime ensures pagination cursors sent
// without fractional seconds (e.g. 2026-05-20T09:43:37+08:00) are accepted.
func TestLoadMessagesAcceptsRFC3339BeforeTime(t *testing.T) {
	var capturedBefore time.Time
	svc := &stubMessageService{
		getBeforeTime: func(_ context.Context, _ string, beforeTime time.Time, _ int) ([]*types.Message, error) {
			capturedBefore = beforeTime
			return []*types.Message{}, nil
		},
	}
	w := httptest.NewRecorder()
	url := "/messages/sess1/load?limit=20&before_time=2026-05-20T09:43:37%2B08:00"
	req := httptest.NewRequest(http.MethodGet, url, nil)
	newMessageTestRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("RFC3339 before_time must be accepted, got %d body=%s", w.Code, w.Body.String())
	}
	expected, err := time.Parse(time.RFC3339, "2026-05-20T09:43:37+08:00")
	if err != nil {
		t.Fatal(err)
	}
	if !capturedBefore.Equal(expected) {
		t.Fatalf("parsed before_time = %v, want %v", capturedBefore, expected)
	}
}

// TestDeleteMessageMapsErrSessionNotFoundToNotFound mirrors the
// LoadMessages test for the delete endpoint.
func TestDeleteMessageMapsErrSessionNotFoundToNotFound(t *testing.T) {
	svc := &stubMessageService{
		deleteMessage: func(_ context.Context, _, _ string) error {
			return apperrors.ErrSessionNotFound
		},
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/messages/sess1/msg1", nil)
	newMessageTestRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("ErrSessionNotFound on DeleteMessage must map to 404, got %d body=%s",
			w.Code, w.Body.String())
	}
}

// TestDeleteMessageHonoursWrappedErrSessionNotFound is the regression
// test against the stale `==` sentinel comparison the original PR used.
// errors.Is unwraps fmt.Errorf("%w", ...); a literal `==` does not. If
// anyone reverts the comparison, this test fails before the change ships.
func TestDeleteMessageHonoursWrappedErrSessionNotFound(t *testing.T) {
	svc := &stubMessageService{
		deleteMessage: func(_ context.Context, _, _ string) error {
			return fmt.Errorf("delete: %w", apperrors.ErrSessionNotFound)
		},
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/messages/sess1/msg1", nil)
	newMessageTestRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("wrapped ErrSessionNotFound must still map to 404, got %d body=%s",
			w.Code, w.Body.String())
	}
	// Defence-in-depth: the response body should expose the AppError
	// envelope (ErrorHandler renders {success,error:{code,message}}),
	// not the bare gin error string.
	if !strings.Contains(w.Body.String(), `"code":1003`) {
		t.Fatalf("expected NotFound envelope with code=1003, got body=%s", w.Body.String())
	}
}

// guardAgainstStaleSentinelEquality is a compile-time assertion: if a
// future refactor accidentally drops the stderrors import, the test file
// stops compiling and the human gets a clear signal that something tied
// to errors.Is wrapping went away.
var _ = stderrors.Is

// messageHistorySessions supplies only ownership/existence; history storage,
// mutation, paging and HTTP serialization use the production implementations.
type messageHistorySessions struct{ interfaces.SessionRepository }

func (messageHistorySessions) Get(
	_ context.Context, tenantID uint64, ownerID, sessionID string,
) (*types.Session, error) {
	return &types.Session{ID: sessionID, TenantID: tenantID, UserID: ownerID}, nil
}

func (messageHistorySessions) GetIMPlatform(context.Context, uint64, string) (string, error) {
	return "", nil
}

func TestLoadMessagesHistoryCursorDoesNotLoseAutomationPairAtPageBoundary(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	})
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&types.Message{}, &types.MessageArtifactRecord{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewMessageRepository(db)
	svc := service.NewMessageService(repo, messageHistorySessions{}, nil, nil, nil, nil, nil, nil)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "fixture-owner")
	ctx = context.WithValue(ctx, types.TenantRoleContextKey, types.TenantRoleAdmin)
	base := time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)
	expected := map[string]bool{}
	var latestAssistant string
	for run := 0; run < 101; run++ {
		// AutomationService.startMessages uses the same instant for each pair.
		at := base.Add(time.Duration(run) * time.Second)
		for _, role := range []string{"user", "assistant"} {
			message, err := svc.CreateMessage(ctx, &types.Message{
				SessionID: "history", RequestID: fmt.Sprintf("run-%d", run), Role: role,
				Content: fmt.Sprintf("run-%d-%s", run, role), CreatedAt: at, IsCompleted: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			expected[message.ID] = true
			if role == "assistant" {
				latestAssistant = message.ID
			}
		}
	}
	router := gin.New()
	router.Use(middleware.ErrorHandler(), func(c *gin.Context) { c.Request = c.Request.WithContext(ctx); c.Next() })
	h := NewMessageHandler(svc, nil, nil, nil)
	router.GET("/messages/:session_id/load", h.LoadMessages)
	router.DELETE("/messages/:session_id/:id", h.DeleteMessage)
	deleted := httptest.NewRecorder()
	router.ServeHTTP(deleted, httptest.NewRequest(http.MethodDelete, "/messages/history/"+latestAssistant, nil))
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", deleted.Code, deleted.Body.String())
	}
	delete(expected, latestAssistant)
	seen := map[string]bool{}
	cursor, before := "", ""
	metadata := true
	for page := 0; page < 30; page++ {
		query := url.Values{"limit": {"20"}}
		if cursor != "" {
			query.Set("cursor", cursor)
		} else if before != "" {
			query.Set("before_time", before)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/messages/history/load?"+query.Encode(), nil))
		if response.Code != http.StatusOK {
			t.Fatalf("history status=%d body=%s", response.Code, response.Body.String())
		}
		var body struct {
			Data       []types.Message `json:"data"`
			NextCursor *string         `json:"next_cursor"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		for _, message := range body.Data {
			if seen[message.ID] {
				t.Fatalf("duplicate history message %s", message.ID)
			}
			seen[message.ID] = true
		}
		if body.NextCursor != nil {
			if *body.NextCursor == "" {
				break
			}
			cursor = *body.NextCursor
		} else {
			metadata = false
			// Walking the old protocol too records the original data-loss failure.
			if len(body.Data) == 0 {
				break
			}
			before = body.Data[0].CreatedAt.Format(time.RFC3339Nano)
		}
	}
	if !metadata {
		t.Error("history responses omit explicit next_cursor metadata")
	}
	if len(seen) != len(expected) {
		t.Errorf("paged messages=%d, want all %d live messages", len(seen), len(expected))
	}
	for id := range expected {
		if !seen[id] {
			t.Errorf("history cursor skipped message %s", id)
		}
	}
}

func TestLoadMessagesHistoryPageAlwaysHasContinuationMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		count       int
	}{
		{"empty first page", "limit=2", 0},
		{"partial time page", "limit=2&before_time=0001-01-01T00:00:00Z", 1},
		{"full final cursor page", "limit=2&cursor=fixture-position", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubMessageService{getHistoryPage: func(_ context.Context, _ string,
				options types.MessageHistoryOptions,
			) (*types.MessageHistoryPage, error) {
				if options.Limit != 2 {
					t.Errorf("limit=%d, want2", options.Limit)
				}
				if strings.Contains(tc.query, "before_time") &&
					(options.BeforeTime == nil || !options.BeforeTime.IsZero()) {
					t.Error("the explicit zero timestamp was lost")
				}
				if strings.Contains(tc.query, "cursor") && options.Cursor != "fixture-position" {
					t.Error("cursor changed")
				}
				page := &types.MessageHistoryPage{}
				for i := 0; i < tc.count; i++ {
					page.Messages = append(page.Messages, &types.Message{ID: fmt.Sprint(i)})
				}
				return page, nil
			}}
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/messages/history/load?"+tc.query, nil)
			newMessageTestRouter(svc).ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			var body struct {
				Data       json.RawMessage `json:"data"`
				NextCursor *string         `json:"next_cursor"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.NextCursor == nil || *body.NextCursor != "" {
				t.Errorf("terminal metadata missing/invalid: %s", response.Body.String())
			}
			if len(body.Data) == 0 || body.Data[0] != '[' {
				t.Errorf("data is not an array: %s", body.Data)
			}
		})
	}
}

func TestLoadMessagesRejectsInvalidHistoryCursorAsBadRequest(t *testing.T) {
	token := func(payload string) string { return base64.RawURLEncoding.EncodeToString([]byte(payload)) }
	for name, query := range map[string]url.Values{
		"malformed": {"cursor": {"!not-base64"}},
		"too long":  {"cursor": {strings.Repeat("a", 1025)}},
		"cross session": {"cursor": {token(
			`{"v":1,"session_id":"other","at":"2026-12-03T01:00:00+08:00","rank":0,"id":"custom"}`,
		)}},
		"unknown version": {"cursor": {token(
			`{"v":2,"session_id":"history","at":"2026-12-03T01:00:00+08:00","rank":0,"id":"custom"}`,
		)}},
		"missing rank": {"cursor": {token(
			`{"v":1,"session_id":"history","at":"2026-12-03T01:00:00+08:00","id":"custom"}`,
		)}},
		"ambiguous":    {"cursor": {"position"}, "before_time": {"2026-12-03T01:00:00Z"}},
		"invalid time": {"before_time": {"not-time"}},
	} {
		t.Run(name, func(t *testing.T) {
			// A nil message repository makes any accidental data read fail loudly.
			svc := service.NewMessageService(nil, messageHistorySessions{}, nil, nil, nil, nil, nil, nil)
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/messages/history/load?"+query.Encode(), nil)
			newMessageTestRouter(svc).ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Errorf("status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
}
