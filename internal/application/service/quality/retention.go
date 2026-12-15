package quality

import (
	"time"

	"gorm.io/gorm"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
)

// Process bounded batches. Authorization always checks the live records;
// the sweep only reclaims space and redacts dependent snapshots.
func sweepExpired(db *gorm.DB, now time.Time) error {
	for _, model := range []any{
		&repo.Resource{}, &repo.TraceDetail{}, &repo.Operation{},
		&repo.ChannelReceipt{}, &repo.Review{},
	} {
		var rows []repo.Row
		if err := db.Model(model).
			Select("tenant_id,id").
			Where("expires_at<=?", now).
			Order("expires_at").
			Limit(500).
			Scan(&rows).
			Error; err != nil {
			return err
		}
		ids := map[uint64][]string{}
		for _, r := range rows {
			ids[r.TenantID] = append(ids[r.TenantID], r.ID)
		}
		for tenant, list := range ids {
			if err := repo.Scoped(db, tenant).
				Where("id IN ? AND expires_at<=?", list, now).
				Delete(model).
				Error; err != nil {
				return err
			}
		}
	}
	var removed []repo.Trace
	if err := db.Table("retrieval_traces AS r").
		Where("r.expires_at<=? OR NOT EXISTS (?)", now, existingTurn(db, "r")).
		Limit(500).
		Find(&removed).
		Error; err != nil {
		return err
	}
	for _, row := range removed {
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := repo.Scoped(tx, row.TenantID).
				Where("trace_id=?", row.ID).
				Delete(&repo.TraceDetail{}).
				Error; err != nil {
				return err
			}
			return repo.ByID(tx, row.TenantID, row.ID).Delete(&repo.Trace{}).Error
		}); err != nil {
			return err
		}
	}
	var expired []repo.Feedback
	if err := db.Table("answer_feedback AS f").
		Where("f.expires_at<=? OR NOT EXISTS (?)", now, existingTurn(db, "f").Where("m.is_completed")).
		Limit(100).
		Find(&expired).
		Error; err != nil {
		return err
	}
	for _, f := range expired {
		if err := db.Transaction(func(tx *gorm.DB) error {
			return expireFeedback(tx, f)
		}); err != nil {
			return err
		}
	}
	var old []repo.Source
	if err := db.Table("quality_case_sources AS q").
		Where("q.revoked_at IS NULL AND (q.expires_at<=? OR NOT EXISTS (?) OR NOT EXISTS (?))", now,
			db.Table("quality_cases AS c").
				Select("1").
				Joins("JOIN knowledge_bases kb ON kb.id=c.kb_id AND kb.tenant_id=c.tenant_id AND "+
					"kb.deleted_at IS NULL").
				Where("q.case_id=c.id AND q.tenant_id=c.tenant_id"),
			db.Table("answer_feedback AS f").
				Select("1").
				Joins("JOIN sessions s ON s.id=f.session_id AND s.tenant_id=f.tenant_id").
				Joins("JOIN users u ON u.id=s.user_id AND u.is_active AND u.deleted_at IS NULL").
				Joins("JOIN tenant_members tm ON tm.tenant_id=s.tenant_id AND tm.user_id=u.id AND "+
					"tm.status='active' AND tm.deleted_at IS NULL").
				Where("f.tenant_id=q.tenant_id AND f.id=q.feedback_id AND "+
					"f.version=q.feedback_version AND f.share_state='shared'"),
		).
		Limit(100).
		Find(&old).
		Error; err != nil {
		return err
	}
	for _, src := range old {
		if err := db.Transaction(func(tx *gorm.DB) error { return revokeSource(tx, src) }); err != nil {
			return err
		}
	}
	if err := db.Where("revoked_at IS NOT NULL AND expires_at<=?", now).Delete(&repo.Source{}).Error; err != nil {
		return err
	}
	if err := db.Model(&repo.Item{}).
		Where("result IS NOT NULL AND updated_at<=? AND status NOT IN ?", now.Add(-30*day),
			[]string{"queued", "running"}).
		UpdateColumn("result", nil).
		Error; err != nil {
		return err
	}
	return db.Model(&repo.Run{}).
		Where("report IS NOT NULL AND expires_at<=?", now).
		Updates(map[string]any{"report": nil, "status": "expired"}).
		Error
}

// Claim only the expired version. A user may have shared again between the
// sweep's query and this transaction.
func expireFeedback(tx *gorm.DB, f repo.Feedback) error {
	removed := repo.ByID(tx, f.TenantID, f.ID).Where("version=?", f.Version).Delete(&repo.Feedback{})
	if removed.Error != nil || removed.RowsAffected == 0 {
		return removed.Error
	}
	return revokeFeedback(tx, f)
}

// A resumed turn is incomplete and no longer waiting for input. Only deletion
// or expiry can retire its earlier trace segments while generation continues.
func existingTurn(db *gorm.DB, alias string) *gorm.DB {
	return db.Table("sessions AS s").Select("1").Joins("JOIN messages m ON m.session_id=s.id AND m.deleted_at IS NULL").
		Joins("JOIN tenants t ON t.id=s.tenant_id AND t.deleted_at IS NULL").
		Where("s.deleted_at IS NULL AND m.role='assistant'").
		Where("s.tenant_id=" + alias + ".tenant_id AND s.id=" + alias + ".session_id AND m.id=" + alias + ".message_id")
}
