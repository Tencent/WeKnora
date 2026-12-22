package chunker

import (
	"strings"
	"testing"
)

func TestMergeBreadcrumbsReplacesSiblingHeading(t *testing.T) {
	parent := "### 3.2 基金净值表现\n#### 3.2.1 本报告期"
	cases := []struct {
		name, child, want string
	}{
		{"new sibling heading", "#### 3.2.2 自基金合同生效以来", "### 3.2 基金净值表现\n#### 3.2.2 自基金合同生效以来"},
		{"inherited full path", "### 3.2 基金净值表现\n#### 3.2.1 本报告期", parent},
		{"inherited parent suffix", "#### 3.2.1 本报告期", parent},
		{"child path repeats ancestor", "### 3.2 基金净值表现\n#### 3.2.2 自基金合同生效以来", "### 3.2 基金净值表现\n#### 3.2.2 自基金合同生效以来"},
		{"new ancestor drops descendants", "### 3.3 其他", "### 3.3 其他"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mergeBreadcrumbs(parent, tc.child); got != tc.want {
				t.Fatalf("mergeBreadcrumbs() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParentChildBreadcrumbCrossesSiblingHeading(t *testing.T) {
	text := "# 基金报告\n## 3 目录\n### 3.2 基金净值表现\n#### 3.2.1 本报告期\n" +
		strings.Repeat("本期净值增长率数据。", 24) + "\n\n" +
		"#### 3.2.2 自基金合同生效以来\n" +
		strings.Repeat("自基金合同生效以来净值走势说明。", 8) + "\n\n" +
		"![净值走势图](chart.webp)\n"
	parentCfg := SplitterConfig{ChunkSize: 400, ChunkOverlap: 20, Strategy: StrategyAuto}
	parentCfg, childCfg := DeriveParentChildConfigs(parentCfg, 400, 80)
	result := SplitParentChild(text, parentCfg, childCfg)
	if len(result.Children) == 0 {
		t.Fatal("expected children")
	}
	foundImage := false
	for _, child := range result.Children {
		if !strings.Contains(child.Content, "chart.webp") {
			continue
		}
		foundImage = true
		if strings.Contains(child.ContextHeader, "3.2.1") {
			t.Fatalf("image child kept stale heading: %q", child.ContextHeader)
		}
		if !strings.Contains(child.ContextHeader, "3.2.2") {
			t.Fatalf("image child missing active heading: %q", child.ContextHeader)
		}
	}
	if !foundImage {
		t.Fatal("image child was not produced; check fixture sizing")
	}
}
