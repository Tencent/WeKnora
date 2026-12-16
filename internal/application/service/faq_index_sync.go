package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type faqFieldQueue interface {
	interfaces.TaskPendingOpsRepository
	ApplyFAQChanges(context.Context, func(interfaces.ChunkRepository) ([]*types.TaskPendingOp, error)) error
	PendingFAQGroupIDs(context.Context, *types.KnowledgeBase, string) ([]string, error)
	ClaimFAQChanges(context.Context, *types.KnowledgeBase, []string, time.Time) ([]*types.TaskPendingOp, error)
	SettleFAQChanges(context.Context, []*types.TaskPendingOp, bool) error
}

type faqFieldChanges struct {
	enabled  map[string]bool
	tags     map[string]string
	retryIDs []string
	group    string
}

// Remember which chunks a group request moved, without storing field values.
// A repeated ByTag selector may no longer match after SQL has committed.
func newFAQFieldChanges(req *types.FAQEntryFieldsBatchUpdate, plan *faqFieldPlan) (*faqFieldChanges, error) {
	change := &faqFieldChanges{enabled: make(map[string]bool), tags: make(map[string]string)}
	for seq, update := range req.ByID {
		if update.TagID != nil || update.IsEnabled != nil {
			change.retryIDs = append(change.retryIDs, plan.chunks[seq].ID)
		}
	}
	if len(req.ByTag) > 0 {
		data, err := json.Marshal(req)
		if err != nil {
			return nil, err
		}
		change.group = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	return change, nil
}

// Only persist IDs and field names. A replay must load current values.
func (s *knowledgeService) commitFAQFields(ctx context.Context, kb *types.KnowledgeBase,
	change *faqFieldChanges, write func(interfaces.ChunkRepository) error,
) error {
	queue, ok := s.taskPendingRepo.(faqFieldQueue)
	if !ok {
		return errors.New("FAQ field queue unavailable")
	}
	err := queue.ApplyFAQChanges(ctx, func(tx interfaces.ChunkRepository) ([]*types.TaskPendingOp, error) {
		if err := write(tx); err != nil {
			return nil, err
		}
		fields := make(map[string]string, len(change.enabled)+len(change.tags))
		for id := range change.enabled {
			fields[id] = "enabled"
		}
		for id := range change.tags {
			if _, both := change.enabled[id]; both {
				fields[id] = "both"
			} else {
				fields[id] = "tag"
			}
		}
		var payload json.RawMessage
		if change.group != "" {
			data, err := json.Marshal(map[string]string{"group": change.group})
			if err != nil {
				return nil, err
			}
			payload = data
		}
		ops := make([]*types.TaskPendingOp, 0, len(fields))
		now := time.Now().UTC()
		for id, field := range fields {
			change.retryIDs = append(change.retryIDs, id)
			ops = append(ops, &types.TaskPendingOp{
				TenantID: kb.TenantID, TaskType: types.TaskFAQSyncFields,
				Scope: types.TaskScopeKnowledgeBase, ScopeID: kb.ID,
				DedupKey: id, Op: field, EnqueuedAt: now, Payload: payload,
			})
		}
		return ops, nil
	})
	if err != nil {
		return err
	}
	if change.group != "" {
		ids, err := queue.PendingFAQGroupIDs(ctx, kb, change.group)
		if err != nil {
			return err
		}
		change.retryIDs = append(change.retryIDs, ids...)
	}
	return s.syncPendingFAQFields(ctx, kb, change.retryIDs)
}

// Only retry entries belonging to this request. An unrelated live claim or
// failing index write in the same knowledge base must not block this edit.
func (s *knowledgeService) syncPendingFAQFields(ctx context.Context, kb *types.KnowledgeBase, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	queue, ok := s.taskPendingRepo.(faqFieldQueue)
	if !ok {
		return errors.New("FAQ field queue unavailable")
	}
	slices.Sort(ids)
	var engine *retriever.CompositeRetrieveEngine
	for batch := range slices.Chunk(slices.Compact(ids), 500) {
		ops, err := queue.ClaimFAQChanges(ctx, kb, batch, time.Now().Add(-5*time.Minute))
		if err != nil {
			return err
		}
		if len(ops) == 0 {
			continue
		}
		if engine == nil {
			engine, err = retriever.CreateRetrieveEngineForKB(
				ctx, s.retrieveEngine, s.ownership, kb.TenantID, kb.VectorStoreID)
		}
		if err == nil {
			call, cancel := context.WithTimeout(ctx, 2*time.Minute)
			err = s.syncFAQFieldClaims(call, kb, engine, ops)
			cancel()
		}
		cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		settleErr := queue.SettleFAQChanges(cleanup, ops, err == nil)
		done()
		if err != nil || settleErr != nil {
			return errors.Join(err, settleErr)
		}
	}
	return nil
}

func (s *knowledgeService) syncFAQFieldClaims(ctx context.Context, kb *types.KnowledgeBase,
	engine *retriever.CompositeRetrieveEngine, ops []*types.TaskPendingOp,
) error {
	unique := make(map[string]struct{})
	for _, op := range ops {
		if op.TenantID != kb.TenantID || op.ScopeID != kb.ID || op.DedupKey == "" {
			return errors.New("invalid FAQ index scope")
		}
		unique[op.DedupKey] = struct{}{}
	}
	chunks, err := s.chunkRepo.ListChunksByID(ctx, kb.TenantID, slices.Collect(maps.Keys(unique)))
	if err != nil {
		return err
	}
	current := make(map[string]*types.Chunk, len(chunks))
	for _, chunk := range chunks {
		if chunk.TenantID == kb.TenantID && chunk.KnowledgeBaseID == kb.ID && chunk.ChunkType == types.ChunkTypeFAQ {
			current[chunk.ID] = chunk
		}
	}
	enabled := make(map[string]bool)
	tags := make(map[string]string)
	for _, op := range ops {
		chunk := current[op.DedupKey]
		if chunk == nil {
			continue // Deleted or moved out of this KB.
		}
		switch op.Op {
		case "enabled":
			enabled[chunk.ID] = chunk.IsEnabled
		case "tag":
			tags[chunk.ID] = chunk.TagID
		case "both":
			enabled[chunk.ID], tags[chunk.ID] = chunk.IsEnabled, chunk.TagID
		default:
			return fmt.Errorf("unsupported FAQ field operation %q", op.Op)
		}
	}
	if len(enabled) > 0 {
		if err := engine.BatchUpdateChunkEnabledStatus(ctx, enabled); err != nil {
			return err
		}
	}
	if len(tags) > 0 {
		return engine.BatchUpdateChunkTagID(ctx, tags)
	}
	return nil
}
