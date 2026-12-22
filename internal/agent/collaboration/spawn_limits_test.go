package collaboration

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSpawnNamesTheRejectedInput(t *testing.T) {
	s, scope := testStore(t)
	r := New(s, nil)
	for _, tc := range []struct {
		label, key, name, agentID, config, query, want string
	}{
		{"request id", "", "check", "", "{}", "OK", "request id"},
		{"agent id", "k", "check", strings.Repeat("a", 65), "{}", "OK", "agent_id"},
		{"name", "k", "Check Docs", "", "{}", "OK", "invalid task name"},
		{"empty message", "k", "check", "", "{}", " ", "message is empty"},
		{
			"long message", "k", "check", "", "{}", strings.Repeat("q", 16001),
			"task message is 16001 bytes, maximum 16000",
		},
		{"snapshot", "k", "check", "", strings.Repeat("c", 65537), "OK", "snapshot is 65537 bytes, maximum 65536"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			_, err := r.Spawn(context.Background(), scope, tc.key, tc.name, tc.agentID, tc.config, tc.query)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestSpawnAcceptsInputsAtTheirLimit(t *testing.T) {
	s, scope := testStore(t)
	_, err := New(s, nil).Spawn(context.Background(), scope, "k", "check", "",
		strings.Repeat("c", 65536), strings.Repeat("q", 16000))
	require.NoError(t, err)
}
