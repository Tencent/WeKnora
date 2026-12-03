package docparser

import (
	"fmt"
	"strings"
	"testing"
)

func TestJsonToMarkdown_DeepWrappersKeepEveryLeaf(t *testing.T) {
	// Four single-key containers lead to a genuinely splittable technical
	// export. Each leaf must retain its path and exact numeric spelling.
	var leaves []string
	for i := 0; i < 40; i++ {
		leaves = append(leaves, fmt.Sprintf(`"record_%02d":{"id":"%04d","rate":1.50,"note":"%s"}`,
			i, i, strings.Repeat("technical context ", 8)))
	}
	input := `{"workspace":{"product":{"spec":{"records":{` + strings.Join(leaves, ",") + `}}}}}`
	result, err := jsonToMarkdown([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	blocks := splitBlocks(result)
	if len(blocks) < 2 {
		t.Fatal("deep single-key wrappers must not prevent semantic splitting")
	}
	if !allBlocksValidJSON(result) {
		t.Fatal("every protected block must remain valid JSON")
	}
	for _, block := range blocks {
		for _, path := range []string{`"workspace"`, `"product"`, `"spec"`, `"records"`} {
			if !strings.Contains(block, path) {
				t.Fatalf("a split block lost ancestor context %s", path)
			}
		}
	}
	for i := 0; i < 40; i++ {
		key := fmt.Sprintf(`"record_%02d"`, i)
		if strings.Count(result, key) != 1 {
			t.Fatalf("record identity must occur exactly once: %s", key)
		}
	}
	if strings.Count(result, `"rate": 1.50`) != 40 {
		t.Fatal("every numeric spelling must survive recursive splitting")
	}
}

func TestJsonToMarkdown_KeepsNumbersAsWritten(t *testing.T) {
	// Decoded into a float64, an id above 2^53 changed digits.
	input := `{"order_id": 12345678901234567890, "big": 9007199254740993, "price": 1.50, "ratio": 1e5}`
	result, err := jsonToMarkdown([]byte(input))
	visualReport(t, "Numbers keep the digits they were written with", input, result, err, []checkResult{
		check("no error", err == nil),
		check("all blocks are valid JSON", allBlocksValidJSON(result)),
		check("order_id keeps all 20 digits", strings.Contains(result, `"order_id": 12345678901234567890`)),
		check("2^53+1 is not rounded to 2^53", strings.Contains(result, `"big": 9007199254740993`)),
		check("1.50 keeps its trailing zero", strings.Contains(result, `"price": 1.50`)),
		check("1e5 keeps its exponent", strings.Contains(result, `"ratio": 1e5`)),
	})
}

func TestJsonToMarkdown_KeepsNumbersAsWrittenAcrossChunks(t *testing.T) {
	// Large enough to take the recursive split path.
	items := make([]string, 0, 60)
	for i := 0; i < 60; i++ {
		item := fmt.Sprintf(`"item_%02d": {"id": 1234567890123456789%d, "label": "entry %d"}`, i, i%10, i)
		items = append(items, item)
	}
	input := "{" + strings.Join(items, ", ") + "}"
	result, err := jsonToMarkdown([]byte(input))
	visualReport(t, "Numbers keep their digits in a split document", input, result, err, []checkResult{
		check("no error", err == nil),
		check("split into several blocks", len(splitBlocks(result)) > 1),
		check("first id kept", strings.Contains(result, `"id": 12345678901234567890`)),
		check("last id kept", strings.Contains(result, `"id": 12345678901234567899`)),
	})
}

func TestJsonToMarkdown_KeepsAngleBracketsAndAmpersands(t *testing.T) {
	// json.Marshal writes <, > and & as \u003c, \u003e and \u0026.
	input := `{"note": "a < b && c > d", "html": "<b>bold</b>"}`
	result, err := jsonToMarkdown([]byte(input))
	visualReport(t, "<, > and & stay readable", input, result, err, []checkResult{
		check("no error", err == nil),
		check("all blocks are valid JSON", allBlocksValidJSON(result)),
		check("comparison text kept", strings.Contains(result, `"note": "a < b && c > d"`)),
		check("markup kept", strings.Contains(result, `"html": "<b>bold</b>"`)),
		check("no \\u003c escapes", !strings.Contains(result, `\u003c`)),
	})
}
