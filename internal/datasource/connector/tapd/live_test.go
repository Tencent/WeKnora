package tapd

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

var errLiveStop = errors.New("live check stop")

// TestLiveTAPD exercises the read-only endpoints against a real TAPD tenant.
// It is skipped unless TAPD_LIVE_TOKEN (an OAuth access token or an
// api_user:api_password pair) is set.
func TestLiveTAPD(t *testing.T) {
	credential := strings.TrimSpace(os.Getenv("TAPD_LIVE_TOKEN"))
	if credential == "" {
		t.Skip("set TAPD_LIVE_TOKEN to run the live TAPD check")
	}
	baseURL := strings.TrimSpace(os.Getenv("TAPD_LIVE_BASE_URL"))
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	cfg := config{baseURL: baseURL}
	if strings.Contains(credential, ":") {
		parts := strings.SplitN(credential, ":", 2)
		cfg.apiUser, cfg.apiPassword = parts[0], parts[1]
	} else {
		cfg.accessToken = credential
	}
	client := newClient(cfg)
	defer client.close()
	ctx := context.Background()

	projects, err := client.listWorkspaces(ctx)
	if err != nil {
		t.Fatalf("listWorkspaces: %v", err)
	}
	if len(projects) == 0 {
		t.Fatal("no accessible projects")
	}
	project := projects[0]
	t.Logf("project: %s (%s)", project.Name, project.ID)

	var firstRoot wiki
	rootErr := client.listWikis(ctx, project.ID, "0", timeZero(), wikiMetaFields, func(node wiki) error {
		t.Logf("wiki root: %s %s", node.ID, node.Name)
		if firstRoot.ID == "" {
			firstRoot = node
			return errLiveStop
		}
		return nil
	})
	if rootErr != nil && !errors.Is(rootErr, errLiveStop) {
		t.Fatalf("listWikis roots: %v", rootErr)
	}
	if firstRoot.ID != "" {
		node, err := client.getWiki(ctx, project.ID, firstRoot.ID, wikiContentFields)
		if err != nil {
			t.Fatalf("getWiki: %v", err)
		}
		t.Logf("wiki sample %s: markdown=%d bytes html=%d bytes",
			node.ID, len(node.MarkdownDescription), len(node.Description))
		rendered := wikiMarkdown(node)
		t.Logf("rendered markdown: %d bytes", len(rendered))
	}

	ds := &types.DataSourceConfig{
		Credentials: map[string]interface{}{"access_token": cfg.accessToken, "api_user": cfg.apiUser, "api_password": cfg.apiPassword},
		Settings:    map[string]interface{}{"base_url": baseURL},
		ResourceIDs: []string{"ws:" + project.ID},
	}
	connector := NewConnector()
	modules, err := connector.ListResources(ctx, ds, "ws:"+project.ID)
	if err != nil {
		t.Fatalf("ListResources modules: %v", err)
	}
	for _, module := range modules {
		t.Logf("module: %s (%s)", module.ExternalID, module.Name)
	}

	// Project-document download requires an enterprise API account in many
	// tenants; record the outcome instead of failing the live check.
	docErr := client.listDocuments(ctx, project.ID, func(doc document) error {
		url, urlErr := client.documentDownloadURL(ctx, project.ID, doc.ID)
		if urlErr != nil {
			t.Logf("document download URL for %s: %v", doc.ID, urlErr)
			return errLiveStop
		}
		_, _, contentType, dlErr := client.download(ctx, url, 1<<20)
		if dlErr != nil {
			t.Logf("document download for %s.%s: %v", doc.ID, doc.Type, dlErr)
			return errLiveStop
		}
		t.Logf("document download for %s.%s ok (content-type %s)", doc.ID, doc.Type, contentType)
		return errLiveStop
	})
	if docErr != nil && !errors.Is(docErr, errLiveStop) {
		t.Fatalf("listDocuments: %v", docErr)
	}
}
