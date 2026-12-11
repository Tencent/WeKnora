package main

import (
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/stretchr/testify/require"
)

func TestKnownResultRebuildTaskKeepsPlanAndBudgetIdentity(t *testing.T) {
	p := &sourcePreview{Plan: repository.WikiSourceRecoveryPlan{
		PlanID: strings.Repeat("a", 64), MaxModelCalls: 5,
	}}
	before := sourceRecoveryTaskID(p)
	p.Plan.RebuildKnownResults = []string{strings.Repeat("b", 32)}
	after := sourceRecoveryTaskID(p)
	require.NotEqual(t, before, after)
	require.Equal(t, after, sourceRecoveryTaskID(p), "the same reviewed rebuild has one stable trigger")
	require.Equal(t, strings.Repeat("a", 64), p.Plan.PlanID, "rebuild cannot create a new call-budget pool")
	require.Equal(t, 5, p.Plan.MaxModelCalls)
}

func TestKnownResultRebuildRequiresCanonicalExactPhysicalIDs(t *testing.T) {
	ids, err := repository.CanonicalWikiKnownResultCalls([]string{strings.Repeat("B", 32), strings.Repeat("a", 32)})
	require.NoError(t, err)
	require.Equal(t, []string{strings.Repeat("a", 32), strings.Repeat("b", 32)}, ids)
	for _, ids := range [][]string{{""}, {"unverified"}, {strings.Repeat("a", 32), strings.Repeat("A", 32)}} {
		_, err := repository.CanonicalWikiKnownResultCalls(ids)
		require.Error(t, err)
	}
}
