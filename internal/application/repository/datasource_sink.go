package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// All source receipt mutations take the datasource lock before the execution
// lock, exactly like cursor writes. A stale generation cannot accept work.
func ordinarySinkExecution(tx *gorm.DB, tenant uint64, kb, source string) (*types.DataSource, error) {
	e, ok := types.SyncExecutionFromContext(tx.Statement.Context)
	if !ok || e.TenantID != tenant || e.DataSourceID != source || e.Generation < 1 {
		return nil, types.ErrStaleSyncExecution
	}
	ds, err := lockSyncDataSource(tx, source, tenant)
	if err != nil {
		return nil, err
	}
	if ds.KnowledgeBaseID != kb || types.FeishuConnectorType(ds.Type) {
		return nil, types.ErrStaleSyncExecution
	}
	var count int64
	if err := ownedSyncLog(tx, e).Count(&count).Error; err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, types.ErrStaleSyncExecution
	}
	return ds, types.CheckSyncAdmission(tx, e)
}

const ordinarySinkScope = "ordinary_sink"

func sinkReceiptQuery(tx *gorm.DB, receipt *types.OrdinarySinkReceipt) *gorm.DB {
	return tx.Where("tenant_id = ? AND scope = ? AND scope_id = ? AND dedup_key = ?",
		receipt.TenantID, ordinarySinkScope, receipt.DataSourceID,
		ordinaryDeleteKey(&types.DataSource{
			TenantID:        receipt.TenantID,
			ID:              receipt.DataSourceID,
			KnowledgeBaseID: receipt.KnowledgeBaseID,
		},
			receipt.ExternalID))
}

func (r *knowledgeRepository) PrepareOrdinarySink(
	ctx context.Context,
	requested *types.OrdinarySinkReceipt,
) (receipt *types.OrdinarySinkReceipt, err error) {
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _,
			err := ordinarySinkExecution(tx,
			requested.TenantID,
			requested.KnowledgeBaseID,
			requested.DataSourceID); err != nil {
			return err
		}
		var op types.TaskPendingOp
		readErr := sinkReceiptQuery(tx, requested).First(&op).Error
		if readErr != nil && !errors.Is(readErr, gorm.ErrRecordNotFound) {
			return readErr
		}
		if readErr == nil {
			var current types.OrdinarySinkReceipt
			if err := json.Unmarshal(op.Payload, &current); err != nil {
				return err
			}
			if current.TenantID != requested.TenantID ||
				current.KnowledgeBaseID != requested.KnowledgeBaseID ||
				current.DataSourceID != requested.DataSourceID ||
				current.ExternalID != requested.ExternalID {
				return errors.New("ordinary receipt binding changed")
			}
			if current.KnowledgeID == requested.KnowledgeID {
				receipt = &current
				return nil
			}
			if op.Op != "completed" && op.Op != "deleted" {
				// A reservation which never admitted a row/intent can be
				// superseded by a newly fetched body without replaying models.
				if op.Op != "pending" {
					return errors.New("previous ordinary candidate still owns this source item")
				}
				var count int64
				if err := tx.Unscoped().Model(&types.Knowledge{}).Where("id = ?",
					current.KnowledgeID).Count(&count).Error; err != nil {
					return err
				}
				if count != 0 {
					return errors.New("previous ordinary candidate requires reconciliation")
				}
				if err := tx.Model(&types.TaskPendingOp{}).Where("tenant_id = ? AND scope = ? AND scope_id = ?",
					current.TenantID,
					types.KnowledgeDispatchScope,
					current.KnowledgeID).Count(&count).Error; err != nil {
					return err
				}
				if count != 0 {
					return errors.New("previous ordinary dispatch outcome requires attention")
				}
			}
		}
		var rows []types.Knowledge
		if err := tx.Where("tenant_id = ?"+
			" AND knowledge_base_id = ?"+
			" AND metadata->>'datasource_id' = ?"+
			" AND metadata->>'external_id' = ?",

			requested.TenantID,
			requested.KnowledgeBaseID,
			requested.DataSourceID,
			requested.ExternalID).Limit(2).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) > 1 {
			return errors.New("ambiguous source identity requires attention")
		}
		copyOf := *requested
		if len(rows) == 1 {
			copyOf.PreviousID = rows[0].ID
		}
		payload, _ := json.Marshal(copyOf)
		if readErr == nil {
			err = tx.Model(&op).Updates(map[string]any{
				"op":          "pending",
				"payload":     types.JSON(payload),
				"enqueued_at": time.Now().UTC(),
			}).Error
		} else {
			err = tx.Create(&types.TaskPendingOp{
				TenantID: requested.TenantID, TaskType: "source_accept", Scope: ordinarySinkScope,
				ScopeID: requested.DataSourceID,
				DedupKey: ordinaryDeleteKey(&types.DataSource{
					TenantID:        requested.TenantID,
					ID:              requested.DataSourceID,
					KnowledgeBaseID: requested.KnowledgeBaseID,
				},
					requested.ExternalID),

				Op: "pending", Payload: payload, EnqueuedAt: time.Now().UTC(),
			}).Error
		}
		receipt = &copyOf
		return err
	})
	return receipt, err
}

