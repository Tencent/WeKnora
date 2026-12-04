package requirementimpact

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/xuri/excelize/v2"
)

// ExportContract is the project-owned declaration of which worksheets are
// configuration data, what each exported field is called and how it is typed.
// It mirrors the desktop export tool's XML so WeKnora applies the same
// cleaning the client build receives instead of guessing headers.
type ExportContract struct {
	Files    map[string][]ContractSheet // keyed by workbook base name
	Revision string                     // digest of the XML; changes when the declaration changes
}

// ContractSheet declares one worksheet. Columns are in contract order.
type ContractSheet struct {
	Sheet   string
	JSON    string
	Columns []ContractColumn
}

// ContractColumn maps one Excel header cell to an exported field.
type ContractColumn struct {
	Excel string
	Name  string
	Type  string
}

// ContractDrift reports a declaration that no longer matches the workbook.
type ContractDrift struct {
	Sheet   string `json:"sheet"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type contractXML struct {
	Files []struct {
		Path   string `xml:"path,attr"`
		Sheets []struct {
			Sheet string `xml:"sheet_name,attr"`
			Cols  []struct {
				Excel string `xml:"colunm_excel_name,attr"`
				Name  string `xml:"column_json_name,attr"`
				Type  string `xml:"column_json_type,attr"`
				Lite  string `xml:"colunm_lite_ignore,attr"`
			} `xml:"columns>column"`
		} `xml:"sheets>sheet"`
	} `xml:"files>file"`
}

// ParseExportContract reads the export tool XML. Paths are Windows-style
// absolute paths; only the workbook base name is significant.
func ParseExportContract(content io.Reader) (ExportContract, error) {
	var buf bytes.Buffer
	var raw contractXML
	dec := xml.NewDecoder(io.TeeReader(content, &buf))
	if err := dec.Decode(&raw); err != nil {
		return ExportContract{}, fmt.Errorf("导出契约无效: %w", err)
	}
	out := ExportContract{Files: map[string][]ContractSheet{}, Revision: contractDigest(buf.String())}
	for _, f := range raw.Files {
		base := path.Base(strings.ReplaceAll(f.Path, "\\", "/"))
		if base == "" || base == "." {
			continue
		}
		for _, s := range f.Sheets {
			if strings.TrimSpace(s.Sheet) == "" {
				continue
			}
			cs := ContractSheet{Sheet: s.Sheet}
			for _, c := range s.Cols {
				if strings.EqualFold(strings.TrimSpace(c.Lite), "true") {
					continue
				}
				if strings.TrimSpace(c.Excel) == "" || strings.TrimSpace(c.Name) == "" {
					return ExportContract{}, fmt.Errorf("导出契约 %s/%s 有空列声明", base, s.Sheet)
				}
				cs.Columns = append(cs.Columns, ContractColumn{
					Excel: strings.TrimSpace(c.Excel), Name: strings.TrimSpace(c.Name), Type: strings.TrimSpace(c.Type),
				})
			}
			out.Files[base] = append(out.Files[base], cs)
		}
	}
	return out, nil
}

func contractDigest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:8])
}

// Workbook returns the declaration for one workbook, or nil when the contract
// does not cover it.
func (c ExportContract) Workbook(workbook string) []ContractSheet {
	return c.Files[path.Base(strings.ReplaceAll(workbook, "\\", "/"))]
}

// readContractSheet builds a snapshot and description for one declared sheet.
// Rows follow the export tool's rule: first data row onward, drop rows whose
// first declared column is empty, stop at the first fully empty row.
func readContractSheet(f *excelize.File, decl ContractSheet) (ConfigSheet, []ContractDrift, error) {
	rows, err := f.GetRows(decl.Sheet, excelize.Options{RawCellValue: true})
	if err != nil {
		return ConfigSheet{}, nil, err
	}
	if len(rows) == 0 {
		return ConfigSheet{}, nil, nil
	}
	header := rows[0]
	index := map[string]int{}
	for j, h := range header {
		key := strings.TrimSpace(h)
		if key == "" {
			continue
		}
		if _, dup := index[key]; !dup {
			index[key] = j
		}
	}
	var drift []ContractDrift
	cols := make([]int, 0, len(decl.Columns))
	fields := make([]string, 0, len(decl.Columns))
	seenName := map[string]bool{}
	for _, c := range decl.Columns {
		j, ok := index[c.Excel]
		if !ok {
			drift = append(drift, ContractDrift{Sheet: decl.Sheet, Code: "config_contract_drift",
				Message: fmt.Sprintf("契约列 %q 不在第 1 行表头中", c.Excel)})
			continue
		}
		if seenName[c.Name] {
			return ConfigSheet{}, nil, fmt.Errorf("契约字段 %q 重复", c.Name)
		}
		seenName[c.Name] = true
		cols = append(cols, j)
		fields = append(fields, c.Name)
	}
	if len(cols) == 0 {
		return ConfigSheet{}, drift, nil
	}
	comments, err := f.GetComments(decl.Sheet)
	if err != nil {
		return ConfigSheet{}, nil, err
	}
	byCell := make(map[string]string, len(comments))
	for _, cm := range comments {
		byCell[cm.Cell] = strings.TrimSpace(cm.Text)
	}
	var text strings.Builder
	fmt.Fprintf(&text, "配置表：%s\n", decl.Sheet)
	snap := Snapshot{Table: decl.Sheet, Complete: true}
	ids := map[string]bool{}
	for _, row := range rows[1:] {
		if !slicesContainsNonEmpty(row) {
			break
		}
		first := ""
		if cols[0] < len(row) {
			first = strings.TrimSpace(row[cols[0]])
		}
		if first == "" {
			continue
		}
		values := make(map[string]any, len(fields))
		for k, j := range cols {
			v := ""
			if j < len(row) {
				v = row[j]
			}
			values[fields[k]] = v
		}
		id := rowFingerprint(values)
		if ids[id] {
			continue
		}
		ids[id] = true
		snap.Rows = append(snap.Rows, Row{ID: id, Values: values})
	}
	for k, j := range cols {
		cell, err := excelize.CoordinatesToCellName(j+1, 1)
		if err != nil {
			return ConfigSheet{}, nil, err
		}
		fmt.Fprintf(&text, "- %s（%s）", fields[k], decl.Columns[k].Excel)
		if note := byCell[cell]; note != "" {
			fmt.Fprintf(&text, "：%s", note)
		}
		text.WriteByte('\n')
	}
	return ConfigSheet{Snapshot: snap, Description: text.String()}, drift, nil
}

// ReadConfigWorkbookWithContract applies the export contract. Only declared
// sheets are published; undeclared worksheets are not configuration data and
// are ignored without diagnostics. Declaration drift is reported so a column
// removed from the workbook cannot vanish silently.
func ReadConfigWorkbookWithContract(content io.Reader, contract []ContractSheet) (ConfigWorkbook, error) {
	if len(contract) == 0 {
		return ConfigWorkbook{}, fmt.Errorf("导出契约未覆盖该工作簿")
	}
	f, err := excelize.OpenReader(content)
	if err != nil {
		return ConfigWorkbook{}, fmt.Errorf("打开配置工作簿失败: %w", err)
	}
	defer f.Close()
	present := map[string]struct{}{}
	for _, n := range f.GetSheetList() {
		present[n] = struct{}{}
	}
	var out ConfigWorkbook
	for _, decl := range contract {
		if _, ok := present[decl.Sheet]; !ok {
			// A declared sheet missing from the workbook is drift, not a reason
			// to reject the other declared sheets.
			out.Issues = append(out.Issues, ConfigIssue{Sheet: decl.Sheet, Code: "config_contract_drift",
				Message: "契约声明的页签在工作簿中不存在"})
			continue
		}
		sheet, drift, err := readContractSheet(f, decl)
		if err != nil {
			return ConfigWorkbook{}, fmt.Errorf("%s: %w", decl.Sheet, err)
		}
		for _, d := range drift {
			out.Issues = append(out.Issues, ConfigIssue{Sheet: d.Sheet, Code: d.Code, Message: d.Message})
		}
		if sheet.Snapshot.Table != "" {
			out.Sheets = append(out.Sheets, sheet)
		}
	}
	if len(out.Sheets) == 0 {
		return ConfigWorkbook{}, fmt.Errorf("导出契约中的页签在工作簿中没有数据")
	}
	return out, nil
}

// DefaultExportContract is the contract shipped for the 六爻 project. A data
// source may override it; when it is absent the heuristic reader is used.
func DefaultExportContract() (ExportContract, error) {
	return ParseExportContract(bytes.NewReader(embeddedContract))
}
