package repository

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiCursorRejectsTamperingExpiryAndScopeChanges(t *testing.T) {
	state := &wikiCursorState{
		Version:  1,
		Snapshot: strings.Repeat("a", 64),
		Offset:   200,
		Binding:  "exact-caller-kb-query",
		Expires:  time.Now().Add(time.Minute).Unix(),
	}
	token, err := encodeWikiCursor(state)
	require.NoError(t, err)
	opaque, err := base64.RawURLEncoding.DecodeString(token)
	require.NoError(t, err)
	require.False(t, bytes.Contains(opaque, []byte(state.Binding)), "cursor must not expose scope/position metadata")
	require.False(t, bytes.Contains(opaque, []byte(`"o":200`)), "raw candidate counts remain private")
	decoded, err := decodeWikiCursor(token, state.Binding)
	require.NoError(t, err)
	require.Equal(t, 200, decoded.Offset)
	extended, err := ExtendWikiCursorReasons(
		token,
		[]string{"missing_provenance", "candidate_window_reached", "result_page_limit_reached", "private-source-id"},
	)
	require.NoError(t, err)
	continued, err := decodeWikiCursor(extended, state.Binding)
	require.NoError(t, err)
	require.Equal(t, state.Offset, continued.Offset)
	require.Equal(t, state.Expires, continued.Expires)
	require.Equal(t, []string{"missing_provenance"}, continued.Reasons)
	_, err = decodeWikiCursor(token, "other-caller-or-query")
	require.ErrorIs(t, err, ErrWikiCursorInvalid)
	_, err = decodeWikiCursor(token+"x", state.Binding)
	require.ErrorIs(t, err, ErrWikiCursorInvalid)
	state.Expires = time.Now().Add(-time.Second).Unix()
	token, err = encodeWikiCursor(state)
	require.NoError(t, err)
	_, err = decodeWikiCursor(token, state.Binding)
	require.ErrorIs(t, err, ErrWikiCursorInvalid)
}

func TestWikiVerificationReasonsPreserveFailClosedContract(t *testing.T) {
	page := &types.WikiPage{
		ID:              "page",
		TenantID:        1,
		KnowledgeBaseID: "kb",
		Content:         "private body",
		SourceRefs:      types.StringArray{"doc"},
	}
	sources := map[string]string{"doc": "v1"}
	seal := &WikiMCPProvenance{
		PageSHA256:       wikiPageDigest(page),
		SourceVersions:   `{"doc":"v1"}`,
		DependencySHA256: wikiDigest(sources),
	}
	proof := &wikiGenerationProof{Sources: map[string]string{"doc": "v2"}}
	err := verifyWikiSeal(page, proof, seal, nil, true)
	require.True(t, errors.Is(err, ErrWikiMCPUnverified))
	require.Equal(t, "source_version_changed", wikiReadFailureReason(err))
	err = verifyWikiSeal(page, proof, seal, map[string]bool{}, false)
	require.ErrorIs(t, err, ErrWikiMCPUnverified)
	require.Equal(t, "unauthorized_source", wikiReadFailureReason(err))
	page.Content = "edited"
	err = verifyWikiSeal(page, proof, seal, nil, false)
	require.Equal(t, "page_validation_failed", wikiReadFailureReason(err))
	ctx, d := WithWikiReadDiagnostics(context.Background())
	RecordWikiReadReason(ctx, "missing_provenance")
	RecordWikiReadReason(ctx, "missing_provenance")
	require.Equal(t, []string{"missing_provenance"}, d.Reasons())
}
