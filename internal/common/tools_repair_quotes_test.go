package common

import (
	"encoding/json"
	"testing"
)

func TestRepairUnescapedQuotes(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantObj map[string]any // when set, the repaired text must parse into this
	}{
		{
			name: "valid JSON is returned unchanged",
			in:   `{"a": "he said \"hi\" and left", "n": 1}`,
			want: `{"a": "he said \"hi\" and left", "n": 1}`,
		},
		{
			name: "valid JSON array is returned unchanged",
			in:   `["a\"b", 2, {"k": "v"}]`,
			want: `["a\"b", 2, {"k": "v"}]`,
		},
		{
			name:    "unescaped quotes around a quoted CJK term are escaped",
			in:      `{"summary": "介绍"参数管理—科室参数分发"模块的功能。"}`,
			wantObj: map[string]any{"summary": `介绍"参数管理—科室参数分发"模块的功能。`},
		},
		{
			name:    "trailing content quote before the closing brace is escaped",
			in:      `{"a": "值"x"}`,
			wantObj: map[string]any{"a": `值"x`},
		},
		{
			name:    "quotes in every string value are repaired independently",
			in:      `{"summary": "通过"HIS"系统", "gist": ""参数分发"概述"}`,
			wantObj: map[string]any{"summary": `通过"HIS"系统`, "gist": `"参数分发"概述`},
		},
		{
			name: "existing escapes survive a repair pass",
			// One stray quote plus one already-escaped quote in the same value.
			in:      `{"a": "说"你好"再\"见\""}`,
			wantObj: map[string]any{"a": `说"你好"再"见"`},
		},
		{
			// A structural ASCII character directly inside the quoted term is
			// ambiguous: the heuristic must not silently invent wrong JSON.
			name: "ambiguous ASCII comma inside the term stays invalid",
			in:   `{"a": "items "a", "b" here"}`,
		},
		{
			// Truncated replies must not gain a phantom closing quote: the
			// truncation error is how callers detect the cut-off.
			name: "string cut off at end of input stays invalid",
			in:   `{"summary": "截断`,
		},
		{
			// The repair assumes JSON-ish input (callers only run it on failed
			// JSON parses); plain prose may get a quote escaped, but it must
			// stay invalid instead of turning into usable JSON.
			name: "non-JSON prose never becomes valid JSON",
			in:   "plain prose with \"quotes\" only",
		},
		{
			name:    "pretty-printed reply with stray quotes is repaired",
			in:      "{\n  \"summary\": \"写\"引号\"测试\",\n  \"n\": 1\n}",
			wantObj: map[string]any{"summary": `写"引号"测试`, "n": float64(1)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RepairUnescapedQuotes(tt.in)
			if tt.want != "" && got != tt.want {
				t.Fatalf("RepairUnescapedQuotes() = %q, want %q", got, tt.want)
			}
			if tt.wantObj != nil {
				var obj map[string]any
				if err := json.Unmarshal([]byte(got), &obj); err != nil {
					t.Fatalf("repaired output does not parse: %v\noutput: %q", err, got)
				}
				for k, want := range tt.wantObj {
					if obj[k] != want {
						t.Fatalf("field %q = %v, want %v", k, obj[k], want)
					}
				}
			}
			if tt.wantObj == nil && tt.want == "" {
				// Documented best-effort cases: the reply must stay invalid
				// instead of being silently mangled into wrong JSON.
				if json.Valid([]byte(got)) {
					t.Fatalf("ambiguous input was repaired into valid JSON: %q", got)
				}
			}
		})
	}
}
