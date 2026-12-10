package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// This capability is server-owned. Connector metadata cannot opt an upload
// into deterministic admission or change its tenant/source identity.
type (
	ordinaryFileAdmissionKey struct{}
	ordinarySinkAdmission    struct {
		ID       string
		Metadata map[string]string
	}
)

var errOrdinarySinkAttention = errors.New("source candidate requires attention; automatic model replay refused")

func ordinarySyncSource(ds *types.DataSource) bool {
	return ds != nil && !types.FeishuConnectorType(ds.Type)
}

func ordinaryCandidateID(ds *types.DataSource, item *types.FetchedItem) string {
	hash := sha256.Sum256(item.Content)
	identity, _ := json.Marshal([]string{
		"ordinary-sync-v1", fmt.Sprint(ds.TenantID),
		ds.KnowledgeBaseID, ds.ID, item.ExternalID, item.FileName, item.URL,
		item.UpdatedAt.UTC().Format(time.RFC3339Nano), hex.EncodeToString(hash[:]),
	})
	return uuid.NewSHA1(uuid.NameSpaceURL, identity).String()
}

// The source receipt, knowledge PK and immutable dispatch are committed
// together. Accepted work owns its continuation independently of the fetch
// cursor. Sync retries never publish another model task for the same revision.
func (s *DataSourceService) ingestOrdinaryItem(ctx context.Context, ds *types.DataSource,
	item *types.FetchedItem, tags []string,
) (updated bool, err error) {
	if item.ReplacesSubtree {
		return false, errors.New("ordinary source subtree replacement requires durable child reconciliation")
	}
	if item.ExternalID == "" || (len(item.Content) == 0 && item.URL == "" && !isEmptyGitLabFile(ds, item)) {
		return false, errors.New("ordinary source requires content or URL and a stable external identity")
	}
	repo := s.knowledgeService.GetRepository()
	dispatch, ok := repo.(interfaces.KnowledgeDispatchRepository)
	if !ok {
		return false, errors.New("ordinary source requires durable dispatch repository")
	}
	store, ok := repo.(interfaces.OrdinarySinkRepository)
	if !ok {
		return false, errors.New("ordinary source receipt repository unavailable")
	}
	id := ordinaryCandidateID(ds, item)
	requested := &types.OrdinarySinkReceipt{
		TenantID: ds.TenantID, KnowledgeBaseID: ds.KnowledgeBaseID,
		DataSourceID: ds.ID, ExternalID: item.ExternalID, KnowledgeID: id,
	}
	err = dispatch.WithKnowledgeDispatchLock(ctx, ordinarySourceLock(requested), func(ctx context.Context) error {
		if err := s.checkSyncExecution(ctx); err != nil {
			return err
		}
		receipt, err := store.PrepareOrdinarySink(ctx, requested)
		if err != nil {
			return sourceAdmissionFailure("receipt_prepare", err)
		}
		updated = receipt.PreviousID != ""
		candidate, readErr := repo.GetKnowledgeByID(ctx, ds.TenantID, id)
		if readErr != nil && !errors.Is(readErr, repository.ErrKnowledgeNotFound) {
			return sourceAdmissionFailure("knowledge_lookup", readErr)
		}
		if errors.Is(readErr, repository.ErrKnowledgeNotFound) {
			candidate = nil
		}
		if candidate == nil {
			// A deleted row with a historical dispatch is never permission
			// to recreate it and run a paid model again.
			_, priorDispatch := dispatch.GetKnowledgeDispatch(ctx, ds.TenantID, id)
			if priorDispatch == nil {
				return errOrdinarySinkAttention
			}
			if !errors.Is(priorDispatch, gorm.ErrRecordNotFound) {
				return priorDispatch
			}
			metadata := make(map[string]string, len(item.Metadata)+7)
			for key, value := range item.Metadata {
				metadata[key] = value
			}
			metadata["datasource_id"] = ds.ID
			metadata["external_id"] = "ordinary-candidate:" + id
			metadata["sink_external_id"] = item.ExternalID
			metadata["sink_protocol"] = "ordinary-v1"
			metadata["sink_previous_id"] = receipt.PreviousID
			delete(metadata, "source_updated_at")
			delete(metadata, "source_created_at")
			if !item.UpdatedAt.IsZero() {
				metadata["source_updated_at"] = item.UpdatedAt.UTC().Format(time.RFC3339Nano)
			}
			if !item.CreatedAt.IsZero() {
				metadata["source_created_at"] = item.CreatedAt.UTC().Format(time.RFC3339Nano)
			}
			metadata["source_resource_id"] = item.SourceResourceID
			scoped := context.WithValue(ctx,
				ordinaryFileAdmissionKey{},
				ordinarySinkAdmission{
					ID:       id,
					Metadata: metadata,
				})
			if len(item.Content) > 0 || isEmptyGitLabFile(ds, item) {
				fh, fileErr := bytesToFileHeader(item.Content, item.FileName)
				if fileErr != nil {
					return fileErr
				}
				candidate, err = s.knowledgeService.CreateKnowledgeFromFile(scoped, ds.KnowledgeBaseID,
					fh, metadata, nil, item.FileName, tags, ds.Type, nil)
			} else {
				candidate, err = s.knowledgeService.CreateKnowledgeFromURL(scoped, ds.KnowledgeBaseID,
					item.URL, item.FileName, "", nil, item.Title, tags, ds.Type, nil)
			}
			if err != nil {
				// Queue publication can fail after atomic admission. Only an
				// authoritative row AND exact durable intent accept the item.
				candidate, readErr = repo.GetKnowledgeByID(ctx, ds.TenantID, id)
				if readErr != nil || candidate == nil {
					return sourceAdmissionFailure("knowledge_persistence_or_dispatch", errors.Join(err, readErr))
				}
			}
		}
		if candidate == nil {
			return errOrdinarySinkAttention
		}
		meta := candidate.GetMetadata()
		if candidate.TenantID != ds.TenantID || candidate.KnowledgeBaseID != ds.KnowledgeBaseID ||
			meta["datasource_id"] != ds.ID || meta["sink_external_id"] != item.ExternalID ||
			meta["sink_previous_id"] != receipt.PreviousID ||
			meta["sink_protocol"] != "ordinary-v1" ||
			candidate.DeletedAt.Valid {
			return errOrdinarySinkAttention
		}
		op, err := dispatch.GetKnowledgeDispatch(ctx, ds.TenantID, id)
		if err != nil {
			return sourceAdmissionFailure("dispatch_receipt", err)
		}
		var intent types.KnowledgeDispatch
		if err := json.Unmarshal(op.Payload, &intent); err != nil {
			return err
		}
		if intent.Task.KnowledgeID != id || intent.Task.TenantID != ds.TenantID ||
			intent.Task.KnowledgeBaseID != ds.KnowledgeBaseID || intent.Revision != candidate.FileHash ||
			(intent.Task.FilePath != "" && intent.Task.FilePath != candidate.FilePath) {
			return errOrdinarySinkAttention
		}
		if err := store.CheckOrdinarySink(ctx, receipt); err != nil {
			return sourceAdmissionFailure("source_receipt_revalidation", err)
		}
		// A pending/failed model is owned by its durable processing lane. The
		// connector cursor can now include new documents, so a later source
		// deletion also discovers and cancels an unfinished first candidate.
		return nil
	})
	return updated, err
}

