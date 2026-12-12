package feishudocx

import (
	"encoding/json"
	"encoding/xml"
)

const (
	drawingNS = "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"
)

// Feishu re-generates a random six-character `descr` for every non-visual
// picture property on each export. The value is display metadata only: it
// never participates in positioning, relationship binding or the referenced
// image bytes. Normalize it to a fixed placeholder so two exports of an
// unchanged workbook produce the same snapshot identity.
//
// Only `descr` on the non-visual picture properties (cNvPr) is rewritten.
// Every other attribute, element and byte ordering still binds, so an actual
// edit (geometry, relationship, added/removed picture) remains a mismatch.
func normalizeDrawingDescriptions(body []byte) ([]byte, error) {
	root, err := parseXML(body)
	if err != nil {
		return nil, err
	}
	if root.Name != (xml.Name{Space: drawingNS, Local: "wsDr"}) {
		return nil, ErrInvalidPackage
	}
	if err := normalizeNonVisualPictureDescriptions(root); err != nil {
		return nil, err
	}
	return json.Marshal(root)
}

func normalizeNonVisualPictureDescriptions(n *node) error {
	if n == nil {
		return nil
	}
	if n.Name.Local == "cNvPr" {
		for i := range n.Attrs {
			if n.Attrs[i].Name == (xml.Name{Local: "descr"}) {
				n.Attrs[i].Value = "feishu-export-generated-picture-description"
			}
		}
	}
	for _, part := range n.Parts {
		if part.Node != nil {
			if err := normalizeNonVisualPictureDescriptions(part.Node); err != nil {
				return err
			}
		}
	}
	return nil
}
