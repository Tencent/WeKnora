package wecomdrive

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadSpreadsheetsAndSmartRecords(t *testing.T) {
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		switch endpoint {
		case "/disk/files/get":
			kind := p["file_id"].(string)
			return map[string]any{"file": diskItem{ID: kind, Type: kind, Name: "业务表", DocID: "online-" + kind}}
		case "/sheet/get":
			require.Equal(t, "online-sheet", p["docid"])
			return map[string]any{"sheets": []map[string]any{
				{"sheet_id": "A", "title": "一月", "data_range": "A1:B2"},
				{"sheet_id": "B", "title": "二月", "data_range": "A1:B2"},
			}}
		case "/sheet/ranges/get":
			require.Equal(t, "online-sheet", p["docid"])
			require.Equal(t, "csv", p["mode"])
			require.Equal(t, "A1:B2", p["range"])
			if p["sheet_id"] == "A" {
				return map[string]string{"content": "name,total\nJane,8"}
			}
			return map[string]string{"file_path": "name,total\nJane,11"}
		case "/smartsheet/get":
			require.Equal(t, "online-smartsheet", p["docid"])
			return map[string]any{"sheets": []map[string]any{
				{"sheet_id": "dash", "title": "图表", "type": "dashboard"},
				{"sheet_id": "f", "title": "订单", "type": "smartsheet", "field_count": 150},
			}}
		case "/smartsheet/records/list":
			require.Equal(t, "online-smartsheet", p["docid"])
			require.Equal(t, "f", p["sheet_id"])
			require.Equal(t, "records", p["type"])
			require.Equal(t, "field_title", p["key_type"])
			require.Equal(t, float64(66), p["limit"])
			if p["cursor"] == nil {
				return map[string]any{
					"records": []map[string]any{{"values": map[string]any{
						"数量": 3, "附件": []any{map[string]string{"title": "示例.pdf", "fileUrl": "private-url"}},
						"员工": []any{map[string]string{"userName": "Jane", "userId": "private-id"}},
						"完成": false,
					}}},
					"has_more": true, "next_cursor": "2",
				}
			}
			require.Equal(t, "2", p["cursor"])
			return map[string]any{"records": []map[string]any{{"values": map[string]any{
				"分类": []any{map[string]string{"text": "文本"}, map[string]string{"text": "选项"}},
			}}}}
		}
		t.Fatalf("unexpected request %s", endpoint)
		return nil
	})
	items, err := c.FetchAll(t.Context(), config(), []string{"sheet:sheet", "smartsheet:smartsheet"})
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, "业务表.md", items[0].FileName)
	require.Equal(t, "## 一月\n\nname,total\nJane,8\n\n## 二月\n\nname,total\nJane,11\n\n", string(items[0].Content))
	text := string(items[1].Content)
	for _, want := range []string{"## 订单", "数量: 3", "附件: 示例.pdf", "员工: Jane", "完成: false", "分类: 文本, 选项"} {
		require.Contains(t, text, want)
	}
	require.NotContains(t, text, "private")
	require.NotContains(t, text, "图表")
}

func TestIncompleteWorkbookIsNotEmitted(t *testing.T) {
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		switch endpoint {
		case "/disk/files/get":
			return map[string]any{"file": diskItem{ID: "s", Type: "smartsheet", Name: "Sheet", DocID: "123"}}
		case "/smartsheet/get":
			return map[string]any{"sheets": []map[string]string{{"sheet_id": "A", "type": "smartsheet"}}}
		case "/smartsheet/records/list":
			if p["cursor"] != nil {
				return map[string]any{"errcode": 538005, "errmsg": "private"}
			}
			return map[string]any{
				"records":  []map[string]any{{"values": map[string]any{"field": "partial"}}},
				"has_more": true, "next_cursor": "next",
			}
		}
		t.Fatalf("unexpected request %s", endpoint)
		return nil
	})
	items, cur, err := c.FetchIncremental(t.Context(), config("smartsheet:s"), nil)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Empty(t, items[0].Content)
	require.Empty(t, items[0].URL)
	require.Contains(t, items[0].Metadata["error"], "538005")
	require.NotContains(t, items[0].Metadata["error"], "private")
	require.Empty(t, cur.ConnectorCursor)
}

