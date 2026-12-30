package sharepoint

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// TestLive is opt-in. Only read a dedicated fixture file and never print
// credentials, source metadata, signed URLs or content.
func TestLive(t *testing.T) {
	if os.Getenv("SHAREPOINT_LIVE_TEST") != "1" {
		t.Skip("requires an isolated SharePoint Online fixture")
	}
	values := map[string]any{}
	for _, pair := range [][2]string{
		{"tenant_id", "TENANT_ID"},
		{"client_id", "CLIENT_ID"},
		{"site_url", "SITE_URL"},
		{"client_secret", "CLIENT_SECRET"},
	} {
		value := os.Getenv("SHAREPOINT_LIVE_" + pair[1])
		if value == "" {
			t.Fatalf("missing %s", pair[1])
		}
		values[pair[0]] = value
	}
	drive, id := os.Getenv("SHAREPOINT_LIVE_DRIVE_ID"), os.Getenv("SHAREPOINT_LIVE_FILE_ID")
	if !idPattern.MatchString(drive) || !idPattern.MatchString(id) {
		t.Fatal("fixture drive and file IDs required")
	}
	ctx, cancel := context.WithTimeout(
		context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1)), 3*time.Minute,
	)
	defer cancel()
	cfg := &types.DataSourceConfig{
		Credentials: values, ResourceIDs: []string{drive + ":" + id},
		Settings: map[string]any{"include_extensions": "pdf"},
	}
	co := NewConnector()
	p, err := co.Preview(ctx, cfg)
	if err != nil || p.Matched != 1 {
		t.Fatalf("expected a readable PDF: %v", err)
	}
	docs, cur, err := co.FetchIncremental(ctx, cfg, nil)
	if err != nil || len(docs) != 1 || len(docs[0].Content) == 0 {
		t.Fatalf("download failed: %v", err)
	}
	again, _, err := co.FetchIncremental(ctx, cfg, cur)
	if err != nil || len(again) != 0 {
		t.Fatalf("unexpected incremental result: %v", err)
	}
}
