package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

// Transfer state lives with the document, so queue retries do not depend on
// an expiring progress cache. It is server metadata, never custom metadata.
type knowledgeTransferState struct {
	TaskID       string                     `json:"task_id"`
	Operation    access.KBTransferOperation `json:"operation"`
	SourceKB     string                     `json:"source_kb"`
	TargetKB     string                     `json:"target_kb"`
	SourceID     string                     `json:"source_id"`
	Mode         string                     `json:"mode,omitempty"`
	WikiChunkIDs []string                   `json:"wiki_chunk_ids,omitempty"`
	WikiSummary  string                     `json:"wiki_summary,omitempty"`
	ParseAttempt int                        `json:"parse_attempt,omitempty"`
	Phase        string                     `json:"phase"`
}

func transferState(k *types.Knowledge) (*knowledgeTransferState, error) {
	fields := map[string]json.RawMessage{}
	if len(k.Metadata) != 0 {
		if err := json.Unmarshal(k.Metadata, &fields); err != nil {
			return nil, err
		}
	}
	raw := fields[types.KnowledgeTransferMetadataKey]
	if len(raw) == 0 {
		return nil, nil
	}
	var state knowledgeTransferState
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, err
	}
	return &state, nil
}

// clearTransferState removes the persisted transfer claim so a document is
// no longer treated as mid-transfer. Used when a transfer terminally failed
// and no worker will advance the phase anymore.
func clearTransferState(k *types.Knowledge) error {
	fields := map[string]json.RawMessage{}
	if len(k.Metadata) != 0 {
		if err := json.Unmarshal(k.Metadata, &fields); err != nil {
			return err
		}
	}
	if _, ok := fields[types.KnowledgeTransferMetadataKey]; !ok {
		return nil
	}
	delete(fields, types.KnowledgeTransferMetadataKey)
	meta, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	k.Metadata = meta
	return nil
}

// releaseStaleMoveClaim frees a phase="moving" marker that a terminally
// failed move left on the document: parse_status=failed proves the move is
// over, because a live move keeps the status in processing. Older releases
// did not clear the marker when recording the failure, and a task lost to a
// crash cannot clear it either, so those rows used to deadlock (delete,
// reparse and writes all rejected with 409 while no move task existed).
// Releasing at write admission keeps every write path operable and stops a
// follow-up write from re-locking the document in a harder state (a manual
// publish would otherwise flip failed to pending and re-deadlock it).
func releaseStaleMoveClaim(
	ctx context.Context,
	repo interfaces.KnowledgeRepository,
	knowledge *types.Knowledge,
) (*types.Knowledge, error) {
	if knowledge == nil {
		return knowledge, nil
	}
	state, err := transferState(knowledge)
	if err != nil {
		return nil, err
	}
	if state == nil || state.Operation != access.KBTransferMove || state.Phase != "moving" ||
		knowledge.ParseStatus != types.ParseStatusFailed {
		return knowledge, nil
	}
	before := *knowledge
	after := *knowledge
	if err := clearTransferState(&after); err != nil {
		return nil, err
	}
	if err := repo.UpdateKnowledgeForTransfer(ctx, &before, &after); err != nil {
		logger.Errorf(ctx, "Failed to release stale move claim for knowledge %s, task %s: %v",
			knowledge.ID, state.TaskID, err)
		return nil, err
	}
	return &after, nil
}

func setTransferState(k *types.Knowledge, state knowledgeTransferState) error {
	fields := map[string]json.RawMessage{}
	if len(k.Metadata) != 0 {
		if err := json.Unmarshal(k.Metadata, &fields); err != nil {
			return err
		}
	}
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	fields[types.KnowledgeTransferMetadataKey] = raw
	k.Metadata, err = json.Marshal(fields)
	return err
}

func matchesTransfer(
	ctx context.Context,
	state *knowledgeTransferState,
	source, target *types.KnowledgeBase,
	operation access.KBTransferOperation,
	sourceID, mode string,
) bool {
	return state != nil && state.TaskID != "" && state.TaskID == access.TransferTaskID(ctx) &&
		state.Operation == operation &&
		state.SourceKB == source.ID &&
		state.TargetKB == target.ID &&
		state.SourceID == sourceID &&
		state.Mode == mode
}

func validateTransferKnowledge(k *types.Knowledge, kb *types.KnowledgeBase) error {
	if k == nil || k.ID == "" || k.TenantID != kb.TenantID || k.KnowledgeBaseID != kb.ID {
		return fmt.Errorf("knowledge binding does not match the transfer scope")
	}
	return nil
}

