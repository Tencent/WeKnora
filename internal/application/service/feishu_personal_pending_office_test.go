package service

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/richardlehane/mscfb"
	"github.com/stretchr/testify/require"
)

const pendingOfficePackageRelNS = "http://schemas.openxmlformats.org/package/2006/relationships"

func pendingOfficeZip(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range parts {
		f, err := z.Create(name)
		require.NoError(t, err)
		_, err = f.Write([]byte(body))
		require.NoError(t, err)
	}
	require.NoError(t, z.Close())
	return b.Bytes()
}

func pendingOfficeTemplateParts(target string) map[string]string {
	return map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default ` +
			`Extension="rels" ContentType="application/vnd.openxmlformats-` +
			`package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-` +
			`officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels": `<Relationships xmlns="` + pendingOfficePackageRelNS + `">` +
			`<Relationship Id="rId1" Type="` + exactOfficeRelNS + `/officeDocument" Target="word/document.xml"/>` +
			`</Relationships>`,
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
			`<w:body><w:p><w:r><w:t>Retained local document text.</w:t></w:r></w:p></w:body></` +
			`w:document>`,
		"word/_rels/document.xml.rels": `<Relationships xmlns="` + pendingOfficePackageRelNS + `">` +

			`<Relationship Id="rId1" Type="` + exactOfficeRelNS + `/settings" Target="settings.xml"/></Relationships>`,
		"word/settings.xml": `<w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
			`xmlns:r="` + exactOfficeRelNS + `"><w:attachedTemplate r:id="rId1"/></w:settings>`,
		"word/_rels/settings.xml.rels": `<Relationships xmlns="` + pendingOfficePackageRelNS + `">` +

			`<Relationship Id="rId1" Type="` + exactOfficeRelNS + `/attachedTemplate" TargetMode="External" Target="` +
			target + `"/></Relationships>`,
	}
}

func TestPendingOfficeTemplateRoleIsBounded(t *testing.T) {
	for _, target := range []string{
		"https://example.invalid/template.dotx",
		"file:///unavailable/template.dotx",
		`\\server\templates\a.dotx`,
	} {
		parts := pendingOfficeTemplateParts(target)
		require.NoError(t, checkExactDOCXDependencies(pendingOfficeZip(t, parts)))
		parts["word/settings.xml"] = strings.Replace(parts["word/settings.xml"], "attachedTemplate", "drawing", 1)
		require.Error(t, checkExactDOCXDependencies(pendingOfficeZip(t, parts)))
	}
	for _, edit := range []func(map[string]string){
		func(p map[string]string) {
			p["word/_rels/settings.xml.rels"] = strings.Replace(
				p["word/_rels/settings.xml.rels"], "/attachedTemplate", "/image", 1,
			)
		},
		func(p map[string]string) { delete(p, "word/settings.xml") },
		func(p map[string]string) { p["word/_rels/document.xml.rels"] = p["word/_rels/settings.xml.rels"] },
	} {
		parts := pendingOfficeTemplateParts("https://example.invalid/a")
		edit(parts)
		require.Error(t, checkExactDOCXDependencies(pendingOfficeZip(t, parts)))
	}
}

func TestPendingOfficeWPSExtensionsPreserveFacts(t *testing.T) {
	data := standaloneTestWorkbook(t, func(p map[string][]byte) {
		p["customXml/"] = nil
		p["xl/customStorage/"] = nil
		p["xl/customStorage/customStorage.xml"] = []byte(
			`<customStorage xmlns="` + standaloneWPSNS + `"><book><sheets>retained-extension-marker</sheets>` +
				`</book></customStorage>`,
		)
		appendStandaloneTestXML(
			p,
			"xl/_rels/workbook.xml.rels",
			"</Relationships>",
			`<Relationship Id="wps" Type="`+standaloneWPSRelNS+
				`customStorage" Target="customStorage/customStorage.xml"/>`,
		)
		appendStandaloneTestXML(
			p,
			"[Content_Types].xml",
			"</Types>",
			`<Override PartName="/xl/customStorage/customStorage.xml" ContentType="application/`+
				`vnd.wps-officedocument.customStorage+xml"/>`,
		)
	})
	w, err := parseExactStandaloneWorkbook(context.Background(), "wps.xlsx", data)
	require.NoError(t, err)
	var text strings.Builder
	for _, s := range w.Sections {
		text.WriteString(s.markdown)
	}
	require.Contains(t, text.String(), "retained-extension-marker")
	require.Contains(t, text.String(), "hidden value")
	for _, body := range []string{`<unknown xmlns="` + standaloneWPSNS +
		`"/>`, `<!DOCTYPE x [<!ENTITY e SYSTEM "file:///private">]><customStorage xmlns="` +
		standaloneWPSNS + `">&e;</customStorage>`} {
		_, err := standaloneExtensionFacts(map[string][]byte{"xl/customstorage/customstorage.xml": []byte(body)})
		require.Error(t, err)
	}
}

func TestPendingOfficePPTXExternalAndEmbeddedStayClosed(t *testing.T) {
	parts := map[string]string{
		"[Content_Types].xml":   "<Types/>",
		"ppt/presentation.xml":  "<presentation/>",
		"ppt/slides/slide1.xml": "<slide/>",
		"ppt/_rels/presentation.xml.rels": `<Relationships><Relationship Id="s1" Type="` +
			exactOfficeRelNS + `/slide" Target="slides/slide1.xml"/></Relationships>`,
	}
	require.NoError(t, checkExactPPTXDependencies(pendingOfficeZip(t, parts)))
	parts["ppt/_rels/presentation.xml.rels"] = `<Relationships><Relationship Id="x" Type="` +
		exactOfficeRelNS + `/image" TargetMode="External" Target="https://example.invalid/image"/></` +

		`Relationships>`
	require.Error(t, checkExactPPTXDependencies(pendingOfficeZip(t, parts)))
	delete(parts, "ppt/_rels/presentation.xml.rels")
	parts["ppt/embeddings/object.bin"] = "not granted"
	require.Error(t, checkExactPPTXDependencies(pendingOfficeZip(t, parts)))
}

