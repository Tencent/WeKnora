package core

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// Explicit read-only metadata acceptance; no export, download, source save,
// application enablement or permission changes are performed.
func TestResourceAccessProbeLiveReadOnly(t *testing.T) {
	if os.Getenv("FEISHU_UPSTREAM_LIVE") != "1" {
		t.Skip("explicit live read-only acceptance is not enabled")
	}
	id, secret := os.Getenv("FEISHU_APP_ID"), os.Getenv("FEISHU_APP_SECRET")
	if id == "" || secret == "" {
		t.Fatal("live application credentials missing")
	}
	t.Setenv("FEISHU_API_RATE_LIMIT_RPS", "2")
	t.Setenv("FEISHU_API_RATE_LIMIT_BURST", "2")
	client := NewClient(&Config{AppID: id, AppSecret: secret})
	for _, kind := range []string{"wiki", "drive"} {
		t.Run(kind, func(t *testing.T) {
			key := "FEISHU_WIKI_RESOURCE_IDS"
			if kind == "drive" {
				key = "FEISHU_DRIVE_RESOURCE_IDS"
			}
			var ids []string
			if os.Getenv(key) == "" {
				t.Skip("no authorized resource fixture supplied")
			}
			if json.Unmarshal([]byte(os.Getenv(key)), &ids) != nil || len(ids) == 0 {
				t.Fatal("invalid authorized resource fixture")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			report, err := client.ProbeResourceMetadata(ctx, kind, ids)
			if err != nil {
				t.Fatal("live metadata probe could not complete")
			}
			for _, check := range report.Checks {
				if !check.MetadataVerified {
					t.Errorf("resource index=%d metadata not verified; safe reason=%s", check.Index, check.Code)
				}
				if check.ContentAccess != "not_checked" {
					t.Fatal("metadata probe must not claim content acceptance")
				}
			}
			if !report.AllMetadataVerified {
				t.Fatal("selected metadata access failed")
			}
			t.Logf("Live %s metadata access passed for %d selected resources; "+
				"content/export/download NOT accepted", kind, len(report.Checks))
		})
	}
}
