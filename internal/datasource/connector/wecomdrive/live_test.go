package wecomdrive

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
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

	_, _ = fmt.Fprintln(tty, "仅列出可见资源和预览所选内容，不修改微盘，不写入知识库。")
	id := hidden("Bot ID")
	secret := hidden("Secret")
	if id == "" || secret == "" {
		t.Fatal("Bot ID 和 Secret 不能为空")
	}
	api := newClient(id, secret)
	defer api.http.CloseIdleConnections()
	if err := api.authenticate(t.Context()); err != nil {
		t.Fatalf("机器人认证失败，请检查 Bot ID 和 Secret。%v", err)
	}
	_, _ = fmt.Fprintln(tty, "机器人认证成功。输入 u 可单独测试文档链接，链接中的分享参数会被忽略。")
	if !probeDrive(t.Context(), api, tty, tty, hidden) {
		t.Fail()
	}
}

var probeLabels = map[string]string{
	"space": "微盘空间", "folder": "文件夹", "file": "普通文件",
	"doc": "在线文档", "sheet": "在线表格", "smartsheet": "智能表格",
	"children": "目录浏览", "recent": "最近浏览", "search": "搜索",
}

// probeDrive uses the connector's own list and export operations. Selecting
// a directory lists only its immediate children and never starts a sync.
func probeDrive(ctx context.Context, api *client, in io.Reader, out io.Writer, hidden func(string) string) bool {
	status := map[string]string{}
	var files []diskItem
	parents := []string{"spaces"}
	list := func(parent string) {
		kind := "children"
		switch {
		case parent == "spaces":
			kind = "space"
		case parent == "":
			kind = "recent"
		case strings.HasPrefix(parent, "search:"):
			kind = "search"
		}
		_, _ = fmt.Fprintln(out, "正在列出资源…")
		var err error
		files, err = api.list(ctx, parent)
		if err != nil {
			_, _ = fmt.Fprintf(out, "列表读取失败，请检查微盘授权。%v\n", err)
			status[kind] = "失败"
			return
		}
		status[kind] = fmt.Sprintf("返回 %d 个", len(files))
		if parent == "spaces" {
			_, _ = fmt.Fprintf(out, "可见微盘空间共 %d 个\n", len(files))
		}
		if len(files) == 0 {
			_, _ = fmt.Fprintln(out, "未列出可用资源。可尝试 r、/关键词 或 u。")
		}
		for i, f := range files {
			_, _ = fmt.Fprintf(out, "%3d  [%s] %s  %s\n",
				i+1, probeLabels[f.Type], probeText(f.Name), probeText(f.folder()))
		}
	}
	list("spaces")
	input := bufio.NewScanner(in)
	for {
		_, _ = fmt.Fprint(out, "\n编号进入或预览 | b 上级 | s 空间 | r 最近 | /关键词 搜索 | u 链接 | q 退出\n> ")
		if !input.Scan() {
			break
		}
		cmd := strings.TrimSpace(input.Text())
		if cmd == "q" {
			break
		}
		var f diskItem
		switch {
		case cmd == "s" || cmd == "r" || (strings.HasPrefix(cmd, "/") && len(cmd) > 1):
			parent := ""
			if cmd == "s" {
				parent = "spaces"
			}
			if cmd[0] == '/' {
				parent = "search:" + strings.TrimSpace(cmd[1:])
			}
			parents = []string{parent}
			list(parent)
			continue
		case cmd == "b":
			if len(parents) > 1 {
				parents = parents[:len(parents)-1]
			}
			list(parents[len(parents)-1])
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
				parents = append(parents, f.key())
				list(f.key())
				continue
			}
			if f.Type == "file" {
				_, _ = fmt.Fprintln(out, "本次只验证在线内容，已跳过普通文件下载。")
				continue
			}
		}
		_, _ = fmt.Fprintf(out, "正在读取%s…\n", probeLabels[f.Type])
		data, err := api.read(ctx, f, utils.GetMaxFileSize())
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
	for _, kind := range []string{"space", "children", "recent", "search", "doc", "sheet", "smartsheet"} {
		result := status[kind]
		if result == "" {
			result = "未测试"
		}
		_, _ = fmt.Fprintf(out, "%s  %s\n", probeLabels[kind], result)
		if result == "失败" {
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
					{ID: "c", FolderID: "s", Name: "附件.pdf", Type: "file"},
				}}
			}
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
	input := strings.NewReader("1\n1\n2\n3\nb\nu\nq\n")
	ok := probeDrive(t.Context(), api, input, &out, func(_ string) string {
		return "https://doc.weixin.qq.com/smartsheet/s3_example?scode=private-code#section"
	})
	require.True(t, ok)
	for _, want := range []string{"微盘空间  返回 1 个", "正文", "设计,123", "状态: 已完成", "已跳过普通文件下载"} {
		require.Contains(t, out.String(), want)
	}
	require.Equal(t, 3, strings.Count(out.String(), "  已读取内容"))
	require.NotContains(t, out.String(), "private-code")
	require.NotContains(t, out.String(), "hidden-tail")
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
