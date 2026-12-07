package service

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"path"
	"sort"
	"strings"
)

func exactPrinterSettingsPart(name string) bool {
	return path.Dir(name) == "xl/printersettings" && strings.HasSuffix(name, ".bin")
}

// DEVMODE is inert saved print configuration, never a driver or executable.
func validExactPrinterSettings(body []byte) bool {
	if len(body) < 72 || len(body) > 64<<10 {
		return false
	}
	size, extra := int(binary.LittleEndian.Uint16(body[68:70])), int(binary.LittleEndian.Uint16(body[70:72]))
	return size >= 72 && size+extra == len(body)
}

func exactPrinterSettingsFacts(parts map[string][]byte) string {
	var names []string
	for n := range parts {
		if exactPrinterSettingsPart(n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var out strings.Builder
	for _, n := range names {
		fmt.Fprintf(
			&out,
			"\nSaved print configuration %s: %d bytes; SHA256=%x. Not executed.\n",
			n,
			len(parts[n]),
			sha256.Sum256(parts[n]),
		)
	}
	return out.String()
}

const (
	standaloneWPSNS        = "https://web.wps.cn/et/2018/main"
	standaloneWPSRelNS     = "http://www.wps.cn/officeDocument/2023/relationships/"
	standaloneDocPropsVTNS = "http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes"
)

func standaloneExtensionPart(name string) bool {
	return name == "docprops/custom.xml" || name == "xl/woinfos.xml" ||
		name == "xl/customstorage/customstorage.xml" ||
		path.Dir(name) == "customxml" && strings.HasSuffix(name, ".xml") ||
		path.Dir(name) == "customxml/_rels" && strings.HasSuffix(name, ".xml.rels")
}

// WPS annotations and custom properties are retained as literal source facts.
// Only the observed inert schema is admitted. No URI in those facts is ever
// resolved and unknown extension payloads still stop publication.
func standaloneExtensionFacts(parts map[string][]byte) (string, error) {
	schema := map[string]string{
		standaloneWPSNS: "woProps woSheetsProps woSheetProps cellprotection appEtDbRelations woBookProps " +
			"bookSettings pixelators pixelatorList customStorage book sheets woInfos bookInfo " +
			"open sheetInfos sheetInfo",
		"http://schemas.openxmlformats.org/officeDocument/2006/customXml":         "datastoreItem schemaRefs schemaRef",
		"http://schemas.openxmlformats.org/officeDocument/2006/custom-properties": "Properties property",
		standaloneDocPropsVTNS: "lpwstr lpstr bstr bool i1 i2 i4 i8 int ui1 ui2 ui4 ui8 uint r4 r8 decimal date " +

			"filetime",
	}
	names := []string{}
	for name := range parts {
		if standaloneExtensionPart(name) && !strings.HasSuffix(name, ".rels") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var out strings.Builder
	for _, name := range names {
		facts, err := standaloneXMLFacts(parts[name], schema, false)
		if err != nil {
			return "", err
		}
		out.WriteString("\nWorkbook extension " + name + ":\n" + facts)
		if out.Len() > 1<<20 {
			return "", errExactWorkbookUnsupported
		}
	}
	return out.String(), nil
}

func standaloneExtensionRelation(owner, kind, target string) bool {
	switch kind {
	case exactWorkbookRelNamespace + "/custom-properties":
		return owner == "" && target == "docprops/custom.xml"
	case exactWorkbookRelNamespace + "/customXml":
		return owner == "xl/workbook.xml" && path.Dir(target) == "customxml" && strings.HasSuffix(target, ".xml") &&
			!strings.HasPrefix(path.Base(target), "itemprops")
	case exactWorkbookRelNamespace + "/customXmlProps":
		return path.Dir(owner) == "customxml" && path.Dir(target) == "customxml" &&
			strings.HasPrefix(path.Base(target), "itemprops") &&
			strings.HasSuffix(target, ".xml")
	case standaloneWPSRelNS + "woinfos":
		return owner == "xl/workbook.xml" && target == "xl/woinfos.xml"
	case standaloneWPSRelNS + "customStorage":
		return owner == "xl/workbook.xml" && target == "xl/customstorage/customstorage.xml"
	case exactWorkbookRelNamespace + "/printerSettings":
		return path.Dir(owner) == "xl/worksheets" && exactPrinterSettingsPart(target)
	}
	return false
}
