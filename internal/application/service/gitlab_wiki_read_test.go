package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

func TestGitLabSyncFailureKeepsLiveAuthorizedWikiAndRechecksRevocation(t *testing.T) {
	// Reuse the existing formally migrated PostgreSQL fixture when configured;
	// ordinary unit runs retain SQLite coverage.
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	types.EnableLegacyReadGuards(f.DB)
	// Seal using the previous active-only path. Enabling live authorization must
	// validate that original seal rather than requiring historical re-signing.
	t.Setenv("KNOWHUB_GITLAB_LIVE_AUTHORIZATION", "false")
	t.Setenv("SSRF_WHITELIST", "127.0.0.1,::1,localhost")
	secutils.ResetSSRFWhitelistForTest()
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)
	var status atomic.Int32
	status.Store(200)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/user":
			_, _ = fmt.Fprint(w, `{"id":7,"state":"active"}`)
		case "/api/v4/projects/1317":
			_, _ = fmt.Fprint(w, `{"id":1317,"default_branch":"master"}`)
		default:
			w.WriteHeader(int(status.Load()))
		}
	}))
	defer server.Close()
	config, _ := json.Marshal(map[string]any{
		"type": "gitlab", "credentials": map[string]string{"base_url": server.URL, "access_token": "synthetic"},
		"settings": map[string]any{
			"projects": []any{map[string]any{"project_id": "1317", "ref": "master", "paths": []string{"docs"}}},
		},
	})
	require.NoError(
		t,
		f.DB.Exec(
			`INSERT INTO data_sources(id,tenant_id,knowledge_base_id,name,type,config,status,legacy_access_state)
			 VALUES('gitlab-read',1,'public-two','test','gitlab',?,'active','unmanaged')`,
			string(config),
		).Error,
	)
	meta, _ := json.Marshal(
		map[string]string{
			"datasource_id":     "gitlab-read",
			"external_id":       "gitlab:source:1317:master:docs/readme.md",
			"gitlab_project_id": "1317",
			"gitlab_ref":        "master",
			"gitlab_path":       "docs/readme.md",
		},
	)
	require.NoError(
		t,
		f.DB.Exec("UPDATE knowledges SET channel='gitlab',metadata=? WHERE id='public-two-doc'", string(meta)).Error,
	)
	r := repository.NewWikiPageRepository(f.DB)
	gen, err := repository.BeginWikiMCPGeneration(context.Background(), r, "public-two")
	require.NoError(t, err)
	for i := 0; i < 100; i++ {
		require.NoError(t, r.Create(gen, &types.WikiPage{
			ID: fmt.Sprintf("gitlab-%d", i), TenantID: 1, KnowledgeBaseID: "public-two",
			Slug: fmt.Sprintf(
				"concept/gitlab-%03d",
				i,
			), Title: "verified", Content: "source fact",
			PageType: types.WikiPageTypeConcept, Status: types.WikiPageStatusPublished,
			SourceRefs: types.StringArray{"public-two-doc"}, Version: 1,
		}))
	}
	// A sync-health change is not an authorization grant. Live GitLab checks remain mandatory.
	t.Setenv("KNOWHUB_GITLAB_LIVE_AUTHORIZATION", "true")
	require.NoError(t, f.DB.Exec("UPDATE data_sources SET status='error' WHERE id='gitlab-read'").Error)
	ctx, trace := perftrace.New(context.Background())
	ctx = repository.WithWikiReadProofSession(ctx)
	store := &repository.PersonalWikiStore{DB: f.DB}
	pages, partial, err := store.VerifiedPages(ctx, 1, "public-two", []string{"public-two-doc"})
	require.NoError(t, err)
	require.False(t, partial)
	require.Len(t, pages, 100)
	require.NoError(t, store.RevalidatePages(ctx, 1, "public-two", []string{"public-two-doc"}, pages))
	stages := trace.Summary()["inclusive_stages"].(map[string]any)
	require.LessOrEqual(
		t,
		stages["wiki_source_proof"].(map[string]any)["calls"].(uint64),
		uint64(2),
		"batch and fresh output boundary each verify the shared source once",
	)
	status.Store(403)
	require.Error(
		t,
		store.RevalidatePages(ctx, 1, "public-two", []string{"public-two-doc"}, pages),
		"permission revocation after read blocks output",
	)
	status.Store(200)
	denied, _, err := store.VerifiedPages(ctx, 1, "public-two", []string{"another-doc"})
	require.NoError(t, err)
	require.Empty(t, denied)
	status.Store(404)
	denied, _, err = store.VerifiedPages(ctx, 1, "public-two", []string{"public-two-doc"})
	require.NoError(t, err)
	require.Empty(t, denied, "deleted or unreadable files never become authorized through sync health")
}
