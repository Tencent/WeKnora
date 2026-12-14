package wecomdrive

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode"

	"github.com/stretchr/testify/require"
	"golang.org/x/term"

	"github.com/Tencent/WeKnora/internal/utils"
)

var wecomLive = flag.Bool("wecom-live", false, "interactive read-only WeCom Drive check")

// TestWeComDriveLive runs only via scripts/test_wecom_drive.sh. Use the
// controlling terminal because go test does not pass through standard input.
func TestWeComDriveLive(t *testing.T) {
	if !*wecomLive {
		t.Skip("run scripts/test_wecom_drive.sh to test a real account")
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Fatal("请在本地交互式终端运行脚本")
	}
	defer func() { _ = tty.Close() }()
	hidden := func(label string) string {
		_, _ = fmt.Fprintf(tty, "%s（输入隐藏）> ", label)
		value, err := term.ReadPassword(int(tty.Fd()))
		_, _ = fmt.Fprintln(tty)
		if err != nil {
			t.Fatal("终端输入失败")
		}
		return strings.TrimSpace(string(value))
	}

	_, _ = fmt.Fprintln(tty, "不修改微盘，不写入知识库。选择普通文件会下载到本机私有临时目录，退出后请自行清理。")
	id := hidden("Bot ID")
	secret := hidden("Secret")
	if id == "" || secret == "" {
		t.Fatal("Bot ID 和 Secret 不能为空")
	}
	api := newClient(id, secret)
	api.onRetry = func(attempt int, delay time.Duration) {
		_, _ = fmt.Fprintf(tty, "企微限流，%g 秒后重试当前请求（%d/%d）。\n", delay.Seconds(), attempt, maxRateRetries)
	}
	defer api.http.CloseIdleConnections()
	if err := api.authenticate(t.Context()); err != nil {
		if errors.Is(err, rateLimited) {
			t.Fatalf("机器人认证仍被限流，请稍后重试。%v", err)
		}
		t.Fatalf("机器人认证失败，请检查 Bot ID 和 Secret。%v", err)
	}
	_, _ = fmt.Fprintln(tty, "机器人认证成功。输入编号进入目录或下载普通文件，输入 n 翻页。")
	if !probeDrive(t.Context(), api, tty, tty, hidden) {
		t.Fail()
	}
}

var probeLabels = map[string]string{
	"space": "微盘空间", "folder": "文件夹", "file": "普通文件",
	"doc": "在线文档", "sheet": "在线表格", "smartsheet": "智能表格",
	"children": "目录浏览", "recent": "最近浏览", "search": "搜索",
}

// Keep page boundaries even when the connector filters out every item in a
// page. Only advance after a successful response, so n retries the same page.
type driveProbeView struct {
	parent string
	files  []diskItem
	seen   map[string]bool
	starts []int
	next   []string
	page   int
}

func (v *driveProbeView) browse(ctx context.Context, api *client, out io.Writer, status map[string]string, cmd string) {
	kind := "children"
	switch {
	case v.parent == "spaces":
		kind = "space"
	case v.parent == "":
		kind = "recent"
	case strings.HasPrefix(v.parent, "search:"):
		kind = "search"
	}
	switch {
	case cmd == "p" && v.page > 0:
		v.page--
	case cmd == "n" && v.page+1 < len(v.starts):
		v.page++
	case len(v.starts) == 0 || cmd == "n":
		var cursor string
		if len(v.starts) > 0 {
			cursor = v.next[v.page]
			if cursor == "" {
				_, _ = fmt.Fprintln(out, "已是最后一页。")
				return
			}
		}
		_, _ = fmt.Fprintf(out, "正在列出第 %d 页…\n", len(v.starts)+1)
		page, next, err := api.listFilesPage(ctx, v.parent, cursor, 20)
		if err == nil && next != "" && slices.Contains(v.next, next) {
			err = errors.New("微盘返回了重复的分页游标")
		}
		if err != nil {
			status[kind] = fmt.Sprintf("失败，已保留 %d 个", len(v.files))
			_, _ = fmt.Fprintf(out, "列表读取%s。可输入 n 重试本页。%v\n", status[kind], err)
			return
		}
		v.page = len(v.starts)
		v.starts = append(v.starts, len(v.files))
		v.next = append(v.next, next)
		if v.seen == nil {
			v.seen = make(map[string]bool)
		}
		for _, f := range page {
			if !v.seen[f.key()] {
				v.seen[f.key()] = true
				v.files = append(v.files, f)
			}
		}
		status[kind] = fmt.Sprintf("返回 %d 个", len(v.files))
		if next != "" {
			status[kind] += "，还有下一页"
		}
	}
	end := len(v.files)
	if v.page+1 < len(v.starts) {
		end = v.starts[v.page+1]
	}
	if v.parent == "spaces" && v.next[v.page] == "" {
		_, _ = fmt.Fprintf(out, "可见微盘空间共 %d 个\n", len(v.files))
	}
	for i := v.starts[v.page]; i < end; i++ {
		f := v.files[i]
		_, _ = fmt.Fprintf(out, "%3d  [%s] %s  %s\n",
			i+1, probeLabels[f.Type], probeText(f.Name), probeText(f.folder()))
	}
	if end == v.starts[v.page] {
		_, _ = fmt.Fprintln(out, "本页没有新的可用资源。")
	}
	if v.next[v.page] != "" {
		_, _ = fmt.Fprintf(out, "第 %d 页，输入 n 查看下一页。\n", v.page+1)
	}
}

