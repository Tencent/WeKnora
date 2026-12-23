package tools

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestShouldOmitRawToolOutput(t *testing.T) {
	if !ShouldOmitRawToolOutput(ToolReadDocument, map[string]interface{}{"display_type": "knowledge_chunks_list"}) {
		t.Fatal("structured read_document output should be omitted")
	}
	if !ShouldOmitRawToolOutput(LegacyToolGrepChunks, map[string]interface{}{"display_type": "grep_results"}) {
		t.Fatal("structured grep output should be omitted")
	}
	if ShouldOmitRawToolOutput("custom_tool", nil) {
		t.Fatal("unknown tools should keep raw output by default")
	}
}

func TestBrowserScreenshotStorageKeepsOneImageWithoutMutatingLiveResult(t *testing.T) {
	result := &types.ToolResult{
		Success: true, Output: `{"width":1}`,
		Data:   map[string]interface{}{"image_base64": "YQ==", "format": "png"},
		Images: []string{"data:image/png;base64,YQ=="},
	}
	steps := []types.AgentStep{{ToolCalls: []types.ToolCall{{Name: "local_browser", Result: result}}}}
	stored := SanitizeAgentStepsForStorage(steps)[0].ToolCalls[0].Result
	if len(stored.Images) != 0 || stored.Data["image_base64"] != "YQ==" || len(result.Images) != 1 {
		t.Fatalf("screenshot storage must retain card data and preserve live model images: %#v", stored)
	}
	client := SanitizeToolResultForClient("local_browser", stored)
	if client["image_base64"] != "YQ==" ||
		strings.Contains(CompactToolOutputForHistory("local_browser", stored), "YQ==") {
		t.Fatal("history must show the image in the card without sending base64 as model text")
	}
}

func TestSanitizeToolDataForPersist_knowledgeChunksList(t *testing.T) {
	data := map[string]interface{}{
		"display_type":    "knowledge_chunks_list",
		"knowledge_title": "sample.pdf",
		"fetched_chunks":  50,
		"total_chunks":    282,
		"chunks":          []map[string]interface{}{{"content": "secret"}},
	}
	out := SanitizeToolDataForPersist(ToolReadDocument, data)
	if _, ok := out["chunks"]; ok {
		t.Fatal("chunk bodies should be stripped from persisted tool data")
	}
	if out["fetched_chunks"] != 50 {
		t.Fatalf("summary fields should be kept, got %#v", out["fetched_chunks"])
	}
}

func TestSanitizeAgentStepsForStorage_stripsLargeOutput(t *testing.T) {
	steps := []types.AgentStep{{
		Iteration: 1,
		ToolCalls: []types.ToolCall{{
			ID:   "call-1",
			Name: ToolReadDocument,
			Result: &types.ToolResult{
				Success: true,
				Output:  strings.Repeat("x", 10000),
				Data: map[string]interface{}{
					"display_type":    "knowledge_chunks_list",
					"knowledge_title": "sample.pdf",
					"fetched_chunks":  50,
					"total_chunks":    282,
					"chunks":          []map[string]interface{}{{"content": "body"}},
				},
			},
		}},
	}}

	sanitized := SanitizeAgentStepsForStorage(steps)
	result := sanitized[0].ToolCalls[0].Result
	if len(result.Output) >= 10000 {
		t.Fatal("persisted output should be compacted")
	}
	if !strings.Contains(result.Output, "content omitted from history") {
		t.Fatalf("unexpected compact output: %q", result.Output)
	}
	if _, ok := result.Data["chunks"]; ok {
		t.Fatal("chunk bodies should be removed from persisted data")
	}
}

