package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type purgeMessageRepo struct {
	deleteMessageRepo
	rows       []types.MessageArtifactRecord
	tenantID   uint64
	limit      int
	after      types.ArtifactPurgeCursor
	markedRefs []types.ArtifactRef
	listErr    error
	markErr    error
}

func (r *purgeMessageRepo) ListDeletedEmbedArtifacts(
	_ context.Context, tenantID uint64, _ string, after types.ArtifactPurgeCursor, limit int,
) ([]types.MessageArtifactRecord, error) {
	r.tenantID, r.after, r.limit = tenantID, after, limit
	return r.rows, r.listErr
}

func (r *purgeMessageRepo) SoftDeleteSessionArtifacts(
	_ context.Context, _ string, refs []types.ArtifactRef, _ time.Time,
) ([]types.ArtifactRef, error) {
	r.markedRefs = refs
	return nil, r.markErr
}

func TestPrepareDeletedEmbedArtifactsRetriesTombstonesAndGroupsBindings(t *testing.T) {
	at := time.Now()
	r := &purgeMessageRepo{rows: []types.MessageArtifactRecord{
		{MessageID: "m1", Position: 0, URL: "resource://report", DeletedAt: &at},
		{MessageID: "m2", Position: 0, URL: "resource://report"},
		{MessageID: "m2", Position: 1, URL: "resource://fork"},
	}}
	r.liveByte = map[string]int64{"resource://fork": 1}
	s := &messageService{messageRepo: r}
	page, err := s.PrepareDeletedEmbedArtifacts(deleteCallerCtx(), "embed-session", types.ArtifactPurgeCursor{})
	require.NoError(t, err)
	require.EqualValues(t, 7, r.tenantID)
	require.Equal(t, 201, r.limit)
	require.Len(t, r.markedRefs, 3)
	require.Nil(t, page.Next)
	require.Len(t, page.Candidates, 2)
	require.Equal(t, []string{"m1", "m2"}, page.Candidates[0].MessageIDs)
	require.True(t, page.Candidates[0].CanDelete)
	require.False(t, page.Candidates[1].CanDelete, "a fork retains bytes but not the deleted owner's binding")
}

func TestPrepareDeletedEmbedArtifactsBoundsPageByStableBusinessKey(t *testing.T) {
	r := &purgeMessageRepo{}
	for i := range 201 {
		r.rows = append(r.rows, types.MessageArtifactRecord{MessageID: fmt.Sprintf("m%03d", i), Position: i})
	}
	s := &messageService{messageRepo: r}
	after := types.ArtifactPurgeCursor{MessageID: "previous", Position: 2}
	page, err := s.PrepareDeletedEmbedArtifacts(deleteCallerCtx(), "s", after)
	require.NoError(t, err)
	require.Equal(t, after, r.after)
	require.Equal(t, 200, page.Scanned)
	require.Len(t, r.markedRefs, 200)
	require.Equal(t, &types.ArtifactPurgeCursor{MessageID: "m199", Position: 199}, page.Next)
}

func TestPrepareDeletedEmbedArtifactsStopsOnDatabaseErrors(t *testing.T) {
	for _, stage := range []string{"list", "mark", "count"} {
		t.Run(stage, func(t *testing.T) {
			failure := errors.New("database unavailable")
			r := &purgeMessageRepo{rows: []types.MessageArtifactRecord{{MessageID: "m", URL: "resource://a"}}}
			switch stage {
			case "list":
				r.listErr = failure
			case "mark":
				r.markErr = failure
			case "count":
				r.liveErr = failure
			}
			page, err := (&messageService{messageRepo: r}).PrepareDeletedEmbedArtifacts(
				deleteCallerCtx(), "s", types.ArtifactPurgeCursor{},
			)
			require.ErrorIs(t, err, failure)
			require.Nil(t, page)
		})
	}
}

func TestHasLiveArtifactReferencesProtectsLegacyPhysicalAliases(t *testing.T) {
	repo := &deleteMessageRepo{liveByte: map[string]int64{"storage://backend/local://7/report": 1}}
	svc := &messageService{messageRepo: repo}
	live, err := svc.HasLiveArtifactReferences(deleteCallerCtx(),
		"local://7/report", "storage://backend/local://7/report")
	require.NoError(t, err)
	require.True(t, live)
	repo.liveErr = errors.New("database unavailable")
	_, err = svc.HasLiveArtifactReferences(deleteCallerCtx(), "local://7/report")
	require.Error(t, err)
}