// Read every chunk type and validate persisted document/KB/tag relationships
// before a clone or move can delete, index, create tags, or copy files.
func (s *knowledgeService) transferChunks(
	ctx context.Context,
	k *types.Knowledge,
	allowedKBs ...string,
) ([]*types.Chunk, error) {
	allowed := map[string]bool{}
	for _, id := range allowedKBs {
		allowed[id] = true
	}
	var all []*types.Chunk
	seen := map[string]bool{}
	tags := map[string]string{}
	chunks, err := s.chunkRepo.ListAllChunksByKnowledgeID(ctx, k.TenantID, k.ID)
	if err != nil {
		return nil, err
	}
	for _, c := range chunks {
		if c == nil || c.ID == "" || seen[c.ID] || c.TenantID != k.TenantID || c.KnowledgeID != k.ID ||
			!allowed[c.KnowledgeBaseID] {
			return nil, fmt.Errorf("chunk binding does not match the transfer scope")
		}
		seen[c.ID] = true
		if c.TagID != "" && tags[c.TagID] != c.KnowledgeBaseID {
			tag, err := s.tagRepo.GetByID(ctx, k.TenantID, c.TagID)
			if err != nil {
				return nil, err
			}
			if tag == nil || tag.ID != c.TagID || tag.TenantID != k.TenantID ||
				tag.KnowledgeBaseID != c.KnowledgeBaseID {
				return nil, fmt.Errorf("chunk tag belongs to another knowledge base")
			}
			tags[c.TagID] = c.KnowledgeBaseID
		}
		all = append(all, c)
	}

	for _, c := range all {
		if c.ParentChunkID != "" && !seen[c.ParentChunkID] {
			return nil, fmt.Errorf("chunk parent belongs to another document")
		}
	}
	return all, nil
}

func (s *knowledgeService) planKnowledgeMove(
	ctx context.Context,
	source, target *types.KnowledgeBase,
	ids []string,
	mode string,
) ([]*types.Knowledge, error) {
	if err := access.RequireKBTransfer(ctx, source, target, access.KBTransferMove); err != nil {
		return nil, err
	}
	tenant, _ := ctx.Value(types.TenantInfoContextKey).(*types.Tenant)
	if err := access.ValidateKBTransferCompatibility(source, target, access.KBTransferMove, mode, tenant); err != nil {
		return nil, err
	}
	ids, err := writeResourceIDs(ids)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("knowledge IDs cannot be empty")
	}
	rows, err := s.repo.GetKnowledgeBatch(ctx, source.TenantID, ids)
	if err != nil {
		return nil, err
	}
	byID := map[string]*types.Knowledge{}
	for _, row := range rows {
		if row != nil {
			byID[row.ID] = row
		}
	}
	engineChecked := false
	result := make([]*types.Knowledge, 0, len(ids))
	for _, id := range ids {
		row := byID[id]
		if row == nil || row.TenantID != source.TenantID {
			return nil, fmt.Errorf("knowledge %s not found in transfer tenant", id)
		}
		if err := validateMoveItem(ctx, row, source, target, mode); err != nil {
			return nil, err
		}
		allowed := []string{row.KnowledgeBaseID}
		state, _ := transferState(row)
		if matchesTransfer(ctx, state, source, target, access.KBTransferMove, row.ID, mode) && state.Phase == "moving" {
			allowed = []string{source.ID, target.ID}
		}
		_, err = s.transferChunks(ctx, row, allowed...)
		if err != nil {
			return nil, err
		}
		if mode == "reuse_vectors" && row.EmbeddingModelID != "" {
			if row.EmbeddingModelID != source.EmbeddingModelID {
				return nil, fmt.Errorf("knowledge %s uses a different embedding model", row.ID)
			}
			if !engineChecked {
				engine, err := retriever.CreateRetrieveEngineForKB(
					ctx,
					s.retrieveEngine,
					s.ownership,
					source.TenantID,
					source.VectorStoreID,
				)
				if err != nil {
					return nil, err
				}
				if err := engine.ValidateKnowledgeIndexMove(ctx); err != nil {
					return nil, err
				}
				engineChecked = true
			}
		}
		snapshot := *row
		result = append(result, &snapshot)
	}
	return result, nil
}

