package utils

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// LocalStorageBaseDir is the shared root of the legacy local file driver.
func LocalStorageBaseDir() string {
	if root := strings.TrimSpace(os.Getenv("LOCAL_STORAGE_BASE_DIR")); root != "" {
		return root
	}
	return "/data/files"
}

// IsLocalKnowledgeOriginal accepts only the local uploader's canonical
// tenant/document/filename layout, including its old absolute spelling.
// A tenant number elsewhere in an object key is not ownership evidence.
func IsLocalKnowledgeOriginal(physical string, tenantID uint64) bool {
	owner, aliases := LocalKnowledgeOriginalAliases(physical)
	if owner == 0 || owner != tenantID {
		return false
	}
	return physical == aliases[0] || physical == aliases[1]
}

// LocalKnowledgeOriginalAliases returns exact lookup candidates for the local
// storage spellings that can address an original. Less precise spellings
// are used for protection only, never to establish a document binding.
func LocalKnowledgeOriginalAliases(physical string) (uint64, []string) {
	physical = strings.TrimSpace(physical)
	// The local driver also opens older single-slash storage spellings.
	if wrapped, ok := strings.CutPrefix(physical, "storage:"); ok {
		_, inner, found := strings.Cut(strings.TrimLeft(wrapped, "/"), "/")
		if !found {
			return 0, nil
		}
		physical = inner
	}
	root, err := filepath.Abs(LocalStorageBaseDir())
	if err != nil || strings.ContainsAny(physical, "\\?#%\x00\r\n\t") {
		return 0, nil
	}
	var relative string
	switch {
	case strings.HasPrefix(physical, "local:"):
		relative = strings.TrimLeft(strings.TrimPrefix(physical, "local:"), "/")
	case filepath.IsAbs(physical):
		safe, err := SafePathUnderBase(root, physical)
		if err != nil {
			return 0, nil
		}
		relative, err = filepath.Rel(root, safe)
		if err != nil {
			return 0, nil
		}
		// A configured local backend may place its files below the global
		// root. Recognize that suffix only to veto non-scoped access.
		if parts := strings.Split(filepath.ToSlash(relative), "/"); len(parts) > 3 {
			relative = strings.Join(parts[len(parts)-3:], "/")
		}
	default:
		if strings.Contains(physical, ":") {
			return 0, nil
		}
		basePrefix := strings.Trim(filepath.ToSlash(root), "/") + "/"
		relative = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(physical)), basePrefix)
	}
	relative = filepath.ToSlash(filepath.Clean(filepath.FromSlash(relative)))
	parts := strings.Split(relative, "/")
	if len(parts) != 3 || parts[1] == "exports" || strings.Contains(relative, "..") {
		return 0, nil
	}
	owner, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil || owner == 0 || strconv.FormatUint(owner, 10) != parts[0] {
		return 0, nil
	}
	return owner, []string{"local://" + relative, filepath.Join(root, filepath.FromSlash(relative))}
}
