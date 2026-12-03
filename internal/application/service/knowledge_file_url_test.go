package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

func TestCreateKnowledgeFromURLContentDisposition(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	secutils.ResetSSRFWhitelistForTest()
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	for _, tc := range []struct {
		name, disposition, supplied, want string
	}{
		{"extended", "attachment; filename*=UTF-8''%E6%8A%A5%E5%91%8A.txt", "", "报告.txt"},
		{"extended with fallback", "attachment; filename=report.txt; filename*=UTF-8''%E6%8A%A5%E5%91%8A.txt", "", "报告.txt"},
		{"quoted semicolon", `attachment; filename="Q4; final.txt"`, "", "Q4; final.txt"},
		{"unquoted legacy name", "attachment; filename=annual report.txt", "", "annual report.txt"},
		{"explicit name", "attachment; filename=remote.txt", "local.txt", "local.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Disposition", tc.disposition)
				_, _ = w.Write([]byte("sample document"))
			}))
			defer server.Close()

			queue := &replaceFileEnqueuer{events: &[]string{}}
			svc := &knowledgeService{
				repo:      &createKnowledgeFileRepoStub{},
				kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
				task:      queue,
				fileSvc:   file.NewLocalFileService(t.TempDir(), ""),
			}
			ctx := newCreateKnowledgeFileContext()
			_, err := svc.CreateKnowledgeFromURL(ctx, "kb-1", server.URL+"/?id=42", tc.supplied, "txt", nil, "", nil, "", nil)
			require.NoError(t, err)
			require.Len(t, queue.payloads, 1)

			payload := queue.payloads[0]
			body, err := downloadFileFromURL(ctx, payload.FileURL, &payload.FileName, &payload.FileType)
			require.NoError(t, err)
			require.Equal(t, "sample document", string(body))
			_, err = svc.fileSvc.SaveBytes(ctx, body, payload.TenantID, payload.FileName, true)
			require.NoError(t, err)
			require.Equal(t, tc.want, payload.FileName)
		})
	}
}
