package gitlab

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestParseConfigCollapsesDirectories(t *testing.T) {
	cfg, err := parseConfig(&types.DataSourceConfig{Settings: map[string]interface{}{
		"projects": []interface{}{map[string]interface{}{
			"project_id": "team/docs", "ref": "main",
			"paths": []interface{}{"docs/guide", "docs", "docs"},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Projects) != 1 || len(cfg.Projects[0].Paths) != 1 || cfg.Projects[0].Paths[0] != "docs" {
		t.Fatalf("unexpected config: %#v", cfg)
	}
}

func TestParseConfigRootMeansWholeProject(t *testing.T) {
	cfg, err := parseConfig(&types.DataSourceConfig{Settings: map[string]interface{}{
		"projects": []interface{}{map[string]interface{}{"project_id": "42", "paths": []interface{}{"/"}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Projects[0].Paths) != 0 {
		t.Fatalf("root path must collapse to whole project: %#v", cfg.Projects[0].Paths)
	}
}

func TestNormalizePathRejectsTraversal(t *testing.T) {
	if _, err := normalizePath("docs/../secrets"); err == nil {
		t.Fatal("expected traversal rejection")
	}
}

func TestKnowledgeRelativePathPreservesRepositoryTreeBelowProjectAndBranch(t *testing.T) {
	got := knowledgeRelativePath("knowledge", "feature/login", "docs/guide/install.md")
	if got != "knowledge-feature-login/docs/guide/install.md" {
		t.Fatalf("knowledge relative path = %q", got)
	}
}

func TestParseConfigKeys(t *testing.T) {
	cfg, err := parseConfig(&types.DataSourceConfig{Settings: map[string]interface{}{
		"projects": []interface{}{map[string]interface{}{
			"project_id": "1", "path_types": map[string]interface{}{"tables": "config"},
			"config_keys": map[string]interface{}{
				"tables/a.xlsx": map[string]interface{}{"突破模板": []interface{}{"模板id", "突破等级"}},
			},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Projects[0].ConfigKeys["tables/a.xlsx"]["突破模板"]
	if len(got) != 2 || got[0] != "模板id" || got[1] != "突破等级" {
		t.Fatalf("config keys = %#v", got)
	}
	for name, raw := range map[string]any{
		"not object":      []interface{}{"tables/a.xlsx"},
		"empty path":      map[string]any{"": map[string]any{"Sheet": []interface{}{"ID"}}},
		"empty sheet map": map[string]any{"tables/a.xlsx": map[string]any{}},
		"empty columns":   map[string]any{"tables/a.xlsx": map[string]any{"Sheet": []interface{}{}}},
		"blank column":    map[string]any{"tables/a.xlsx": map[string]any{"Sheet": []interface{}{" "}}},
		"dup column":      map[string]any{"tables/a.xlsx": map[string]any{"Sheet": []interface{}{"ID", "ID"}}},
		"traversal path":  map[string]any{"../escape.xlsx": map[string]any{"Sheet": []interface{}{"ID"}}},
	} {
		if _, err := parseConfigKeys(raw); err == nil {
			t.Fatalf("%s: expected rejection", name)
		}
	}
}

func TestDocumentTypeUsesNearestAncestor(t *testing.T) {
	kinds, err := parsePathTypes(map[string]any{"": "requirement", "tables": "config", "tables/a.xlsx": "requirement"})
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]documentType{"tables/a.xlsx": "requirement", "tables/b.xlsx": "config", "tables_backup/a.xlsx": "requirement"} {
		if got := resolveDocumentType(kinds, file); got != want {
			t.Fatalf("%s: got %q, want %q", file, got, want)
		}
	}
	for _, raw := range []any{map[string]any{"../escape": "config"}, map[string]any{"tables": "diff"}, []any{"config"}} {
		if _, err := parsePathTypes(raw); err == nil {
			t.Fatalf("expected rejection: %v", raw)
		}
	}
}