// Never let a remote file name choose a local path. CreateTemp opens a new
// file with mode 0600 and O_EXCL even when the same file is requested twice.
func saveProbeDownload(dir, name string, data []byte) (string, error) {
	ext := utils.NormalizeImportExtension(filepath.Ext(name))
	if !utils.IsSupportedImportExtension(ext) {
		return "", errors.New("不支持的文件扩展名")
	}
	file, err := os.CreateTemp(dir, "download-*."+ext)
	if err != nil {
		return "", err
	}
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// probeDrive uses the connector's own list and export operations. Selecting
// a directory lists only its immediate children and never starts a sync.
func probeDrive(ctx context.Context, api *client, in io.Reader, out io.Writer, hidden func(string) string) bool {
	status := map[string]string{}
	var files []diskItem
	var downloadDir string
	parents := []*driveProbeView{{parent: "spaces"}}
	list := func(cmd string) {
		view := parents[len(parents)-1]
		view.browse(ctx, api, out, status, cmd)
		files = view.files
	}
	list("")
	input := bufio.NewScanner(in)
	for {
		_, _ = fmt.Fprintln(out, "\n微盘  s 空间 | r 最近 | /关键词 搜索")
		_, _ = fmt.Fprint(out, "编号进入目录、下载普通文件或预览文档 | n 下一页或重试 | p 上一页 | b 返回 | u 链接 | q 退出\n> ")
		if !input.Scan() {
			break
		}
		cmd := strings.TrimSpace(input.Text())
		if cmd == "q" {
			break
		}
		var f diskItem
		switch {
		case cmd == "n" || cmd == "p":
			list(cmd)
			continue
		case cmd == "s" || cmd == "r" || (strings.HasPrefix(cmd, "/") && len(cmd) > 1):
			parent := ""
			if cmd == "s" {
				parent = "spaces"
			}
			if cmd[0] == '/' {
				parent = "search:" + strings.TrimSpace(cmd[1:])
			}
			parents = []*driveProbeView{{parent: parent}}
			list("")
			continue
		case cmd == "b":
			if len(parents) > 1 {
				parents = parents[:len(parents)-1]
			}
			list("")
			continue
		case cmd == "u":
			link, err := url.Parse(hidden("企微文档、在线表格或智能表格链接"))
			if err == nil && link.Scheme == "https" && link.Host == "doc.weixin.qq.com" && link.User == nil {
				f.Type, f.DocID, _ = strings.Cut(strings.Trim(link.Path, "/"), "/")
			}
			online := f.Type == "doc" || f.Type == "sheet" || f.Type == "smartsheet"
			if !online || f.DocID == "" || strings.Contains(f.DocID, "/") {
				_, _ = fmt.Fprintln(out, "请使用 https://doc.weixin.qq.com/ 下的 doc、sheet 或 smartsheet 链接。")
				continue
			}
		default:
			n, err := strconv.Atoi(cmd)
			if err != nil || n < 1 || n > len(files) {
				_, _ = fmt.Fprintln(out, "请输入列表中的编号或菜单命令。")
				continue
			}
			f = files[n-1]
			if f.directory() {
				parents = append(parents, &driveProbeView{parent: f.key()})
				list("")
				continue
			}
		}
		_, _ = fmt.Fprintf(out, "正在读取%s…\n", probeLabels[f.Type])
		limit := utils.GetMaxFileSize()
		data, err := api.read(ctx, f, limit)
		if errors.Is(err, rateLimited) {
			status[f.Type] = "失败，企微限流"
			_, _ = fmt.Fprintf(out, "重试后仍被限流，请稍后重新选择该文件。%v\n", err)
			continue
		}
		if f.Type == "file" {
			status[f.Type] = "失败"
			switch {
			case errors.Is(err, errTooLarge) || int64(len(data)) > limit:
				_, _ = fmt.Fprintln(out, "下载失败，文件超过大小限制。")
				continue
			case err != nil:
				_, _ = fmt.Fprintf(out, "下载失败。%v\n", err)
				continue
			case len(data) == 0:
				_, _ = fmt.Fprintln(out, "下载失败，文件为空。")
				continue
			}
			if downloadDir == "" {
				downloadDir, err = os.MkdirTemp("", "weknora-wecom-*")
				if err != nil {
					_, _ = fmt.Fprintln(out, "本机临时目录创建失败。")
					continue
				}
			}
			saved, err := saveProbeDownload(downloadDir, f.Name, data)
			if err != nil {
				_, _ = fmt.Fprintf(out, "保存文件失败。%v\n", err)
				continue
			}
			status[f.Type] = fmt.Sprintf("已下载 %d 字节", len(data))
			_, _ = fmt.Fprintf(out, "%s，SHA-256 %x\n保存路径 %s\n", status[f.Type], sha256.Sum256(data), saved)
			continue
		}
		if err != nil {
			status[f.Type] = "失败"
			_, _ = fmt.Fprintf(out, "读取失败，请检查文档授权和该文件的访问权限。%v\n", err)
			continue
		}
		status[f.Type] = "未返回正文或单元格"
		content := string(data)
		if strings.TrimSpace(content) != "" {
			status[f.Type] = "已读取内容"
		}
		_, _ = fmt.Fprintf(out, "%s，%d 字节，最多预览 500 字符\n%s\n",
			status[f.Type], len(data), probeText(fmt.Sprintf("%.500s", content)))
	}
	if err := input.Err(); err != nil {
		_, _ = fmt.Fprintln(out, "终端输入失败。")
		return false
	}
	_, _ = fmt.Fprintln(out, "\n验证结果（各项最后一次请求）")
	ok := true
	for _, kind := range []string{"space", "children", "recent", "search", "file", "doc", "sheet", "smartsheet"} {
		result := status[kind]
		if result == "" {
			result = "未测试"
		}
		_, _ = fmt.Fprintf(out, "%s  %s\n", probeLabels[kind], result)
		if strings.HasPrefix(result, "失败") {
			ok = false
		}
	}
	return ok
}

func probeText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

func TestProbeDrive(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	attachment := []byte("\x00\xffprivate-binary\x1b")
	c := mockDrive(t, func(endpoint string, params map[string]any) any {
		switch endpoint {
		case "/disk/files/list":
			switch params["scope"] {
			case "visible_spaces":
				return map[string]any{"files": []diskItem{{ID: "s", Name: "项目", Type: "space"}}}
			case "folder_children":
				require.Equal(t, "s", params["folder_id"])
				return map[string]any{"files": []diskItem{
					{ID: "a", FolderID: "s", Name: "方案", Type: "word", DocID: "doc-a"},
					{ID: "b", FolderID: "s", Name: "成本", Type: "sheet", DocID: "sheet-b"},
					{ID: "c", FolderID: "s", Name: "../../附件.PDF", Type: "file", Size: int64(len(attachment))},
				}}
			}
		case "/disk/files/download":
			require.Equal(t, map[string]any{"file_id": "c"}, params)
			return map[string]any{"file_path": base64.StdEncoding.EncodeToString(attachment), "size": len(attachment)}
		case "/doc/contents/get":
			require.Equal(t, "doc-a", params["docid"])
			return map[string]string{"content": "正文" + strings.Repeat("中", 498) + "hidden-tail"}
		case "/sheet/get":
			require.Equal(t, "sheet-b", params["docid"])
			return map[string]any{"sheets": []map[string]string{{"sheet_id": "t", "title": "成本表"}}}
		case "/sheet/ranges/get":
			return map[string]string{"content": "项目,费用\n设计,123"}
		case "/smartsheet/get":
			require.Equal(t, "s3_example", params["docid"])
			return map[string]any{"sheets": []map[string]string{{"sheet_id": "t", "title": "跟进记录"}}}
		case "/smartsheet/records/list":
			require.Equal(t, "s3_example", params["docid"])
			return map[string]any{"records": []map[string]any{{"values": map[string]string{"状态": "已完成"}}}}
		}
		t.Fatalf("unexpected request %s", endpoint)
		return nil
	})
	api := c.newClient("bot", "secret")
	var out strings.Builder
	input := strings.NewReader("1\n1\n2\n3\n3\nb\nu\nq\n")
	ok := probeDrive(t.Context(), api, input, &out, func(_ string) string {
		return "https://doc.weixin.qq.com/smartsheet/s3_example?scode=private-code#section"
	})
	require.True(t, ok)
	for _, want := range []string{"微盘空间  返回 1 个", "正文", "设计,123", "状态: 已完成", "普通文件  已下载"} {
		require.Contains(t, out.String(), want)
	}
	paths, err := filepath.Glob(filepath.Join(tmp, "weknora-wecom-*", "download-*.pdf"))
	require.NoError(t, err)
	require.Len(t, paths, 2)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, attachment, data)
		require.Contains(t, out.String(), "保存路径 "+path)
		for _, name := range []string{path, filepath.Dir(path)} {
			info, err := os.Stat(name)
			require.NoError(t, err)
			require.Zero(t, info.Mode().Perm()&0o077)
		}
	}
	require.Contains(t, out.String(), fmt.Sprintf("%d 字节，SHA-256 %x", len(attachment), sha256.Sum256(attachment)))
	require.NotContains(t, out.String(), "private-binary")
	require.NotContains(t, out.String(), base64.StdEncoding.EncodeToString(attachment))
	require.Equal(t, 3, strings.Count(out.String(), "  已读取内容"))
	require.NotContains(t, out.String(), "private-code")
	require.NotContains(t, out.String(), "hidden-tail")
}