func validateMoveItem(ctx context.Context, k *types.Knowledge, source, target *types.KnowledgeBase, mode string) error {
	if k == nil || k.TenantID != source.TenantID {
		return access.ErrForbidden
	}
	state, err := transferState(k)
	if err != nil {
		return err
	}
	if matchesTransfer(ctx, state, source, target, access.KBTransferMove, k.ID, mode) {
		switch state.Phase {
		case "moving":
			if k.KnowledgeBaseID == source.ID &&
				(k.ParseStatus == types.ParseStatusProcessing || k.ParseStatus == types.ParseStatusFailed) {
				return nil
			}
		case "reparse_pending", "done":
			if k.KnowledgeBaseID == target.ID {
				return nil
			}
		}
		return fmt.Errorf("knowledge %s changed during move", k.ID)
	}
	if k.KnowledgeBaseID != source.ID || k.ParseStatus != types.ParseStatusCompleted {
		return fmt.Errorf("knowledge %s must be completed in the source knowledge base", k.ID)
	}
	if state != nil && state.Phase != "done" {
		return fmt.Errorf("knowledge %s has an unfinished transfer", k.ID)
	}
	if mode == "reparse" {
		if k.IsManual() {
			meta, err := k.ManualMetadata()
			if err != nil || meta == nil || meta.Content == "" {
				return fmt.Errorf("knowledge %s has no manual content to reparse", k.ID)
			}
		} else if k.FilePath == "" {
			return fmt.Errorf("knowledge %s has no stored file to reparse", k.ID)
		}
	}
	return nil
}

type knowledgeClonePlan struct {
	add    []*types.Knowledge
	remove []string
}

func (s *knowledgeService) planKnowledgeClone(
	ctx context.Context,
	source, target *types.KnowledgeBase,
) (*knowledgeClonePlan, error) {
	if err := access.RequireKBTransfer(ctx, source, target, access.KBTransferClone); err != nil {
		return nil, err
	}
	src, err := s.repo.ListKnowledgeByKnowledgeBaseID(ctx, source.TenantID, source.ID)
	if err != nil {
		return nil, err
	}
	dst, err := s.repo.ListKnowledgeByKnowledgeBaseID(ctx, target.TenantID, target.ID)
	if err != nil {
		return nil, err
	}
	for _, pair := range []struct {
		rows []*types.Knowledge
		kb   *types.KnowledgeBase
	}{{src, source}, {dst, target}} {
		for _, k := range pair.rows {
			if err := validateTransferKnowledge(k, pair.kb); err != nil {
				return nil, err
			}
			if _, err := s.transferChunks(ctx, k, pair.kb.ID); err != nil {
				return nil, err
			}
		}
	}
	sort.Slice(src, func(i, j int) bool { return src[i].ID < src[j].ID })
	sort.Slice(dst, func(i, j int) bool { return dst[i].ID < dst[j].ID })
	plan := &knowledgeClonePlan{}
	used := map[string]bool{}
	for _, k := range src {
		if k.ParseStatus != types.ParseStatusCompleted {
			return nil, fmt.Errorf("source knowledge %s is not completed", k.ID)
		}
		matched := false
		// Prefer exact source bindings created by this task; unlike file hashes,
		// these also identify manual/empty-hash documents across retries.
		for _, other := range dst {
			state, err := transferState(other)
			if err != nil {
				return nil, err
			}
			if !used[other.ID] && matchesTransfer(ctx, state, source, target, access.KBTransferClone, k.ID, "") {
				used[other.ID] = true
				if state.Phase == "done" && other.ParseStatus == types.ParseStatusCompleted {
					matched = true
				} else {
					plan.remove = append(plan.remove, other.ID)
				}
				break
			}
		}
		if !matched && k.FileHash != "" {
			for _, other := range dst {
				if !used[other.ID] && other.FileHash == k.FileHash && other.ParseStatus == types.ParseStatusCompleted {
					used[other.ID] = true
					matched = true
					break
				}
			}
		}
		if !matched {
			plan.add = append(plan.add, k)
		}
	}
	for _, k := range dst {
		if used[k.ID] {
			continue
		}
		if k.ParseStatus == types.ParseStatusProcessing || k.ParseStatus == types.ParseStatusPending ||
			k.ParseStatus == types.ParseStatusDeleting {
			return nil, fmt.Errorf("target knowledge %s is busy", k.ID)
		}
		plan.remove = append(plan.remove, k.ID)
	}
	return plan, nil
}