func acceptOrdinarySink(tx *gorm.DB, k *types.Knowledge) error {
	meta := k.GetMetadata()
	requested := &types.OrdinarySinkReceipt{
		TenantID:        k.TenantID,
		KnowledgeBaseID: k.KnowledgeBaseID,
		DataSourceID:    meta["datasource_id"],
		ExternalID:      meta["sink_external_id"],
		KnowledgeID:     k.ID,
		PreviousID:      meta["sink_previous_id"],
	}
	var op types.TaskPendingOp
	if err := sinkReceiptQuery(tx, requested).First(&op).Error; err != nil {
		return err
	}
	var current types.OrdinarySinkReceipt
	if err := json.Unmarshal(op.Payload, &current); err != nil {
		return err
	}
	if current != *requested || op.Op != "pending" {
		return errors.New("ordinary source reservation changed")
	}
	return tx.Model(&op).UpdateColumn("op", "accepted").Error
}

func (r *knowledgeRepository) ListOrdinarySinks(
	ctx context.Context,
	after int64,
	limit int,
) ([]*types.TaskPendingOp, error) {
	var ops []*types.TaskPendingOp
	err := r.db.WithContext(ctx).Where("scope = ? AND op = ? AND id > ?",
		ordinarySinkScope,
		"accepted",
		after).Order("id").Limit(limit).Find(&ops).Error
	return ops, err
}

// A continuation is authorized by the durable accepted receipt, not by the
// expired sync generation. Source/KB ownership and exact candidate are rechecked.
func (r *knowledgeRepository) CheckOrdinarySink(ctx context.Context, receipt *types.OrdinarySinkReceipt) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return checkOrdinarySink(tx, receipt) })
}

func checkOrdinarySink(tx *gorm.DB, receipt *types.OrdinarySinkReceipt) error {
	ds, err := lockSyncDataSource(tx, receipt.DataSourceID, receipt.TenantID)
	if err != nil {
		return err
	}
	if ds.KnowledgeBaseID != receipt.KnowledgeBaseID || types.FeishuConnectorType(ds.Type) {
		return errors.New("ordinary source binding changed")
	}
	var op types.TaskPendingOp
	if err := sinkReceiptQuery(tx, receipt).First(&op).Error; err != nil {
		return err
	}
	var current types.OrdinarySinkReceipt
	if err := json.Unmarshal(op.Payload, &current); err != nil {
		return err
	}
	if current != *receipt || (op.Op != "accepted" && op.Op != "completed") {
		return errors.New("ordinary continuation superseded")
	}
	return nil
}

