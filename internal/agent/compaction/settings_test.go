package compaction

import "testing"

func TestSummaryCompletionBudget(t *testing.T) {
	for _, test := range []struct {
		name        string
		limit       int
		wantSummary int
		wantPrefix  int
	}{
		{name: "default", wantSummary: 2000, wantPrefix: 1000},
		{name: "cap below history floor", limit: 768, wantSummary: 768, wantPrefix: 512},
		{name: "cap below both floors", limit: 256, wantSummary: 256, wantPrefix: 256},
		{name: "cap above budget", limit: 4096, wantSummary: 2000, wantPrefix: 1000},
	} {
		t.Run(test.name, func(t *testing.T) {
			settings := Settings{
				MaxContextTokens: 40000,
				ReserveTokens:    8000,
				KeepRecentTokens: 2000,
				MaxSummaryTokens: test.limit,
			}
			if got := settings.summaryBudget(); got != test.wantSummary {
				t.Errorf("history completion budget = %d, want %d", got, test.wantSummary)
			}
			if got := settings.turnPrefixBudget(); got != test.wantPrefix {
				t.Errorf("split-turn completion budget = %d, want %d", got, test.wantPrefix)
			}
		})
	}
}
