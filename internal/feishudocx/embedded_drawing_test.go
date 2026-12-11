package feishudocx

import (
	"archive/zip"
	"bytes"
	"testing"
)

// buildDOCXWithDrawing assembles a minimal snapshot-comparable DOCX whose
// embedded workbook carries one drawing with the given descr and colOff.
func buildDOCXWithDrawing(t *testing.T, descr, colOff string) []byte {
	t.Helper()
	const (
		ctNS   = "http://schemas.openxmlformats.org/package/2006/content-types"
		relNS  = "http://schemas.openxmlformats.org/package/2006/relationships"
		wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
		coreNS = "http://schemas.openxmlformats.org/package/2006/metadata/core-properties"
		sNS    = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
		dNS    = "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"
	)
	outer := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="` + ctNS + `"><Default Extension="xml" ContentType="application/xml"/><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="` + relNS + `"></Relationships>`,
		"word/document.xml":   `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><document xmlns="` + wordNS + `"></document>`,
		"docProps/core.xml":   `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><cp:coreProperties xmlns:cp="` + coreNS + `" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><dcterms:created xsi:type="dcterms:W3CDTF">2026-12-11T22:58:07Z</dcterms:created></cp:coreProperties>`,
	}
	inner := map[string]string{
		"[Content_Types].xml":      `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="` + ctNS + `"><Default Extension="xml" ContentType="application/xml"/><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/></Types>`,
		"_rels/.rels":              `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="` + relNS + `"></Relationships>`,
		"xl/workbook.xml":          `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><workbook xmlns="` + sNS + `"></workbook>`,
		"xl/drawings/drawing1.xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><xdr:wsDr xmlns:xdr="` + dNS + `"><xdr:twoCellAnchor><xdr:from><xdr:colOff>` + colOff + `</xdr:colOff></xdr:from><xdr:pic><xdr:nvPicPr><xdr:cNvPr id="2" name="Picture 2" descr="` + descr + `"></xdr:cNvPr></xdr:nvPicPr></xdr:pic></xdr:twoCellAnchor></xdr:wsDr>`,
	}
	var xlsx bytes.Buffer
	xw := zip.NewWriter(&xlsx)
	for name, body := range inner {
		fw, _ := xw.Create(name)
		fw.Write([]byte(body))
	}
	xw.Close()

	outer["word/embeddings/Microsoft_Excel_Worksheet1.xlsx"] = string(xlsx.Bytes())
	var docx bytes.Buffer
	dw := zip.NewWriter(&docx)
	for name, body := range outer {
		fw, _ := dw.Create(name)
		fw.Write([]byte(body))
	}
	dw.Close()
	return docx.Bytes()
}

// Two exports of an unchanged document differ only in Feishu's random picture
// description; the snapshot identity must still match.
func TestSnapshotDigestIgnoresRandomPictureDescription(t *testing.T) {
	a := buildDOCXWithDrawing(t, "oOCcSP", "38100")
	b := buildDOCXWithDrawing(t, "YaScgl", "38100")
	ha, algA, errA := CanonicalDOCXSnapshotDigest(a)
	hb, algB, errB := CanonicalDOCXSnapshotDigest(b)
	if errA != nil || errB != nil {
		t.Fatalf("digest: %v / %v", errA, errB)
	}
	if algA != "feishu-docx-snapshot-v3" || algB != algA {
		t.Fatalf("unexpected algorithm %q/%q", algA, algB)
	}
	if ha != hb {
		t.Fatalf("random picture description must not change snapshot identity")
	}
}

// A genuine geometry edit still binds.
func TestSnapshotDigestBindsDrawingGeometry(t *testing.T) {
	a := buildDOCXWithDrawing(t, "oOCcSP", "38100")
	b := buildDOCXWithDrawing(t, "oOCcSP", "99999")
	ha, _, _ := CanonicalDOCXSnapshotDigest(a)
	hb, _, _ := CanonicalDOCXSnapshotDigest(b)
	if ha == hb {
		t.Fatalf("SECURITY: drawing geometry edit was normalized away")
	}
}

// The legacy v1 identity (snapshot=false) must keep binding descr so stored
// historical identities are never silently re-interpreted.
func TestLegacyDigestStillBindsPictureDescription(t *testing.T) {
	a := buildDOCXWithDrawing(t, "oOCcSP", "38100")
	b := buildDOCXWithDrawing(t, "YaScgl", "38100")
	ha, algA, err := CanonicalDOCXDigest(a)
	if err != nil {
		t.Fatalf("digest: %v", err)
	}
	hb, _, _ := CanonicalDOCXDigest(b)
	if algA == "feishu-docx-snapshot-v3" {
		t.Fatalf("legacy digest must not use snapshot algorithm")
	}
	if ha == hb {
		t.Fatalf("legacy identity must still bind descr")
	}
}
