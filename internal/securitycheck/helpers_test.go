package securitycheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

type parsedGoFile struct {
	relPath string
	fset    *token.FileSet
	file    *ast.File
	src     string
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to locate test file via runtime.Caller")
	}
	dir := filepath.Dir(thisFile)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not locate go.mod above %s", thisFile)
		}
		dir = parent
	}
}

func parseGoTree(t *testing.T, relDir string) []parsedGoFile {
	t.Helper()
	root := repoRoot(t)
	start := filepath.Join(root, relDir)
	fset := token.NewFileSet()
	var files []parsedGoFile

	err := filepath.WalkDir(start, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		parsed, parseErr := parser.ParseFile(fset, path, raw, parser.ParseComments)
		if parseErr != nil {
			return parseErr
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		files = append(files, parsedGoFile{
			relPath: filepath.ToSlash(rel),
			fset:    fset,
			file:    parsed,
			src:     string(raw),
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", relDir, err)
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].relPath < files[j].relPath
	})
	return files
}

// assertRatchetedViolations enforces a strict one-way security debt ratchet:
//   - Any violation in a file not listed in baseline fails immediately.
//   - Any file whose violation count exceeds baseline fails immediately.
//   - Any baseline entry whose violations have dropped to 0 fails so the stale
//     exception is removed and the fix can never regress.
func assertRatchetedViolations(
	t *testing.T,
	ruleName string,
	guidance string,
	found map[string][]string,
	baseline map[string]int,
) {
	t.Helper()

	var allFiles []string
	seen := make(map[string]struct{}, len(found)+len(baseline))
	for f := range found {
		seen[f] = struct{}{}
		allFiles = append(allFiles, f)
	}
	for f := range baseline {
		if _, ok := seen[f]; !ok {
			allFiles = append(allFiles, f)
		}
	}
	sort.Strings(allFiles)

	for _, relPath := range allFiles {
		hits := found[relPath]
		allowed := baseline[relPath]
		switch {
		case len(hits) > allowed:
			t.Errorf(
				"[%s] %s has %d violation(s), exceeding baseline %d.\n  Fix: %s\n  Sites:\n    - %s",
				ruleName, relPath, len(hits), allowed, guidance, strings.Join(hits, "\n    - "),
			)
		case allowed > 0 && len(hits) == 0:
			t.Errorf(
				"[%s] %s has 0 violations (baseline was %d): remove it from the debt baseline to lock in the fix",
				ruleName, relPath, allowed,
			)
		}
	}
}

func importAliases(f *ast.File, targetImport string) map[string]bool {
	aliases := map[string]bool{}
	for _, imp := range f.Imports {
		pathVal := strings.Trim(imp.Path.Value, `"`)
		if pathVal != targetImport {
			continue
		}
		if imp.Name != nil {
			aliases[imp.Name.Name] = true
		} else {
			parts := strings.Split(pathVal, "/")
			aliases[parts[len(parts)-1]] = true
		}
	}
	return aliases
}
