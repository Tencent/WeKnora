package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDocxSourceRevisionPinsPagesAndMetadata(t *testing.T) {
	var revisions []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_, _ = fmt.Fprint(w, `{"code":0,"tenant_access_token":"test","expire":7200}`)
		case "/open-apis/docx/v1/documents/doc":
			_, _ = fmt.Fprint(w, `{"code":0,"data":{"document":{"document_id":"doc","revision_id":42}}}`)
		case "/open-apis/docx/v1/documents/doc/blocks":
			revisions = append(revisions, r.URL.Query().Get("document_revision_id"))
			if r.URL.Query().Get("page_token") == "" {
				_, _ = fmt.Fprint(w, `{"code":0,"data":{"items":[{"block_id":"a","block_type":2,
				"text":{"elements":[{"text_run":{"content":"First"}}]}}],"has_more":true,"page_token":"next"}}`)
			} else {
				_, _ = fmt.Fprint(w, `{"code":0,"data":{"items":[{"block_id":"b","block_type":2,
				"text":{"elements":[{"text_run":{"content":"Second"}}]}}],"has_more":false}}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	cfg, err := ParseFeishuConfig(&types.DataSourceConfig{
		Credentials: map[string]interface{}{"app_id": "a", "app_secret": "s", "base_url": server.URL},
		Settings:    map[string]interface{}{"record_docx_revision": true},
	}, RegionFeishu)
	require.NoError(t, err)
	input := DocxFetchInput{
		DocToken: "wiki", ObjToken: "doc", Title: "Example", BaseMeta: map[string]string{"channel": "feishu"},
	}
	items, err := FetchDocxWithBlocks(context.Background(), NewClient(cfg), input)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "42", items[0].Metadata["feishu_docx_revision"])
	require.Equal(t, []string{"42", "42"}, revisions, "all pages must read the captured source version")
	require.Contains(t, string(items[0].Content), "First")
	require.Contains(t, string(items[0].Content), "Second")
	require.NotContains(t, input.BaseMeta, "feishu_docx_revision", "do not mutate shared source metadata")
	require.True(t, items[0].UpdatedAt.IsZero(), "never invent a modification timestamp from a version")
}

func TestDocxRevisionOptInAndFailures(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			metadataCalls, blockCalls := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/open-apis/auth/v3/tenant_access_token/internal":
					_, _ = fmt.Fprint(w, `{"code":0,"tenant_access_token":"test","expire":7200}`)
				case "/open-apis/docx/v1/documents/doc":
					metadataCalls++
					http.Error(w, "permission denied", http.StatusForbidden)
				case "/open-apis/docx/v1/documents/doc/blocks":
					blockCalls++
					require.Equal(t, "-1", r.URL.Query().Get("document_revision_id"))
					_, _ = fmt.Fprint(w, `{"code":0,"data":{"items":[{"block_id":"a","block_type":2,
					"text":{"elements":[{"text_run":{"content":"Current content"}}]}}]}}`)
				default:
					t.Error("unexpected export or request: " + r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			cfg, err := ParseFeishuConfig(&types.DataSourceConfig{
				Credentials: map[string]interface{}{"app_id": "a", "app_secret": "s", "base_url": server.URL},
				Settings:    map[string]interface{}{"record_docx_revision": enabled},
			}, RegionFeishu)
			require.NoError(t, err)
			items, err := FetchDocxWithBlocks(context.Background(), NewClient(cfg), DocxFetchInput{
				DocToken: "wiki", ObjToken: "doc", Title: "Example", BaseMeta: map[string]string{},
			})
			if enabled {
				require.Error(t, err)
				require.Empty(t, items)
				require.Equal(t, 1, metadataCalls)
				require.Zero(t, blockCalls, "do not silently replace the requested version with current content")
			} else {
				require.NoError(t, err)
				require.Len(t, items, 1)
				require.NotContains(t, items[0].Metadata, "feishu_docx_revision")
				require.Zero(t, metadataCalls)
				require.Equal(t, 1, blockCalls)
			}
		})
	}
}

type revisionSyncOps struct{ fullSyncOps }

func (*revisionSyncOps) ObjType(string) string { return "docx" }

func TestDocxRevisionSettingRefetchesOnce(t *testing.T) {
	ops := &revisionSyncOps{fullSyncOps{nodes: map[string][]string{"r": {"doc"}}}}
	cfg := &types.DataSourceConfig{ResourceIDs: []string{"r"}}
	cursor := ops.EncodeCursor(map[string]map[string]string{"r": {"doc": "100"}}, time.Now())
	client := &Client{}
	for _, enabled := range []bool{false, true, true, false, false} {
		client.recordDocxRevision = enabled
		var err error
		_, cursor, err = FetchIncrementalEngine(context.Background(), client, cfg, cursor, ops)
		require.NoError(t, err)
	}
	require.Equal(t, []string{"doc", "doc"}, ops.fetched, "changing the setting refetches; unchanged settings skip")
}

func TestDocxRevisionConfigurationAndExport(t *testing.T) {
	base := &types.DataSourceConfig{Credentials: map[string]interface{}{"app_id": "a", "app_secret": "s"}}
	cfg, err := ParseFeishuConfig(base, RegionLark)
	require.NoError(t, err)
	require.False(t, cfg.RecordDocxRevision)
	base.Settings = map[string]interface{}{"record_docx_revision": "true"}
	_, err = ParseFeishuConfig(base, RegionLark)
	require.ErrorContains(t, err, "must be a boolean")
	client := NewClient(&Config{RecordDocxRevision: true, ParseMode: ParseModeExport})
	require.False(t, client.recordDocxRevision, "the export API does not promise revision-pinned bytes")
}

func TestDocxRevisionRejectsMissingZeroAndNegativeMetadata(t *testing.T) {
	for _, document := range []string{`{}`, `{"revision_id":0}`, `{"revision_id":-1}`} {
		t.Run(document, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
					_, _ = fmt.Fprint(w, `{"code":0,"tenant_access_token":"test","expire":7200}`)
					return
				}
				_, _ = fmt.Fprintf(w, `{"code":0,"data":{"document":%s}}`, document)
			}))
			t.Cleanup(server.Close)
			client := NewClient(&Config{AppID: "a", AppSecret: "s", BaseURL: server.URL})
			_, err := client.documentRevision(context.Background(), "doc")
			require.ErrorContains(t, err, "no valid source revision")
		})
	}
}

func TestDocxRevisionMetadataFailureDoesNotAdvanceCursor(t *testing.T) {
	ops := &revisionSyncOps{fullSyncOps{
		nodes: map[string][]string{"r": {"doc"}}, fail: map[string]bool{"doc": true},
	}}
	cfg := &types.DataSourceConfig{ResourceIDs: []string{"r"}}
	cursor := ops.EncodeCursor(map[string]map[string]string{"r": {"doc": "100"}}, time.Now())
	for range 2 {
		var err error
		_, cursor, err = FetchIncrementalEngine(
			context.Background(), &Client{recordDocxRevision: true}, cfg, cursor, ops)
		require.NoError(t, err, "the engine reports isolated item failures without blocking other documents")
		require.Equal(t, "100", ops.DecodeCursorTimes(cursor.ConnectorCursor)["r"]["doc"])
	}
	require.Equal(t, []string{"doc", "doc"}, ops.fetched, "failed source revision acquisition is retried")
}