func TestSanitizeToolResultForClient_omitsOutput(t *testing.T) {
	meta := SanitizeToolResultForClient(ToolReadDocument, &types.ToolResult{
		Success: true,
		Output:  "<knowledge_chunks>very large</knowledge_chunks>",
		Data: map[string]interface{}{
			"display_type":    "knowledge_chunks_list",
			"knowledge_title": "sample.pdf",
			"fetched_chunks":  1,
			"total_chunks":    1,
		},
	})
	if _, ok := meta["output"]; ok {
		t.Fatal("raw output should not be sent to client metadata")
	}
	if meta["fetched_chunks"] != 1 {
		t.Fatalf("summary metadata should remain, got %#v", meta["fetched_chunks"])
	}
}

func TestSandboxToolPersistenceStripsDuplicatePayloadsAndCompactsHistory(t *testing.T) {
	rawOutput := strings.Repeat("shell output ", 1000)
	steps := []types.AgentStep{{
		ToolCalls: []types.ToolCall{{
			Name: ToolShellExec,
			Result: &types.ToolResult{
				Success: true,
				Output:  rawOutput,
				Data: map[string]interface{}{
					"stdout":                strings.Repeat("x", 10000),
					"stderr":                strings.Repeat("y", 10000),
					"content":               strings.Repeat("z", 10000),
					"content_base64":        strings.Repeat("A", 10000),
					"exit_code":             0,
					"stdout_original_bytes": 10000,
					"stdout_truncated":      true,
				},
			},
		}},
	}}

	sanitized := SanitizeAgentStepsForStorage(steps)
	result := sanitized[0].ToolCalls[0].Result

	assert := func(condition bool, message string) {
		t.Helper()
		if !condition {
			t.Fatal(message)
		}
	}
	assert(len(result.Output) <= historicalSandboxOutputChars, "persisted shell output must be capped")
	assert(strings.Contains(result.Output, "shell output"),
		"persisted output must keep the stream, not a one-line omit")
	stdout, _ := result.Data["stdout"].(string)
	stderr, _ := result.Data["stderr"].(string)
	assert(stdout != "" && len(stdout) <= historicalSandboxOutputChars, "stdout should be kept and capped")
	assert(stderr != "" && len(stderr) <= historicalSandboxOutputChars, "stderr should be kept and capped")
	for _, key := range []string{"content", "content_base64"} {
		_, exists := result.Data[key]
		assert(!exists, key+" should be stripped")
	}
	assert(result.Data["exit_code"] == 0, "exit metadata should remain")
	assert(len(CompactToolOutputForHistory(ToolShellExec, steps[0].ToolCalls[0].Result)) <= historicalSandboxOutputChars,
		"historical replay must independently cap legacy raw output")
}

func TestSanitizeAgentStepsForStorage_shellExecKeepsStructuredOutput(t *testing.T) {
	skillDir := "/opt/weknora/tenant/skills/smart-charts"
	command := skillDir + "/.venv/bin/python " + skillDir + "/plot.py"
	stdout := "README.md\ncharts.py\nrequirements.txt\n"
	markdown := "=== Shell Exec ===\n**Command**: `" + command + "`\n" +
		"**Work Dir**: " + skillDir + "\n**Exit Code**: 0\n\n" +
		"## Stdout\n\n```\n" + stdout + "```\n"
	steps := []types.AgentStep{{
		ToolCalls: []types.ToolCall{{
			Name: ToolShellExec,
			Result: &types.ToolResult{
				Success: true,
				Output:  markdown,
				Data: map[string]interface{}{
					"display_type": "shell_exec",
					"command":      command,
					"work_dir":     skillDir,
					"exit_code":    0,
					"stdout":       stdout,
					"stderr":       "",
				},
			},
		}},
	}}

	sanitized := SanitizeAgentStepsForStorage(steps)
	result := sanitized[0].ToolCalls[0].Result
	if strings.Contains(result.Output, "omitted from history") {
		t.Fatalf("structured shell_exec must not collapse to an omit line, got %q", result.Output)
	}
	if !strings.Contains(result.Output, "README.md") {
		t.Fatalf("persisted output should keep stdout structure, got %q", result.Output)
	}
	if got, _ := result.Data["stdout"].(string); got != stdout {
		t.Fatalf("persisted stdout should remain for the UI card, got %#v", result.Data["stdout"])
	}

	history := CompactToolOutputForHistory(ToolShellExec, result)
	if strings.Contains(history, "omitted from history") {
		t.Fatalf("history replay must keep the streams, got %q", history)
	}
	if !strings.Contains(history, "README.md") {
		t.Fatalf("history replay should keep stdout, got %q", history)
	}
	if !strings.Contains(history, "plot.py") {
		t.Fatalf("history replay should keep the full command, got %q", history)
	}
}

