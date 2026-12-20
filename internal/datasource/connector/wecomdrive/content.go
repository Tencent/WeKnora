package wecomdrive

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

var errTooLarge = errors.New("WeCom file exceeds the configured file size limit")

// The CLI's x-wecom-file-save directive receives the actual data in file_path.
// It is never a path for the WeKnora server to open.
type fileResult struct {
	Content     string          `json:"content"`
	FileContent string          `json:"file_content"`
	FilePath    json.RawMessage `json:"file_path"`
}

func (r fileResult) bytes(binary bool) ([]byte, error) {
	if r.FileContent != "" {
		return []byte(r.FileContent), nil
	}
	if r.Content != "" || len(r.FilePath) == 0 {
		return []byte(r.Content), nil
	}
	var payload struct {
		Content  string `json:"content"`
		Encoding string `json:"content_encoding"`
	}
	if binary {
		payload.Encoding = "base64"
	}
	var err error
	if r.FilePath[0] == '"' {
		err = json.Unmarshal(r.FilePath, &payload.Content)
	} else {
		err = json.Unmarshal(r.FilePath, &payload)
	}
	if err != nil {
		return nil, errors.New("invalid WeCom file data")
	}
	if payload.Encoding == "base64" {
		return base64.StdEncoding.DecodeString(payload.Content)
	}
	return []byte(payload.Content), nil
}

func (c *client) read(ctx context.Context, f diskItem, limit int64) ([]byte, error) {
	if f.Type == "file" {
		if f.Size > limit {
			return nil, errTooLarge
		}
		var data struct {
			fileResult
			Size int64 `json:"size"`
		}
		if err := c.call(ctx, "/disk/files/download", map[string]string{"file_id": f.ID}, &data); err != nil {
			return nil, err
		}
		content, err := data.bytes(true)
		if err != nil {
			return nil, err
		}
		// A download can omit its size. Never checkpoint a truncated body
		// against the original file's size and modification time.
		for _, expected := range []int64{f.Size, data.Size} {
			if expected > 0 && int64(len(content)) != expected {
				return nil, fmt.Errorf("WeCom download size mismatch (expected %d bytes, received %d)",
					expected, len(content))
			}
		}
		return content, nil
	}
	docID := f.DocID
	if docID == "" {
		docID = f.DocURL
	}
	if docID == "" {
		return nil, errors.New("WeCom Drive returned no document identifier")
	}
	if f.Type == "doc" {
		var data fileResult
		params := map[string]string{"docid": docID, "content_type": "markdown"}
		if err := c.call(ctx, "/doc/contents/get", params, &data); err != nil {
			return nil, fmt.Errorf("check WeCom document authorization: %w", err)
		}
		return data.bytes(false)
	}

	// Assemble one Markdown document per workbook. Never emit a partial
	// replacement when one of the worksheets or record pages fails.
	var book struct {
		Sheets []struct {
			ID     string `json:"sheet_id"`
			Title  string `json:"title"`
			Type   string `json:"type"`
			Range  string `json:"data_range"`
			Fields int    `json:"field_count"`
		} `json:"sheets"`
	}
	if err := c.call(ctx, "/"+f.Type+"/get", map[string]string{"docid": docID}, &book); err != nil {
		return nil, fmt.Errorf("check WeCom document authorization: %w", err)
	}
	var out bytes.Buffer
	for _, sheet := range book.Sheets {
		if f.Type == "smartsheet" && sheet.Type != "" && sheet.Type != "smartsheet" {
			continue
		}
		if sheet.ID == "" {
			return nil, errors.New("missing WeCom worksheet ID")
		}
		params := map[string]any{"docid": docID, "sheet_id": sheet.ID}
		start := out.Len()
		fmt.Fprintf(&out, "## %s\n\n", sheet.Title)
		body := out.Len()
		if f.Type == "sheet" {
			params["mode"] = "csv"
			if sheet.Range != "" {
				params["range"] = sheet.Range
			}
			var data fileResult
			if err := c.call(ctx, "/sheet/ranges/get", params, &data); err != nil {
				return nil, err
			}
			csv, err := data.bytes(false)
			if err != nil {
				return nil, err
			}
			if len(bytes.TrimSpace(csv)) == 0 && sheet.Range != "" {
				return nil, errors.New("missing WeCom worksheet data")
			}
			out.Write(csv)
			out.WriteString("\n\n")
		} else {
			// WeCom requires strictly fewer than 10,000 cells per records request.
			rows := min(100, 9999/max(1, sheet.Fields))
			if rows == 0 {
				return nil, errors.New("too many WeCom worksheet columns")
			}
			params["type"], params["key_type"], params["limit"] = "records", "field_title", rows
			if err := c.readRecords(ctx, params, &out, limit); err != nil {
				return nil, err
			}
		}
		// Generated headings must never turn an empty workbook into an
		// apparently successful replacement of the last imported version.
		if len(bytes.TrimSpace(out.Bytes()[body:])) == 0 {
			out.Truncate(start)
		}
		if int64(out.Len()) > limit {
			return nil, errTooLarge
		}
	}
	return out.Bytes(), nil
}

func (c *client) readRecords(ctx context.Context, params map[string]any, out *bytes.Buffer, limit int64) error {
	seen := map[string]bool{}
	for {
		var page struct {
			pagination
			Records []struct {
				Values map[string]any `json:"values"`
			} `json:"records"`
		}
		if err := c.call(ctx, "/smartsheet/records/list", params, &page); err != nil {
			return err
		}
		for _, row := range page.Records {
			for _, title := range slices.Sorted(maps.Keys(row.Values)) {
				if value := cellText(row.Values[title]); value != "" {
					fmt.Fprintf(out, "- %s: %s\n", title, value)
				}
			}
			out.WriteByte('\n')
			if int64(out.Len()) > limit {
				return errTooLarge
			}
		}
		if !page.More {
			return nil
		}
		if err := page.advance(params, seen); err != nil {
			return err
		}
	}
}

// Project structured cells to display values. In particular, attachment and
// image URLs are temporary grants and must not enter the index or cursor.
func cellText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case []any:
		values := make([]string, 0, len(x))
		for _, one := range x {
			if text := cellText(one); text != "" {
				values = append(values, text)
			}
		}
		return strings.Join(values, ", ")
	case map[string]any:
		for _, key := range []string{"text", "title", "userName", "address"} {
			if text, ok := x[key].(string); ok && text != "" {
				return text
			}
		}
		return ""
	default:
		return fmt.Sprint(v)
	}
}