func (s *knowledgeService) executeKnowledgeClone(
	ctx context.Context,
	source, target *types.KnowledgeBase,
	progress func(int, int),
) error {
	plan, err := s.planKnowledgeClone(ctx, source, target)
	if err != nil {
		return err
	}
	total, done := len(plan.add)+len(plan.remove), 0
	if progress != nil {
		progress(done, total)
	}
	if len(plan.remove) > 0 {
		// The complete binding/preflight plan above precedes the first deletion.
		if err := deleteReferencedKnowledge(ctx, s, target.ID, plan.remove); err != nil {
			return err
		}
		done += len(plan.remove)
		if progress != nil {
			progress(done, total)
		}
	}
	// Serial execution keeps storage accounting, tag creation and progress
	// coherent; each completed document is independently resumable.
	for _, k := range plan.add {
		if err := s.cloneKnowledge(ctx, k, target); err != nil {
			return err
		}
		done++
		if progress != nil {
			progress(done, total)
		}
	}
	return nil
}

// acknowledgeMovedReparse completes transfer admission, not document parsing.
// The target processing pipeline owns ParseStatus after its task is enqueued.
func (s *knowledgeService) acknowledgeMovedReparse(
	ctx context.Context,
	knowledge *types.Knowledge,
	source, target *types.KnowledgeBase,
) error {
	// The processing worker can already have updated the row after enqueue
	// (especially under Lite mode's in-process SyncTaskExecutor). Reload and
	// retry the CAS checkpoint if the worker concurrently advanced parse_status.
	var lastErr error
	for range 5 {
		current, err := s.repo.GetKnowledgeByID(ctx, knowledge.TenantID, knowledge.ID)
		if err != nil {
			return err
		}
		if err := validateTransferKnowledge(current, target); err != nil {
			return err
		}
		state, err := transferState(current)
		if err != nil {
			return err
		}
		if !matchesTransfer(ctx, state, source, target, access.KBTransferMove, knowledge.ID, "reparse") {
			return access.ErrForbidden
		}
		if state.Phase == "done" {
			return nil
		}
		before := *current
		after := *current
		state.Phase = "done"
		if err := setTransferState(&after, *state); err != nil {
			return err
		}
		lastErr = s.repo.UpdateKnowledgeForTransfer(ctx, &before, &after)
		if lastErr == nil {
			return nil
		}
	}
	return lastErr
}

func (s *knowledgeService) preflightFAQClone(
	ctx context.Context,
	source, target *types.KnowledgeBase,
) (map[string]*types.Chunk, map[string]*types.Chunk, error) {
	if err := access.RequireKBTransfer(ctx, source, target, access.KBTransferClone); err != nil {
		return nil, nil, err
	}
	maps := []map[string]*types.Chunk{{}, {}}
	for i, kb := range []*types.KnowledgeBase{source, target} {
		rows, err := s.repo.ListKnowledgeByKnowledgeBaseID(ctx, kb.TenantID, kb.ID)
		if err != nil {
			return nil, nil, err
		}
		if len(rows) > 1 {
			return nil, nil, fmt.Errorf("FAQ knowledge base has multiple document containers")
		}
		for _, row := range rows {
			if err := validateTransferKnowledge(row, kb); err != nil {
				return nil, nil, err
			}
			if row.Type != types.KnowledgeTypeFAQ {
				return nil, nil, fmt.Errorf("invalid FAQ container")
			}
			chunks, err := s.transferChunks(ctx, row, kb.ID)
			if err != nil {
				return nil, nil, err
			}
			for _, chunk := range chunks {
				if chunk.ChunkType != types.ChunkTypeFAQ {
					return nil, nil, fmt.Errorf("invalid FAQ chunk type")
				}
				maps[i][chunk.ID] = chunk
			}
		}
	}
	return maps[0], maps[1], nil
}

