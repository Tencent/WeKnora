package chunker

import (
	"strconv"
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
	text := "# 基金报告\n## 3 目录\n" +
		"### 3.1 基金概况\n" + strings.Repeat("基金概况说明。", 8) + "\n\n" +
		"### 3.2 基金净值表现\n" +
		"#### 3.2.1 本报告期\n" +
		strings.Repeat("本期净值增长率数据。", 12) + "\n\n" +
		strings.Repeat("本期净值增长率数据。", 12) + "\n\n" +
		strings.Repeat("本期净值增长率数据。", 12) + "\n\n" +
		strings.Repeat("本期净值增长率数据。", 12) + "\n\n" +
		strings.Repeat("本期净值增长率数据。", 12) + "\n\n" +
		"#### 3.2.2 自基金合同生效以来\n" +
		"![净值走势图](chart.webp)\n" +
		"本图展示基金合同生效以来的累计净值走势与同期业绩比较基准。\n\n" +
		"### 3.3 其他说明\n" + strings.Repeat("其他说明内容。", 8) + "\n"
	parentCfg := SplitterConfig{ChunkSize: 400, ChunkOverlap: 20, Strategy: StrategyAuto}
	parentCfg, childCfg := DeriveParentChildConfigs(parentCfg, 400, 80)
	parents := Split(text, parentCfg)
	crossing := false
	for _, parent := range parents {
		if strings.Contains(parent.ContextHeader, "#### 3.2.1") && strings.Contains(parent.Content, "#### 3.2.2") {
			crossing = true
			break
		}
	}
	if !crossing {
		t.Fatal("fixture did not produce a parent that starts in 3.2.1 and crosses into 3.2.2")
	}
	result := SplitParentChild(text, parentCfg, childCfg)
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
		if !strings.Contains(child.ContextHeader, "### 3.2 基金净值表现") {
			t.Fatalf("image child missing ancestor heading: %q", child.ContextHeader)
		}
	}
	if !foundImage {
		t.Fatal("image child was not produced; check fixture sizing")
	}
}

func TestParentChildBreadcrumbIgnoresHeadingBeyondChildOverlap(t *testing.T) {
	para := strings.Repeat("本期净值增长率数据表明基金表现稳定。", 7)
	text := "# 基金报告\n## 3 目录\n" +
		"### 3.1 基金概况\n" + strings.Repeat("基金概况说明。", 8) + "\n\n" +
		"### 3.2 基金净值表现\n" +
		"#### 3.2.1 本报告期\n" +
		strings.Repeat(para+"\n\n", 3) +
		"#### 3.2.2 自基金合同生效以来\n" +
		strings.Repeat("本图展示基金合同生效以来的累计净值走势与同期业绩比较基准。", 6) + "\n\n" +
		"### 3.3 其他说明\n" + strings.Repeat("其他说明内容。", 8) + "\n"
	parentCfg := SplitterConfig{ChunkSize: 400, ChunkOverlap: 20, Strategy: StrategyAuto}
	parentCfg, childCfg := DeriveParentChildConfigs(parentCfg, 400, 384)
	found := false
	for _, child := range SplitParentChild(text, parentCfg, childCfg).Children {
		offset := strings.Index(child.Content, "#### 3.2.2")
		if offset <= childCfg.ChunkOverlap {
			continue
		}
		found = true
		if !strings.Contains(child.ContextHeader, "#### 3.2.1 本报告期") {
			t.Fatalf("child starting in 3.2.1 lost its heading: %q", child.ContextHeader)
		}
		if strings.Contains(child.ContextHeader, "3.2.2") {
			t.Fatalf("child starting in 3.2.1 was labelled with later heading: %q", child.ContextHeader)
		}
	}
	if !found {
		t.Fatal("fixture did not produce a child crossing deeply into 3.2.2; check fixture sizing")
	}
}

func TestParentChildBreadcrumbPreservesMergedChildPath(t *testing.T) {
	var doc strings.Builder
	doc.WriteString("# 常见问题\n\n")
	for i := 1; i <= 10; i++ {
		doc.WriteString("## 问题" + strconv.Itoa(i) + "\n")
		doc.WriteString(strings.Repeat("这是该问题的具体说明与排查步骤。", 7) + "\n\n")
	}
	parentCfg := SplitterConfig{ChunkSize: 4096, ChunkOverlap: 20, Strategy: StrategyAuto}
	parentCfg, childCfg := DeriveParentChildConfigs(parentCfg, 4096, 384)
	found := false
	for _, child := range SplitParentChild(doc.String(), parentCfg, childCfg).Children {
		if !strings.Contains(child.Content, "问题3") || !strings.Contains(child.Content, "问题4") {
			continue
		}
		found = true
		if strings.Contains(child.ContextHeader, "## 问题3") {
			t.Fatalf("merged child kept only the first section heading: %q", child.ContextHeader)
		}
		if strings.Contains(child.ContextHeader, "## 问题4") {
			t.Fatalf("merged child labelled with a later section heading: %q", child.ContextHeader)
		}
		if !strings.Contains(child.ContextHeader, "# 常见问题") {
			t.Fatalf("merged child lost its own path: %q", child.ContextHeader)
		}
	}
	if !found {
		t.Fatal("fixture did not produce a child containing both 问题3 and 问题4; check fixture sizing")
	}
}
