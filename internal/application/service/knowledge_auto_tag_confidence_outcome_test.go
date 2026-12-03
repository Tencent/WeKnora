package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAutoTagHandleConfiguredConfidencePolicy(t *testing.T) {
	for _, tc := range []struct {
		name, policy, response string
		wantTags               []string
	}{
		{
			"higher floor", `{"enabled":true,"min_confidence":0.95}`,
			`{"matches":[{"index":1,"confidence":0.8}]}`, nil,
		},
		{
			"explicit zero floor", `{"enabled":true,"min_confidence":0}`,
			`{"matches":[{"index":1,"confidence":0.1}]}`,
			[]string{"tag-a"},
		},
		{
			"require reported confidence", `{"enabled":true,"require_confidence":true}`,
			`{"matches":[{"index":1}]}`, nil,
		},
		{
			"reject invalid reported confidence", `{"enabled":true,"require_confidence":true}`,
			`{"matches":[{"index":1,"confidence":150}]}`, nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newAutoTagFixture(t, tc.response)
			config := fixture.service.kbService.(*autoTagKBService).kb.AutoTagConfig
			require.NoError(t, json.Unmarshal([]byte(tc.policy), config))
			require.NoError(t, fixture.handle(t))
			require.Equal(t, tc.wantTags, fixture.repo.added)
		})
	}
}

func TestAutoTagHandleConfidenceDefaultStillKeepsLegacyReplies(t *testing.T) {
	fixture := newAutoTagFixture(t, `{"matches":[{"index":1}]}`)
	require.NoError(t, fixture.handle(t))
	require.Equal(t, []string{"tag-a"}, fixture.repo.added)
}