func TestSanitizeToolResultForClientKeepsShellStreams(t *testing.T) {
	meta := SanitizeToolResultForClient(ToolShellExec, &types.ToolResult{
		Success: true,
		Output:  "=== Shell Exec ===\n**Command**: `ls`\n",
		Data: map[string]interface{}{
			"display_type": "shell_exec",
			"command":      "ls",
			"exit_code":    0,
			"stdout":       "README.md\n",
			"stderr":       "",
		},
	})
	if _, ok := meta["output"]; ok {
		t.Fatal("structured shell_exec should omit the markdown Output from client metadata")
	}
	if meta["stdout"] != "README.md\n" {
		t.Fatalf("live UI needs stdout, got %#v", meta["stdout"])
	}
	if meta["command"] != "ls" {
		t.Fatalf("command should remain, got %#v", meta["command"])
	}
	if meta["display_type"] != "shell_exec" {
		t.Fatalf("display_type should remain, got %#v", meta["display_type"])
	}
}

func TestCompactToolOutputForHistory_recoversStreamsFromPlaceholder(t *testing.T) {
	history := CompactToolOutputForHistory(ToolShellExec, &types.ToolResult{
		Success: true,
		Output:  "shell_exec exit=0 command=ls (output omitted from history)",
		Data: map[string]interface{}{
			"display_type": "shell_exec",
			"command":      "ls /opt/weknora/tenant/skills/smart-charts",
			"exit_code":    0,
			"stdout":       "SKILL.md\nplot.py\n",
		},
	})
	if strings.Contains(history, "omitted from history") {
		t.Fatalf("should rebuild from stdout instead of the omit placeholder, got %q", history)
	}
	if !strings.Contains(history, "SKILL.md") {
		t.Fatalf("rebuilt history should keep stdout, got %q", history)
	}
	if !strings.Contains(history, "smart-charts") {
		t.Fatalf("rebuilt history should keep the command, got %q", history)
	}
}

func TestCompactToolOutputForHistory_failedSkillScriptKeepsStdout(t *testing.T) {
	stdout := `{"chart":{"success":false,"error":{"error":"X轴字段不存在：工作项目","available":["name","value"]}}}`
	output := "=== Script Execution: smart-charts/scripts/cli.py ===\n\n**Exit Code**: 1\n\n## Standard Output\n\n```\n" + stdout + "\n```\n"
	errMsg := "Script exited with code 1\n\n[Analyze the error above and try a different approach.]"
	history := CompactToolOutputForHistory(LegacyToolExecuteSkillScript, &types.ToolResult{
		Success: false,
		Output:  output,
		Error:   errMsg,
		Data: map[string]interface{}{
			"display_type": "shell_exec",
			"command":      "smart-charts/scripts/cli.py --x-axis 工作项目",
			"exit_code":    1,
			"stdout":       stdout,
		},
	})
	if !strings.Contains(history, "X轴字段不存在：工作项目") {
		t.Fatalf("failed skill script history must keep stdout, got %q", history)
	}
	if !strings.Contains(history, "Error: Script exited with code 1") {
		t.Fatalf("failed skill script history must still surface the error, got %q", history)
	}
}

