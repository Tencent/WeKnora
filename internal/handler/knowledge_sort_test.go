package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestListKnowledgeSortQuery(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		wantCode  int
		wantBy    types.KnowledgeListSortField
		wantOrder types.KnowledgeListSortOrder
	}{
		{
			name:      "未传参数时默认最新创建",
			wantCode:  http.StatusOK,
			wantBy:    types.KnowledgeListSortByCreatedAt,
			wantOrder: types.KnowledgeListSortDescending,
		},
		{
			name:      "接受创建时间升序",
			query:     "?sort_by=created_at&sort_order=asc",
			wantCode:  http.StatusOK,
			wantBy:    types.KnowledgeListSortByCreatedAt,
			wantOrder: types.KnowledgeListSortAscending,
		},
		{
			name:      "接受文件名称降序",
			query:     "?sort_by=file_name&sort_order=desc",
			wantCode:  http.StatusOK,
			wantBy:    types.KnowledgeListSortByFileName,
			wantOrder: types.KnowledgeListSortDescending,
		},
		{
			name:      "接受资料标题升序",
			query:     "?sort_by=title&sort_order=asc",
			wantCode:  http.StatusOK,
			wantBy:    types.KnowledgeListSortByTitle,
			wantOrder: types.KnowledgeListSortAscending,
		},
		{
			name:     "拒绝未知排序字段",
			query:    "?sort_by=deleted_at&sort_order=desc",
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "拒绝未知排序方向",
			query:    "?sort_by=updated_at&sort_order=random",
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "拒绝排序字段中的 SQL 片段",
			query:    "?sort_by=updated_at%3BDELETE%20FROM%20knowledges",
			wantCode: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kg := &stubFolderKGService{}
			router := newFolderRouter(kg)
			req := httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb-1/knowledge"+tt.query, nil)
			w := httptest.NewRecorder()

			router.ServeHTTP(w, req)

			if w.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d; body=%s", w.Code, tt.wantCode, w.Body.String())
			}
			if tt.wantCode == http.StatusOK {
				if kg.gotFilter.SortBy != tt.wantBy {
					t.Fatalf("sort_by = %q, want %q", kg.gotFilter.SortBy, tt.wantBy)
				}
				if kg.gotFilter.SortOrder != tt.wantOrder {
					t.Fatalf("sort_order = %q, want %q", kg.gotFilter.SortOrder, tt.wantOrder)
				}
			}
		})
	}
}

func TestListKnowledgeTypeAndCreationFilters(t *testing.T) {
	kg := &stubFolderKGService{}
	router := newFolderRouter(kg)
	list := func(query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb-1/knowledge?"+query, nil))
		return w
	}
	w := list("file_types=doc,.DOCX&created_from=2026-12-01T00:00:00%2B08:00&created_before=2026-12-02T00:00:00%2B08:00")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []string{"doc", "docx"}, kg.gotFilter.FileTypes)
	require.True(t, kg.gotFilter.CreatedFrom.Equal(time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)))
	require.True(t, kg.gotFilter.CreatedBefore.Equal(time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)))
	for _, query := range []string{
		"file_types=doc,%25", "file_types=doc,", "created_from=2026-12-01",
		"created_from=2026-12-02T00:00:00Z&created_before=2026-12-01T00:00:00Z",
	} {
		w := list(query)
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	}
}
