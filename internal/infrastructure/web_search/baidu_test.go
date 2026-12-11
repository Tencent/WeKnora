package web_search

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestBaiduSearchErrorCode(t *testing.T) {
	for _, tc := range []struct {
		name string
		code string
		want string
	}{
		{"string error", ",\"code\":\"InvalidArgument\"", "baidu API error (code InvalidArgument): unsupported query"},
		{"numeric error", ",\"code\":216003", "baidu API error (code 216003): unsupported query"},
		{"missing code", "", ""},
		{"null code", ",\"code\":null", ""},
		{"numeric zero", ",\"code\":0", ""},
		{"string zero", ",\"code\":\"0\"", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				body := `{"message":"unsupported query","references":[{"title":"example"}]` + tc.code + "}"
				_, _ = io.WriteString(w, body)
			}))
			defer server.Close()

			provider := &BaiduProvider{baseURL: server.URL, client: server.Client()}
			results, err := provider.Search(t.Context(), types.WebSearchRequest{Query: "example"})
			if tc.want != "" {
				if err == nil || err.Error() != tc.want {
					t.Fatalf("Search error = %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil || len(results) != 1 || results[0].Title != "example" {
				t.Fatalf("Search results = %v, error = %v, want one example result", results, err)
			}
		})
	}
}