func TestPendingOfficeLegacyAdmissionRequiresDeploymentGate(t *testing.T) {
	t.Setenv("FEISHU_PERSONAL_EXACT_LEGACY_OFFICE", "")
	for _, fmt := range []string{"doc", "pptx"} {
		require.False(t, exactPersonalFormatEnabled(fmt))
	}
	t.Setenv("FEISHU_PERSONAL_EXACT_LEGACY_OFFICE", "1")
	for _, fmt := range []string{"doc", "pptx"} {
		require.True(t, exactPersonalFormatEnabled(fmt))
		require.Equal(t, fmt, exactPersonalFileFormat("source."+fmt))
	}
	require.False(t, exactPersonalFormatEnabled("ppt"))
	require.Error(t, checkExactDOCDependencies([]byte("unverified")))
}

func TestPendingOfficeLegacyStreamNamesPreserveControlPrefix(t *testing.T) {
	for _, test := range []struct {
		name    string
		initial uint16
		want    string
	}{
		{"Ole", 1, "\x01Ole"},
		{"CompObj", 1, "\x01CompObj"},
		{"ObjInfo", 3, "\x03ObjInfo"},
		{"Package", 'P', "Package"},
		{"Ole", 'O', "Ole"},
		{"Ole", 5, "\x05Ole"},
	} {
		require.Equal(t, test.want, exactLegacyStreamName(&mscfb.File{Name: test.name, Initial: test.initial}))
	}
}

func TestPendingOfficeLegacyWorkbookPreservesAllSheetsAndPrintMetadata(t *testing.T) {
	data := standaloneTestWorkbook(t, func(p map[string][]byte) {
		printer := make([]byte, 220)
		appendStandaloneTestXML(p, "xl/workbook.xml", "</workbook>", `<oleSize ref="A1:J100"/>`)
		binary.LittleEndian.PutUint16(printer[68:70], 220)
		p["xl/printerSettings/printerSettings1.bin"] = printer
		p["xl/worksheets/_rels/sheet1.xml.rels"] = []byte(
			`<Relationships xmlns="` + pendingOfficePackageRelNS + `">` +
				`<Relationship Id="printer" Type="` + exactOfficeRelNS +
				`/printerSettings" Target="../printerSettings/` +
				`printerSettings1.bin"/></Relationships>`,
		)
		appendStandaloneTestXML(
			p,
			"[Content_Types].xml",
			"</Types>",
			`<Override PartName="/xl/printerSettings/printerSettings1.bin" `+
				`ContentType="application/vnd.openxmlformats-`+
				`officedocument.spreadsheetml.printerSettings"/>`,
		)
	})
	w, err := parseExactLegacyWorkbook(data, 1)
	require.NoError(t, err)
	var text strings.Builder
	for _, s := range w.Sections {
		text.WriteString(s.markdown)
	}
	require.Contains(t, text.String(), "hidden value")
	require.Contains(t, text.String(), "Empty")
	require.Contains(t, text.String(), "Saved print configuration")
	require.Contains(t, text.String(), "oleSize")
	require.NotEmpty(t, w.NativeMarkdownSHA256)
	for _, n := range []int{0, 71, 221, 65537} {
		require.False(t, validExactPrinterSettings(make([]byte, n)))
	}
	bad := make([]byte, 220)
	binary.LittleEndian.PutUint16(bad[68:70], 220)
	binary.LittleEndian.PutUint16(bad[70:72], 1)
	require.False(t, validExactPrinterSettings(bad))
}

func TestPendingOfficeWPSDeletedWorksheetRelationshipIsNotLiveContent(t *testing.T) {
	data := standaloneTestWorkbook(t, func(p map[string][]byte) {
		appendStandaloneTestXML(p, "xl/_rels/workbook.xml.rels", "</Relationships>",
			`<Relationship Id="deleted" Type="`+exactOfficeRelNS+
				`/worksheet" Target="worksheets/deleted.xml"/>`)
		appendStandaloneTestXML(p, "[Content_Types].xml", "</Types>",
			`<Override PartName="/xl/worksheets/deleted.xml" ContentType="application/vnd.openxmlformats-`+
				`officedocument.spreadsheetml.worksheet+xml"/>`)
	})
	w, err := parseExactStandaloneWorkbook(context.Background(), "wps.xlsx", data)
	require.NoError(t, err)
	var text strings.Builder
	for _, s := range w.Sections {
		text.WriteString(s.markdown)
	}
	require.Contains(t, text.String(), "Unused worksheet relationship deleted")
	require.Contains(t, text.String(), "hidden value")
	for _, present := range []bool{false, true} {
		bad := standaloneTestWorkbook(t, func(p map[string][]byte) {
			if !present {
				delete(p, "xl/worksheets/sheet2.xml")
				return
			}
			p["xl/worksheets/deleted.xml"] = p["xl/worksheets/sheet2.xml"]
			appendStandaloneTestXML(p, "xl/_rels/workbook.xml.rels", "</Relationships>",
				`<Relationship Id="deleted" Type="`+exactOfficeRelNS+
					`/worksheet" Target="worksheets/deleted.xml"/>`)
		})
		_, err := parseExactStandaloneWorkbook(context.Background(), "bad.xlsx", bad)
		require.Error(t, err)
	}
}
