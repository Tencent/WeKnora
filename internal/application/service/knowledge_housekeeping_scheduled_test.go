package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type scheduledInspector struct {
	fakeTaskInspector
	work  types.ScheduledWork
	err   error
	calls int
}

func (s *scheduledInspector) ScheduledWork(context.Context) (types.ScheduledWork, error) {
	s.calls++
	if s.err != nil {
		return types.ScheduledWork{}, s.err
	}
	return s.work, nil
}

func TestHousekeepingScheduledWorkCachesScan(t *testing.T) {
	due := time.Now().Add(time.Hour).Truncate(time.Second)
	var work types.ScheduledWork
	work.AddKnowledge("k", due)
	probe := &scheduledInspector{work: work}
	svc := newHousekeepingSvcWithInspector(nil, probe)

	first, err := svc.ScheduledWork(context.Background())
	require.NoError(t, err)
	assert.True(t, first.KnowledgeDueAt("k", due))

	second, err := svc.ScheduledWork(context.Background())
	require.NoError(t, err)
	assert.True(t, second.KnowledgeDueAt("k", due))
	assert.Equal(t, 1, probe.calls, "the second call must reuse the cached snapshot")
}

// A scheduled KB-scoped wiki trigger belongs to every knowledge row in that
// KB that still has a pending wiki ingest op.
func TestHousekeepingScheduledWorkExpandsWikiPendingOps(t *testing.T) {
	db := setupHousekeepingDB(t)
	insertWikiPendingOp(t, db, "kb-1", "k-from-wiki")
	insertWikiPendingOp(t, db, "kb-2", "k-other-kb")
	due := time.Now().Add(time.Hour).Truncate(time.Second)
	var work types.ScheduledWork
	work.AddKnowledge("k-per-knowledge", due)
	work.AddKnowledgeBase("kb-1", due)
	svc := newHousekeepingSvcWithInspector(db, &scheduledInspector{work: work})

	got, err := svc.ScheduledWork(context.Background())
	require.NoError(t, err)
	assert.True(t, got.KnowledgeDueAt("k-per-knowledge", due))
	assert.True(t, got.KnowledgeDueAt("k-from-wiki", due))
	assert.False(t, got.KnowledgeDueAt("k-other-kb", due), "only KBs with a scheduled wiki trigger expand")
}

func TestHousekeepingScheduledWorkDegradesWithoutScheduledProbe(t *testing.T) {
	svc := newHousekeepingSvcWithInspector(nil, fakeTaskInspector{})

	work, err := svc.ScheduledWork(context.Background())
	require.NoError(t, err)
	assert.False(t, work.KnowledgeDueAt("k", time.Now()))
	assert.Empty(t, work.Knowledge)
	assert.Empty(t, work.KnowledgeBases)
}

func TestHousekeepingScheduledWorkPropagatesError(t *testing.T) {
	svc := newHousekeepingSvcWithInspector(nil, &scheduledInspector{err: errors.New("redis down")})

	if _, err := svc.ScheduledWork(context.Background()); err == nil {
		t.Fatal("expected a probe error to surface")
	}
}
