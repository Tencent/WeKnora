package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type historySessionRepo struct {
	interfaces.SessionRepository
	err              error
	tenant           uint64
	owner, sessionID string
}

func (r *historySessionRepo) Get(_ context.Context, tenant uint64, owner, id string) (*types.Session, error) {
	r.tenant, r.owner, r.sessionID = tenant, owner, id
	if r.err != nil {
		return nil, r.err
	}
	return &types.Session{ID: id, TenantID: tenant, UserID: owner}, nil
}

func (*historySessionRepo) GetIMPlatform(context.Context, uint64, string) (string, error) {
	return "", nil
}

type historyPageRepo struct {
	interfaces.MessageRepository
	calls  int
	rows   []*types.Message
	more   bool
	cursor *types.MessageHistoryCursor
	before *time.Time
	limit  int
}

func (r *historyPageRepo) ListMessageHistory(_ context.Context, _ string, cursor *types.MessageHistoryCursor,
	before *time.Time, limit int,
) ([]*types.Message, bool, error) {
	r.calls++
	r.cursor = cursor
	r.before = before
	r.limit = limit
	return r.rows, r.more, nil
}

func historyContext() context.Context {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	return context.WithValue(ctx, types.UserIDContextKey, "fixture-owner")
}

func historyToken(t *testing.T, payload any) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func TestGetHistoryPageRejectsInvalidCursorsBeforeReadingMessages(t *testing.T) {
	at := time.Date(2026, 12, 3, 1, 2, 3, 123456789, time.FixedZone("fixture", 8*3600))
	valid := map[string]any{"v": 1, "session_id": "history", "at": at, "rank": 0, "id": "custom-message"}
	cases := map[string]string{
		"bad base64": "!bad", "oversized": strings.Repeat("a", 1025),
		"null": historyToken(t, nil), "array": historyToken(t, []string{"bad"}),
		"malformed JSON": base64.RawURLEncoding.EncodeToString([]byte(`{"v":1`)),
	}
	for _, tc := range []struct {
		name, field string
		value       any
	}{
		{"wrong version", "v", 2},
		{"wrong session", "session_id", "other"},
		{"empty session", "session_id", ""},
		{"control session", "session_id", "history\n"},
		{"long session", "session_id", strings.Repeat("s", 257)},
		{"empty id", "id", ""},
		{"nul id", "id", "m\x00"},
		{"long id", "id", strings.Repeat("m", 257)},
		{"negative rank", "rank", -1},
		{"large rank", "rank", 3},
		{"fraction rank", "rank", 0.5},
		{"string rank", "rank", "0"},
		{"null rank", "rank", nil},
		{"zero timestamp", "at", time.Time{}},
		{"invalid timestamp", "at", "not-time"},
	} {
		payload := map[string]any{}
		for key, value := range valid {
			payload[key] = value
		}
		payload[tc.field] = tc.value
		cases[tc.name] = historyToken(t, payload)
	}
	missing := map[string]any{}
	for key, value := range valid {
		if key != "rank" {
			missing[key] = value
		}
	}
	cases["missing rank"] = historyToken(t, missing)
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &historyPageRepo{}
			svc := NewMessageService(repo, &historySessionRepo{}, nil, nil, nil, nil, nil, nil)
			_, err := svc.GetHistoryPage(historyContext(), "history", types.MessageHistoryOptions{Cursor: token})
			var appErr *apperrors.AppError
			require.ErrorAs(t, err, &appErr)
			require.Equal(t, 400, appErr.HTTPCode)
			require.Zero(t, repo.calls)
		})
	}
}

func TestGetHistoryPageCursorKeepsDatabasePrecisionOffsetAndCustomID(t *testing.T) {
	at := time.Date(2026, 12, 3, 1, 2, 3, 123456789, time.FixedZone("fixture", 8*3600))
	repo := &historyPageRepo{rows: []*types.Message{{ID: "custom-message", CreatedAt: at, Role: "user"}}, more: true}
	svc := NewMessageService(repo, &historySessionRepo{}, nil, nil, nil, nil, nil, nil)
	first, err := svc.GetHistoryPage(historyContext(), "history", types.MessageHistoryOptions{Limit: 1})
	require.NoError(t, err)
	raw, err := base64.RawURLEncoding.DecodeString(first.NextCursor)
	require.NoError(t, err)
	require.Contains(t, string(raw), "2026-12-03T01:02:03.123456789+08:00")
	repo.more = false
	_, err = svc.GetHistoryPage(historyContext(), "history",
		types.MessageHistoryOptions{Cursor: first.NextCursor, Limit: 3})
	require.NoError(t, err)
	require.Equal(t, "custom-message", repo.cursor.ID)
	require.Zero(t, repo.cursor.Rank)
	require.Equal(t, 123456789, repo.cursor.At.Nanosecond())
	_, offset := repo.cursor.At.Zone()
	require.Equal(t, 8*3600, offset)
	require.Equal(t, 3, repo.limit)
}

