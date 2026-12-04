package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type wikiArchivePending struct {
	interfaces.TaskPendingOpsRepository
	events *[]string
	count  int
}

func (p *wikiArchivePending) IncrFailCount(context.Context, int64) (int, error) {
	*p.events = append(*p.events, "increment")
	return p.count, nil
}

func (p *wikiArchivePending) DeleteByIDs(context.Context, []int64) error {
	*p.events = append(*p.events, "delete")
	return nil
}

func (p *wikiArchivePending) ReleaseByIDs(context.Context, []int64) error {
	*p.events = append(*p.events, "release")
	return nil
}

type wikiArchiveKnowledge struct {
	interfaces.KnowledgeRepository
	events *[]string
}

func (k *wikiArchiveKnowledge) FinalizeSubtask(context.Context, string, int) (int, bool, error) {
	*k.events = append(*k.events, "finalize")
	return 0, false, nil
}

type wikiArchiveStore struct {
	interfaces.TaskDeadLetterRepository
	events *[]string
	err    error
	rows   []*types.TaskDeadLetter
}

func (a *wikiArchiveStore) Insert(_ context.Context, row *types.TaskDeadLetter) error {
	*a.events = append(*a.events, "archive")
	if a.err != nil {
		return a.err
	}
	a.rows = append(a.rows, row)
	return nil
}

type wikiArchiveSource struct {
	interfaces.KnowledgeService
	events *[]string
	err    error
}

func (s *wikiArchiveSource) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	*s.events = append(*s.events, "source")
	return &types.Knowledge{Channel: "feishu_personal", Metadata: []byte(`{"feishu_mvp_attempt":"original"}`)}, s.err
}

func TestWikiFailureSourceGuardPrecedesArchive(t *testing.T) {
	var events []string
	denied := errors.New("source generation proof denied")
	s := &wikiIngestService{
		pendingRepo:    &wikiArchivePending{events: &events, count: wikiMaxFailRetries + 1},
		deadLetterRepo: &wikiArchiveStore{events: &events},
		knowledgeSvc:   &wikiArchiveSource{events: &events, err: denied},
		knowledgeRepo:  &wikiArchiveKnowledge{events: &events},
	}
	require.ErrorIs(t, s.requeueFailedOps(context.Background(), WikiIngestPayload{},
		[]WikiPendingOp{{Op: WikiOpIngest, KnowledgeID: "document", dbID: 42}}), denied)
	require.Equal(t, []string{"increment", "source"}, events)
}

func TestWikiFailurePersonalFirstAddRetentionRemains(t *testing.T) {
	var events []string
	failed := errors.New("archive unavailable")
	s := &wikiIngestService{
		pendingRepo:    &wikiArchivePending{events: &events, count: wikiMaxFailRetries + 1},
		deadLetterRepo: &wikiArchiveStore{events: &events, err: failed},
		knowledgeSvc:   &wikiArchiveSource{events: &events},
		knowledgeRepo:  &wikiArchiveKnowledge{events: &events},
	}
	require.ErrorIs(t, s.requeueFailedOps(context.Background(), WikiIngestPayload{},
		[]WikiPendingOp{{Op: WikiOpIngest, KnowledgeID: "document", dbID: 42}}), failed)
	require.Equal(t, []string{"increment", "source", "archive"}, events)
}

func TestWikiFailureArchiveRetention(t *testing.T) {
	for _, op := range []string{WikiOpIngest, WikiOpRetract} {
		t.Run(op, func(t *testing.T) {
			var events []string
			pending := &wikiArchivePending{events: &events, count: wikiMaxFailRetries + 1}
			archiveErr := errors.New("archive temporarily unavailable")
			archive := &wikiArchiveStore{events: &events, err: archiveErr}
			s := &wikiIngestService{
				pendingRepo: pending, deadLetterRepo: archive,
				knowledgeRepo: &wikiArchiveKnowledge{events: &events},
			}
			payload := WikiIngestPayload{TenantID: 7, KnowledgeBaseID: "kb"}
			failed := []WikiPendingOp{{Op: op, KnowledgeID: "document", Attempt: 3, dbID: 42}}
			err := s.requeueFailedOps(context.Background(), payload, failed)
			require.ErrorIs(t, err, archiveErr)
			require.Equal(t, []string{"increment", "archive"}, events,
				"failed archive must retain both pending work and the subtask slot")
			require.Empty(t, archive.rows)

			// A later attempt archives the original payload and its accumulated
			// failure budget before any terminal settlement. No model is called.
			events = nil
			archive.err = nil
			pending.count++
			require.NoError(t, s.requeueFailedOps(context.Background(), payload, failed))
			want := []string{"increment", "archive"}
			if op == WikiOpIngest {
				want = append(want, "finalize")
			}
			want = append(want, "delete")
			require.Equal(t, want, events)
			require.Len(t, archive.rows, 1)
			require.Equal(t, uint64(7), archive.rows[0].TenantID)
			require.Equal(t, "kb", archive.rows[0].ScopeID)
			require.Equal(t, "document", archive.rows[0].RelatedID)
			require.Equal(t, wikiMaxFailRetries+2, archive.rows[0].FailCount)
			require.Contains(t, string(archive.rows[0].Payload), `"attempt":3`)
		})
	}
}

func TestWikiFailureMissingArchiveRetainsTerminalWork(t *testing.T) {
	var events []string
	s := &wikiIngestService{
		pendingRepo:   &wikiArchivePending{events: &events, count: wikiMaxFailRetries + 1},
		knowledgeRepo: &wikiArchiveKnowledge{events: &events},
	}
	err := s.requeueFailedOps(context.Background(), WikiIngestPayload{},
		[]WikiPendingOp{{Op: WikiOpIngest, KnowledgeID: "document", dbID: 42}})
	require.Error(t, err)
	require.Equal(t, []string{"increment"}, events)
}

func TestWikiFailureWithinBudgetRetainsExistingRetry(t *testing.T) {
	var events []string
	s := &wikiIngestService{
		pendingRepo:   &wikiArchivePending{events: &events, count: 1},
		knowledgeRepo: &wikiArchiveKnowledge{events: &events},
	}
	require.NoError(t, s.requeueFailedOps(context.Background(), WikiIngestPayload{},
		[]WikiPendingOp{{Op: WikiOpIngest, KnowledgeID: "document", dbID: 42}}))
	require.Equal(t, []string{"increment", "release"}, events)
}