func TestProbeDriveReselectAfterDownloadRateLimit(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	synctest.Test(t, func(t *testing.T) {
		attempts := 0
		c := mockDrive(t, func(endpoint string, params map[string]any) any {
			if endpoint == "/disk/files/list" {
				if params["scope"] == "visible_spaces" {
					return map[string]any{}
				}
				return map[string]any{"files": []diskItem{{ID: "a", Type: "file", Name: "example.csv", Size: 4}}}
			}
			require.Equal(t, "/disk/files/download", endpoint)
			require.Equal(t, "a", params["file_id"])
			attempts++
			if attempts <= 3 {
				return map[string]int{"errcode": 850005}
			}
			return map[string]string{"file_content": "a,b\n"}
		})
		start := time.Now()
		var out strings.Builder
		api := c.newClient("bot", "secret")
		require.True(t, probeDrive(t.Context(), api, strings.NewReader("r\n1\n1\nq\n"), &out, nil))
		require.Equal(t, 90*time.Second, time.Since(start))
		require.Equal(t, 4, attempts)
		require.Contains(t, out.String(), "重试后仍被限流")
		require.NotContains(t, out.String(), "请检查微盘文件访问权限")
		require.Contains(t, out.String(), "已下载 4 字节")
	})
	paths, err := filepath.Glob(filepath.Join(tmp, "weknora-wecom-*", "download-*.csv"))
	require.NoError(t, err)
	require.Len(t, paths, 1)
}

