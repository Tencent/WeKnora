package service

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"unicode"

	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser/anydoc"
	"github.com/richardlehane/mscfb"
)

const (
	exactOfficeRelNS = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	exactWordNS      = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
)

func checkExactOfficeDependencies(data []byte, format string) error {
	switch format {
	case "doc":
		_, err := prepareExactLegacyWorkbooks(data)
		return err
	case "pptx":
		return checkExactPPTXDependencies(data)
	default:
		return errPersonalExactDocument
	}
}

func checkExactTemplateUses(z *zip.Reader, ids map[string]bool) error {
	if len(ids) == 0 {
		return nil
	}
	seen := map[string]bool{}
	for _, file := range z.File {
		if strings.ToLower(file.Name) != "word/settings.xml" {
			continue
		}
		r, err := file.Open()
		if err != nil {
			return errPersonalExactDocument
		}
		defer func() { _ = r.Close() }()
		d := xml.NewDecoder(io.LimitReader(r, (8<<20)+1))
		depth := 0
		for {
			t, err := d.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				return errPersonalExactDocument
			}
			switch n := t.(type) {
			case xml.Directive:
				return errPersonalExactDocument
			case xml.StartElement:
				depth++
				if depth == 1 && n.Name != (xml.Name{Space: exactWordNS, Local: "settings"}) {
					return errPersonalExactDocument
				}
				for _, a := range n.Attr {
					if a.Name.Space != exactOfficeRelNS || !ids[a.Value] {
						continue
					}
					if depth != 2 || n.Name != (xml.Name{Space: exactWordNS, Local: "attachedTemplate"}) ||
						a.Name.Local != "id" || seen[a.Value] {
						return errPersonalExactDocument
					}
					seen[a.Value] = true
				}
			case xml.EndElement:
				depth--
			}
		}
	}
	if len(seen) != len(ids) {
		return errPersonalExactDocument
	}
	return nil
}

// PPTX conversion is local bytes only. Embedded packages, macros, external
// media and unsupported relationships stay closed before native conversion.
func checkExactPPTXDependencies(data []byte) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) == 0 || len(z.File) > 4096 {
		return errPersonalExactDocument
	}
	parts := map[string]bool{}
	var expanded uint64
	for _, f := range z.File {
		n := strings.ToLower(f.Name)
		if f.FileInfo().IsDir() {
			if f.UncompressedSize64 != 0 || path.Clean(n) != strings.TrimSuffix(n, "/") || strings.Contains(n, "..") {
				return errPersonalExactDocument
			}
			continue
		}
		if parts[n] || n == "" || path.Clean(n) != n || strings.ContainsAny(n, "\\:\x00") ||
			strings.HasPrefix(n, "/") ||
			strings.HasPrefix(n, "../") ||
			f.UncompressedSize64 > 64<<20 ||
			expanded > (128<<20)-f.UncompressedSize64 ||
			strings.Contains(n, "/embeddings/") ||
			strings.Contains(n, "/activex/") ||
			strings.HasSuffix(n, "vbaproject.bin") {
			return errPersonalExactDocument
		}
		expanded += f.UncompressedSize64
		parts[n] = true
	}
	if !parts["ppt/presentation.xml"] || !parts["[content_types].xml"] {
		return errPersonalExactDocument
	}
	allowed := map[string]bool{}
	for _, kind := range strings.Fields("officeDocument theme notesMaster slide viewProps notesSlide " +
		"presProps slideMaster " +

		"image slideLayout tableStyles handoutMaster") {
		allowed[exactOfficeRelNS+"/"+kind] = true
	}
	allowed["http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties"] = true
	allowed[exactOfficeRelNS+"/extended-properties"] = true
	allowed[exactOfficeRelNS+"/custom-properties"] = true
	for _, f := range z.File {
		n := strings.ToLower(f.Name)
		if !strings.HasSuffix(n, ".rels") {
			continue
		}
		if f.UncompressedSize64 > 1<<20 {
			return errPersonalExactDocument
		}
		r, err := f.Open()
		if err != nil {
			return errPersonalExactDocument
		}
		var rels struct {
			Rows []standaloneWorkbookRelation `xml:"Relationship"`
		}
		err = xml.NewDecoder(io.LimitReader(r, (1<<20)+1)).Decode(&rels)
		_ = r.Close()
		if err != nil {
			return errPersonalExactDocument
		}
		ids := map[string]bool{}
		for _, rel := range rels.Rows {
			if rel.ID == "" || ids[rel.ID] || !allowed[rel.Type] || rel.Mode != "" && rel.Mode != "Internal" ||
				rel.Target == "" ||
				strings.ContainsAny(rel.Target, "\\:\x00?#%") ||
				strings.HasPrefix(rel.Target, "//") {
				return errPersonalExactDocument
			}
			ids[rel.ID] = true
			base := path.Dir(path.Dir(n))
			if strings.HasPrefix(rel.Target, "/") {
				base = "."
			}
			target := strings.ToLower(path.Clean(path.Join(base, strings.TrimPrefix(rel.Target, "/"))))
			if !parts[target] {
				return errPersonalExactDocument
			}
		}
	}
	return nil
}

// Legacy Word is admitted only as a bounded compound document. Native anydoc
// receives the verified buffer; embedded OLE/VBA stores are not source grants.
func checkExactDOCDependencies(data []byte) error {
	_, err := exactLegacyWorkbookPackages(data)
	return err
}

