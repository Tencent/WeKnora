package tapd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func testDataSource(serverURL string) *types.DataSourceConfig {
	return &types.DataSourceConfig{
		Credentials: map[string]interface{}{
			"api_user":     "api-user",
			"api_password": "api-secret",
			"base_url":     serverURL,
		},
		Settings: map[string]interface{}{},
	}
}

func TestListResourcesTree(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/workspaces/user_participant_projects":
			_, _ = w.Write([]byte(`{"status":1,"data":[
				{"Workspace":{"id":"1","name":"公司","category":"organization"}},
				{"Workspace":{"id":"2","name":"象柚系统","category":"project"}}
			],"info":"success"}`))
		case "/tapd_wikis":
			if r.URL.Query().Get("cursor") != "" {
				_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
				return
			}
			switch {
			case r.URL.Query().Get("id") != "":
				_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"` + r.URL.Query().Get("id") + `","name":"child","parent_wiki_id":"A"}}],"info":"success"}`))
			case r.URL.Query().Get("parent_wiki_id") == "0":
				_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"101","name":"2026","parent_wiki_id":"0"}}],"info":"success"}`))
			case r.URL.Query().Get("parent_wiki_id") == "101":
				_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"102","name":"发布记录","parent_wiki_id":"101"}}],"info":"success"}`))
			default:
				_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
			}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	connector := NewConnector()
	ds := testDataSource(server.URL)

	projects, err := connector.ListResources(context.Background(), ds, "")
	if err != nil {
		t.Fatalf("projects: %v", err)
	}
	if len(projects) != 1 || projects[0].ExternalID != "ws:2" || !projects[0].HasChildren {
		t.Fatalf("projects = %+v", projects)
	}

	modules, err := connector.ListResources(context.Background(), ds, "ws:2")
	if err != nil {
		t.Fatalf("modules: %v", err)
	}
	if len(modules) != 5 {
		t.Fatalf("modules = %+v", modules)
	}
	for _, module := range modules {
		if module.ParentID != "ws:2" {
			t.Errorf("module %s parent = %q", module.ExternalID, module.ParentID)
		}
	}

	roots, err := connector.ListResources(context.Background(), ds, "ws:2:wiki")
	if err != nil {
		t.Fatalf("roots: %v", err)
	}
	if len(roots) != 1 || roots[0].ExternalID != "ws:2:wiki:101" || roots[0].ParentID != "ws:2:wiki" {
		t.Fatalf("roots = %+v", roots)
	}

	children, err := connector.ListResources(context.Background(), ds, "ws:2:wiki:101")
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	if len(children) != 1 || children[0].ExternalID != "ws:2:wiki:102" {
		t.Fatalf("children = %+v", children)
	}
}

func TestResolveResourceAncestors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tapd_wikis" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.URL.Query().Get("id") {
		case "103":
			_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"103","name":"C","parent_wiki_id":"102"}}],"info":"success"}`))
		case "102":
			_, _ = w.Write([]byte(`{"status":1,"data":[{"Wiki":{"id":"102","name":"B","parent_wiki_id":"0"}}],"info":"success"}`))
		default:
			_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
		}
	}))
	defer server.Close()

	ids, err := NewConnector().ResolveResourceAncestors(
		context.Background(), testDataSource(server.URL), []string{"ws:2:wiki:103"})
	if err != nil {
		t.Fatalf("ResolveResourceAncestors: %v", err)
	}
	want := map[string]bool{"ws:2": true, "ws:2:wiki": true, "ws:2:wiki:102": true}
	for _, id := range ids {
		delete(want, id)
	}
	if len(want) != 0 {
		t.Fatalf("missing ancestors: %v (got %v)", want, ids)
	}
}

func TestValidateRequiresAccessibleProject(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
	}))
	defer server.Close()

	if err := NewConnector().Validate(context.Background(), testDataSource(server.URL)); err == nil {
		t.Fatal("expected an error for an account with no projects")
	}
}

func TestListResourcesRejectsInvalidParent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":1,"data":[],"info":"success"}`))
	}))
	defer server.Close()

	_, err := NewConnector().ListResources(context.Background(), testDataSource(server.URL), "bad-id")
	if err == nil || !strings.Contains(err.Error(), "invalid TAPD resource ID") {
		t.Fatalf("err = %v", err)
	}
}