func TestGetHistoryPageKeepsReadScopeTimePresenceAndBounds(t *testing.T) {
	repo := &historyPageRepo{}
	sessions := &historySessionRepo{err: apperrors.ErrSessionNotFound}
	svc := NewMessageService(repo, sessions, nil, nil, nil, nil, nil, nil)
	_, err := svc.GetHistoryPage(historyContext(), "history", types.MessageHistoryOptions{})
	require.ErrorIs(t, err, apperrors.ErrSessionNotFound)
	require.Zero(t, repo.calls)
	require.Equal(t, uint64(7), sessions.tenant)
	require.Equal(t, "fixture-owner", sessions.owner)
	require.Equal(t, "history", sessions.sessionID)
	sessions.err = nil
	zero := time.Time{}
	page, err := svc.GetHistoryPage(historyContext(), "history",
		types.MessageHistoryOptions{BeforeTime: &zero, Limit: -1})
	require.NoError(t, err)
	require.NotNil(t, repo.before)
	require.True(t, repo.before.IsZero())
	require.Equal(t, 20, repo.limit)
	require.NotNil(t, page.Messages)
	require.Empty(t, page.NextCursor)
	_, err = svc.GetHistoryPage(historyContext(), "history", types.MessageHistoryOptions{Limit: 999})
	require.NoError(t, err)
	require.Equal(t, 200, repo.limit)
	_, err = svc.GetHistoryPage(historyContext(), "history",
		types.MessageHistoryOptions{Cursor: "anything", BeforeTime: &zero})
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, 400, appErr.HTTPCode)
}

func TestGetHistoryPageTraversesNonUTCEqualTimeRowsAfterAnchorDeletion(t *testing.T) {
	for _, sizes := range [][]int{{1}, {2}, {1, 2, 1, 3}} {
		t.Run(fmt.Sprint(sizes), func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			sqlDB.SetMaxOpenConns(1)
			require.NoError(t, db.AutoMigrate(&types.Message{}, &types.MessageArtifactRecord{}))
			repo := repository.NewMessageRepository(db)
			svc := NewMessageService(repo, &historySessionRepo{}, nil, nil, nil, nil, nil, nil)
			at := time.Date(2026, 12, 3, 1, 2, 3, 123456789, time.FixedZone("fixture", 8*3600))
			var expected []*types.Message
			for _, entry := range []struct {
				role string
				at   time.Time
			}{
				{"user", at.Add(-time.Second)},
				{"assistant", at},
				{"user", at},
				{"system", at},
				{"user", at},
				{"assistant", at},
				{"assistant", at.Add(time.Second)},
			} {
				row, err := repo.CreateMessage(historyContext(), &types.Message{
					SessionID: "history", Role: entry.role, CreatedAt: entry.at,
				})
				require.NoError(t, err)
				if entry.at.Before(at.Add(time.Second)) {
					expected = append(expected, row)
				}
			}
			_, err = repo.CreateMessage(historyContext(), &types.Message{
				SessionID: "other", Role: "user", CreatedAt: at,
			})
			require.NoError(t, err)
			sort.Slice(expected, func(i, j int) bool {
				a, b := expected[i], expected[j]
				if !a.CreatedAt.Equal(b.CreatedAt) {
					return a.CreatedAt.Before(b.CreatedAt)
				}
				ar, br := types.MessageHistoryRoleRank(a.Role), types.MessageHistoryRoleRank(b.Role)
				if ar != br {
					return ar < br
				}
				return a.ID < b.ID
			})
			before := at.Add(time.Second)
			options := types.MessageHistoryOptions{Limit: sizes[0], BeforeTime: &before}
			var got []*types.Message
			for n := 0; n < 20; n++ {
				page, err := svc.GetHistoryPage(historyContext(), "history", options)
				require.NoError(t, err)
				got = append(page.Messages, got...)
				if n == 0 {
					require.NotEmpty(t, page.NextCursor)
					require.NoError(t, repo.DeleteMessage(historyContext(), "history", page.Messages[0].ID))
				}
				if page.NextCursor == "" {
					break
				}
				options = types.MessageHistoryOptions{Limit: sizes[(n+1)%len(sizes)], Cursor: page.NextCursor}
			}
			ids := func(rows []*types.Message) []string {
				out := []string{}
				for _, row := range rows {
					out = append(out, row.ID)
				}
				return out
			}
			require.Equal(t, ids(expected), ids(got))
			// before_time remains a strict filter, including an explicit zero timestamp.
			empty, err := svc.GetHistoryPage(historyContext(), "history",
				types.MessageHistoryOptions{BeforeTime: &time.Time{}})
			require.NoError(t, err)
			require.Empty(t, empty.Messages)
			require.Empty(t, empty.NextCursor)
		})
	}
}

func TestGetHistoryPageNeverIssuesAnOversizedCursor(t *testing.T) {
	at := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)
	// JSON HTML escaping expands these otherwise bounded identifiers.
	id := strings.Repeat("&", 256)
	repo := &historyPageRepo{rows: []*types.Message{{ID: id, CreatedAt: at, Role: "user"}}, more: true}
	svc := NewMessageService(repo, &historySessionRepo{}, nil, nil, nil, nil, nil, nil)
	page, err := svc.GetHistoryPage(historyContext(), id, types.MessageHistoryOptions{Limit: 1})
	require.Error(t, err)
	require.Nil(t, page, "never label an unusable next cursor as a successful page")
}
