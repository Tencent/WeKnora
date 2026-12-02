package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type oversizedSourceFailureRepo struct {
	interfaces.KnowledgeRepository
	err error
}

func (r oversizedSourceFailureRepo) FailProcessingSource(
	context.Context, uint64, string, string, string,
) (bool, error) {
	return false, r.err
}

func TestOversizedStoredFileRetriesWhenFailureCannotBePersisted(t *testing.T) {
	persistenceErr := errors.New("temporary write failure")
	svc := &knowledgeService{repo: oversizedSourceFailureRepo{err: persistenceErr}}
	k := &types.Knowledge{ID: "document", TenantID: 7, FilePath: "storage-file"}

	err := svc.settleOversizedStoredFile(t.Context(), k, docparser.ErrStoredFileTooLarge)
	require.ErrorIs(t, err, persistenceErr)
}

type oversizedSourceAttemptTracker struct {
	SpanTracker
}

func (oversizedSourceAttemptTracker) LatestAttempt(context.Context, string) int { return 2 }

func TestOversizedStoredFileLeavesCanceledAndSupersededAttemptsAlone(t *testing.T) {
	// Neither guard should need to access the repository.
	svc := &knowledgeService{spanTracker: oversizedSourceAttemptTracker{}}
	k := &types.Knowledge{ID: "document", TenantID: 7, FilePath: "storage-file"}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	err := svc.settleOversizedStoredFile(canceled, k, docparser.ErrStoredFileTooLarge)
	require.ErrorIs(t, err, context.Canceled)

	err = svc.settleOversizedStoredFile(withAttempt(t.Context(), 1), k, docparser.ErrStoredFileTooLarge)
	require.NoError(t, err)
}
