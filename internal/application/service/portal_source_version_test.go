package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// The same contract compiles against the old API: it observes the serialized
// public payload rather than referring to newly-added Go fields.
func TestPortalDocumentSourceVersion(t *testing.T) {
	f := fixture.New(t)
	f.PreparePublished(t)
	s := publishedServiceM7(t, f)
	targets, err := s.Resolve(fixture.Key("A", 1, 1, true), []string{"public-kb"})
	require.NoError(t, err)
	require.Len(t, targets, 1)
	for _, tc := range []struct {
		name string
		date time.Time
		hash string
	}{
		{"utc_nanoseconds", time.Date(2026, 12, 4, 9, 29, 26, 123456789, time.FixedZone("fixture", 8*60*60)), ""},
		{"stored_file_hash", time.Time{}, strings.Repeat("a", 64)},
		{"unknown_omitted", time.Time{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := &types.Knowledge{
				ID: "public-doc", Title: "version fixture", UpdatedAt: tc.date, FileHash: tc.hash,
				FilePath: "/private/internal-path-must-not-be-exposed",
			}
			hit := portalHit(targets[0], row, &types.Chunk{
				ID: "source-chunk", Content: "rate 12%", ChunkType: types.ChunkTypeText,
			})
			body, err := json.Marshal(hit)
			require.NoError(t, err)
			var payload map[string]any
			require.NoError(t, json.Unmarshal(body, &payload))
			if tc.date.IsZero() {
				require.NotContains(t, payload, "document_updated_at", "unknown is not year0001")
			} else {
				require.Equal(t, "2026-12-04T01:29:26.123456789Z", payload["document_updated_at"])
			}
			if tc.hash == "" {
				require.NotContains(t, payload, "document_file_hash")
			} else {
				require.Equal(t, tc.hash, payload["document_file_hash"])
			}
			require.Equal(t, "public-doc", payload["knowledge_id"])
			require.Equal(t, "source-chunk", payload["chunk_id"])
			require.Equal(t, "rate 12%", payload["content"])
			require.NotContains(t, string(body), row.FilePath)
		})
	}
}
