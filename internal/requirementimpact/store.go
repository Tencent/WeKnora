package requirementimpact

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ConfigRow is one persisted configuration record. Rows are partitioned by the
// owning knowledge (workbook) first: generic sheet names such as Sheet1 or
// Sheet2 appear in dozens of workbooks, so a KB-wide unique table name cannot
// be guaranteed. Business identity is (knowledge, sheet, row_id).
type ConfigRow struct {
	TenantID        uint64    `gorm:"primaryKey" json:"-"`
	KnowledgeBaseID string    `gorm:"type:varchar(36);primaryKey" json:"-"`
	KnowledgeID     string    `gorm:"type:varchar(36);primaryKey;not null;default:''" json:"knowledge_id"`
	TableName       string    `gorm:"column:table_name;type:varchar(255);primaryKey" json:"table"`
	RowID           string    `gorm:"type:varchar(255);primaryKey" json:"row_id"`
	ValuesJSON      string    `gorm:"type:text;not null" json:"-"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// SnapshotHead records that one knowledge owns one sheet, independently of row
// writes. It is scoped per knowledge so two workbooks may both declare Sheet1.
type SnapshotHead struct {
	TenantID        uint64 `gorm:"primaryKey;autoIncrement:false"`
	KnowledgeBaseID string `gorm:"primaryKey;size:36"`
	KnowledgeID     string `gorm:"primaryKey;size:36;not null;default:''"`
	TableName       string `gorm:"primaryKey;size:255"`
}

// Store persists configuration snapshots through GORM.
type Store struct{ db *gorm.DB }

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// AutoMigrate is used by tests; production schema comes from SQL migrations.
func (s *Store) AutoMigrate() error {
	return s.db.AutoMigrate(&ConfigRow{}, &SnapshotHead{})
}

// ApplySnapshot materializes one version of a sheet inside its own knowledge
// partition. baselineKnowledgeID names the version the diff was computed
// against; when it differs from knowledgeID the unchanged rows are carried
// over first, so every version owns a complete copy and LoadSnapshot stays a
// plain partition read.
func (s *Store) ApplySnapshot(ctx context.Context, tenantID uint64, kbID, knowledgeID, baselineKnowledgeID string,
	after Snapshot, changes []Change,
) (written, deleted int, err error) {
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if baselineKnowledgeID != "" && baselineKnowledgeID != knowledgeID {
			if e := tx.Exec(`INSERT INTO config_rows (tenant_id, knowledge_base_id, knowledge_id, table_name, row_id, values_json, updated_at)
				SELECT tenant_id, knowledge_base_id, ?, table_name, row_id, values_json, ?
				FROM config_rows
				WHERE tenant_id = ? AND knowledge_base_id = ? AND knowledge_id = ? AND table_name = ?
				ON CONFLICT (tenant_id, knowledge_base_id, knowledge_id, table_name, row_id) DO NOTHING`,
				knowledgeID, time.Now(), tenantID, kbID, baselineKnowledgeID, after.Table).Error; e != nil {
				return e
			}
		}
		byID := make(map[string]Row, len(after.Rows))
		for _, r := range after.Rows {
			byID[r.ID] = r
		}
		// Several field changes on one row must rewrite that row once.
		seen := map[string]bool{}
		for _, c := range changes {
			if seen[c.RowID] {
				continue
			}
			seen[c.RowID] = true
			next, exists := byID[c.RowID]
			if !exists {
				if e := tx.Where("tenant_id = ? AND knowledge_base_id = ? AND knowledge_id = ? AND table_name = ? AND row_id = ?",
					tenantID, kbID, knowledgeID, after.Table, c.RowID).Delete(&ConfigRow{}).Error; e != nil {
					return e
				}
				deleted++
			} else {
				values, e := json.Marshal(next.Values)
				if e != nil {
					return e
				}
				row := ConfigRow{
					TenantID: tenantID, KnowledgeBaseID: kbID, KnowledgeID: knowledgeID, TableName: after.Table, RowID: c.RowID,
					ValuesJSON: string(values), UpdatedAt: time.Now(),
				}
				if e := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "knowledge_base_id"}, {Name: "knowledge_id"}, {Name: "table_name"}, {Name: "row_id"}},
					DoUpdates: clause.AssignmentColumns([]string{"values_json", "updated_at"}),
				}).Create(&row).Error; e != nil {
					return e
				}
				written++
			}
		}
		return nil
	})
	return written, deleted, err
}

// LoadSnapshot reads one version of a logical table. An empty partition yields
// an empty complete snapshot (a valid first-ingest baseline).
func (s *Store) LoadSnapshot(ctx context.Context, tenantID uint64, kbID, knowledgeID, table string) (Snapshot, error) {
	var rows []ConfigRow
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND knowledge_base_id = ? AND knowledge_id = ? AND table_name = ?",
		tenantID, kbID, knowledgeID, table).Order("row_id").Find(&rows).Error; err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{Table: table, Complete: true}
	for _, r := range rows {
		var values map[string]any
		if err := json.Unmarshal([]byte(r.ValuesJSON), &values); err != nil {
			return Snapshot{}, fmt.Errorf("row %s: %w", r.RowID, err)
		}
		snap.Rows = append(snap.Rows, Row{ID: r.RowID, Values: values})
	}
	return snap, nil
}

// lockHead serializes changes to one table for one knowledge before reading
// its baseline.
func (s *Store) lockHead(ctx context.Context, tenantID uint64, kbID, knowledgeID, table string) (SnapshotHead, error) {
	head := SnapshotHead{TenantID: tenantID, KnowledgeBaseID: kbID, KnowledgeID: knowledgeID, TableName: table}
	db := s.db.WithContext(ctx)
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&head).Error; err != nil {
		return head, err
	}
	err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where(&head).Take(&head).Error
	return head, err
}

// latestTableOwner returns the most recent knowledge that materialized this
// sheet in the KB, excluding exclude. Impact analysis compares one logical
// table across versions, so a fresh delivery needs the previous version's rows
// as its baseline. Empty means the sheet has never been ingested.
func latestTableOwner(tx *gorm.DB, tenantID uint64, kbID, table, exclude string) string {
	var row struct{ KnowledgeID string }
	q := tx.Model(&ConfigRow{}).Select("knowledge_id").
		Where("tenant_id = ? AND knowledge_base_id = ? AND table_name = ?", tenantID, kbID, table)
	if exclude != "" {
		q = q.Where("knowledge_id <> ?", exclude)
	}
	if err := q.Order("updated_at DESC").Limit(1).Scan(&row).Error; err != nil {
		return ""
	}
	return row.KnowledgeID
}