func exactLegacyWorkbookPackages(data []byte) (map[string][]byte, error) {
	if len(data) < 512 || len(data) > 32<<20 ||
		!bytes.HasPrefix(data, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}) {
		return nil, errPersonalExactDocument
	}
	shift := binary.LittleEndian.Uint16(data[30:32])
	if shift != 9 && shift != 12 {
		return nil, errPersonalExactDocument
	}
	sectors := len(data)/(1<<shift) - 1
	if sectors < 0 {
		return nil, errPersonalExactDocument
	}
	for _, off := range []int{40, 44, 64, 72} {
		if uint64(binary.LittleEndian.Uint32(data[off:off+4])) > uint64(sectors) {
			return nil, errPersonalExactDocument
		}
	}
	r, err := mscfb.New(bytes.NewReader(data))
	if err != nil {
		return nil, errPersonalExactDocument
	}
	word, table := false, false
	packages := map[string][]byte{}
	objects := map[string]bool{}
	for i := 0; ; i++ {
		if i >= 4096 {
			return nil, errPersonalExactDocument
		}
		f, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errPersonalExactDocument
		}
		n := strings.ToLower(f.Name)
		if strings.Contains(n, "encryptedpackage") {
			return nil, errPersonalExactDocument
		}
		// VBA is retained in the original but is never interpreted, invoked,
		// or sent to a model. The native converter reads saved Word content.
		if len(f.Path) > 0 && strings.EqualFold(f.Path[0], "ObjectPool") && !f.FileInfo().IsDir() {
			if len(f.Path) != 2 {
				return nil, errPersonalExactDocument
			}
			object := f.Path[1]
			objects[object] = true
			switch exactLegacyStreamName(f) {
			case "Package":
				if f.Size <= 0 || f.Size > 8<<20 || len(packages) >= 16 || packages[object] != nil {
					return nil, errPersonalExactDocument
				}
				body, e := io.ReadAll(io.LimitReader(f, (8<<20)+1))
				if e != nil || int64(len(body)) != f.Size {
					return nil, errPersonalExactDocument
				}
				if _, e = exactWorkbookPartsForFormat(body, true); e != nil {
					return nil, e
				}
				packages[object] = body
			case "\x01Ole":
				body := make([]byte, 20)
				if _, e := io.ReadFull(f, body); e != nil || binary.LittleEndian.Uint32(body[4:8])&1 != 0 {
					return nil, errPersonalExactDocument
				}
			case "\x01CompObj", "\x03ObjInfo":
			default:
				return nil, errPersonalExactDocument
			}
		}
		if len(f.Path) == 0 && !f.FileInfo().IsDir() {
			word = word || f.Name == "WordDocument"
			table = table || f.Name == "0Table" || f.Name == "1Table"
		}
	}
	if !word || !table {
		return nil, errPersonalExactDocument
	}
	if len(objects) != len(packages) {
		return nil, errPersonalExactDocument
	}
	if err := checkExactWorkbookExpansionBudget(packages); err != nil {
		return nil, err
	}
	return packages, nil
}

// mscfb removes one non-printable leading UTF-16 code unit from File.Name
// and exposes it separately as Initial. Reconstruct the actual stream name
// before classifying it; a plain "Ole" stream must not impersonate \x01Ole.
func exactLegacyStreamName(file *mscfb.File) string {
	if !unicode.IsPrint(rune(file.Initial)) {
		return string(rune(file.Initial)) + file.Name
	}
	return file.Name
}

func prepareExactLegacyWorkbooks(data []byte) ([]exactEmbeddedWorkbook, error) {
	packages, err := exactLegacyWorkbookPackages(data)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(packages))
	for n := range packages {
		names = append(names, n)
	}
	sort.Strings(names)
	var result []exactEmbeddedWorkbook
	for i, n := range names {
		w, e := parseExactLegacyWorkbook(packages[n], i+1)
		if e != nil {
			return nil, e
		}
		result = append(result, *w)
	}
	return result, nil
}

func parseExactLegacyWorkbook(data []byte, ordinal int) (*exactEmbeddedWorkbook, error) {
	w, err := parseExactStandaloneWorkbook(context.Background(), fmt.Sprintf("legacy/embedded-%d.xlsx", ordinal), data)
	if err != nil {
		return nil, err
	}
	for i := range w.Assets {
		old := w.Assets[i].Name
		name := fmt.Sprintf("embedded-workbook-%d-%s", ordinal, old)
		w.Assets[i].Name = name
		for j := range w.Sections {
			w.Sections[j].markdown = strings.ReplaceAll(
				w.Sections[j].markdown,
				anydoc.ImageDir+old,
				anydoc.ImageDir+name,
			)
		}
	}
	var text strings.Builder
	for _, s := range w.Sections {
		text.WriteString(s.markdown)
	}
	sum := sha256.Sum256([]byte(text.String()))
	w.NativeMarkdownSHA256 = hex.EncodeToString(sum[:])
	return w, nil
}

func replaceExactLegacyWorkbookPlaceholders(parsed *anydoc.Result, workbooks []exactEmbeddedWorkbook) error {
	var assets []anydoc.Asset
	for _, a := range parsed.Assets {
		if a.MediaType != "application/vnd.ms-ole-object" {
			assets = append(assets, a)
			continue
		}
		sum := sha256.Sum256(a.Data)
		matched := false
		for _, w := range workbooks {
			if hex.EncodeToString(sum[:]) == w.SHA256 {
				markdown, count := docparser.ReplacePackageImageReference(parsed.Markdown, anydoc.ImageDir+a.Name)
				if count < 1 {
					return errPersonalExactDocument
				}
				parsed.Markdown = markdown
				matched = true
				break
			}
		}
		if !matched {
			return errPersonalExactDocument
		}
	}
	parsed.Assets = assets
	return nil
}
