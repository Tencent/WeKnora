package docparser

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestCSVGBKMatchesUTF8WithoutChangingValues(t *testing.T) {
	input := "编号,说明,数值\r\n00123,\"中文 RG-FW_V1.2.3 & <tag>，换行\n保留\\|原样\",12.50%\r\n"
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	original := bytes.Clone(gbk)
	want, err := csvToMarkdown([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	got, err := csvToMarkdown(gbk)
	if err != nil {
		t.Fatal(err)
	}
	if got != want || !strings.Contains(got, "中文") || !bytes.Equal(gbk, original) {
		t.Fatalf("GBK conversion changed values or original bytes: got %q, want %q", got, want)
	}
	for _, value := range []string{"00123", "12.50%", "RG-FW_V1.2.3", "<tag>", `保留\\\|原样`} {
		if !strings.Contains(got, value) {
			t.Errorf("missing literal %q in %q", value, got)
		}
	}
	// The budget counts rendered UTF-8 bytes, not the smaller GBK upload.
	got, err = csvToMarkdownContext(t.Context(), gbk, len(want)-1)
	if !errors.Is(err, ErrCSVMarkdownTooLarge) || got != "" {
		t.Fatalf("decoded output bypassed budget: got %q, error %v", got, err)
	}
}

func TestCSVUTF8PriorityAndDeclaredEncoding(t *testing.T) {
	for _, input := range []string{"名称,表情\n中文,😀�\n", "name,value\nplain,00123\n"} {
		want, err := csvToMarkdown([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		got, err := csvToMarkdown(append([]byte{0xef, 0xbb, 0xbf}, []byte(input)...))
		if err != nil || got != want {
			t.Fatalf("UTF-8/BOM changed: got %q, want %q, error %v", got, want, err)
		}
	}
	for _, input := range [][]byte{
		{'h', '\n', 0xff},                   // Undefined GBK byte.
		{'h', '\n', 0xd6},                   // Truncated Chinese character.
		{'h', '\n', 0x81, 0x30, 0x81, 0x30}, // GB18030 four-byte form is not GBK.
		{0xef, 0xbb, 0xbf, 0xd6, 0xd0},      // UTF-8 BOM declares UTF-8, not GBK.
		{0xff, 0xfe, 'h', 0, '\n', 0},       // UTF-16 LE.
		{0xfe, 0xff, 0, 'h', 0, '\n'},       // UTF-16 BE.
		{0, 0, 0xfe, 0xff, 0, 0, 0, 'h'},    // UTF-32 BE.
	} {
		got, err := csvToMarkdown(input)
		if !errors.Is(err, ErrCSVEncoding) || got != "" {
			t.Errorf("malformed/unsupported bytes %x persisted: got %q, error %v", input, got, err)
		}
	}
}

func TestCSVGBKStreamingCancellation(t *testing.T) {
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("内容\n" + strings.Repeat("中文", 100000)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := &csvEncodingCancelContext{Context: t.Context()}
	got, err := csvToMarkdownContext(ctx, gbk, maxCSVMarkdownBytes)
	if !errors.Is(err, context.Canceled) || got != "" {
		t.Fatalf("streaming GBK ignored cancellation: %d output bytes, error %v", len(got), err)
	}
}

type csvEncodingCancelContext struct {
	context.Context
	checks int
}

func (c *csvEncodingCancelContext) Err() error {
	c.checks++
	if c.checks >= 5 {
		return context.Canceled
	}
	return nil
}
