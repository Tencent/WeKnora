package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type scheduledInspector struct {
	fakeTaskInspector
	work  map[string]time.Time
	err   error
	calls int
}

func (s *scheduledInspector) ScheduledKnowledgeWork(context.Context) (map[string]time.Time, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return s.work, nil
}

func TestHousekeepingScheduledWorkCachesScan(t *testing.T) {
	due := time.Now().Add(time.Hour).Truncate(time.Second)
	probe := &scheduledInspector{work: map[string]time.Time{"k": due}}
	svc := newHousekeepingSvcWithInspector(nil, probe)

	first, err := svc.ScheduledWork(context.Background())
	require.NoError(t, err)
	assert.Equal(t, due, first["k"])

	second, err := svc.ScheduledWork(context.Background())
	require.NoError(t, err)
	assert.Equal(t, due, second["k"])
	assert.Equal(t, 1, probe.calls, "the second call must reuse the cached snapshot")
}

func TestHousekeepingScheduledWorkDegradesWithoutScheduledProbe(t *testing.T) {
	svc := newHousekeepingSvcWithInspector(nil, fakeTaskInspector{})

	work, err := svc.ScheduledWork(context.Background())
	require.NoError(t, err)
	assert.Empty(t, work)
}

func TestHousekeepingScheduledWorkPropagatesError(t *testing.T) {
	svc := newHousekeepingSvcWithInspector(nil, &scheduledInspector{err: errors.New("redis down")})

	if _, err := svc.ScheduledWork(context.Background()); err == nil {
		t.Fatal("expected a probe error to surface")
	}
}
