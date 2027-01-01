package chunker

import (
	"strings"
	"testing"
)

func TestSplitWithDiagnostics_LegacyStrategy_ReportsLegacyTier(t *testing.T) {
	// Splittable input so the validator accepts the legacy output cleanly.
	text := strings.Repeat("Hello world.\n\nNext paragraph here.\n\n", 50)
	cfg := SplitterConfig{ChunkSize: 200, ChunkOverlap: 20, Separators: []string{"\n\n", "\n"}, Strategy: StrategyLegacy}
	chunks, diag := SplitWithDiagnostics(text, cfg)
	if len(chunks) == 0 {
		t.Fatal("expected chunks")
	}
	if diag.SelectedTier != TierLegacy {
		t.Errorf("expected SelectedTier=legacy, got %s", diag.SelectedTier)
	}
	if len(diag.TierChain) != 1 || diag.TierChain[0] != TierLegacy {
		t.Errorf("expected single-tier chain [legacy], got %v", diag.TierChain)
	}
	if len(diag.Rejected) != 0 {
		t.Errorf("expected no rejections for splittable input, got %v", diag.Rejected)
	}
}

func TestSplitWithDiagnostics_AutoOnHeadingDoc_PicksHeading(t *testing.T) {
	doc := strings.Repeat("# Top\nintro paragraph here.\n\n## Section A\nbody A here.\n\n## Section B\nbody B here.\n\n## Section C\nbody C here.\n\n", 1)
	cfg := SplitterConfig{ChunkSize: 300, ChunkOverlap: 30, Strategy: StrategyAuto}
	_, diag := SplitWithDiagnostics(doc, cfg)
	if len(diag.TierChain) == 0 {
		t.Fatal("expected non-empty tier chain")
	}
	// Heading tier should be tried first for this doc.
	if diag.TierChain[0] != TierHeading {
		t.Errorf("expected heading tier first, got chain %v", diag.TierChain)
	}
}

func TestSplitWithDiagnostics_EmptyText(t *testing.T) {
	chunks, diag := SplitWithDiagnostics("", DefaultConfig())
	if chunks != nil {
		t.Errorf("expected nil chunks for empty text, got %v", chunks)
	}
	if diag == nil {
		t.Fatal("diag must never be nil")
	}
}

// TestSplit_AndDiagnostics_AgreeOnChunks ensures Split (no diagnostics)
// and SplitWithDiagnostics produce the same chunk set for a given input.
// They run independent loops as of the post-audit refactor — this test
// is the regression wall against them drifting.
func TestSplit_AndDiagnostics_AgreeOnChunks(t *testing.T) {
	text := "para one.\n\npara two.\n\npara three."
	cfg := SplitterConfig{ChunkSize: 100, ChunkOverlap: 10}
	a := Split(text, cfg)
	b, diag := SplitWithDiagnostics(text, cfg)
	if len(a) != len(b) {
		t.Fatalf("chunk count disagrees: Split=%d Diagnostics=%d", len(a), len(b))
	}
	for i := range a {
		if a[i].Content != b[i].Content || a[i].Start != b[i].Start || a[i].End != b[i].End {
			t.Errorf("chunk %d differs:\n  Split: %+v\n  Diag : %+v", i, a[i], b[i])
		}
	}
	if diag == nil {
		t.Error("diagnostics must not be nil")
	}
}

// TestSplitWithDiagnostics_ProfileSetForAuto verifies that auto-strategy
// returns the DocProfile that drove tier selection — required by the
// preview endpoint to avoid double-profiling.
func TestSplitWithDiagnostics_ProfileSetForAuto(t *testing.T) {
	doc := "# Top\nintro.\n\n## A\nbody A.\n\n## B\nbody B."
	_, diag := SplitWithDiagnostics(doc, SplitterConfig{ChunkSize: 200, Strategy: StrategyAuto})
	if diag.Profile == nil {
		t.Fatal("auto strategy must populate diag.Profile")
	}
	if diag.Profile.MdHeadingTotal == 0 {
		t.Errorf("profile should have detected headings, got %+v", diag.Profile)
	}
}

