package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// Test-only prototype for the proposed feishu_links source. It is deliberately
// unregistered and does not change personal import's update-disabled contract.
func prototypeLinkPlan(links []string) ([]PersonalResource, error) {
	if len(links) < 1 || len(links) > 100 {
		return nil, errors.New("invalid_link_count")
	}
	seen := map[string]bool{}
	plan := []PersonalResource{}
	for _, link := range links {
		r, err := ParsePersonalResourceURL(link)
		if err != nil {
			return nil, err
		}
		switch r.Type {
		case "docx", "sheet", "bitable", "file":
		default:
			return nil, ErrUnsupportedPersonalResource
		}
		key := PersonalResourceID(r)
		if !seen[key] {
			plan = append(plan, r)
			seen[key] = true
		}
	}
	return plan, nil
}

func TestFeishuLinksPrototypePlanAndLiveRevisionContract(t *testing.T) {
	links := []string{"https://test.feishu.cn/docx/doc", "https://test.feishu.cn/sheets/sheet", "https://test.feishu.cn/base/base", "https://test.feishu.cn/file/file", "https://test.feishu.cn/docx/doc#section"}
	plan, err := prototypeLinkPlan(links)
	require.NoError(t, err)
	require.Len(t, plan, 4)
	_, err = prototypeLinkPlan([]string{"https://evil.example/docx/doc"})
	require.Error(t, err)
	_, err = prototypeLinkPlan(make([]string, 101))
	require.Error(t, err)
	var revision atomic.Int64
	revision.Store(1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/open-apis/drive/v1/metas/batch_query", r.URL.Path)
		require.Equal(t, "Bearer bound-application", r.Header.Get("Authorization"))
		var request struct {
			Docs []struct {
				Token string `json:"doc_token"`
				Type  string `json:"doc_type"`
			} `json:"request_docs"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		require.Len(t, request.Docs, 1)
		doc := request.Docs[0]
		fmt.Fprintf(w, `{"code":0,"data":{"metas":[{"doc_token":%q,"doc_type":%q,"title":"fixture","latest_modify_time":"%d"}]}}`, doc.Token, doc.Type, revision.Load())
	}))
	defer server.Close()
	client := fastRetryClient(&Config{AppID: "prototype", AppSecret: "must-not-be-used", BaseURL: server.URL}, 0)
	ctx := WithApplicationTables(WithApplicationIdentityValidation(context.Background(), func(context.Context) (string, error) { return "bound-application", nil }, func(context.Context) error { return nil }))
	for _, resource := range plan {
		first, err := client.resolveResource(ctx, resource)
		require.NoError(t, err)
		revision.Add(1)
		second, err := client.resolveResource(ctx, resource)
		require.NoError(t, err)
		require.Equal(t, PersonalResourceID(first), PersonalResourceID(second))
		require.NotEqual(t, first.Modified, second.Modified)
	}
}
