package feishudocx

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// embeddedXLSXIdentity normalizes only the ZIP envelope. In particular, it does
// not use CanonicalXLSXDigest: an embedded workbook's widths, properties, XML
// serialization, relationships and all binary parts remain byte-for-byte bound.
// Expansion shares the outer DOCX budget; nested workbook assets stay opaque.
func embeddedXLSXIdentity(content []byte, expanded *uint64) ([]byte, error) {
	return embeddedXLSXSnapshotIdentity(content, expanded, false)
}

func embeddedXLSXSnapshotIdentity(content []byte, expanded *uint64, snapshot bool) ([]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil || len(z.File) == 0 || len(z.File) > 4096 {
		return nil, ErrInvalidPackage
	}
	seen := map[string]bool{}
	required := map[string]xml.Name{
		"[Content_Types].xml": {Space: "http://schemas.openxmlformats.org/package/2006/content-types", Local: "Types"},
		"_rels/.rels": {
			Space: "http://schemas.openxmlformats.org/package/2006/relationships", Local: "Relationships",
		},
		"xl/workbook.xml": {Space: spreadsheetNS, Local: "workbook"},
	}
	var parts []partDigest
	snapshotParts := map[string][]byte{}
	for _, entry := range z.File {
		name := entry.Name
		clean := strings.TrimSuffix(name, "/")
		if clean == "" || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 ||
			strings.ContainsAny(name, "\\%?#:") || strings.HasPrefix(name, "/") || path.Clean(clean) != clean ||
			clean == ".." || strings.HasPrefix(clean, "../") || seen[strings.ToLower(clean)] {
			return nil, ErrInvalidPackage
		}
		seen[strings.ToLower(clean)] = true
		if entry.FileInfo().IsDir() {
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > maxPart ||
			entry.CompressedSize64 > uint64(len(content)) ||
			entry.UncompressedSize64 > entry.CompressedSize64*200+1024 {
			return nil, ErrInvalidPackage
		}
		*expanded += entry.UncompressedSize64
		if *expanded > maxExpanded {
			return nil, ErrInvalidPackage
		}
		reader, openErr := entry.Open()
		if openErr != nil {
			return nil, ErrInvalidPackage
		}
		body, readErr := io.ReadAll(io.LimitReader(reader, maxPart+1))
		closeErr := reader.Close()
		if readErr != nil || closeErr != nil || len(body) > maxPart || uint64(len(body)) != entry.UncompressedSize64 {
			return nil, ErrInvalidPackage
		}
		if strings.HasSuffix(name, ".xml") || strings.HasSuffix(name, ".rels") {
			root, parseErr := parseXML(body)
			if parseErr != nil {
				return nil, ErrInvalidPackage
			}
			if want, ok := required[name]; ok {
				if root.Name != want {
					return nil, ErrInvalidPackage
				}
				delete(required, name)
			}
		}
		if snapshot && name == "[Content_Types].xml" {
			var canonical bytes.Buffer
			if err := writeSnapshotContentTypes(bytes.NewReader(body), &canonical); err != nil {
				return nil, ErrInvalidPackage
			}
			body = canonical.Bytes()
		}
		if snapshot && strings.HasPrefix(name, "xl/drawings/") && strings.HasSuffix(name, ".xml") {
			// Feishu assigns a fresh random six-character `descr` to every
			// picture on each export. It carries no document content, so bind
			// the drawing by its geometry and relationship instead.
			normalized, err := normalizeDrawingDescriptions(body)
			if err != nil {
				return nil, ErrInvalidPackage
			}
			body = normalized
		}
		parts = append(parts, partDigest{Name: name, SHA256: sum(body)})
		if snapshot && (name == "xl/styles.xml" || strings.HasPrefix(name, "xl/worksheets/") &&
			strings.HasSuffix(name, ".xml")) {
			snapshotParts[name] = body
		}
	}
	if len(required) != 0 {
		return nil, ErrInvalidPackage
	}
	if snapshot {
		canonical, err := normalizeEmbeddedStyleIndexes(snapshotParts)
		if err != nil {
			return nil, err
		}
		for i, part := range parts {
			if body, ok := canonical[part.Name]; ok {
				parts[i].SHA256 = sum(body)
			}
		}
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].Name < parts[j].Name })
	identity, err := json.Marshal(struct {
		Algorithm string
		Parts     []partDigest
	}{"feishu-embedded-xlsx-zip-v1", parts})
	return identity, err
}