func TestSanitizeAgentStepsForStorage_skillScriptKeepsStreamsOnFailure(t *testing.T) {
	stdout := `{"chart":{"success":false,"error":{"error":"X轴字段不存在：工作项目"}}}`
	output := "=== Script Execution: smart-charts/scripts/cli.py ===\n\n" + stdout
	steps := []types.AgentStep{{
		ToolCalls: []types.ToolCall{{
			Name: LegacyToolExecuteSkillScript,
			Result: &types.ToolResult{
				Success: false,
				Output:  output,
				Error:   "Script exited with code 1",
				Data: map[string]interface{}{
					"display_type": "shell_exec",
					"command":      "smart-charts/scripts/cli.py",
					"exit_code":    1,
					"stdout":       stdout,
					"stderr":       "",
				},
			},
		}},
	}}

	sanitized := SanitizeAgentStepsForStorage(steps)
	result := sanitized[0].ToolCalls[0].Result
	if strings.Contains(result.Output, "omitted from history") {
		t.Fatalf("failed skill script must not collapse to an omit line, got %q", result.Output)
	}
	if got, _ := result.Data["stdout"].(string); !strings.Contains(got, "X轴字段不存在") {
		t.Fatalf("persisted stdout should remain for the UI card, got %#v", result.Data["stdout"])
	}
}

func TestCompactToolOutputForHistory_writeSandboxFileKeepsPath(t *testing.T) {
	history := CompactToolOutputForHistory(ToolWriteSandboxFile, &types.ToolResult{
		Success: true,
		Output:  "=== Wrote sandbox file: /workspace/output/generate_ppt.py ===\n",
		Data: map[string]interface{}{
			"display_type": ToolWriteSandboxFile,
			"path":         "/workspace/output/generate_ppt.py",
			"size":         12345,
		},
	})
	if history != "Wrote /workspace/output/generate_ppt.py (12345 bytes)" {
		t.Fatalf("history should keep path and size, got %q", history)
	}
}

func TestCompactToolOutputForHistory_editSandboxFileKeepsPath(t *testing.T) {
	history := CompactToolOutputForHistory(ToolEditSandboxFile, &types.ToolResult{
		Success: true,
		Output:  "=== Edited sandbox file: /workspace/output/generate_ppt.py ===\n",
		Data: map[string]interface{}{
			"display_type": ToolEditSandboxFile,
			"path":         "/workspace/output/generate_ppt.py",
			"size":         12345,
			"replacements": 1,
		},
	})
	if history != "Edited /workspace/output/generate_ppt.py (1 replacement(s), 12345 bytes)" {
		t.Fatalf("history should keep path, replacements, and size, got %q", history)
	}
}

func TestCompactToolOutputForHistory_writeSandboxFileIncludesDiffStat(t *testing.T) {
	history := CompactToolOutputForHistory(ToolWriteSandboxFile, &types.ToolResult{
		Success: true,
		Data: map[string]interface{}{
			"display_type":  ToolWriteSandboxFile,
			"path":          "/workspace/output/a.py",
			"size":          80,
			"added_lines":   12,
			"removed_lines": 0,
		},
	})
	if history != "Wrote /workspace/output/a.py (+12, 80 bytes)" {
		t.Fatalf("history should include +N, got %q", history)
	}
}

func TestCompactToolOutputForHistory_editSandboxFileIncludesDiffStat(t *testing.T) {
	history := CompactToolOutputForHistory(ToolEditSandboxFile, &types.ToolResult{
		Success: true,
		Data: map[string]interface{}{
			"display_type":  ToolEditSandboxFile,
			"path":          "/workspace/output/a.py",
			"size":          80,
			"replacements":  2,
			"added_lines":   5,
			"removed_lines": 3,
		},
	})
	if history != "Edited /workspace/output/a.py (+5 -3, 2 replacement(s), 80 bytes)" {
		t.Fatalf("history should include +/- and replacements, got %q", history)
	}
}