func (s *knowledgeService) markMoveItemFailed(
	ctx context.Context,
	id string,
	source, target *types.KnowledgeBase,
	mode string,
	taskErr error,
) {
	if access.RequireKBTransfer(ctx, source, target, access.KBTransferMove) != nil {
		return
	}
	row, err := s.repo.GetKnowledgeByID(ctx, source.TenantID, id)
	if err != nil || row == nil || row.ID != id || row.TenantID != source.TenantID {
		return
	}
	state, err := transferState(row)
	if err != nil || !matchesTransfer(ctx, state, source, target, access.KBTransferMove, id, mode) {
		return
	}
	sourceFailed := row.KnowledgeBaseID == source.ID && state.Phase == "moving" &&
		row.ParseStatus == types.ParseStatusProcessing
	enqueueFailed := row.KnowledgeBaseID == target.ID && state.Phase == "reparse_pending" &&
		row.ParseStatus == types.ParseStatusPending
	if !sourceFailed && !enqueueFailed {
		return
	}
	before, after := *row, *row
	after.ParseStatus = types.ParseStatusFailed
	after.ErrorMessage = taskErr.Error()
	if sourceFailed {
		// Retries are exhausted while the document was still claimed in the
		// source KB. The move task is over and nothing will advance the phase,
		// so release the claim: a lingering phase="moving" marker would make
		// RejectMovingKnowledge block delete, reparse and every write forever
		// ("unfinished move" deadlock), while validateMoveItem would refuse a
		// renewed move because the document is no longer completed.
		if err := clearTransferState(&after); err != nil {
			logger.Errorf(ctx, "Failed to release move claim for knowledge %s, task %s: %v (move error: %v)",
				row.ID, state.TaskID, err, taskErr)
			return
		}
	}
	if err := s.repo.UpdateKnowledgeForTransfer(ctx, &before, &after); err != nil {
		logger.Errorf(ctx, "Failed to record move failure for knowledge %s, task %s: %v (move error: %v)",
			row.ID, state.TaskID, err, taskErr)
	}
}

// A stale parser must not start after a move has claimed a completed document,
// including the interval before its knowledge_base_id changes. Reparse tasks
// emitted by the move are admitted only once the destination checkpoint exists.
func validateProcessingKnowledge(knowledge *types.Knowledge, tenant uint64, kbID, knowledgeID string) error {
	if knowledge == nil || tenant == 0 || kbID == "" || knowledge.ID != knowledgeID || knowledge.TenantID != tenant ||
		knowledge.KnowledgeBaseID != kbID {
		return fmt.Errorf("processing task binding changed: %w", asynq.SkipRetry)
	}
	state, err := transferState(knowledge)
	if err != nil {
		return fmt.Errorf("invalid processing metadata: %v: %w", err, asynq.SkipRetry)
	}
	if state != nil && state.Operation == access.KBTransferMove && state.Phase == "moving" {
		return fmt.Errorf("knowledge is being moved: %w", asynq.SkipRetry)
	}
	// Under Lite mode's SyncTaskExecutor, the target reparse worker can load
	// the row before acknowledgeMovedReparse commits phase="done". Normalize
	// the in-memory copy so full-row UpdateKnowledge saves never roll phase
	// back to "reparse_pending" and block future moves.
	if state != nil && state.Operation == access.KBTransferMove &&
		state.Phase == "reparse_pending" && state.TargetKB == kbID {
		state.Phase = "done"
		if err := setTransferState(knowledge, *state); err != nil {
			return fmt.Errorf("acknowledge processing metadata: %v: %w", err, asynq.SkipRetry)
		}
	}
	return nil
}

// Cleanup consumes the durable source references only after target ownership
// is committed. A done transfer is retried here when wiki reconciliation fails.
func (s *knowledgeService) cleanupMovedSourceWiki(ctx context.Context, knowledge *types.Knowledge,
	source, target *types.KnowledgeBase,
) error {
	if !source.IsWikiEnabled() {
		return nil
	}
	if knowledge.KnowledgeBaseID != target.ID {
		return access.ErrForbidden
	}
	state, err := transferState(knowledge)
	if err != nil {
		return err
	}
	if state == nil || state.SourceKB != source.ID || state.TargetKB != target.ID {
		return access.ErrForbidden
	}
	old := *knowledge
	old.KnowledgeBaseID = source.ID
	old.Description = state.WikiSummary
	refs := make(map[string]bool, len(state.WikiChunkIDs))
	for _, id := range state.WikiChunkIDs {
		refs[id] = true
	}
	return s.cleanupWikiReferences(ctx, &old, refs)
}

