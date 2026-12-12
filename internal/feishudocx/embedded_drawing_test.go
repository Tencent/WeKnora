package feishudocx

import (
	"archive/zip"
	"bytes"
	"testing"
)

const (
	fixtureXMLDecl = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`

	fixtureCTNS   = "http://schemas.openxmlformats.org/package/2006/content-types"
	fixtureRelNS  = "http://schemas.openxmlformats.org/package/2006/relationships"
	fixtureWordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	fixtureCoreNS = "http://schemas.openxmlformats.org/package/2006/metadata/core-properties"
	fixtureSNS    = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	fixtureDNS    = "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"

	fixtureRelsContentType  = "application/vnd.openxmlformats-package.relationships+xml"
	fixtureSheetContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"
)

func fixtureRels() string {
	return fixtureXMLDecl + `<Relationships xmlns="` + fixtureRelNS + `"></Relationships>`
}

func fixtureDocument() string {
	return fixtureXMLDecl + `<document xmlns="` + fixtureWordNS + `"></document>`
}

func fixtureCore() string {
	return fixtureXMLDecl +
		`<cp:coreProperties xmlns:cp="` + fixtureCoreNS + `" ` +
		`xmlns:dcterms="http://purl.org/dc/terms/" ` +
		`xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">` +
		`<dcterms:created xsi:type="dcterms:W3CDTF">2026-12-11T22:58:07Z</dcterms:created>` +
		`</cp:coreProperties>`
}

func fixtureOuterContentTypes() string {
	return fixtureXMLDecl +
		`<Types xmlns="` + fixtureCTNS + `">` +
		`<Default Extension="xml" ContentType="application/xml"/>` +
		`<Default Extension="rels" ContentType="` + fixtureRelsContentType + `"/>` +
		`</Types>`
}

func fixtureInnerContentTypes() string {
	return fixtureXMLDecl +
		`<Types xmlns="` + fixtureCTNS + `">` +
		`<Default Extension="xml" ContentType="application/xml"/>` +
		`<Default Extension="rels" ContentType="` + fixtureRelsContentType + `"/>` +
		`<Override PartName="/xl/workbook.xml" ContentType="` + fixtureSheetContentType + `"/>` +
		`</Types>`
}

func fixtureWorkbook() string {
	return fixtureXMLDecl + `<workbook xmlns="` + fixtureSNS + `"></workbook>`
}

func fixtureDrawing(descr, colOff string) string {
	return fixtureXMLDecl +
		`<xdr:wsDr xmlns:xdr="` + fixtureDNS + `">` +
		`<xdr:twoCellAnchor><xdr:from><xdr:colOff>` + colOff + `</xdr:colOff></xdr:from>` +
		`<xdr:pic><xdr:nvPicPr>` +
		`<xdr:cNvPr id="2" name="Picture 2" descr="` + descr + `"></xdr:cNvPr>` +
		`</xdr:nvPicPr></xdr:pic></xdr:twoCellAnchor></xdr:wsDr>`
}

func writeFixtureEntry(t *testing.T, zw *zip.Writer, name, body string) {
	t.Helper()
	fw, err := zw.Create(name)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	if _, err := fw.Write([]byte(body)); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// buildDOCXWithDrawing assembles a minimal snapshot-comparable DOCX whose
// embedded workbook carries one drawing with the given descr and colOff.
func buildDOCXWithDrawing(t *testing.T, descr, colOff string) []byte {
	t.Helper()
	var xlsx bytes.Buffer
	xw := zip.NewWriter(&xlsx)
	writeFixtureEntry(t, xw, "[Content_Types].xml", fixtureInnerContentTypes())
	writeFixtureEntry(t, xw, "_rels/.rels", fixtureRels())
	writeFixtureEntry(t, xw, "xl/workbook.xml", fixtureWorkbook())
	writeFixtureEntry(t, xw, "xl/drawings/drawing1.xml", fixtureDrawing(descr, colOff))
	if err := xw.Close(); err != nil {
		t.Fatalf("close embedded workbook: %v", err)
	}

	var docx bytes.Buffer
	dw := zip.NewWriter(&docx)
	writeFixtureEntry(t, dw, "[Content_Types].xml", fixtureOuterContentTypes())
	writeFixtureEntry(t, dw, "_rels/.rels", fixtureRels())
	writeFixtureEntry(t, dw, "word/document.xml", fixtureDocument())
	writeFixtureEntry(t, dw, "docProps/core.xml", fixtureCore())
	writeFixtureEntry(t, dw, "word/embeddings/Microsoft_Excel_Worksheet1.xlsx", xlsx.String())
	if err := dw.Close(); err != nil {
		t.Fatalf("close docx: %v", err)
	}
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
