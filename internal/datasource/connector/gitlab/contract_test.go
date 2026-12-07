package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// The contract file is fetched directly by path. The tree walk filters .xml out
// of gitLabSupportedFileExtensions, so this must not depend on the file being
// selectable, and it must reuse the data source's own access token.
func TestFetchContractReadsFileByPathAndReportsItsCommit(t *testing.T) {
	allowLocalGitLabServer(t)

	const xmlBody = `<ExcelConfig><files><file path="E:\a\B_百世书.xlsx"><sheets>` +
		`<sheet sheet_name="百世书" json_file_name="DictBaiShiShu"><columns>` +
		`<column colunm_excel_name="书籍ID" column_json_name="id" column_json_type="number"/>` +
		`</columns></sheet></sheets></file></files></ExcelConfig>`

	var commitQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "source-token" {
			t.Errorf("PRIVATE-TOKEN = %q", r.Header.Get("PRIVATE-TOKEN"))
		}
		switch {
		case r.URL.Path == "/api/v4/projects/1460":
			fmt.Fprint(w, `{"id":1460,"name":"design","default_branch":"main","path_with_namespace":"sixline/design"}`)
		case r.URL.Path == "/api/v4/projects/1460/repository/commits":
			commitQuery = r.URL.RawQuery
			fmt.Fprint(w, `[{"id":"sha-file-commit"}]`)
		case strings.HasPrefix(r.URL.Path, "/api/v4/projects/1460/repository/files/") &&
			strings.HasSuffix(r.URL.Path, "/raw"):
			decoded, err := url.PathUnescape(strings.TrimSuffix(
				strings.TrimPrefix(r.URL.Path, "/api/v4/projects/1460/repository/files/"), "/raw"))
			if err != nil || decoded != "tools/导表工具/工具配置/xx.xml" {
				t.Errorf("file path = %q (err=%v)", decoded, err)
				http.NotFound(w, r)
				return
			}
			if r.URL.Query().Get("ref") != "main" {
				t.Errorf("ref = %q", r.URL.Query().Get("ref"))
			}
			_, _ = w.Write([]byte(xmlBody))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ds := &types.DataSourceConfig{
		Credentials: map[string]interface{}{"base_url": server.URL, "access_token": "source-token"},
		Settings: map[string]interface{}{
			"projects": []interface{}{map[string]interface{}{"project_id": "1457", "paths": []interface{}{"项目配置表"}}},
			"export_contract": map[string]interface{}{
				"project_id": "1460",
				"path":       "tools/导表工具/工具配置/xx.xml",
			},
		},
	}

	content, revision, err := NewConnector().FetchContract(context.Background(), ds)
	if err != nil {
		t.Fatalf("FetchContract() error = %v", err)
	}
	if string(content) != xmlBody {
		t.Fatalf("content = %q", string(content))
	}
	if revision != "sha-file-commit" {
		t.Fatalf("revision = %q", revision)
	}
	// The revision must track the file, not the branch head: an unrelated commit
	// elsewhere in the project must not trigger a full re-ingest.
	if !strings.Contains(commitQuery, "path=tools") || !strings.Contains(commitQuery, "ref_name=main") {
		t.Fatalf("commits query = %q (want path + ref_name filter)", commitQuery)
	}
}

// No export_contract configured: nothing is fetched and the caller keeps using
// the embedded contract, without a request against the remote.
func TestFetchContractUnconfiguredMakesNoRequest(t *testing.T) {
	allowLocalGitLabServer(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request: %s", r.URL.Path)
		http.NotFound(w, r)
	}))
	defer server.Close()

	ds := &types.DataSourceConfig{
		Credentials: map[string]interface{}{"base_url": server.URL, "access_token": "t"},
		Settings: map[string]interface{}{
			"projects": []interface{}{map[string]interface{}{"project_id": "1"}},
		},
	}
	content, revision, err := NewConnector().FetchContract(context.Background(), ds)
	if err != nil || content != nil || revision != "" {
		t.Fatalf("FetchContract() = (%q, %q, %v)", string(content), revision, err)
	}
}

func TestParseConfigRejectsInvalidExportContract(t *testing.T) {
	for _, raw := range []interface{}{
		"not-an-object",
		map[string]interface{}{"path": "a.xml"},                        // missing project
		map[string]interface{}{"project_id": "1"},                      // missing path
		map[string]interface{}{"project_id": "1", "path": "../escape"}, // traversal
		map[string]interface{}{"project_id": "1", "path": "a\\b.xml"},  // backslash
	} {
		_, err := parseConfig(&types.DataSourceConfig{Settings: map[string]interface{}{
			"projects":        []interface{}{map[string]interface{}{"project_id": "1"}},
			"export_contract": raw,
		}})
		if err == nil {
			t.Errorf("expected rejection for %v", raw)
		}
	}
}