func TestProbeDriveInvalidDownload(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		if endpoint == "/disk/files/list" {
			if p["scope"] == "visible_spaces" {
				return map[string]any{}
			}
			return map[string]any{"files": []diskItem{
				{ID: "bad", Name: "受限.txt", Type: "file"},
				{ID: "empty", Name: "空.txt", Type: "file"},
				{ID: "short", Name: "截断.txt", Type: "file", Size: 10},
			}}
		}
		require.Equal(t, "/disk/files/download", endpoint)
		switch p["file_id"] {
		case "bad":
			return map[string]any{"error": map[string]any{"code": 403, "message": "private-error"}}
		case "empty":
			return map[string]any{}
		default:
			return map[string]string{"file_path": "YWJj"}
		}
	})
	var out strings.Builder
	ok := probeDrive(t.Context(), c.newClient("bot", "secret"), strings.NewReader("r\n1\n2\n3\nq\n"), &out, nil)
	require.False(t, ok)
	for _, want := range []string{"403", "文件为空", "expected 10 bytes, received 3", "普通文件  失败"} {
		require.Contains(t, out.String(), want)
	}
	require.NotContains(t, out.String(), "private-error")
	entries, err := os.ReadDir(tmp)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestProbeDrivePages(t *testing.T) {
	var calls, retries int
	var previews []any
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		if endpoint == "/doc/contents/get" {
			previews = append(previews, p["docid"])
			return map[string]string{"content": "正文"}
		}
		calls++
		require.Equal(t, float64(20), p["limit"])
		switch p["scope"] {
		case "visible_spaces":
			if p["cursor"] == nil {
				return map[string]any{"has_more": true, "next_cursor": "private-space"}
			}
			require.Equal(t, "private-space", p["cursor"])
			return map[string]any{"files": []diskItem{{ID: "s", Type: "space", Name: "空间"}}}
		case "folder_children":
			require.Equal(t, "s", p["folder_id"])
			first := diskItem{ID: "1", FolderID: "s", Name: "甲", Type: "word", DocID: "first"}
			if p["cursor"] == nil {
				return map[string]any{"files": []diskItem{first}, "has_more": true, "next_cursor": "private-child"}
			}
			require.Equal(t, "private-child", p["cursor"])
			retries++
			if retries == 1 {
				return map[string]int{"errcode": 403}
			}
			require.Equal(t, []any{"first"}, previews)
			second := diskItem{ID: "2", FolderID: "s", Name: "乙", Type: "word", DocID: "second"}
			return map[string]any{"files": []diskItem{first, second}}
		case "recent_files":
			if p["cursor"] == nil {
				return map[string]any{"has_more": true, "next_cursor": "private-recent"}
			}
			require.Equal(t, "private-recent", p["cursor"])
		default:
			require.Equal(t, "/disk/files/search", endpoint)
			require.Equal(t, []any{"示例"}, p["keywords"])
			if p["cursor"] == nil {
				return map[string]any{"has_more": true, "next_cursor": "private-search"}
			}
			require.Equal(t, "private-search", p["cursor"])
		}
		return map[string]any{}
	})
	var out strings.Builder
	input := strings.NewReader("n\n1\nn\n1\nn\np\nn\n2\nb\nr\nn\n/示例\nn\nq\n")
	require.True(t, probeDrive(t.Context(), c.newClient("bot", "secret"), input, &out, nil))
	require.Equal(t, 9, calls)
	require.Equal(t, []any{"first", "second"}, previews)
	require.Contains(t, out.String(), "已保留 1 个。可输入 n 重试")
	require.Contains(t, out.String(), "目录浏览  返回 2 个")
	require.NotContains(t, out.String(), "private-")
}

