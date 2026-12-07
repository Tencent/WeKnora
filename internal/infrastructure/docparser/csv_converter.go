package docparser

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// Match upstream's 64 MiB Markdown-entry budget without importing its unrelated
// ZIP extraction changes. Ragged CSV padding can greatly exceed upload size.
const maxCSVMarkdownBytes = 64 << 20

// ErrCSVMarkdownTooLarge marks deterministic CSV expansion failures.
// Callers should report the failure without retrying the same document.
var ErrCSVMarkdownTooLarge = errors.New("CSV conversion exceeds maximum Markdown size")

// ErrCSVEncoding rejects unsupported or malformed input instead of persisting
// replacement characters. Without an encoding declaration, prefer valid UTF-8
// and otherwise accept GBK only when its decoder reports no replacement runes.
var ErrCSVEncoding = errors.New("CSV must contain valid UTF-8 or GBK text")

// Escape backslashes before pipes and preserve quoted multiline cells inside
// their original table rows.
var csvCellReplacer = strings.NewReplacer(`\`, `\\`, "|", `\|`, "\r\n", "<br />", "\n", "<br />", "\r", "<br />")

func csvToMarkdown(data []byte) (string, error) {
	return csvToMarkdownContext(context.Background(), data, maxCSVMarkdownBytes)
}

func csvToMarkdownContext(ctx context.Context, data []byte, limit int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// A declared Unicode encoding must never fall back to a legacy decoder.
	if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) ||
		bytes.HasPrefix(data, []byte{0x00, 0x00, 0xfe, 0xff}) {
		return "", ErrCSVEncoding
	}
	utf8BOM := bytes.HasPrefix(data, []byte("\xef\xbb\xbf"))
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	gbk := !utf8.Valid(data)
	if utf8BOM && gbk {
		return "", ErrCSVEncoding
	}
	rows, width, contentBytes := 0, 0, 0
	reader := newCSVReader(ctx, data, gbk)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		rows++
		width = max(width, len(record))
		for _, cell := range record {
			// The GBK decoder replaces undefined and incomplete byte sequences
			// with U+FFFD without returning an error. GBK cannot encode that
			// character, so any occurrence here is a decoding failure.
			if gbk && strings.ContainsRune(cell, utf8.RuneError) {
				return "", ErrCSVEncoding
			}
			size, err := csvEscapedSize(ctx, cell, limit-contentBytes)
			if errors.Is(err, ErrCSVMarkdownTooLarge) {
				return "", csvSizeError(limit)
			}
			if err != nil {
				return "", err
			}
			contentBytes += size
		}
		// Check after every row: a late wide row also widens all preceding rows.
		if _, err := csvMarkdownSize(rows, width, contentBytes, limit); err != nil {
			return "", err
		}
	}
	if rows == 0 {
		return "", nil
	}
	size, err := csvMarkdownSize(rows, width, contentBytes, limit)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	// Re-read the input rather than retain every record. Grow only after the
	// entire output has passed preflight; rejected inputs allocate no table.
	var out strings.Builder
	out.Grow(size)
	reader = newCSVReader(ctx, data, gbk)
	for row := 0; row < rows; row++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		record, err := reader.Read()
		if err != nil {
			return "", err
		}
		out.WriteString("| ")
		for col := 0; col < width; col++ {
			if col%1024 == 0 {
				if err := ctx.Err(); err != nil {
					return "", err
				}
			}
			if col > 0 {
				out.WriteString(" | ")
			}
			if col < len(record) {
				writer := csvContextWriter{ctx: ctx, out: &out}
				if _, err := csvCellReplacer.WriteString(writer, record[col]); err != nil {
					return "", err
				}
			}
		}
		out.WriteString(" |\n")
		if row == 0 {
			out.WriteByte('|')
			for col := 0; col < width; col++ {
				if col%1024 == 0 {
					if err := ctx.Err(); err != nil {
						return "", err
					}
				}
				out.WriteString(" --- |")
			}
			out.WriteByte('\n')
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return out.String(), nil
}

func csvSizeError(limit int) error {
	return fmt.Errorf("%w: table would render beyond the limit (%d bytes); reduce the number of rows or columns",
		ErrCSVMarkdownTooLarge, limit)
}

// A row needs 3*width+2 framing bytes; the separator needs 6*width+2.
// Divide before multiplying so even extreme row/column counts cannot overflow.
func csvMarkdownSize(rows, width, contentBytes, limit int) (int, error) {
	if limit < 2 || width > (limit-2)/6 {
		return 0, csvSizeError(limit)
	}
	size := 6*width + 2
	if contentBytes > limit-size {
		return 0, csvSizeError(limit)
	}
	size += contentBytes
	rowBytes := 3*width + 2
	if rows > (limit-size)/rowBytes {
		return 0, csvSizeError(limit)
	}
	return size + rows*rowBytes, nil
}

// Count the exact bytes csvCellReplacer will emit without allocating the
// escaped string. CRLF is replaced once, matching strings.Replacer's ordering.
func csvEscapedSize(ctx context.Context, cell string, remaining int) (int, error) {
	size := 0
	for i := 0; i < len(cell); i++ {
		if i%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
		}
		n := 1
		switch cell[i] {
		case '\\', '|':
			n = 2
		case '\r':
			n = 6
			if i+1 < len(cell) && cell[i+1] == '\n' {
				i++
			}
		case '\n':
			n = 6
		}
		if n > remaining-size {
			return 0, ErrCSVMarkdownTooLarge
		}
		size += n
	}
	return size, nil
}

func newCSVReader(ctx context.Context, data []byte, gbk bool) *csv.Reader {
	var input io.Reader = csvContextReader{ctx: ctx, reader: bytes.NewReader(data)}
	if gbk {
		// Stream both passes; a legacy upload must not allocate an unbounded
		// intermediate UTF-8 copy before the Markdown budget is checked.
		input = transform.NewReader(input, simplifiedchinese.GBK.NewDecoder())
	}
	reader := csv.NewReader(input)
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1
	reader.ReuseRecord = true
	return reader
}

type csvContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r csvContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

type csvContextWriter struct {
	ctx context.Context
	out *strings.Builder
}

func (w csvContextWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.out.Write(p)
}

func (w csvContextWriter) WriteString(s string) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.out.WriteString(s)
}