func (s *knowledgeService) cloneKnowledge(
	ctx context.Context,
	src *types.Knowledge,
	targetKB *types.KnowledgeBase,
) (err error) {
	sourceKB, err := knowledgeWriteKB(ctx, s.kbService, src)
	if err != nil {
		return err
	}
	if err := access.RequireKBTransfer(ctx, sourceKB, targetKB, access.KBTransferClone); err != nil {
		return err
	}
	if src.ParseStatus != types.ParseStatusCompleted {
		return fmt.Errorf("source knowledge %s is not completed", src.ID)
	}
	if _, err := s.transferChunks(ctx, src, sourceKB.ID); err != nil {
		return err
	}
	dst := &types.Knowledge{
		ID:               uuid.NewString(),
		TenantID:         targetKB.TenantID,
		KnowledgeBaseID:  targetKB.ID,
		Type:             src.Type,
		Channel:          src.Channel,
		Title:            src.Title,
		Description:      src.Description,
		Profile:          src.Profile.Clone(),
		Source:           src.Source,
		ParseStatus:      "processing",
		EnableStatus:     "disabled",
		EmbeddingModelID: targetKB.EmbeddingModelID,
		FileName:         src.FileName,
		FolderPath:       src.FolderPath,
		FileType:         src.FileType,
		FileSize:         src.FileSize,
		FileHash:         src.FileHash,
		FilePath:         src.FilePath,
		StorageSize:      0,
		Metadata:         src.Metadata,
		CustomMetadata:   src.CustomMetadata,
	}

	state := knowledgeTransferState{
		TaskID:    access.TransferTaskID(ctx),
		Operation: access.KBTransferClone,
		SourceKB:  sourceKB.ID,
		TargetKB:  targetKB.ID,
		SourceID:  src.ID,
		Phase:     "cloning",
	}
	if err := setTransferState(dst, state); err != nil {
		return err
	}

	// Deep-copy the source document file into an object owned by the destination
	// knowledge. Without this the clone only shares the source's storage path, so
	// deleting the source knowledge would destroy the clone's file too. The new
	// object is tracked for cleanup if the clone fails downstream.
	var copiedFilePaths []string
	if src.FilePath != "" {
		srcKB, kbErr := s.kbService.GetKnowledgeBaseByID(ctx, src.KnowledgeBaseID)
		if kbErr != nil {
			return fmt.Errorf("clone knowledge: failed to load source knowledge base: %w", kbErr)
		}
		srcSvc := s.resolveFileServiceForPath(ctx, srcKB, src.FilePath)
		dstSvc, dstErr := s.resolveStrictKBFileService(ctx, targetKB)
		if dstErr != nil {
			return fmt.Errorf("clone knowledge: failed to resolve destination storage backend: %w", dstErr)
		}
		newPath, copyErr := copyOwnedObject(
			ctx, srcSvc, dstSvc, src.FilePath, targetKB.TenantID, dst.ID,
			s.resourceCatalog, types.ResourceRelationSourceFile)
		if copyErr != nil {
			return fmt.Errorf("clone knowledge file copy failed: %w", copyErr)
		}
		dst.FilePath = newPath
		copiedFilePaths = append(copiedFilePaths, newPath)
	}

	defer func() {
		if err == nil {
			return
		}
		stored, loadErr := s.repo.GetKnowledgeByID(ctx, dst.TenantID, dst.ID)
		if errors.Is(loadErr, repository.ErrKnowledgeNotFound) {
			dstFallback := s.resolveFileService(ctx, targetKB)
			cleanupCopiedObjectsWithResolver(
				ctx,
				s.newPathFileServiceResolver(ctx, targetKB, dstFallback),
				knowledgeResourceOwners(s.resourceCatalog, dst.ID),
				copiedFilePaths,
			)
			return
		}
		// An uncertain save/read must not delete objects that may be referenced.
		if loadErr != nil || stored == nil || validateTransferKnowledge(stored, targetKB) != nil {
			return
		}
		marker, markerErr := transferState(stored)
		if markerErr != nil || !matchesTransfer(ctx, marker, sourceKB, targetKB, access.KBTransferClone, src.ID, "") ||
			stored.ParseStatus == types.ParseStatusCompleted {
			return
		}
		before, after := *stored, *stored
		after.ParseStatus = types.ParseStatusFailed
		after.ErrorMessage = err.Error()
		_ = s.repo.UpdateKnowledgeForTransfer(ctx, &before, &after)
	}()
	if err = s.repo.CreateKnowledge(ctx, dst); err != nil {
		return err
	}
	// Create timestamps can be rounded by the database before the first CAS.
	persisted, err := s.repo.GetKnowledgeByID(ctx, dst.TenantID, dst.ID)
	if err != nil {
		return err
	}
	if err := validateTransferKnowledge(persisted, targetKB); err != nil {
		return err
	}
	dst.UpdatedAt = persisted.UpdatedAt
	if err = s.CloneChunk(ctx, src, dst); err != nil {
		return err
	}
	before := *dst
	state.Phase = "done"
	if err = setTransferState(dst, state); err != nil {
		return err
	}
	dst.ParseStatus = types.ParseStatusCompleted
	dst.EnableStatus = "enabled"
	dst.StorageSize = src.StorageSize
	return s.repo.UpdateKnowledgeForTransfer(ctx, &before, dst)
}