func TestProbeDriveCanReadLinksAfterSpaceListingFails(t *testing.T) {
	c := mockDrive(t, func(endpoint string, params map[string]any) any {
		switch endpoint {
		case "/disk/files/list":
			return map[string]any{"error": map[string]any{"code": 403, "message": "private-error"}}
		case "/doc/contents/get":
			require.Equal(t, "test-doc", params["docid"])
			return map[string]string{"content": "可见正文"}
		case "/sheet/get":
			return map[string]any{"sheets": []map[string]string{{"sheet_id": "t", "title": "空表"}}}
		case "/sheet/ranges/get":
			return map[string]any{}
		}
		t.Fatalf("unexpected request %s", endpoint)
		return nil
	})
	var out strings.Builder
	links := []string{
		"https://example.org/doc/test-doc", "https://doc.weixin.qq.com/doc/test-doc",
		"https://doc.weixin.qq.com/sheet/test-sheet",
	}
	input := strings.NewReader("u\nu\nu\nq\n")
	ok := probeDrive(t.Context(), c.newClient("bot", "secret"), input, &out, func(_ string) string {
		link := links[0]
		links = links[1:]
		return link
	})
	require.False(t, ok)
	for _, want := range []string{
		"403", "微盘空间  失败", "请使用 https://doc.weixin.qq.com/",
		"在线文档  已读取内容", "在线表格  未返回正文或单元格", "智能表格  未测试",
	} {
		require.Contains(t, out.String(), want)
	}
	require.NotContains(t, out.String(), "private-error")
}

func TestProbeDriveReportsChildListingFailure(t *testing.T) {
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		require.Equal(t, "/disk/files/list", endpoint)
		if p["scope"] == "visible_spaces" {
			return map[string]any{"files": []diskItem{{ID: "s", Name: "Space", Type: "space"}}}
		}
		return map[string]any{"error": map[string]any{"code": 403}}
	})
	var out strings.Builder
	ok := probeDrive(t.Context(), c.newClient("bot", "secret"), strings.NewReader("1\nb\nq\n"), &out, nil)
	require.False(t, ok)
	require.Contains(t, out.String(), "微盘空间  返回 1 个")
	require.Contains(t, out.String(), "目录浏览  失败")
}
