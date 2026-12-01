package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type iterationKnowledgeStub struct {
	handlerKnowledgeAccessStub
	original []byte
	reads    int
}

func (s *iterationKnowledgeStub) GetKnowledgeFile(_ context.Context, _ string) (io.ReadCloser, string, error) {
	s.reads++
	return io.NopCloser(bytes.NewReader(s.original)), "prd.md", nil
}

func TestIterationWorkbenchRealSources(t *testing.T) {
	root := os.Getenv("ITERATION_TEST_REPOS_ROOT")
	if root == "" {
		t.Skip("set ITERATION_TEST_REPOS_ROOT for the real three-repository fixture")
	}
	original, err := exec.Command("git", "-C", filepath.Join(root, "wf_dhxx"), "show", "606df21c9cbf7ccc03e357dd9ed6e10dc65aca4c:doc/天命台条件限制.md").Output()
	require.NoError(t, err)
	spec, err := os.ReadFile("../../docs/reference/iteration-testing-v1/iteration.yaml")
	require.NoError(t, err)
	registry := filepath.Join(t.TempDir(), "registry.json")
	data, err := json.Marshal(map[string][]json.RawMessage{"kb-1": {spec}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(registry, data, 0600))
	t.Setenv("WEKNORA_ITERATION_REGISTRY", registry)
	t.Setenv("WEKNORA_ITERATION_REPOS_ROOT", root)
	t.Chdir("../..")
	kb := &types.KnowledgeBase{ID: "kb-1", TenantID: 7, CreatorID: "tester"}
	doc := &types.Knowledge{ID: "prd", TenantID: 7, KnowledgeBaseID: kb.ID}
	stub := &iterationKnowledgeStub{handlerKnowledgeAccessStub: handlerKnowledgeAccessStub{knowledge: doc}, original: original}
	h := NewRequirementImpactHandler(nil, &KnowledgeHandler{kgService: stub, kbService: &downloadKBStub{kb: kb}})
	router := gin.New()
	router.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), types.Caller{TenantID: 7, UserID: "tester", Role: types.TenantRoleAdmin})
		c.Request = c.Request.WithContext(types.WithExecutionTenant(ctx, 7))
		c.Next()
	})
	router.POST("/knowledge-bases/:id/knowledge/:knowledge_id/iteration-cases", h.GenerateIterationCases)
	request := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb-1/knowledge/prd/iteration-cases", nil))
		return w
	}
	w := request()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var result struct {
		Data struct {
			Cases []struct {
				Expected string
				Links    []struct{ Target string }
			}
			Evidence []struct{ ID, Role, Base, Head string }
			Pending  []string
		}
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Len(t, result.Data.Cases, 3)
	require.Contains(t, result.Data.Cases[0].Expected, "ConditionNotEnough")
	require.NotEmpty(t, result.Data.Pending)
	targets := map[string]bool{}
	roles := map[string]bool{}
	for _, e := range result.Data.Evidence {
		targets[e.ID] = true
		roles[e.Role] = true
		require.Len(t, e.Base, 40)
		require.Len(t, e.Head, 40)
	}
	require.Equal(t, map[string]bool{"frontend": true, "backend": true, "config": true, "prd": true}, roles)
	for _, item := range result.Data.Cases {
		require.NotEmpty(t, item.Links)
		for _, link := range item.Links {
			require.True(t, targets[link.Target])
		}
	}
	stub.original = []byte("unregistered version")
	w = request()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"cases":[]`)
	doc.KnowledgeBaseID = "kb-other"
	w = request()
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	require.Equal(t, 2, stub.reads)
}