// TestSplitWithDiagnostics_ProfileNilForExplicit verifies the inverse:
// explicit strategies bypass profiling and leave Profile nil so the
// preview handler knows to materialize one if it needs stats.
func TestSplitWithDiagnostics_ProfileNilForExplicit(t *testing.T) {
	for _, strat := range []string{StrategyHeading, StrategyHeuristic, StrategyRecursive, StrategyLegacy} {
		t.Run(strat, func(t *testing.T) {
			_, diag := SplitWithDiagnostics("plain text", SplitterConfig{ChunkSize: 200, Strategy: strat})
			if diag.Profile != nil {
				t.Errorf("strategy %q should leave Profile nil, got %+v", strat, diag.Profile)
			}
		})
	}
}

func TestSplitParentChildWithDiagnostics_MatchesSplitParentChild(t *testing.T) {
	text := strings.Repeat("## Record\n"+strings.Repeat("A sufficiently long entry body. ", 10)+"\n\n", 12)
	parentCfg := SplitterConfig{ChunkSize: 300, ChunkOverlap: 30, Separators: []string{"\n\n", "\n"}, Strategy: StrategyHeading}
	childCfg := SplitterConfig{ChunkSize: 100, ChunkOverlap: 20, Separators: []string{"\n\n", "\n"}, Strategy: StrategyHeading}

	want := SplitParentChild(text, parentCfg, childCfg)
	got, diag := SplitParentChildWithDiagnostics(text, parentCfg, childCfg)

	if len(got.Parents) != len(want.Parents) || len(got.Children) != len(want.Children) {
		t.Fatalf("parent-child result differs: got %d parents/%d children, want %d parents/%d children",
			len(got.Parents), len(got.Children), len(want.Parents), len(want.Children))
	}
	for i := range want.Children {
		if got.Children[i] != want.Children[i] {
			t.Errorf("child %d differs:\n  got:  %+v\n  want: %+v", i, got.Children[i], want.Children[i])
		}
	}
	if diag == nil || diag.SelectedTier == "" {
		t.Fatal("expected diagnostics for parent split")
	}
}

func TestSplit_OversizedProtectedBlockKeepsHeadingTier(t *testing.T) {
	codeEntry := "  \"configuration_key\": \"configuration_value_for_endpoint\",\n"
	codeBlock := "```json\n{\n" + strings.Repeat(codeEntry, 24) + "  \"final\": true\n}\n```"
	latexTerm := "\\alpha_{i} + \\beta_{i} \\cdot x_{i}^{2} + \\gamma_{i} = "
	latexBlock := "$$\n" + strings.Repeat(latexTerm, 28) + "0\n$$"

	buildDoc := func(atomic string) string {
		para := strings.Repeat(
			"Service architecture documentation covering initialization, routing, and retries. ",
			4,
		)
		return "# Architecture Guide\n\n" +
			"## Section 1 Overview\n" + para + "\n\n" +
			"## Section 2 Networking\n" + para + "\n\n" +
			"## Section 3 Payload\nReference block:\n\n" + atomic + "\n\n" +
			"## Section 4 Metrics\n" + para + "\n\n" +
			"## Section 5 Rollback\n" + para + "\n"
	}

	cases := []struct {
		name     string
		doc      string
		strategy string
	}{
		{name: "fenced_code_auto", doc: buildDoc(codeBlock), strategy: StrategyAuto},
		{name: "fenced_code_heading", doc: buildDoc(codeBlock), strategy: StrategyHeading},
		{name: "latex_block_auto", doc: buildDoc(latexBlock), strategy: StrategyAuto},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := SplitterConfig{
				ChunkSize:    512,
				ChunkOverlap: 80,
				Separators:   []string{"\n\n", "\n", "。"},
				Strategy:     tc.strategy,
			}
			diagChunks, diag := SplitWithDiagnostics(tc.doc, cfg)
			directChunks := Split(tc.doc, cfg)

			if diag.SelectedTier != TierHeading {
				t.Fatalf("SelectedTier = %q, want %q (rejected=%+v)",
					diag.SelectedTier, TierHeading, diag.Rejected)
			}
			if len(diagChunks) != len(directChunks) {
				t.Fatalf("Split (%d) and SplitWithDiagnostics (%d) disagree on chunk count",
					len(directChunks), len(diagChunks))
			}

			docRunes := []rune(tc.doc)
			for i, dc := range diagChunks {
				if dc != directChunks[i] {
					t.Errorf("chunk %d differs between Split and SplitWithDiagnostics:\n  Split: %+v\n  Diag : %+v",
						i, directChunks[i], dc)
				}
				if dc.ContextHeader == "" {
					t.Errorf("chunk %d lost ContextHeader: %q", i, dc.Content)
				}
				if strings.Count(dc.Content, "## Section ") > 1 {
					t.Errorf("chunk %d merged across ## section boundary:\n%s", i, dc.Content)
				}
				if dc.End-dc.Start != len([]rune(dc.Content)) {
					t.Errorf("chunk %d span mismatch: End(%d)-Start(%d)=%d len=%d",
						i, dc.End, dc.Start, dc.End-dc.Start, len([]rune(dc.Content)))
				}
				if dc.Start >= 0 && dc.End <= len(docRunes) &&
					string(docRunes[dc.Start:dc.End]) != dc.Content {
					t.Errorf("chunk %d runes[Start:End] differs from Content", i)
				}
			}
		})
	}
}

