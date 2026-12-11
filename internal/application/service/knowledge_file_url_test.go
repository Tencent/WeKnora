package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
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
		name, path, disposition, supplied, want string
	}{
		{"extended", "/?id=42", "attachment; filename*=UTF-8''%E6%8A%A5%E5%91%8A.txt", "", "报告.txt"},
		{"extended with fallback", "/?id=42", "attachment; filename=report.txt; filename*=UTF-8''%E6%8A%A5%E5%91%8A.txt", "", "报告.txt"},
		{"quoted semicolon", "/?id=42", `attachment; filename="Q4; final.txt"`, "", "Q4; final.txt"},
		{"unquoted legacy name", "/?id=42", "attachment; filename=annual report.txt", "", "annual report.txt"},
		{"explicit name", "/download?id=42", "attachment; filename=remote.txt", "local.txt", "local.txt"},
		{"non-root download", "/download?id=42", "attachment; filename=remote.txt", "", "remote.txt"},
		{"missing header", "/?id=42", "", "", "document.txt"},
		{"blank header name", "/from-path.txt", `attachment; filename="   "`, "", "from-path.txt"},
		{"malformed fallback with extended", "/download", "attachment; filename=??.txt; filename*=UTF-8''%E6%8A%A5%E5%91%8A.txt", "", "报告.txt"},
		{"windows path", "/download", `attachment; filename="C:\docs\report.txt"`, "", "report.txt"},
		{"different extension", "/download", "attachment; filename=report.html", "", "report.txt"},
		{"unsupported extension", "/download", "attachment; filename=report.exe", "", "report.txt"},
		{"no extension", "/download", "attachment; filename=report", "", "report.txt"},
		{"legacy single quotes", "/download", "attachment; filename='report.txt'", "", "report.txt"},
		{"decoded control", "/fallback.txt", "attachment; filename*=UTF-8''report%0A.txt", "", "fallback.txt"},
		{"invalid UTF-8", "/fallback.txt", "attachment; filename*=UTF-8''%FF.txt", "", "fallback.txt"},
		{"long header", "/fallback.txt", "attachment; filename=" + strings.Repeat("a", 4096), "", "fallback.txt"},
		{"long unicode name", "/download", `attachment; filename="` + strings.Repeat("文", 100) + `.txt"`, "", strings.Repeat("文", 77) + ".txt"},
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
			_, err := svc.CreateKnowledgeFromURL(ctx, "kb-1", server.URL+tc.path, tc.supplied, "txt", nil, "", nil, "", nil)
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
