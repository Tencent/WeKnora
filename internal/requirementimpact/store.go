package requirementimpact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/xuri/excelize/v2"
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

// Reference is one persisted 回归引用 rule row. Rules are replaced wholesale per
// PRD knowledge ID on each ingest.
type Reference struct {
	ID              uint64    `gorm:"primaryKey;autoIncrement" json:"-"`
	TenantID        uint64    `gorm:"index:idx_req_refs_scope,priority:1" json:"-"`
	KnowledgeBaseID string    `gorm:"type:varchar(36);index:idx_req_refs_scope,priority:2" json:"-"`
	KnowledgeID     string    `gorm:"type:varchar(36);index:idx_req_refs_scope,priority:3" json:"knowledge_id"`
	RuleID          string    `gorm:"type:varchar(255);not null" json:"rule_id"`
	Field           string    `gorm:"type:varchar(512);not null;index" json:"field"`
	RowID           *string   `gorm:"type:varchar(255)" json:"row_id,omitempty"`
	Feature         string    `gorm:"type:varchar(512);not null" json:"feature"`
	TestsJSON       string    `gorm:"type:text;not null;default:'[]'" json:"-"`
	Source          string    `gorm:"type:varchar(1024);not null" json:"source"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// ReportRow is one persisted regression report bound to a version pair of
// config knowledge IDs. Re-delivering the same pair updates in place.
type ReportRow struct {
	ID                uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	TenantID          uint64    `gorm:"uniqueIndex:idx_req_reports_pair,priority:1" json:"-"`
	KnowledgeBaseID   string    `gorm:"type:varchar(36);uniqueIndex:idx_req_reports_pair,priority:2" json:"-"`
	TableName         string    `gorm:"type:varchar(255);uniqueIndex:idx_req_reports_pair,priority:3" json:"table"`
	BeforeKnowledgeID string    `gorm:"type:varchar(36);uniqueIndex:idx_req_reports_pair,priority:4" json:"before_knowledge_id"`
	AfterKnowledgeID  string    `gorm:"type:varchar(36);uniqueIndex:idx_req_reports_pair,priority:5" json:"after_knowledge_id"`
	Mode              string    `gorm:"type:varchar(16);not null;default:'incremental'" json:"mode"`
	Status            string    `gorm:"type:varchar(32);not null" json:"status"`
	ReportJSON        string    `gorm:"type:text;not null" json:"-"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// Store persists snapshots, references and reports through GORM.
type Store struct{ db *gorm.DB }

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// AutoMigrate is used by tests; production schema comes from SQL migrations.
func (s *Store) AutoMigrate() error {
	return s.db.AutoMigrate(&ConfigRow{}, &Reference{}, &ReportRow{}, &SnapshotHead{})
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

// ReplaceReferences swaps the rule set of one PRD knowledge ID atomically.
func (s *Store) ReplaceReferences(ctx context.Context, tenantID uint64, kbID, knowledgeID string, rules []Rule) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND knowledge_base_id = ? AND knowledge_id = ?",
			tenantID, kbID, knowledgeID).Delete(&Reference{}).Error; err != nil {
			return err
		}
		for _, r := range rules {
			tests, err := json.Marshal(r.Tests)
			if err != nil {
				return err
			}
			ref := Reference{
				TenantID: tenantID, KnowledgeBaseID: kbID, KnowledgeID: knowledgeID,
				RuleID: r.ID, Field: r.Field, RowID: r.RowID, Feature: r.Feature,
				TestsJSON: string(tests), Source: r.Source, UpdatedAt: time.Now(),
			}
			if err := tx.Create(&ref).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// LoadReferences returns rules in scope. When knowledgeID is non-empty only
// that PRD's rules are returned (used for full-rebuild verification).
func (s *Store) LoadReferences(ctx context.Context, tenantID uint64, kbID, knowledgeID string) ([]Rule, error) {
	q := s.db.WithContext(ctx).Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID)
	if knowledgeID != "" {
		q = q.Where("knowledge_id = ?", knowledgeID)
	}
	var refs []Reference
	if err := q.Order("id").Find(&refs).Error; err != nil {
		return nil, err
	}
	rules := make([]Rule, 0, len(refs))
	for _, ref := range refs {
		var tests []string
		if err := json.Unmarshal([]byte(ref.TestsJSON), &tests); err != nil {
			return nil, fmt.Errorf("rule %s: %w", ref.RuleID, err)
		}
		rules = append(rules, Rule{ID: ref.RuleID, Field: ref.Field, RowID: ref.RowID,
			Feature: ref.Feature, Source: ref.Source, SourceKnowledgeID: ref.KnowledgeID, Tests: tests})
	}
	return rules, nil
}

// SaveReport upserts the report for one version pair.
func (s *Store) SaveReport(ctx context.Context, row *ReportRow) error {
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "tenant_id"}, {Name: "knowledge_base_id"}, {Name: "table_name"},
			{Name: "before_knowledge_id"}, {Name: "after_knowledge_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"mode", "status", "report_json", "updated_at"}),
	}).Create(row).Error
}