func TestSplit_OversizedProtectedBlockPrefersHeadingOverHeuristic(t *testing.T) {
	codeEntry := "  \"k\": \"long_config_value_entry_for_testing\",\n"
	codeBlock := "```json\n{\n" + strings.Repeat(codeEntry, 26) + "  \"done\": true\n}\n```"
	para := strings.Repeat("Detailed operational instructions for cluster failover and validation. ", 5)
	doc := "# System Manual\n\n" +
		"## Chapter 1 Overview\n第1章 概述说明。\n" + para + "\n\n" +
		"## Chapter 2 Network\n第2章 网络规划。\n" + para + "\n\n" +
		"## Chapter 3 Config\n第3章 配置模板。\n" + codeBlock + "\n\n" +
		"## Chapter 4 Alerts\n第4章 告警策略。\n" + para + "\n\n" +
		"## Chapter 5 Recovery\n第5章 应急恢复。\n" + para + "\n"

	cfg := SplitterConfig{
		ChunkSize:    512,
		ChunkOverlap: 80,
		Separators:   []string{"\n\n", "\n", "。"},
		Strategy:     StrategyAuto,
	}
	chunks, diag := SplitWithDiagnostics(doc, cfg)
	if len(diag.TierChain) != 3 ||
		diag.TierChain[0] != TierHeading ||
		diag.TierChain[1] != TierHeuristic ||
		diag.TierChain[2] != TierLegacy {
		t.Fatalf("expected [heading heuristic legacy] chain, got %v", diag.TierChain)
	}
	if diag.SelectedTier != TierHeading {
		t.Fatalf("SelectedTier = %q, want %q (rejected=%+v)",
			diag.SelectedTier, TierHeading, diag.Rejected)
	}
	if len(chunks) == 0 {
		t.Fatal("expected chunks")
	}
	for i, c := range chunks {
		if c.ContextHeader == "" {
			t.Errorf("chunk %d missing ContextHeader", i)
		}
	}
}

func TestSplit_OversizedProtectedBlockKeepsHeuristicTier(t *testing.T) {
	codeEntry := "  \"key\": \"value_for_heuristic_tier_check\",\n"
	codeBlock := "```json\n{\n" + strings.Repeat(codeEntry, 26) + "  \"ok\": true\n}\n```"
	zhPara := strings.Repeat("本章节详细说明多节点部署下的配置加载流程、健康检查与异常降级治理方案。", 4)
	doc := "第1章 架构概述\n" + zhPara + "\n\n" +
		"第2章 网络配置\n" + zhPara + "\n\n" +
		"第3章 参数样例\n配置如下：\n\n" + codeBlock + "\n\n" +
		"第4章 监控告警\n" + zhPara + "\n\n" +
		"第5章 故障排查\n" + zhPara + "\n"

	cfg := SplitterConfig{
		ChunkSize:    512,
		ChunkOverlap: 80,
		Separators:   []string{"\n\n", "\n", "。"},
		Strategy:     StrategyAuto,
	}
	diagChunks, diag := SplitWithDiagnostics(doc, cfg)
	directChunks := Split(doc, cfg)

	if len(diag.TierChain) < 2 || diag.TierChain[0] != TierHeuristic {
		t.Fatalf("expected heuristic tier first, got chain %v", diag.TierChain)
	}
	if diag.SelectedTier != TierHeuristic {
		t.Fatalf("SelectedTier = %q, want %q (rejected=%+v)",
			diag.SelectedTier, TierHeuristic, diag.Rejected)
	}
	if len(diagChunks) != len(directChunks) {
		t.Fatalf("Split (%d) and SplitWithDiagnostics (%d) disagree",
			len(directChunks), len(diagChunks))
	}
}

