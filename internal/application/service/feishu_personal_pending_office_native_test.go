//go:build anydoc

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/infrastructure/docparser/anydoc"
	"github.com/Tencent/WeKnora/internal/officeguard"
	"github.com/stretchr/testify/require"
)

func TestPendingOfficeNativeTemplateNeverFetches(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer s.Close()
	data := pendingOfficeZip(t, pendingOfficeTemplateParts(s.URL+"/template.dotx"))
	require.NoError(t, checkExactDOCXDependencies(data))
	r, err := anydoc.Convert(data, anydoc.Options{Format: "docx", WithAssets: true})
	require.NoError(t, err)
	require.NoError(t, r.AssetsError)
	require.Contains(t, r.Markdown, "Retained local document text.")
	require.Zero(t, requests.Load())
}

// An operator runs the same CI-built test binary without network or DB access,
// against explicitly mounted originals. It emits hashes/counts, never content.
func TestPendingOfficeRetainedProbe(t *testing.T) {
	base := os.Getenv("PENDING_OFFICE_PROBE_DIR")
	if base == "" {
		t.Skip("explicit retained-original directory required")
	}
	var inputs []struct{ ID, Name, File, SHA256 string }
	body, err := os.ReadFile(filepath.Join(base, "inputs.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(body, &inputs))
	require.Len(t, inputs, 5)
	for _, in := range inputs {
		t.Run(in.ID, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(base, in.File))
			require.NoError(t, err)
			sum := sha256.Sum256(data)
			require.Equal(t, in.SHA256, hex.EncodeToString(sum[:]))
			require.NoError(t, officeguard.ValidateBytes(context.Background(), data, in.Name))
			format := exactPersonalFileFormat(in.Name)
			var markdown string
			assets := 0
			if format == "xlsx" {
				w, e := parseExactStandaloneWorkbook(context.Background(), in.Name, data)
				require.NoError(t, e)
				for _, s := range w.Sections {
					markdown += s.markdown
				}
				assets = len(w.Assets)
			} else {
				var books []exactEmbeddedWorkbook
				if format == "docx" {
					books, err = prepareExactEmbeddedWorkbooks(data)
				} else if format == "doc" {
					books, err = prepareExactLegacyWorkbooks(data)
				} else {
					err = checkExactOfficeDependencies(data, format)
				}
				require.NoError(t, err)
				r, e := anydoc.Convert(data, anydoc.Options{Format: format, WithAssets: true})
				require.NoError(t, e)
				require.NoError(t, r.AssetsError)
				if format == "doc" {
					require.NoError(t, replaceExactLegacyWorkbookPlaceholders(r, books))
				} else {
					require.NoError(t, replaceExactWorkbookPlaceholders(r, books))
				}
				for _, book := range books {
					for _, section := range book.Sections {
						r.Markdown += section.markdown
					}
					assets += len(book.Assets)
				}
				markdown = r.Markdown
				assets += len(r.Assets)
			}
			require.NotEmpty(t, strings.TrimSpace(markdown))
			digest := sha256.Sum256([]byte(markdown))
			t.Logf(
				"retained_probe id=%s format=%s text_bytes=%d assets=%d output_sha256=%x",
				in.ID,
				format,
				len(markdown),
				assets,
				digest,
			)
		})
	}
}