// ListReports returns recent reports in scope, newest first.
func (s *Store) ListReports(ctx context.Context, tenantID uint64, kbID string, limit int) ([]ReportRow, error) {
	var rows []ReportRow
	err := s.db.WithContext(ctx).Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Order("updated_at DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

// GetReport fetches one report by ID within scope. nil means not found.
func (s *Store) GetReport(ctx context.Context, tenantID uint64, kbID string, id uint64) (*ReportRow, error) {
	var row ReportRow
	err := s.db.WithContext(ctx).Where("tenant_id = ? AND knowledge_base_id = ? AND id = ?",
		tenantID, kbID, id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// IngestStats records scan vs write volumes for one ingest or report.
type IngestStats struct {
	ScannedRows   int `json:"scanned_rows"`
	ScannedRules  int `json:"scanned_rules"`
	WrittenRows   int `json:"written_rows"`
	DeletedRows   int `json:"deleted_rows"`
	WrittenRules  int `json:"written_rules"`
	ModelCalls    int `json:"model_calls"`
	WikiRefreshes int `json:"wiki_refreshes"`
}

// IngestResult is what one workbook ingest produced.
type IngestResult struct {
	Kind        string       `json:"kind"` // "config" or "requirement"
	KnowledgeID string       `json:"knowledge_id"`
	Tables      []string     `json:"tables,omitempty"`
	Stats       IngestStats  `json:"stats"`
	Reports     []ReportView `json:"reports,omitempty"`
}

// ReportView is the API shape of a persisted report.
type ReportView struct {
	ID                uint64          `json:"id"`
	Table             string          `json:"table"`
	BeforeKnowledgeID string          `json:"before_knowledge_id"`
	AfterKnowledgeID  string          `json:"after_knowledge_id"`
	Mode              string          `json:"mode"`
	Status            string          `json:"status"` // complete | needs_review
	Scope             RegressionScope `json:"scope"`
	Stats             IngestStats     `json:"stats"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

type storedReport struct {
	Scope RegressionScope `json:"scope"`
	Stats IngestStats     `json:"stats"`
}

// DecodeReportView inflates a persisted row into its API shape.
func DecodeReportView(row *ReportRow) (*ReportView, error) {
	var payload storedReport
	if err := json.Unmarshal([]byte(row.ReportJSON), &payload); err != nil {
		return nil, err
	}
	return &ReportView{
		ID: row.ID, Table: row.TableName,
		BeforeKnowledgeID: row.BeforeKnowledgeID, AfterKnowledgeID: row.AfterKnowledgeID,
		Mode: row.Mode, Status: row.Status, Scope: payload.Scope, Stats: payload.Stats,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, nil
}

func persistReport(ctx context.Context, store *Store, tenantID uint64, kbID, table, beforeID, afterID, mode string,
	scope RegressionScope, stats IngestStats,
) (*ReportView, error) {
	payload, err := json.Marshal(storedReport{Scope: scope, Stats: stats})
	if err != nil {
		return nil, err
	}
	status := "complete"
	if scope.NeedsReview {
		status = "needs_review"
	}
	row := &ReportRow{
		TenantID: tenantID, KnowledgeBaseID: kbID, TableName: table,
		BeforeKnowledgeID: beforeID, AfterKnowledgeID: afterID,
		Mode: mode, Status: status, ReportJSON: string(payload),
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := store.SaveReport(ctx, row); err != nil {
		return nil, err
	}
	return DecodeReportView(row)
}

// IngestWorkbook parses one uploaded workbook and persists what it declares:
// a 回归引用 sheet makes it a requirement (rules); otherwise template-shaped
// sheets (or only tableFilter when set) are ingested as config tables. Config
// ingest compares against the persisted baseline and writes only the diff.
func IngestWorkbook(ctx context.Context, store *Store, tenantID uint64, kbID, knowledgeID, fileName string,
	content io.Reader, tableFilter, lastColumn string,
) (*IngestResult, error) {
	f, err := excelize.OpenReader(content)
	if err != nil {
		return nil, fmt.Errorf("打开工作簿失败: %w", err)
	}
	defer f.Close()

	res := &IngestResult{KnowledgeID: knowledgeID}
	for _, name := range f.GetSheetList() {
		if name != referenceSheet {
			continue
		}
		rules, err := readReferenceSheet(f, fileName)
		if err != nil {
			return nil, err
		}
		if err := store.ReplaceReferences(ctx, tenantID, kbID, knowledgeID, rules); err != nil {
			return nil, err
		}
		res.Kind = "requirement"
		res.Stats.ScannedRules = len(rules)
		res.Stats.WrittenRules = len(rules)
		return res, nil
	}

	res.Kind = "config"
	for _, name := range f.GetSheetList() {
		if tableFilter != "" && name != tableFilter {
			continue
		}
		snap, err := readConfigSheet(f, name, lastColumn)
		if err != nil {
			if tableFilter != "" {
				return nil, fmt.Errorf("配置 %s: %w", name, err)
			}
			continue // not a template-shaped sheet; skip without failing the upload
		}
		if err := store.commitSnapshot(ctx, tenantID, kbID, knowledgeID, snap, false, res); err != nil {
			return nil, err
		}
	}
	if len(res.Tables) == 0 {
		return nil, fmt.Errorf("工作簿中没有符合模板的配置页签（首行字段名、A 列主键），也没有 %s 页签", referenceSheet)
	}
	return res, nil
}

// RebuildFull re-ingests a config workbook from scratch (mode "full"): the
// baseline for its tables is replaced by an empty snapshot comparison, so the
// resulting report lists every row as added and can be compared against the
// incremental report for the same target version.
func RebuildFull(ctx context.Context, store *Store, tenantID uint64, kbID, knowledgeID, fileName string,
	content io.Reader, tableFilter, lastColumn string,
) (*IngestResult, error) {
	f, err := excelize.OpenReader(content)
	if err != nil {
		return nil, fmt.Errorf("打开工作簿失败: %w", err)
	}
	defer f.Close()
	res := &IngestResult{Kind: "config", KnowledgeID: knowledgeID}
	for _, name := range f.GetSheetList() {
		if name == referenceSheet || (tableFilter != "" && name != tableFilter) {
			continue
		}
		snap, err := readConfigSheet(f, name, lastColumn)
		if err != nil {
			if tableFilter != "" {
				return nil, fmt.Errorf("配置 %s: %w", name, err)
			}
			continue
		}
		if err := store.commitSnapshot(ctx, tenantID, kbID, knowledgeID, snap, true, res); err != nil {
			return nil, err
		}
	}
	if len(res.Tables) == 0 {
		return nil, fmt.Errorf("工作簿中没有符合模板的配置页签（首行字段名、A 列主键）")
	}
	return res, nil
}

func (s *Store) commitSnapshot(ctx context.Context, tenantID uint64, kbID, knowledgeID string,
	snap Snapshot, full bool, res *IngestResult,
) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		store := NewStore(tx)
		if tx.Dialector.Name() == "postgres" {
			// Serialize the cross-version read-modify-write. SQLite relies on
			// its database-level write lock.
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))",
				fmt.Sprintf("config-table:%d:%s:%s", tenantID, kbID, snap.Table)).Error; err != nil {
				return err
			}
		}
		head, err := store.lockHead(ctx, tenantID, kbID, knowledgeID, snap.Table)
		if err != nil {
			return err
		}
		beforeID, mode := "", "incremental"
		if full {
			mode = "full"
			// Full rebuild discards every version of this sheet in the KB.
			if err := tx.Where("tenant_id = ? AND knowledge_base_id = ? AND table_name = ?", tenantID, kbID, snap.Table).Delete(&ConfigRow{}).Error; err != nil {
				return err
			}
		} else {
			beforeID = latestTableOwner(tx, tenantID, kbID, snap.Table, knowledgeID)
		}
		before := Snapshot{Table: snap.Table, Complete: true}
		if beforeID != "" {
			if before, err = store.LoadSnapshot(ctx, tenantID, kbID, beforeID, snap.Table); err != nil {
				return err
			}
		}
		changes, err := Compare(before, snap)
		if err != nil {
			return err
		}
		written, deleted, err := store.ApplySnapshot(ctx, tenantID, kbID, knowledgeID, beforeID, snap, changes)
		if err != nil {
			return err
		}
		_ = head
		if err := tx.Model(&head).Update("knowledge_id", knowledgeID).Error; err != nil {
			return err
		}
		res.Tables = append(res.Tables, snap.Table)
		res.Stats.ScannedRows += len(snap.Rows)
		res.Stats.WrittenRows += written
		res.Stats.DeletedRows += deleted
		if !full && (beforeID == "" || len(changes) == 0) {
			return nil
		}
		rules, err := store.LoadReferences(ctx, tenantID, kbID, "")
		if err != nil {
			return err
		}
		// Imported edges prove individual matches, not project-wide coverage.
		scope, err := BuildScope(before, snap, rules, rules, false)
		if err != nil {
			return err
		}
		view, err := persistReport(ctx, store, tenantID, kbID, snap.Table, beforeID, knowledgeID, mode, scope, IngestStats{
			ScannedRows: len(snap.Rows), ScannedRules: len(rules), WrittenRows: written, DeletedRows: deleted,
		})
		if err != nil {
			return err
		}
		res.Reports = append(res.Reports, *view)
		return nil
	})
}