func TestSplitParentChild_OversizedProtectedBlockPreservesChildBreadcrumbs(t *testing.T) {
	codeEntry := "  \"child_key\": \"value_entry_exceeding_2x_384\",\n"
	codeBlock := "```json\n{\n" + strings.Repeat(codeEntry, 24) + "  \"done\": true\n}\n```"
	subPara := "Operational runbook procedure covering pre-flight checks, " +
		"lock acquisition, and replica lag inspection during scheduled windows."
	doc := "# Operations Manual\n\n" +
		"## Chapter 1 Cluster Maintenance\n" +
		"### 1.1 Drain Procedure\n" + subPara + "\n\n" +
		"### 1.2 Static Manifest Template\nApply this JSON template:\n\n" + codeBlock + "\n\n" +
		"### 1.3 Health Verification\n" + subPara + "\n\n" +
		"### 1.4 Rejoin Checklist\n" + subPara + "\n"

	base := NormalizeSplitterConfig(SplitterConfig{
		ChunkSize:    512,
		ChunkOverlap: 80,
		Separators:   []string{"\n\n", "\n", "。"},
		Strategy:     StrategyAuto,
	})
	parentCfg, childCfg := DeriveParentChildConfigs(base, 4096, 384)

	res, diag := SplitParentChildWithDiagnostics(doc, parentCfg, childCfg)
	direct := SplitParentChild(doc, parentCfg, childCfg)
	if diag == nil || diag.SelectedTier != TierHeading {
		t.Fatalf("expected parent tier heading, got %+v", diag)
	}
	if len(res.Children) != len(direct.Children) || len(res.Children) == 0 {
		t.Fatalf("children count mismatch or empty: diag=%d direct=%d",
			len(res.Children), len(direct.Children))
	}

	subBreadcrumbs := 0
	for _, c := range res.Children {
		if strings.Contains(c.ContextHeader, "### ") {
			subBreadcrumbs++
		}
	}
	if subBreadcrumbs == 0 {
		t.Fatalf("expected child chunks to preserve ### sub-heading breadcrumbs "+
			"despite >2x child atomic code block; headers=%q", firstHeader(res.Children))
	}
}

func TestSplit_NonOversizeRejectionStillFallsBackToLegacy(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 10; i++ {
		b.WriteString("# Topic ")
		b.WriteByte('0' + byte(i%10))
		b.WriteString("\nshort body.\n\n")
	}
	doc := b.String()
	cfg := SplitterConfig{
		ChunkSize:    512,
		ChunkOverlap: 0,
		Separators:   []string{"\n\n", "\n", "。"},
		Strategy:     StrategyHeading,
	}

	diagChunks, diag := SplitWithDiagnostics(doc, cfg)
	directChunks := Split(doc, cfg)
	if diag.SelectedTier != TierLegacy {
		t.Fatalf("SelectedTier = %q, want %q", diag.SelectedTier, TierLegacy)
	}
	if len(diag.Rejected) == 0 || diag.Rejected[0].Reason != "too many tiny chunks" {
		t.Fatalf("expected rejection 'too many tiny chunks', got %+v", diag.Rejected)
	}
	if len(diagChunks) != len(directChunks) {
		t.Fatalf("Split (%d) and SplitWithDiagnostics (%d) disagree",
			len(directChunks), len(diagChunks))
	}

	// Verify betterOversizeCandidate selection rules directly.
	oversize100 := ValidationResult{Reason: reasonChunkExceeds2x, maxLen: 100}
	oversize900 := ValidationResult{Reason: reasonChunkExceeds2x, maxLen: 900}
	oversize1200 := ValidationResult{Reason: reasonChunkExceeds2x, maxLen: 1200}
	tinyErr := ValidationResult{Reason: "too many tiny chunks", maxLen: 100}

	if betterOversizeCandidate(TierLegacy, oversize100, false, 0) {
		t.Error("TierLegacy should never be recorded as a non-legacy oversize candidate")
	}
	if betterOversizeCandidate(TierHeading, tinyErr, false, 0) {
		t.Error("non-2x rejection reason must not qualify as oversize candidate")
	}
	if !betterOversizeCandidate(TierHeading, oversize1200, false, 0) {
		t.Error("first 2x candidate should be accepted")
	}
	if betterOversizeCandidate(TierHeuristic, oversize1200, true, 1200) {
		t.Error("equal maxLen should keep earlier higher-priority tier")
	}
	if !betterOversizeCandidate(TierHeuristic, oversize900, true, 1200) {
		t.Error("strictly smaller maxLen should replace worse candidate")
	}
}
