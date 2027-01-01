package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestKnowledgeCustomMetadataTextIsStableAndSeparate(t *testing.T) {
	knowledge := &Knowledge{
		Metadata:       JSON(`{"external_id":"secret-internal-id"}`),
		CustomMetadata: JSON(`{"region":"Shanghai","department":"R&D"}`),
	}
	require.Equal(t, "department: R&D\nregion: Shanghai", knowledge.CustomMetadataText())
	require.NotContains(t, knowledge.CustomMetadataText(), "external_id")
}

func TestKnowledgeCitationDisabled(t *testing.T) {
	for metadata, want := range map[string]bool{
		`{"citable":false}`:    true,
		`{"citable":"False "}`: true,
		`{"citable":true}`:     false,
		`{"citable":null}`:     false,
		`{"region":"EU"}`:      false,
		`{}`:                   false,
		``:                     false,
	} {
		require.Equal(t, want, (&Knowledge{CustomMetadata: JSON(metadata)}).CitationDisabled(), metadata)
	}
	require.False(t, (*Knowledge)(nil).CitationDisabled())
}
