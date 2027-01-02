package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestIMDirectMessagePolicyAPI(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&types.IMDirectMessagePolicy{}); err != nil {
		t.Fatal(err)
	}
	h := NewIMDirectMessagePolicyHandler(repository.NewIMDirectMessagePolicyRepository(db))
	gin.SetMode(gin.TestMode)

	call := func(method, body string, tenantID uint64) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set(types.TenantIDContextKey.String(), tenantID)
		ctx.Request = httptest.NewRequest(method, "/", bytes.NewReader([]byte(body)))
		ctx.Request.Header.Set("Content-Type", "application/json")
		switch method {
		case http.MethodPut:
			h.Upsert(ctx)
		case http.MethodGet:
			h.List(ctx)
		case http.MethodDelete:
			h.Delete(ctx)
		}
		return recorder
	}

	w := call(http.MethodPut, `{"enabled":true,"allowed_open_ids":[" ou_a ",""]}`, 7)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", w.Code, w.Body.String())
	}

	w = call(http.MethodGet, "", 7)
	if w.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", w.Code, w.Body.String())
	}
	var list struct {
		Data []struct {
			Enabled        bool     `json:"enabled"`
			AllowedOpenIDs []string `json:"allowed_open_ids"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Data) != 1 || !list.Data[0].Enabled ||
		len(list.Data[0].AllowedOpenIDs) != 1 || list.Data[0].AllowedOpenIDs[0] != "ou_a" {
		t.Fatalf("GET data = %+v; want enabled with one normalized open_id", list.Data)
	}

	// The tenant comes from the authenticated context: another workspace sees
	// no policy even though it shares the same database.
	w = call(http.MethodGet, "", 8)
	if !strings.Contains(w.Body.String(), `"data":[]`) {
		t.Fatalf("tenant 8 saw tenant 7's policy: %s", w.Body.String())
	}

	w = call(http.MethodDelete, "", 7)
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d, body = %s", w.Code, w.Body.String())
	}
	w = call(http.MethodGet, "", 7)
	if !strings.Contains(w.Body.String(), `"data":[]`) {
		t.Fatalf("policy survived DELETE: %s", w.Body.String())
	}
}
