package requirementimpact

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xuri/excelize/v2"
)

const referenceSheet = "回归引用"

// WorkbookVersion describes one local, authorized version pair of source files.
type WorkbookVersion struct {
	Config, Requirement string
}

// ReplayWorkbooks compares one explicitly selected logical table. It does not
// certify the business completeness of the references in the supplied PRDs.
func ReplayWorkbooks(before, after WorkbookVersion, table, lastColumn string) (RegressionScope, error) {
	load := func(v WorkbookVersion) (Snapshot, []Rule, error) {
		s, err := readConfig(v.Config, table, lastColumn)
		if err != nil {
			return Snapshot{}, nil, fmt.Errorf("配置 %s: %w", v.Config, err)
		}
		r, err := readReferences(v.Requirement)
		if err != nil {
			return Snapshot{}, nil, fmt.Errorf("需求 %s: %w", v.Requirement, err)
		}
		return s, r, nil
	}
	old, oldRules, err := load(before)
	if err != nil {
		return RegressionScope{}, fmt.Errorf("旧版: %w", err)
	}
	next, newRules, err := load(after)
	if err != nil {
		return RegressionScope{}, fmt.Errorf("新版: %w", err)
	}
	return BuildScope(old, next, oldRules, newRules, false)
}

func readConfig(path, table, lastColumn string) (Snapshot, error) {
	f, err := excelize.OpenFile(path)
	if err != nil {
		return Snapshot{}, err
	}
	defer f.Close()
	return readConfigSheet(f, table, lastColumn)
}

// readConfigSheet reads one logical table from an open workbook. lastColumn
// empty means the header row's own width (trailing empty headers trimmed).
func readConfigSheet(f *excelize.File, table, lastColumn string) (Snapshot, error) {
	width := 0
	if lastColumn != "" {
		w, err := excelize.ColumnNameToNumber(lastColumn)
		if err != nil || w < 2 || w > 16384 {
			return Snapshot{}, fmt.Errorf("需要至少两列的有效列范围")
		}
		width = w
	}
	if table == "" {
		return Snapshot{}, fmt.Errorf("需要表名")
	}
	rows, err := f.GetRows(table, excelize.Options{RawCellValue: true})
	if err != nil {
		return Snapshot{}, err
	}
	if len(rows) == 0 {
		return Snapshot{}, fmt.Errorf("空页签")
	}
	header := rows[0]
	if width == 0 {
		width = len(header)
		for width > 0 && strings.TrimSpace(header[width-1]) == "" {
			width--
		}
	}
	if width < 2 || len(header) < width {
		return Snapshot{}, fmt.Errorf("首行表头未覆盖指定列范围")
	}
	return readConfigRows(table, header[:width], rows[1:], 0, 2)
}

func readConfigRows(table string, fields []string, rows [][]string, startCol, firstRow int) (Snapshot, error) {
	seen := map[string]bool{}
	for _, field := range fields {
		if strings.TrimSpace(field) == "" || seen[field] {
			return Snapshot{}, fmt.Errorf("表头为空或重复: %q", field)
		}
		seen[field] = true
	}
	snap := Snapshot{Table: table, Complete: true}
	for i, row := range rows {
		if len(row) <= startCol {
			continue
		}
		selected := row[startCol:min(len(row), startCol+len(fields))]
		if !slices.ContainsFunc(selected, func(v string) bool { return v != "" }) {
			continue
		}
		if strings.TrimSpace(selected[0]) == "" {
			return Snapshot{}, fmt.Errorf("第 %d 行缺主键", i+firstRow)
		}
		values := make(map[string]any, len(fields)-1)
		for j := 1; j < len(fields); j++ {
			v := ""
			if j < len(selected) {
				v = selected[j]
			}
			values[fields[j]] = v
		}
		snap.Rows = append(snap.Rows, Row{ID: selected[0], Values: values})
	}
	return snap, nil
}

func readReferences(path string) ([]Rule, error) {
	f, err := excelize.OpenFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readReferenceSheet(f, filepath.Base(path))
}

// readReferenceSheet reads the 回归引用 tab from an open workbook. sourceName
// prefixes the evidence locator so reports can trace back to the source file.
func readReferenceSheet(f *excelize.File, sourceName string) ([]Rule, error) {
	rows, err := f.GetRows(referenceSheet, excelize.Options{RawCellValue: true})
	if err != nil {
		return nil, err
	}
	headers := []string{"规则ID", "配置表.字段", "业务ID", "功能点", "测试点", "证据Sheet", "证据单元格"}
	if len(rows) == 0 || !slices.Equal(rows[0], headers) {
		return nil, fmt.Errorf("%s 页签表头应为 %v", referenceSheet, headers)
	}
	var rules []Rule
	for i, row := range rows[1:] {
		if !slices.ContainsFunc(row, func(v string) bool { return v != "" }) {
			continue
		}
		line := i + 2
		if len(row) != len(headers) {
			return nil, fmt.Errorf("%s 第 %d 行列数不符", referenceSheet, line)
		}
		table, field, qualified := strings.Cut(row[1], ".")
		if row[0] == "" || !qualified || table == "" || field == "" || row[3] == "" || row[5] == referenceSheet {
			return nil, fmt.Errorf("%s 第 %d 行缺少有效规则、字段、功能或证据", referenceSheet, line)
		}
		text, e := f.GetCellValue(row[5], row[6])
		if e != nil || strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("%s 第 %d 行证据 %s!%s 无法读取或为空", referenceSheet, line, row[5], row[6])
		}
		rule := Rule{ID: row[0], Field: row[1], Feature: row[3], Source: sourceName + "#" + row[5] + "!" + row[6]}
		if row[2] != "" {
			id := row[2]
			rule.RowID = &id
		}
		for test := range strings.SplitSeq(row[4], "\n") {
			if test = strings.TrimSpace(test); test != "" {
				rule.Tests = append(rule.Tests, test)
			}
		}
		rules = append(rules, rule)
	}
	return rules, nil
}
