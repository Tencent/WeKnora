package handler

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestMarkNotificationsReadValidatesBeforeUpdatingHistory(t *testing.T) {
	cases := []struct {
		name, body string
		status     int
		read       []string
	}{
		{name: "wrong ids type", body: `{"ids":"first"}`, status: http.StatusBadRequest},
		{name: "truncated object", body: `{"ids":["first"]`, status: http.StatusBadRequest},
		{name: "wrong element type", body: `{"ids":["first",2]}`, status: http.StatusBadRequest},
		{name: "unknown field", body: `{"id":["first"]}`, status: http.StatusBadRequest},
		{name: "null object", body: `null`, status: http.StatusBadRequest},
		{name: "trailing object", body: `{ } { }`, status: http.StatusBadRequest},
		{name: "whitespace only", body: `   `, status: http.StatusBadRequest},
		{name: "specific ID", body: `{"ids":["first"]}`, status: http.StatusOK, read: []string{"first"}},
		{name: "empty object", body: `{}`, status: http.StatusOK, read: []string{"first", "second"}},
		{name: "empty ids", body: `{"ids":[]}`, status: http.StatusOK, read: []string{"first", "second"}},
		{name: "absent body", status: http.StatusOK, read: []string{"first", "second"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "notifications.db")), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			require.NoError(t, db.AutoMigrate(&types.Notification{}))
			require.NoError(t, db.Create(&[]types.Notification{
				{ID: "first", TenantID: 1, UserID: "viewer", Kind: types.NotificationAutomationSucceeded},
				{ID: "second", TenantID: 1, UserID: "viewer", Kind: types.NotificationAutomationFailed},
				{ID: "other", TenantID: 1, UserID: "someone-else", Kind: types.NotificationAutomationFailed},
			}).Error)

			router := gin.New()
			router.Use(middleware.ErrorHandler())
			h := NewAutomationHandler(nil, service.NewNotificationService(db))
			router.POST("/notifications/read", h.MarkNotificationsRead)
			req := httptest.NewRequest(http.MethodPost, "/notifications/read", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req = req.WithContext(types.WithCaller(req.Context(), types.Caller{TenantID: 1, UserID: "viewer"}))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			var read []string
			require.NoError(t, db.Model(&types.Notification{}).Where("read_at IS NOT NULL").Pluck("id", &read).Error)
			require.Equal(t, tc.status, w.Code)
			require.ElementsMatch(t, tc.read, read)
		})
	}
}
