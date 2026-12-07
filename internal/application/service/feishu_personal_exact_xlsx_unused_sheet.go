package service

import (
	"encoding/xml"
	"fmt"
	"path"
	"strings"
)

// WPS may leave a relationship for a deleted worksheet. It is inert only when
// the workbook does not reference the ID AND no worksheet payload exists.
// A missing live sheet or an unassigned existing payload must still fail.
func standaloneUnusedWorksheetRelation(parts map[string][]byte, rel standaloneWorkbookRelation) bool {
	if rel.ID == "" || rel.Type != exactWorkbookRelNamespace+"/worksheet" ||
		(rel.Mode != "" && rel.Mode != "Internal") || strings.ContainsAny(rel.Target, "\\:%?#\x00") {
		return false
	}
	target := standaloneRelationshipTarget("xl/workbook.xml", rel)
	if path.Dir(target) != "xl/worksheets" || !strings.HasSuffix(target, ".xml") || parts[target] != nil {
		return false
	}
	var book struct {
		XMLName xml.Name `xml:"http://schemas.openxmlformats.org/spreadsheetml/2006/main workbook"`
		Sheets  []struct {
			ID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	if xml.Unmarshal(parts["xl/workbook.xml"], &book) != nil || len(book.Sheets) == 0 || len(book.Sheets) > 64 {
		return false
	}
	seen := map[string]bool{}
	for _, s := range book.Sheets {
		if s.ID == "" || seen[s.ID] || s.ID == rel.ID {
			return false
		}
		seen[s.ID] = true
	}
	return true
}

func standaloneUnusedWorksheetFacts(parts map[string][]byte) (string, error) {
	rels, err := standaloneWorkbookRelations(parts, "xl/workbook.xml")
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, rel := range rels {
		if standaloneUnusedWorksheetRelation(parts, rel) {
			fmt.Fprintf(&out, "\nUnused worksheet relationship %s: %s; no worksheet payload exists.\n",
				standaloneFactText(rel.ID), standaloneFactText(rel.Target))
		}
	}
	return out.String(), nil
}

func standaloneUnusedWorksheetTarget(parts map[string][]byte, target string) bool {
	rels, err := standaloneWorkbookRelations(parts, "xl/workbook.xml")
	if err != nil {
		return false
	}
	for _, rel := range rels {
		if standaloneRelationshipTarget("xl/workbook.xml", rel) == target &&
			standaloneUnusedWorksheetRelation(parts, rel) {
			return true
		}
	}
	return false
}
