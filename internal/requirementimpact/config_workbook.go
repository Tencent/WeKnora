package requirementimpact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
)

// ErrConfigTableOwnedElsewhere marks a permanent ownership conflict: another
// document already manages the same logical table. Callers can surface it as a
// per-file rejection instead of retrying the whole sync forever.
var ErrConfigTableOwnedElsewhere = errors.New("配置表已由其他文档管理")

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
// any rows. Blank worksheets are ignored. Configuration keys are explicit
// column names per sheet; without a declaration, a unique first column keeps
// the legacy behavior. A sheet whose key cannot be established is reported as
// an issue and preserved, rather than failing the whole workbook.
func ReadConfigWorkbook(content io.Reader, keys map[string][]string) (ConfigWorkbook, error) {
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
		keyNames := keys[name]
		snap, idColumn, implicitUnique, err := readConfigSnapshot(name, fields, rows[headerRow+1:], start, headerRow+2, keyNames)
		if err != nil {
			code := "config_sheet_invalid"
			if len(keyNames) > 0 {
				code = "config_key_invalid"
			} else if !implicitUnique {
				code = "config_key_required"
			}
			out.skip(name, code, err.Error())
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
			if idColumn[col] {
				text.WriteString("（业务主键）")
			}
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

// readConfigSnapshot builds one sheet snapshot. keyNames nil means legacy
// first-column identity; any non-empty declaration must name real, unique
// header fields and every data row must have a non-empty value for each.
func readConfigSnapshot(
	table string, fields []string, rows [][]string, startCol, firstRow int, keyNames []string,
) (Snapshot, []bool, bool, error) {
	seen := map[string]bool{}
	for _, field := range fields {
		if strings.TrimSpace(field) == "" || seen[field] {
			return Snapshot{}, nil, false, fmt.Errorf("表头为空或重复: %q", field)
		}
		seen[field] = true
	}
	explicit := len(keyNames) > 0
	keyColumn := make([]bool, len(fields))
	keyIndexes := make([]int, 0, len(keyNames))
	if explicit {
		seenKeys := map[string]bool{}
		for _, name := range keyNames {
			name = strings.TrimSpace(name)
			if name == "" || seenKeys[name] {
				return Snapshot{}, nil, false, fmt.Errorf("业务键列为空或重复")
			}
			seenKeys[name] = true
			idx := -1
			for i, field := range fields {
				if strings.TrimSpace(field) == name {
					idx = i
					break
				}
			}
			if idx < 0 {
				return Snapshot{}, nil, false, fmt.Errorf("业务键列 %q 不存在", name)
			}
			keyColumn[idx] = true
			keyIndexes = append(keyIndexes, idx)
		}
	} else {
		keyColumn[0] = true
		keyIndexes = append(keyIndexes, 0)
	}
	snap := Snapshot{Table: table, Complete: true}
	ids := make(map[string]bool, len(rows))
	implicitUnique := !explicit
	implicitFirst := ""
	for i, row := range rows {
		if len(row) <= startCol {
			continue
		}
		selected := row[startCol:min(len(row), startCol+len(fields))]
		if !slicesContainsNonEmpty(selected) {
			continue
		}
		values := make(map[string]any, len(fields)-len(keyIndexes))
		keyValues := make([]string, 0, len(keyIndexes))
		for _, idx := range keyIndexes {
			v := ""
			if idx < len(selected) {
				v = strings.TrimSpace(selected[idx])
			}
			if v == "" {
				return Snapshot{}, nil, implicitUnique, fmt.Errorf("第 %d 行业务键为空", i+firstRow)
			}
			keyValues = append(keyValues, v)
		}
		var id string
		if explicit {
			obj := make(map[string]string, len(keyNames))
			for j, name := range keyNames {
				obj[strings.TrimSpace(name)] = keyValues[j]
			}
			raw, err := json.Marshal(obj)
			if err != nil {
				return Snapshot{}, nil, implicitUnique, err
			}
			id = string(raw)
		} else {
			id = selected[0]
			keyValues[0] = id
		}
		if utf8.RuneCountInString(id) > 255 {
			return Snapshot{}, nil, implicitUnique, fmt.Errorf("业务键超过 255 字符")
		}
		if ids[id] {
			if !explicit && implicitFirst == id {
				implicitUnique = false
			}
			return Snapshot{}, nil, implicitUnique, fmt.Errorf("业务主键重复: %q", id)
		}
		if !explicit {
			implicitFirst = id
		}
		ids[id] = true
		for j, field := range fields {
			if keyColumn[j] {
				continue
			}
			v := ""
			if j < len(selected) {
				v = selected[j]
			}
			values[field] = v
		}
		snap.Rows = append(snap.Rows, Row{ID: id, Values: values})
	}
	return snap, keyColumn, implicitUnique, nil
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
// A logical table already owned by a different file is rejected, not replaced.
// A removed sheet is represented by an empty snapshot and releases its head.
// Skipped sheets are excluded from that deletion accounting so a key/config
// error cannot silently wipe the last good baseline.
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
			head, err := store.lockHead(ctx, tenantID, kbID, table)
			if err != nil {
				return err
			}
			if head.KnowledgeID != "" && head.KnowledgeID != knowledgeID {
				return fmt.Errorf("%w: %q", ErrConfigTableOwnedElsewhere, table)
			}
			before, err := store.LoadSnapshot(ctx, tenantID, kbID, table)
			if err != nil {
				return err
			}
			if head.KnowledgeID == "" && len(before.Rows) > 0 {
				return fmt.Errorf("配置表 %q 有现存数据但缺少来源基线", table)
			}
			after, exists := incoming[table]
			if !exists {
				after = Snapshot{Table: table, Complete: true}
			}
			changes, err := Compare(before, after)
			if err != nil {
				return err
			}
			if _, _, err = store.ApplySnapshot(ctx, tenantID, kbID, knowledgeID, after, changes); err != nil {
				return err
			}
			if exists {
				err = tx.Model(&head).Update("knowledge_id", knowledgeID).Error
			} else {
				err = tx.Delete(&head).Error
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}
