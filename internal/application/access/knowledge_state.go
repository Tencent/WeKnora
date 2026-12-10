package access

import (
	"encoding/json"
	"fmt"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

// RejectMovingKnowledge is shared by admission and persisted service checks.
// Admission prevents misleading task acceptance; workers must recheck after
// enqueue because a move can claim the document in the intervening window.
func RejectMovingKnowledge(knowledge *types.Knowledge) error {
	if knowledge == nil {
		return apperrors.NewNotFoundError("knowledge not found")
	}
	fields := map[string]json.RawMessage{}
	if len(knowledge.Metadata) != 0 {
		if err := json.Unmarshal(knowledge.Metadata, &fields); err != nil {
			return err
		}
	}
	raw := fields[types.KnowledgeTransferMetadataKey]
	if len(raw) == 0 {
		return nil
	}
	var state struct {
		Operation KBTransferOperation `json:"operation"`
		Phase     string              `json:"phase"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return err
	}
	if state.Operation == KBTransferMove && state.Phase == "moving" {
		return apperrors.NewConflictError("knowledge has an unfinished move; retry the move first")
	}
	return nil
}

// NewKnowledgeBeingDeletedError is the conflict returned when index work is
// submitted for a document a delete already owns. The message carries the
// document id: a batch submit aborts on the first hit, so without it the caller
// cannot tell which of two hundred documents to wait for.
func NewKnowledgeBeingDeletedError(knowledgeID string) error {
	if knowledgeID == "" {
		return apperrors.NewConflictError("knowledge is being deleted; retry once the delete finishes")
	}
	return apperrors.NewConflictError(fmt.Sprintf(
		"knowledge %s is being deleted; retry once the delete finishes", knowledgeID))
}

// RejectDeletingKnowledge refuses work that rebuilds a document's index while a
// delete owns the row. The delete path keeps the row visible only until it
// reaches the storage cleanup, so any index work submitted in that window is
// wasted: the status write is rejected (UpdateKnowledge keeps parse_status out of
// the deleting state) and the queued tasks drop themselves on their first status
// check. Rejecting here turns that silent no-op into an answer the caller can act
// on. Callers must still recheck after enqueue - the same way RejectMovingKnowledge
// is applied at admission and again in the task - because a delete can claim the
// row in the intervening window, and because the status write itself reports a
// skipped write (UpdateKnowledgeUnlessDeleting) once it does.
func RejectDeletingKnowledge(knowledge *types.Knowledge) error {
	if knowledge == nil {
		return apperrors.NewNotFoundError("knowledge not found")
	}
	if knowledge.ParseStatus == types.ParseStatusDeleting {
		return NewKnowledgeBeingDeletedError(knowledge.ID)
	}
	return nil
}
