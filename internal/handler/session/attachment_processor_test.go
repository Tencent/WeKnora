package session

import (
	"bufio"
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcessTextFileKeepsSmallFilesWhole(t *testing.T) {
	attachment := &types.MessageAttachment{}
	(&AttachmentProcessor{}).processTextFile(context.Background(), []byte("header\r\nbody\nfooter\n"), attachment)

	assert.Equal(t, "header\nbody\nfooter", attachment.Content)
	assert.Equal(t, 3, attachment.LineCount)
	assert.False(t, attachment.IsTruncated)
}

func TestProcessTextFileCapsASingleLineOverTheByteLimit(t *testing.T) {
	// A minified JSON export is one line, here longer than bufio.MaxScanTokenSize:
	// it keeps a prefix of maxTextFileContentBytes and is marked truncated.
	longLine := `{"rows":[` + strings.Repeat(`{"id":1,"name":"item"},`, bufio.MaxScanTokenSize/20) + `{}]}`
	require.Greater(t, len(longLine), bufio.MaxScanTokenSize)

	attachment := &types.MessageAttachment{}
	(&AttachmentProcessor{}).processTextFile(context.Background(), []byte(longLine), attachment)

	assert.Equal(t, longLine[:maxTextFileContentBytes], attachment.Content)
	assert.Equal(t, 1, attachment.LineCount)
	assert.True(t, attachment.IsTruncated)
}

func TestProcessTextFileByteCapKeepsValidUTF8(t *testing.T) {
	data := []byte(strings.Repeat("中", maxTextFileContentBytes))

	attachment := &types.MessageAttachment{}
	(&AttachmentProcessor{}).processTextFile(context.Background(), data, attachment)

	assert.True(t, attachment.IsTruncated)
	assert.True(t, utf8.ValidString(attachment.Content))
	assert.LessOrEqual(t, len(attachment.Content), maxTextFileContentBytes)
	assert.Greater(t, len(attachment.Content), maxTextFileContentBytes-utf8.UTFMax)
}

func TestProcessTextFileStillTruncatesByLineCount(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= maxTextFileLines+1; i++ {
		fmt.Fprintf(&sb, "line %d\n", i)
	}

	attachment := &types.MessageAttachment{}
	(&AttachmentProcessor{}).processTextFile(context.Background(), []byte(sb.String()), attachment)

	assert.Equal(t, maxTextFileLines+1, attachment.LineCount)
	assert.True(t, attachment.IsTruncated)
	assert.True(t, strings.HasSuffix(attachment.Content, fmt.Sprintf("line %d", maxTextFileLines)))
}

type inlineReader struct {
	interfaces.DocumentReader
	result *types.ReadResult
	err    error
}

func (r inlineReader) Read(context.Context, *types.ReadRequest) (*types.ReadResult, error) {
	return r.result, r.err
}

type inlineFiles struct{ interfaces.FileService }

func (inlineFiles) SaveBytes(_ context.Context, _ []byte, _ uint64, name string, _ bool) (string, error) {
	return "local://test/" + name, nil
}

func TestProcessAttachmentReaderResults(t *testing.T) {
	read := func(t *testing.T, name string, reader inlineReader) *types.MessageAttachment {
		t.Helper()
		p := NewAttachmentProcessor(inlineFiles{}, reader, nil, nil)
		att, err := p.ProcessAttachment(t.Context(), []byte("pdf"), name, 3, 1, "")
		require.NoError(t, err)
		require.Equal(t, name, att.FileName)
		require.NotEmpty(t, att.URL)
		return att
	}
	good := read(t, "a.pdf", inlineReader{result: &types.ReadResult{MarkdownContent: "first document"}})
	for _, tc := range []struct {
		name   string
		result *types.ReadResult
		err    error
	}{
		{"reported error", &types.ReadResult{Error: "reader detail"}, nil},
		{"parser error", &types.ReadResult{Error: "reader detail", MarkdownContent: "partial output"}, nil},
		{"empty", &types.ReadResult{}, nil},
		{"whitespace", &types.ReadResult{MarkdownContent: " \n "}, nil},
		{"transport error", nil, fmt.Errorf("reader detail")},
		{"nil result", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := read(t, "b.pdf", inlineReader{result: tc.result, err: tc.err})
			prompt := types.MessageAttachments{*good, *bad}.BuildAgentPrompt()
			assert.Contains(t, prompt, "first document")
			assert.Contains(t, prompt, "<message>Failed to read document</message>")
			assert.NotContains(t, prompt, "reader detail")
			assert.NotContains(t, prompt, "partial output")
		})
	}
}