func (r *knowledgeRepository) OrdinarySinkPrior(
	ctx context.Context,
	receipt *types.OrdinarySinkReceipt,
) (*types.Knowledge, error) {
	var row types.Knowledge
	err := r.db.Unscoped().WithContext(ctx).Where("id = ? AND tenant_id = ?"+
		" AND knowledge_base_id = ?"+
		" AND metadata->>'datasource_id' = ?"+
		" AND metadata->>'external_id' = ?",

		receipt.PreviousID,
		receipt.TenantID,
		receipt.KnowledgeBaseID,
		receipt.DataSourceID,
		receipt.ExternalID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}

func (r *knowledgeRepository) PromoteOrdinarySink(ctx context.Context, receipt *types.OrdinarySinkReceipt) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := checkOrdinarySink(tx, receipt); err != nil {
			return err
		}
		var current types.Knowledge
		if err := tx.Where("id = ? AND tenant_id = ?"+
			" AND knowledge_base_id = ?",
			receipt.KnowledgeID,
			receipt.TenantID,
			receipt.KnowledgeBaseID).First(&current).Error; err != nil {
			return err
		}
		var dispatch types.TaskPendingOp
		if err := tx.Where("tenant_id = ? AND scope = ? AND scope_id = ?",
			receipt.TenantID, types.KnowledgeDispatchScope, receipt.KnowledgeID).First(&dispatch).Error; err != nil {
			return err
		}
		var intent types.KnowledgeDispatch
		if err := json.Unmarshal(dispatch.Payload, &intent); err != nil {
			return err
		}
		if intent.Revision != current.FileHash || intent.Task.KnowledgeID != current.ID ||
			intent.Task.TenantID != current.TenantID || intent.Task.KnowledgeBaseID != current.KnowledgeBaseID ||
			(intent.Task.FilePath != "" && intent.Task.FilePath != current.FilePath) {
			return errors.New("ordinary candidate differs from immutable dispatch")
		}
		live := current.GetMetadata()
		if current.ParseStatus != types.ParseStatusCompleted || live["sink_external_id"] != receipt.ExternalID ||
			live["sink_protocol"] != "ordinary-v1" ||
			live["datasource_id"] != receipt.DataSourceID ||
			live["sink_previous_id"] != receipt.PreviousID {
			return errors.New("ordinary candidate changed before promotion")
		}
		live["external_id"] = receipt.ExternalID
		payload, err := json.Marshal(live)
		if err != nil {
			return err
		}
		if err := tx.Model(&current).UpdateColumn("metadata", types.JSON(payload)).Error; err != nil {
			return err
		}
		return sinkReceiptQuery(tx.Model(&types.TaskPendingOp{}), receipt).UpdateColumn("op", "completed").Error
	})
}

const ordinaryDeleteScope = "ordinary_sink_delete"

type ordinaryDeleteReceipt struct{ KB, Source, External, Knowledge string }

func ordinaryDeleteKey(ds *types.DataSource, external string) string {
	raw, _ := json.Marshal([]string{fmt.Sprint(ds.TenantID), ds.KnowledgeBaseID, ds.ID, external})
	return uuid.NewSHA1(uuid.NameSpaceURL, raw).String()
}

// Persist the exact deletion target BEFORE the destructive call. Even after
// soft deletion or an unknown hard-delete result, restart retries this ID,
// never a replacement row with the same external identity.
func (r *knowledgeRepository) OrdinaryDeletionTarget(
	ctx context.Context,
	ds *types.DataSource,
	external string,
) (target *types.Knowledge, err error) {
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := ordinarySinkExecution(tx, ds.TenantID, ds.KnowledgeBaseID, ds.ID); err != nil {
			return err
		}
		key := ordinaryDeleteKey(ds, external)
		var op types.TaskPendingOp
		readErr := tx.Where("tenant_id = ? AND scope = ? AND scope_id = ? AND dedup_key = ?",
			ds.TenantID, ordinaryDeleteScope, ds.ID, key).First(&op).Error
		if readErr != nil && !errors.Is(readErr, gorm.ErrRecordNotFound) {
			return readErr
		}
		if readErr == nil && op.Op != "completed" {
			var receipt ordinaryDeleteReceipt
			if err := json.Unmarshal(op.Payload, &receipt); err != nil {
				return err
			}
			if receipt.KB != ds.KnowledgeBaseID ||
				receipt.Source != ds.ID ||
				receipt.External != external ||
				receipt.Knowledge == "" {
				return errors.New("invalid ordinary deletion receipt")
			}
			var row types.Knowledge
			err := tx.Unscoped().Where("id = ? AND tenant_id = ? AND knowledge_base_id = ?",
				receipt.Knowledge, ds.TenantID, ds.KnowledgeBaseID).First(&row).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				if err := tx.Model(&op).UpdateColumn("op", "completed").Error; err != nil {
					return err
				}
				if err := markOrdinarySinkDeleted(tx, ds, external, receipt.Knowledge); err != nil {
					return err
				}
			} else {
				if err != nil {
					return err
				}
				if row.GetMetadata()["datasource_id"] != ds.ID ||
					(row.GetMetadata()["external_id"] != external &&
						row.GetMetadata()["sink_external_id"] != external) {
					return errors.New("deletion target binding changed")
				}
				target = &row
				return nil
			}
		}
		var rows []types.Knowledge
		if err := tx.Where("tenant_id = ?"+
			" AND knowledge_base_id = ?"+
			" AND metadata->>'datasource_id' = ?"+
			" AND (metadata->>'external_id' = ? OR metadata->>'sink_external_id' = ?)",

			ds.TenantID,
			ds.KnowledgeBaseID,
			ds.ID,
			external,
			external).Order("id").Limit(1).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		target = &rows[0]
		receipt, _ := json.Marshal(ordinaryDeleteReceipt{ds.KnowledgeBaseID, ds.ID, external, target.ID})
		if readErr == nil {
			return tx.Model(&op).Updates(map[string]any{
				"op":          "pending",
				"payload":     types.JSON(receipt),
				"enqueued_at": time.Now().UTC(),
			}).Error
		}
		return tx.Create(&types.TaskPendingOp{
			TenantID: ds.TenantID, TaskType: "source_delete", Scope: ordinaryDeleteScope,
			ScopeID: ds.ID, DedupKey: key, Op: "pending", Payload: receipt, EnqueuedAt: time.Now().UTC(),
		}).Error
	})
	return target, err
}

