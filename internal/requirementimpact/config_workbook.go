package requirementimpact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
)

// ConfigSheet keeps indexable field descriptions separate from the row values.
type ConfigSheet struct {
	Snapshot    Snapshot
	Description string
}

// ConfigIssue is one worksheet that could not be imported. The workbook stays
// usable: valid sheets are published, and these sheets keep their previous
// structured baseline instead of being interpreted as deletions.
type ConfigIssue struct {
	Sheet   string `json:"sheet"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ConfigWorkbook is the validated view of one configuration workbook.
type ConfigWorkbook struct {
	Sheets        []ConfigSheet
	Issues        []ConfigIssue
	SkippedSheets []string
}

// ReadConfigWorkbook validates every worksheet before the caller can publish
// any rows. Blank worksheets are ignored. A row's identity is the SHA-256 of
// its content (fields sorted by header name), so no business key has to be
// declared or inferred; identical rows collapse to one record. A sheet whose
// header block is unusable is reported as an issue and preserved, rather than
// failing the whole workbook.
func ReadConfigWorkbook(content io.Reader) (ConfigWorkbook, error) {
	f, err := excelize.OpenReader(content)
	if err != nil {
		return ConfigWorkbook{}, fmt.Errorf("打开配置工作簿失败: %w", err)
	}
	defer f.Close()

	var out ConfigWorkbook
	for _, name := range f.GetSheetList() {
		rows, err := f.GetRows(name, excelize.Options{RawCellValue: true})
		if err != nil {
			return ConfigWorkbook{}, err
		}
		headerRow, start := 0, 0
		for ; headerRow < len(rows); headerRow++ {
			start = 0
			for start < len(rows[headerRow]) && strings.TrimSpace(rows[headerRow][start]) == "" {
				start++
			}
			if start < len(rows[headerRow]) {
				break
			}
		}
		if headerRow == len(rows) {
			continue
		}
		header := rows[headerRow]
		end := start
		for end < len(header) && strings.TrimSpace(header[end]) != "" {
			end++
		}
		if end-start < 2 {
			out.skip(name, "config_sheet_invalid", fmt.Sprintf("第 %d 行字段区至少需要两列", headerRow+1))
			continue
		}
		fields := header[start:end]
		snap, err := readConfigSnapshot(name, fields, rows[headerRow+1:], start)
		if err != nil {
			out.skip(name, "config_sheet_invalid", err.Error())
			continue
		}
		comments, err := f.GetComments(name)
		if err != nil {
			return ConfigWorkbook{}, err
		}
		byCell := make(map[string]string, len(comments))
		for _, comment := range comments {
			byCell[comment.Cell] = strings.TrimSpace(comment.Text)
		}
		var text strings.Builder
		fmt.Fprintf(&text, "配置表：%s\n", name)
		for col, field := range fields {
			cell, err := excelize.CoordinatesToCellName(start+col+1, headerRow+1)
			if err != nil {
				return ConfigWorkbook{}, err
			}
			fmt.Fprintf(&text, "- %s", field)
			if note := byCell[cell]; note != "" {
				fmt.Fprintf(&text, "：%s", note)
			}
			text.WriteByte('\n')
		}
		out.Sheets = append(out.Sheets, ConfigSheet{Snapshot: snap, Description: text.String()})
	}
	if len(out.Sheets) == 0 && len(out.Issues) == 0 {
		return ConfigWorkbook{}, fmt.Errorf("配置工作簿没有非空配置页签")
	}
	return out, nil
}

func (w *ConfigWorkbook) skip(sheet, code, message string) {
	w.Issues = append(w.Issues, ConfigIssue{Sheet: sheet, Code: code, Message: message})
	w.SkippedSheets = append(w.SkippedSheets, sheet)
}

// readConfigSnapshot turns one sheet's header and data rows into a Snapshot
// whose Row.ID is the content fingerprint. Duplicate headers make the field
// to value mapping ambiguous and reject the sheet; duplicate rows are
// identical records and collapse silently.
func readConfigSnapshot(table string, fields []string, rows [][]string, startCol int) (Snapshot, error) {
	seen := map[string]bool{}
	for _, field := range fields {
		if strings.TrimSpace(field) == "" || seen[field] {
			return Snapshot{}, fmt.Errorf("表头为空或重复: %q", field)
		}
		seen[field] = true
	}
	snap := Snapshot{Table: table, Complete: true}
	ids := make(map[string]bool, len(rows))
	for _, row := range rows {
		if len(row) <= startCol {
			continue
		}
		selected := row[startCol:min(len(row), startCol+len(fields))]
		if !slicesContainsNonEmpty(selected) {
			continue
		}
		values := make(map[string]any, len(fields))
		for j, field := range fields {
			v := ""
			if j < len(selected) {
				v = selected[j]
			}
			values[field] = v
		}
		id := rowFingerprint(values)
		if ids[id] {
			continue
		}
		ids[id] = true
		snap.Rows = append(snap.Rows, Row{ID: id, Values: values})
	}
	return snap, nil
}

// rowFingerprint hashes a row's content with fields in a stable order so the
// same row always yields the same ID regardless of column order in the file.
func rowFingerprint(values map[string]any) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		fmt.Fprint(h, values[k])
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func slicesContainsNonEmpty(values []string) bool {
	for _, v := range values {
		if v != "" {
			return true
		}
	}
	return false
}

// ApplyConfigWorkbook applies a complete version for a stable knowledge ID.
// A removed sheet is represented by an empty snapshot and releases its head.
// Skipped sheets are excluded from that deletion accounting so an unusable
// header cannot silently wipe the last good baseline.
func (s *Store) ApplyConfigWorkbook(ctx context.Context, tenantID uint64, kbID, knowledgeID string,
	workbook ConfigWorkbook,
) error {
	if knowledgeID == "" {
		return fmt.Errorf("配置工作簿需要稳定的来源知识 ID")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		store := NewStore(tx)
		var owned []SnapshotHead
		if err := tx.Where("tenant_id = ? AND knowledge_base_id = ? AND knowledge_id = ?",
			tenantID, kbID, knowledgeID).Find(&owned).Error; err != nil {
			return err
		}
		incoming := make(map[string]Snapshot, len(workbook.Sheets))
		for _, sheet := range workbook.Sheets {
			incoming[sheet.Snapshot.Table] = sheet.Snapshot
		}
		skipped := make(map[string]bool, len(workbook.SkippedSheets))
		for _, name := range workbook.SkippedSheets {
			skipped[name] = true
		}
		tables := make([]string, 0, len(workbook.Sheets)+len(owned))
		for table := range incoming {
			tables = append(tables, table)
		}
		for _, head := range owned {
			if _, exists := incoming[head.TableName]; !exists && !skipped[head.TableName] {
				tables = append(tables, head.TableName)
			}
		}
		sort.Strings(tables) // Consistent lock order for overlapping workbooks.
		for _, table := range tables {
			if _, err := store.lockHead(ctx, tenantID, kbID, knowledgeID, table); err != nil {
				return err
			}
			before, err := store.LoadSnapshot(ctx, tenantID, kbID, knowledgeID, table)
			if err != nil {
				return err
			}
			after, exists := incoming[table]
			if !exists {
				after = Snapshot{Table: table, Complete: true}
			}
			changes, err := Compare(before, after)
			if err != nil {
				return err
			}
			if _, _, err = store.ApplySnapshot(ctx, tenantID, kbID, knowledgeID, knowledgeID, after, changes); err != nil {
				return err
			}
			if exists {
				if err := tx.Model(&SnapshotHead{TenantID: tenantID, KnowledgeBaseID: kbID, KnowledgeID: knowledgeID, TableName: table}).
					Update("knowledge_id", knowledgeID).Error; err != nil {
					return err
				}
			} else if err := tx.Where("tenant_id = ? AND knowledge_base_id = ? AND knowledge_id = ? AND table_name = ?",
				tenantID, kbID, knowledgeID, table).Delete(&SnapshotHead{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