func TestOperationDataChangeIsClientOnly(t *testing.T) {
	result := &types.ToolResult{
		Success: true, Output: "ok",
		Data: map[string]any{"data_change": map[string]any{"operation": "agent.create", "area": "agent"}},
	}
	if SanitizeToolResultForClient(ToolRunOperation, result)["data_change"] == nil {
		t.Fatal("live operation results must retain the marker")
	}
	if SanitizeToolResultForClient(ToolWikiWritePage, result)["data_change"] == nil {
		t.Fatal("Wiki edits must retain the marker so open Wiki pages reload")
	}
	if SanitizeToolResultForClient("other_tool", result)["data_change"] != nil {
		t.Fatal("other tools must not emit operation change markers")
	}
	stored := SanitizeAgentStepsForStorage([]types.AgentStep{{ToolCalls: []types.ToolCall{{
		Name: ToolRunOperation, Result: result,
	}}}})
	if stored[0].ToolCalls[0].Result.Data["data_change"] != nil {
		t.Fatal("history must not retain change markers")
	}
	if result.Data["data_change"] == nil {
		t.Fatal("storage sanitization must not mutate the live result")
	}
}

func TestCompactHistoricalSandboxOutputKeepsMultiByteCharactersWhole(t *testing.T) {
	// 2000 CJK characters (6000 bytes) exceed the 4 KiB budget and the head
	// cut lands mid-rune: a plain byte cut leaves broken UTF-8 in the
	// persisted transcript, which a JSON replay mangles into U+FFFD.
	output := strings.Repeat("中", 2000)
	got := compactHistoricalSandboxOutput(output)

	if !utf8.ValidString(got) {
		t.Fatalf("compacted output %q is not valid UTF-8", got)
	}
	const marker = "\n...[historical tool output compacted]...\n"
	idx := strings.Index(got, marker)
	if idx == -1 {
		t.Fatalf("compacted output %q lost the compaction marker", got)
	}
	head, tail := got[:idx], got[idx+len(marker):]
	if !strings.HasPrefix(output, head) || !strings.HasSuffix(output, tail) {
		t.Fatalf("cuts must keep whole characters: head %q tail %q", head, tail)
	}
	if len(got) > historicalSandboxOutputChars {
		t.Fatalf("compacted output is %d bytes, want at most %d", len(got), historicalSandboxOutputChars)
	}

	if untouched := compactHistoricalSandboxOutput("ls 中文"); untouched != "ls 中文" {
		t.Fatalf("short output = %q, want unchanged", untouched)
	}
}

func TestCompactShellExecHeadlineKeepsMultiByteCharactersWhole(t *testing.T) {
	// One ASCII byte plus 100 CJK characters: byte 240 falls inside the 80th
	// character, so a plain byte cut leaves a broken rune at the end.
	cmd := "x" + strings.Repeat("中", 100)
	got := compactShellExecHeadline(map[string]interface{}{"command": cmd, "exit_code": 1})

	if !utf8.ValidString(got) {
		t.Fatalf("headline %q is not valid UTF-8", got)
	}
	if !strings.HasSuffix(got, "...") || strings.Count(got, "中") != 79 {
		t.Fatalf("headline = %q, want 79 whole characters then ...", got)
	}

	short := compactShellExecHeadline(map[string]interface{}{"command": "ls 中文", "exit_code": 0})
	if short != "shell_exec exit=0 command=ls 中文" {
		t.Fatalf("short headline = %q", short)
	}
}

