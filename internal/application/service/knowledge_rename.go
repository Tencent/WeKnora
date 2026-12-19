package service

import (
	"path/filepath"
	"strings"
	"unicode/utf8"

	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// maxKnowledgeNameLength matches the VARCHAR(255) title and file_name columns.
const maxKnowledgeNameLength = 255

// normalizeKnowledgeTitle validates a new title for a document. It applies the
// same input checks as an upload's file name, trims surrounding whitespace, and
// makes sure the title and the file name derived from it fit their columns.
// Documents backed by a file name also reject path separators, since that name
// is used for downloads.
func normalizeKnowledgeTitle(record *types.Knowledge, raw string) (string, error) {
	title, ok := secutils.ValidateInput(raw)
	if !ok {
		return "", werrors.NewValidationError("title contains invalid characters")
	}
	if title == "" {
		return "", werrors.NewValidationError("title cannot be empty")
	}
	if knowledgeHasFileName(record) && strings.ContainsAny(title, `/\`) {
		return "", werrors.NewValidationError("title cannot contain / or \\")
	}
	if utf8.RuneCountInString(title) > maxKnowledgeNameLength ||
		utf8.RuneCountInString(renamedKnowledgeFileName(record, title)) > maxKnowledgeNameLength {
		return "", werrors.NewValidationError("title is too long")
	}
	return title, nil
}

// knowledgeHasFileName reports whether the document's display name comes from
// its file name, so a rename has to update file_name as well as title.
func knowledgeHasFileName(record *types.Knowledge) bool {
	return record.Type == types.KnowledgeTypeManual || record.FileName != ""
}

// renamedKnowledgeFileName returns the file name that goes with a new title.
// The document list shows file_name, so renaming only the title would not be
// visible. The original extension is kept because file_type, the preview and
// downloads depend on it; manual documents keep their .md name. Documents
// without a file name (for example URL imports) keep it empty.
func renamedKnowledgeFileName(record *types.Knowledge, title string) string {
	if record.Type == types.KnowledgeTypeManual {
		return ensureManualFileName(title)
	}
	if record.FileName == "" {
		return ""
	}
	ext := filepath.Ext(record.FileName)
	if ext == "" || strings.EqualFold(filepath.Ext(title), ext) {
		return title
	}
	return title + ext
}
