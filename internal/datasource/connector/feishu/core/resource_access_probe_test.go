package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResourceAccessProbeIsBoundedLiveAndSafe(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		require.Equal(t, "Bearer user-token", r.Header.Get("Authorization"))
		switch {
		case strings.Contains(r.URL.Path, "/spaces/good/nodes"):
			require.Equal(t, "1", r.URL.Query().Get("page_size"))
			_, _ = fmt.Fprint(w, `{"code":0,"data":{"items":[],"has_more":false}}`)
		case strings.Contains(r.URL.Path, "/spaces/denied/nodes"):
			w.WriteHeader(403)
			_, _ = fmt.Fprint(w, `{"code":131006,"msg":"private-token ticket http://internal/path?secret=1"}`)
		case strings.Contains(r.URL.Path, "/folder/folder/meta"):
			_, _ = fmt.Fprint(w, `{"code":0,"data":{"name":"test"}}`)
		case r.URL.Path == "/open-apis/drive/v1/files":
			require.Equal(t, "1", r.URL.Query().Get("page_size"))
			_, _ = fmt.Fprint(w, `{"code":0,"data":{"files":[],"has_more":false}}`)
		default:
			t.Errorf("probe must not export/download or fetch a tenant token: %s", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	client := fastRetryClient(&Config{AppID: "app", AppSecret: "unused", BaseURL: server.URL}, 0)
	ctx := WithUserIdentity(context.Background(), func(context.Context) (string, error) { return "user-token", nil })
	report, err := client.ProbeResourceMetadata(ctx, "wiki", []string{"good", "denied"})
	require.NoError(t, err)
	require.False(t, report.AllMetadataVerified)
	require.True(t, report.Checks[0].MetadataVerified)
	require.False(t, report.Checks[1].MetadataVerified)
	for _, check := range report.Checks {
		require.Equal(t, "not_checked", check.ContentAccess)
	}
	b, _ := json.Marshal(report)
	for _, secret := range []string{"private-token", "ticket", "internal", "secret=1"} {
		require.NotContains(t, string(b), secret)
	}
	before := calls.Load()
	_, err = client.ProbeResourceMetadata(ctx, "wiki", []string{"good?ticket=secret"})
	require.Error(t, err)
	require.Equal(t, before, calls.Load())
	report, err = client.ProbeResourceMetadata(ctx, "drive", []string{"folder"})
	require.NoError(t, err)
	require.True(t, report.AllMetadataVerified)
	_, err = client.ProbeResourceMetadata(ctx, "wiki", make([]string, 21))
	require.Error(t, err)
}

func TestResourceAccessProbeRevocationNeverFallsBackToApp(t *testing.T) {
	client := fastRetryClient(&Config{AppID: "app", AppSecret: "must-not-be-used", BaseURL: "http://127.0.0.1:1"}, 0)
	ctx := WithUserIdentity(context.Background(), func(context.Context) (string, error) { return "", ErrPermission })
	report, err := client.ProbeResourceMetadata(ctx, "wiki", []string{"selected"})
	require.NoError(t, err)
	require.False(t, report.AllMetadataVerified)
	require.Equal(t, "feishu_auth_or_permission", report.Checks[0].Code)
}

func TestResourceAccessProbeDriveRequiresSelectedParentBinding(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer user-token", r.Header.Get("Authorization"))
		switch {
		case r.URL.Path == "/open-apis/drive/v1/files":
			if r.URL.Query().Get("folder_token") == "parent" {
				_, _ = fmt.Fprint(w, `{"code":0,"data":{"files":[{"token":"child","type":"file"}],"has_more":false}}`)
			} else {
				_, _ = fmt.Fprint(w, `{"code":0,"data":{"files":[],"has_more":false}}`)
			}
		case strings.Contains(r.URL.Path, "/folder/"):
			w.WriteHeader(403)
		case r.URL.Path == "/open-apis/drive/v1/metas/batch_query":
			_, _ = fmt.Fprint(w, `{"code":0,"data":{"metas":[`+
				`{"doc_token":"child","doc_type":"file","title":"controlled","latest_modify_time":"100"}]}}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	client := fastRetryClient(&Config{AppID: "app", AppSecret: "unused", BaseURL: server.URL}, 0)
	ctx := WithUserIdentity(context.Background(), func(context.Context) (string, error) { return "user-token", nil })
	report, err := client.ProbeResourceMetadata(ctx, "drive", []string{"parent:child", "unrelated:child"})
	require.NoError(t, err)
	require.True(t, report.Checks[0].MetadataVerified)
	require.False(t, report.Checks[1].MetadataVerified,
		"accessible file alone does not prove the submitted parent relationship")
}

func TestResourceAccessProbeWikiRejectsIncorrectSpace(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer user-token", r.Header.Get("Authorization"))
		if r.URL.Path != "/open-apis/wiki/v2/spaces/get_node" {
			t.Errorf("incorrect space must stop before reading children")
			w.WriteHeader(500)
			return
		}
		_, _ = fmt.Fprint(w, `{"code":0,"data":{"node":{"node_token":"node",`+
			`"space_id":"actual-space","obj_type":"docx","obj_token":"object"}}}`)
	}))
	defer server.Close()
	client := fastRetryClient(&Config{AppID: "app", AppSecret: "unused", BaseURL: server.URL}, 0)
	ctx := WithUserIdentity(context.Background(), func(context.Context) (string, error) { return "user-token", nil })
	report, err := client.ProbeResourceMetadata(ctx, "wiki", []string{"wrong-space:node"})
	require.NoError(t, err)
	require.False(t, report.AllMetadataVerified)
}
