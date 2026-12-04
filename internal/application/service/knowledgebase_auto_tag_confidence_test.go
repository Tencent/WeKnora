package service

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestUpdateKnowledgeBaseAutoTagConfidenceCompatibility(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy omission", true: "explicit reset"}[explicit], func(t *testing.T) {
			repo := newFakeKBRepo()
			svc := newPR3KBService(repo, &fakeRegistry{registered: map[string]struct{}{}}, &fakeOwnership{})
			stored := imageConfiguredKB()
			require.NoError(
				t,
				json.Unmarshal(
					[]byte(`{"enabled":true,"min_confidence":0.95,"require_confidence":true}`),
					&stored.AutoTagConfig,
				),
			)
			repo.rows[stored.ID] = stored
			policy := `{"enabled":true,"max_tags":2}`
			if explicit {
				policy = `{"enabled":true,"max_tags":2,"min_confidence":0,"require_confidence":false}`
			}
			var config types.AutoTagConfig
			require.NoError(t, json.Unmarshal([]byte(policy), &config))
			// The fixture has no indexing or model dependencies: calling them fails.
			updated, err := svc.UpdateKnowledgeBase(ctxWithTenant(1), stored.ID, stored.Name, stored.Description,
				&types.KnowledgeBaseConfig{AutoTagConfig: &config})
			require.NoError(t, err)
			wantFloor := 0.95
			if explicit {
				wantFloor = 0
			}
			require.Equal(t, wantFloor, updated.AutoTagConfig.ConfidenceFloor())
			require.Equal(t, !explicit, updated.AutoTagConfig.NeedsReportedConfidence())
		})
	}
}

func TestAutoTagInvalidConfidenceDoesNotCallModelOrWrite(t *testing.T) {
	for _, floor := range []float64{-0.1, 1.1} {
		fixture := newAutoTagFixture(t, `{"matches":[{"index":1,"confidence":0.9}]}`)
		fixture.service.kbService.(*autoTagKBService).kb.AutoTagConfig.MinConfidence = &floor
		require.Error(t, fixture.handle(t))
		require.Empty(t, fixture.chatModel.messages)
		require.Empty(t, fixture.repo.added)
	}
}

func TestKnowledgeBaseRejectsInvalidAutoTagBeforeDependencies(t *testing.T) {
	invalid := 1.1
	svc := &knowledgeBaseService{}
	_, err := svc.CreateKnowledgeBase(ctxWithTenant(1), &types.KnowledgeBase{
		AutoTagConfig: &types.AutoTagConfig{MinConfidence: &invalid},
	})
	require.ErrorContains(t, err, "min_confidence")
	_, err = svc.UpdateKnowledgeBase(ctxWithTenant(1), "kb", "name", "desc", &types.KnowledgeBaseConfig{
		AutoTagConfig: &types.AutoTagConfig{MinConfidence: &invalid},
	})
	require.ErrorContains(t, err, "min_confidence")
}