func (r *knowledgeRepository) CompleteOrdinaryDeletion(
	ctx context.Context,
	ds *types.DataSource,
	external,
	id string,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := ordinarySinkExecution(tx, ds.TenantID, ds.KnowledgeBaseID, ds.ID); err != nil {
			return err
		}
		var op types.TaskPendingOp
		err := tx.Where("tenant_id = ? AND scope = ? AND scope_id = ? AND dedup_key = ?",
			ds.TenantID, ordinaryDeleteScope, ds.ID, ordinaryDeleteKey(ds, external)).First(&op).Error
		if err != nil {
			return err
		}
		var receipt ordinaryDeleteReceipt
		if err := json.Unmarshal(op.Payload, &receipt); err != nil {
			return err
		}
		if receipt.Knowledge != id ||
			receipt.KB != ds.KnowledgeBaseID ||
			receipt.Source != ds.ID ||
			receipt.External != external {
			return errors.New("deletion receipt changed")
		}
		if err := tx.Model(&op).UpdateColumn("op", "completed").Error; err != nil {
			return err
		}
		return markOrdinarySinkDeleted(tx, ds, external, id)
	})
}

// Include soft-deleted targets whose cleanup may still need retry. No source
// revision is returned: these rows supply deletion ownership only.
func (r *knowledgeRepository) ListSourceSinkOwners(
	ctx context.Context,
	ds *types.DataSource,
) ([]types.SourceSinkOwner, error) {
	var rows []types.Knowledge
	err := r.db.Unscoped().WithContext(ctx).Select("metadata").Where("tenant_id = ?"+
		" AND knowledge_base_id = ?"+
		" AND metadata->>'datasource_id' = ?",

		ds.TenantID, ds.KnowledgeBaseID, ds.ID).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	owners := make([]types.SourceSinkOwner, 0, len(rows))
	for _, row := range rows {
		meta := row.GetMetadata()
		external := meta["external_id"]
		if meta["sink_protocol"] == "ordinary-v1" {
			external = meta["sink_external_id"]
		}
		if external != "" && meta["source_resource_id"] != "" {
			owners = append(owners, types.SourceSinkOwner{ExternalID: external, ResourceID: meta["source_resource_id"]})
		}
	}
	return owners, nil
}

func markOrdinarySinkDeleted(tx *gorm.DB, ds *types.DataSource, external, id string) error {
	sink := &types.OrdinarySinkReceipt{
		TenantID:        ds.TenantID,
		KnowledgeBaseID: ds.KnowledgeBaseID,
		DataSourceID:    ds.ID,
		ExternalID:      external,
	}
	var owner types.TaskPendingOp
	readErr := sinkReceiptQuery(tx, sink).First(&owner).Error
	if errors.Is(readErr, gorm.ErrRecordNotFound) {
		return nil
	}
	if readErr != nil {
		return readErr
	}
	var accepted types.OrdinarySinkReceipt
	if err := json.Unmarshal(owner.Payload, &accepted); err != nil {
		return err
	}
	if accepted.KnowledgeID == id {
		return tx.Model(&owner).UpdateColumn("op", "deleted").Error
	}
	return nil
}