func TestDriveContentLimitsAndEncodings(t *testing.T) {
	t.Setenv("MAX_FILE_SIZE_MB", "1")
	c := mockDrive(t, func(endpoint string, p map[string]any) any {
		switch endpoint {
		case "/disk/files/get":
			id := p["file_id"].(string)
			file := diskItem{ID: id, Name: "资料.txt", Type: "file"}
			if id == "large" {
				file.Size = 2 << 20
			}
			if id == "d" {
				file.Type = "word"
				file.DocID = "doc-id"
				file.Name = "A/B"
			}
			return map[string]any{"file": file}
		case "/doc/contents/get":
			return map[string]any{"file_path": map[string]any{"content": "IyBUaXRsZQ==", "content_encoding": "base64"}}
		case "/disk/files/download":
			switch p["file_id"] {
			case "invalid":
				return map[string]string{"file_path": "!!"}
			case "short":
				return map[string]any{"file_content": "unexpected", "size": 1}
			case "base64":
				return map[string]any{"file_path": "cGxhaW4=", "size": 5}
			case "text":
				return map[string]any{"file_path": map[string]string{"content": "原文", "content_encoding": "utf-8"}}
			case "overflow":
				return map[string]any{"file_content": strings.Repeat("x", (1<<20)+1)}
			}
		}
		t.Fatalf("unexpected request %s %v", endpoint, p)
		return nil
	})
	cfg := config("file:large", "file:overflow", "file:invalid", "file:short", "file:base64", "file:text", "doc:d")
	items, cur, err := c.FetchIncremental(t.Context(), cfg, nil)
	require.NoError(t, err)
	require.Len(t, items, 7)
	require.Equal(t, "wecom_drive_file_too_large", items[0].Metadata["error_reason_code"])
	require.Equal(t, "wecom_drive_file_too_large", items[1].Metadata["error_reason_code"])
	for i := range 4 {
		require.NotEmpty(t, items[i].Metadata["error"], fmt.Sprint(i))
		require.Empty(t, items[i].Content)
	}
	require.Equal(t, "plain", string(items[4].Content))
	require.Equal(t, "原文", string(items[5].Content))
	require.Equal(t, "A_B.md", items[6].FileName)
	require.Equal(t, "# Title", string(items[6].Content))
	require.Len(t, cur.ConnectorCursor, 3)
}

func TestEmptyWorkbookKeepsPreviousContent(t *testing.T) {
	for _, kind := range []string{"sheet", "smartsheet"} {
		t.Run(kind, func(t *testing.T) {
			empty := false
			c := mockDrive(t, func(endpoint string, _ map[string]any) any {
				switch endpoint {
				case "/disk/files/get":
					return map[string]any{"file": diskItem{ID: "1", Type: kind, Name: "Book", DocID: "doc-1"}}
				case "/sheet/get", "/smartsheet/get":
					return map[string]any{"sheets": []map[string]string{{"sheet_id": "a", "title": "Sales"}}}
				case "/sheet/ranges/get":
					if empty {
						return map[string]string{"content": "\r\n"}
					}
					return map[string]string{"content": "Revenue\n123"}
				case "/smartsheet/records/list":
					values := map[string]any{}
					if !empty {
						values["Revenue"] = 123
					}
					return map[string]any{"records": []map[string]any{{"values": values}}}
				}
				t.Fatal(endpoint)
				return nil
			})
			cfg := config(kind + ":1")
			items, initial, err := c.FetchIncremental(t.Context(), cfg, nil)
			require.NoError(t, err)
			require.Len(t, items, 1)
			require.Contains(t, string(items[0].Content), "123")
			empty = true
			items, next, err := c.FetchIncremental(t.Context(), cfg, initial)
			require.NoError(t, err)
			require.Len(t, items, 1)
			require.Empty(t, items[0].Content)
			require.NotEmpty(t, items[0].Metadata["error"])
			require.Equal(t, initial.ConnectorCursor, next.ConnectorCursor)
		})
	}
}

func TestDriveTruncatedDownloadRemainsRetryable(t *testing.T) {
	downloads := 0
	c := mockDrive(t, func(endpoint string, _ map[string]any) any {
		if endpoint == "/disk/files/list" {
			return map[string]any{"files": []diskItem{{
				ID: "a", FolderID: "f", Type: "file", Name: "data.csv", Size: 4, Updated: "2026-01-02 03:04:05",
			}}}
		}
		require.Equal(t, "/disk/files/download", endpoint)
		downloads++
		if downloads == 1 {
			return map[string]string{"file_path": "YWJj"}
		}
		return map[string]string{"file_content": "a,b\n"}
	})
	cfg := config("folder:f")
	items, cursor, err := c.FetchIncremental(t.Context(), cfg, nil)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Empty(t, items[0].Content)
	require.Contains(t, items[0].Metadata["error"], "size mismatch")
	require.Empty(t, cursor.ConnectorCursor)

	items, cursor, err = c.FetchIncremental(t.Context(), cfg, cursor)
	require.NoError(t, err)
	require.Equal(t, 2, downloads)
	require.Len(t, items, 1)
	require.Equal(t, "a,b\n", string(items[0].Content))
	require.Contains(t, cursor.ConnectorCursor, "file:a")
}
