package utils

import (
	"sort"
	"strings"
)

// supportedImportFileExtensions is the single source of truth for extensions
// accepted by every knowledge import path: direct upload, file-URL download,
// the worker's post-download re-check and data source connectors. Keeping one
// set avoids the drift that let direct upload accept xlsx while URL import
// rejected it (#2447). Locally registered parser formats are checked against
// this set by docparser's contract test to prevent advertised-but-rejected
// formats (#4598).
var supportedImportFileExtensions = map[string]struct{}{
	"pdf": {}, "txt": {}, "docx": {}, "doc": {}, "wps": {}, "epub": {},
	"docm": {}, "odt": {}, "rtf": {},
	"html": {}, "htm": {}, "mhtml": {}, "md": {}, "markdown": {},
	"xmind": {},
	"png":   {}, "jpg": {}, "jpeg": {}, "gif": {},
	"bmp": {}, "tiff": {}, "webp": {},
	"csv": {}, "xlsx": {}, "xls": {}, "et": {}, "pptx": {}, "ppt": {}, "dps": {}, "json": {},
	"xlsm": {}, "ods": {}, "pptm": {}, "odp": {},
	"mp3": {}, "wav": {}, "m4a": {}, "flac": {}, "ogg": {},
}

// NormalizeImportExtension lowercases an extension and strips surrounding
// whitespace and one leading dot, so callers can pass "xlsx", ".XLSX" or a
// raw user-supplied file_type.
func NormalizeImportExtension(ext string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
}

// IsSupportedImportExtension reports whether a bare extension can be imported.
func IsSupportedImportExtension(ext string) bool {
	ext = NormalizeImportExtension(ext)
	if ext == "" {
		return false
	}
	_, ok := supportedImportFileExtensions[ext]
	return ok
}

// SupportedImportExtensions returns a sorted copy of the supported extensions.
func SupportedImportExtensions() []string {
	out := make([]string, 0, len(supportedImportFileExtensions))
	for ext := range supportedImportFileExtensions {
		out = append(out, ext)
	}
	sort.Strings(out)
	return out
}

// ImportExtensionGroup is a user-facing grouping of the supported extensions.
// The keys are stable identifiers that the UI localises.
type ImportExtensionGroup struct {
	Key        string   `json:"key"`
	Extensions []string `json:"extensions"`
}

// importExtensionGroups partitions supportedImportFileExtensions so a picker can
// offer every accepted format without the user having to type (or guess) them.
// Every extension in the map must appear in exactly one group.
var importExtensionGroups = []ImportExtensionGroup{
	{Key: "document", Extensions: []string{
		"pdf", "docx", "doc", "docm", "wps", "odt", "rtf", "epub",
		"xmind", "md", "markdown", "txt", "html", "htm", "mhtml",
	}},
	{Key: "spreadsheet", Extensions: []string{"xlsx", "xls", "xlsm", "et", "ods", "csv", "json"}},
	{Key: "presentation", Extensions: []string{"pptx", "ppt", "pptm", "dps", "odp"}},
	{Key: "image", Extensions: []string{"png", "jpg", "jpeg", "gif", "bmp", "tiff", "webp"}},
	{Key: "audio", Extensions: []string{"mp3", "wav", "m4a", "flac", "ogg"}},
}

// SupportedImportExtensionGroups returns the grouped extensions in display order.
func SupportedImportExtensionGroups() []ImportExtensionGroup {
	out := make([]ImportExtensionGroup, 0, len(importExtensionGroups))
	for _, group := range importExtensionGroups {
		out = append(out, ImportExtensionGroup{
			Key:        group.Key,
			Extensions: append([]string(nil), group.Extensions...),
		})
	}
	return out
}