func ordinarySourceLock(receipt *types.OrdinarySinkReceipt) string {
	return "ordinary-source-" + feishuAdmissionID(receipt.TenantID, receipt.KnowledgeBaseID,
		map[string]string{"datasource_id": receipt.DataSourceID, "external_id": receipt.ExternalID}, "", "")
}

// Called under the per-source-document lock. No source cursor or expired
// execution authorizes this cleanup: the exact accepted receipt does.
func finishOrdinarySink(ctx context.Context, svc interfaces.KnowledgeService,
	store interfaces.OrdinarySinkRepository, receipt *types.OrdinarySinkReceipt,
) error {
	if err := store.CheckOrdinarySink(ctx, receipt); err != nil {
		return err
	}
	candidate, err := svc.GetRepository().GetKnowledgeByID(ctx, receipt.TenantID, receipt.KnowledgeID)
	if err != nil {
		return err
	}
	if candidate.ParseStatus != types.ParseStatusCompleted {
		return nil
	}
	dispatch, ok := svc.GetRepository().(interfaces.KnowledgeDispatchRepository)
	if !ok {
		return errOrdinarySinkAttention
	}
	op, err := dispatch.GetKnowledgeDispatch(ctx, receipt.TenantID, receipt.KnowledgeID)
	if err != nil {
		return err
	}
	var intent types.KnowledgeDispatch
	if err := json.Unmarshal(op.Payload, &intent); err != nil {
		return err
	}
	if intent.Revision != candidate.FileHash || intent.Task.KnowledgeID != candidate.ID ||
		intent.Task.TenantID != receipt.TenantID || intent.Task.KnowledgeBaseID != receipt.KnowledgeBaseID ||
		(intent.Task.FilePath != "" && intent.Task.FilePath != candidate.FilePath) {
		return errOrdinarySinkAttention
	}
	meta := candidate.GetMetadata()
	if candidate.KnowledgeBaseID != receipt.KnowledgeBaseID || meta["datasource_id"] != receipt.DataSourceID ||
		meta["sink_external_id"] != receipt.ExternalID ||
		meta["sink_previous_id"] != receipt.PreviousID ||
		meta["sink_protocol"] != "ordinary-v1" {
		return errOrdinarySinkAttention
	}
	if receipt.PreviousID != "" {
		prior, err := store.OrdinarySinkPrior(ctx, receipt)
		if err != nil {
			return err
		}
		if prior != nil {
			cleanup := withKnowledgeCleanup(ctx, receipt.TenantID, map[string]string{prior.ID: receipt.KnowledgeBaseID})
			if !prior.DeletedAt.Valid {
				if err := svc.DeleteKnowledge(cleanup, prior.ID); err != nil {
					return err
				}
			}
			if err := store.CheckOrdinarySink(ctx, receipt); err != nil {
				return err
			}
			if err := svc.GetRepository().HardDeleteKnowledge(ctx, receipt.TenantID, prior.ID); err != nil {
				return err
			}
		}
	}
	return store.PromoteOrdinarySink(ctx, receipt)
}