func TestCompactToolOutputForHistory_AfterAgentStepsValueScan(t *testing.T) {
	steps := types.AgentSteps{{
		ToolCalls: []types.ToolCall{
			{
				Name: ToolSearchKnowledge,
				Result: &types.ToolResult{
					Success: true,
					Data: map[string]interface{}{
						"display_type": "search_results",
						"result_count": 5,
					},
				},
			},
			{
				Name: ToolReadDocument,
				Result: &types.ToolResult{
					Success: true,
					Data: map[string]interface{}{
						"display_type":    "knowledge_chunks_list",
						"knowledge_title": "Spec.pdf",
						"fetched_chunks":  20,
						"total_chunks":    120,
					},
				},
			},
			{
				Name: LegacyToolGrepChunks,
				Result: &types.ToolResult{
					Success: true,
					Data: map[string]interface{}{
						"display_type":   "grep_results",
						"total_matches":  7,
						"document_count": 3,
					},
				},
			},
			{
				Name: ToolShellExec,
				Result: &types.ToolResult{
					Success: false,
					Output:  "Tool completed (shell_exec; payload omitted from history)",
					Error:   "exit status 2",
					Data: map[string]interface{}{
						"display_type": "shell_exec",
						"command":      "make test",
						"exit_code":    2,
						"stderr":       "boom\n",
					},
				},
			},
			{
				Name: ToolWriteSandboxFile,
				Result: &types.ToolResult{
					Success: true,
					Data: map[string]interface{}{
						"display_type":  ToolWriteSandboxFile,
						"path":          "/workspace/a.py",
						"size":          42,
						"added_lines":   3,
						"removed_lines": 0,
					},
				},
			},
			{
				Name: ToolEditSandboxFile,
				Result: &types.ToolResult{
					Success: true,
					Data: map[string]interface{}{
						"display_type":  ToolEditSandboxFile,
						"path":          "/workspace/a.py",
						"size":          80,
						"replacements":  2,
						"added_lines":   5,
						"removed_lines": 3,
					},
				},
			},
			{
				Name: "attachment_parsing",
				Result: &types.ToolResult{
					Success: true,
					Data: map[string]interface{}{
						"display_type":  "attachment_parsing",
						"parsed_count":  2,
						"skipped_count": 1,
					},
				},
			},
		},
	}}

	raw, err := steps.Value()
	if err != nil {
		t.Fatalf("Value() error = %v", err)
	}
	var restored types.AgentSteps
	if err := restored.Scan(raw); err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	calls := restored[0].ToolCalls

	wantExact := map[int]string{
		0: "Knowledge search returned 5 result(s) (details omitted from history)",
		1: "Listed 20/120 chunks from Spec.pdf (content omitted from history)",
		2: "Keyword search found 7 matching chunks across 3 document(s) (details omitted from history)",
		4: "Wrote /workspace/a.py (+3, 42 bytes)",
		5: "Edited /workspace/a.py (+5 -3, 2 replacement(s), 80 bytes)",
		6: "Parsed 2 attachment(s), 1 skipped (still processing)",
	}
	for idx, want := range wantExact {
		got := CompactToolOutputForHistory(calls[idx].Name, calls[idx].Result)
		if got != want {
			t.Errorf("call %d (%s) = %q, want %q", idx, calls[idx].Name, got, want)
		}
	}

	shellGot := CompactToolOutputForHistory(calls[3].Name, calls[3].Result)
	if !strings.Contains(shellGot, "shell_exec exit=2 command=make test") ||
		!strings.Contains(shellGot, "boom") ||
		strings.Contains(shellGot, "exit=0") {
		t.Errorf("shell_exec rebuilt = %q, want exit=2 and boom without exit=0", shellGot)
	}

	if got := intField(map[string]interface{}{"n": json.Number("5")}, "n"); got != 5 {
		t.Errorf("intField(json.Number(\"5\")) = %d, want 5", got)
	}
	if got := intField(map[string]interface{}{"n": json.Number("5.0")}, "n"); got != 5 {
		t.Errorf("intField(json.Number(\"5.0\")) = %d, want 5", got)
	}
	if got := intField(map[string]interface{}{"n": json.Number("bad")}, "n"); got != 0 {
		t.Errorf("intField(json.Number(\"bad\")) = %d, want 0", got)
	}
}