func (s *knowledgeService) recoverOrdinarySinks(ctx context.Context) error {
	store, ok := s.repo.(interfaces.OrdinarySinkRepository)
	if !ok {
		return nil
	}
	dispatch, ok := s.repo.(interfaces.KnowledgeDispatchRepository)
	if !ok {
		return nil
	}
	var after int64
	var failures []error
	for ctx.Err() == nil {
		ops, err := store.ListOrdinarySinks(ctx, after, 100)
		if err != nil {
			return errors.Join(errors.Join(failures...), err)
		}
		if len(ops) == 0 {
			return errors.Join(failures...)
		}
		for _, op := range ops {
			after = op.ID
			var receipt types.OrdinarySinkReceipt
			if err := json.Unmarshal(op.Payload, &receipt); err != nil {
				failures = append(failures, err)
				continue
			}
			if receipt.TenantID != op.TenantID || receipt.DataSourceID != op.ScopeID || receipt.KnowledgeID == "" {
				failures = append(failures, errOrdinarySinkAttention)
				continue
			}
			scoped := types.WithExecutionTenant(ctx, receipt.TenantID)
			err := dispatch.WithKnowledgeDispatchLock(scoped,
				ordinarySourceLock(&receipt),
				func(ctx context.Context) error {
					return finishOrdinarySink(ctx, s, store, &receipt)
				})
			if err != nil {
				logger.Warnf(ctx,
					"ordinary source continuation pending source=%s knowledge=%s: %v",
					receipt.DataSourceID,
					receipt.KnowledgeID,
					err)
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(errors.Join(failures...), ctx.Err())
}

// Drain the persisted exact target before discovering another version. This
// also cancels an unpromoted candidate when the source disappears mid-parse.
func (s *DataSourceService) deleteOrdinaryItem(
	ctx context.Context,
	ds *types.DataSource,
	item *types.FetchedItem,
) (deleted bool, err error) {
	repo := s.knowledgeService.GetRepository()
	journal, ok := repo.(interface {
		OrdinaryDeletionTarget(context.Context, *types.DataSource, string) (*types.Knowledge, error)
		CompleteOrdinaryDeletion(context.Context, *types.DataSource, string, string) error
	})
	if !ok {
		return false, errors.New("ordinary deletion journal unavailable")
	}
	dispatch, ok := repo.(interfaces.KnowledgeDispatchRepository)
	if !ok {
		return false, errors.New("ordinary source lock unavailable")
	}
	lockID := feishuAdmissionID(ds.TenantID, ds.KnowledgeBaseID,
		map[string]string{"datasource_id": ds.ID, "external_id": item.ExternalID}, "", "")
	err = dispatch.WithKnowledgeDispatchLock(ctx, "ordinary-source-"+lockID, func(ctx context.Context) error {
		for range 64 {
			if err := s.checkSyncExecution(ctx); err != nil {
				return err
			}
			target, err := journal.OrdinaryDeletionTarget(ctx, ds, item.ExternalID)
			if err != nil {
				return err
			}
			if target == nil {
				return nil
			}
			if !target.DeletedAt.Valid {
				if err := s.knowledgeService.DeleteKnowledge(ctx, target.ID); err != nil {
					return err
				}
			}
			if err := s.checkSyncExecution(ctx); err != nil {
				return err
			}
			if err := repo.HardDeleteKnowledge(ctx, ds.TenantID, target.ID); err != nil {
				return err
			}
			if err := journal.CompleteOrdinaryDeletion(ctx, ds, item.ExternalID, target.ID); err != nil {
				return err
			}
			deleted = true
		}
		return errors.New("ordinary source deletion continuation required")
	})
	return deleted, err
}

func applyOrdinaryAdmission(ctx context.Context, knowledge *types.Knowledge) {
	admission := ctx.Value(ordinaryFileAdmissionKey{}).(ordinarySinkAdmission)
	knowledge.ID = admission.ID
	meta := knowledge.GetMetadata()
	if meta == nil {
		meta = make(map[string]string)
	}
	for key, value := range admission.Metadata {
		meta[key] = value
	}
	raw, _ := json.Marshal(meta)
	knowledge.Metadata = types.JSON(raw)
}
