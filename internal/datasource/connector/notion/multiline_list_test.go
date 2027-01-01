package notion

import (
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

func TestMultilineListContentStaysInsideItsItem(t *testing.T) {
	for _, kind := range []string{"bulleted_list_item", "numbered_list_item", "to_do"} {
		t.Run(kind, func(t *testing.T) {
			block := makeBlock(t, kind, map[string]interface{}{
				"rich_text": []notionRichText{{Type: "text", PlainText: "Step\n\nSame step paragraph"}},
				"checked":   true,
			})
			after := makeBlock(t, "paragraph", map[string]interface{}{
				"rich_text": []notionRichText{{Type: "text", PlainText: "Following paragraph"}},
			})
			md, _ := BlocksToMarkdown([]notionBlock{block, after})
			source := []byte(md)
			root := goldmark.DefaultParser().Parse(text.NewReader(source))
			list, ok := root.FirstChild().(*ast.List)
			if !ok {
				t.Fatalf("first block = %T", root.FirstChild())
			}
			item := list.FirstChild()
			if item.FirstChild() == nil || item.FirstChild().NextSibling() == nil {
				t.Fatalf("second paragraph escaped the list: %s", md)
			}
			if next := list.NextSibling(); next == nil || next.NextSibling() != nil {
				t.Fatalf("expected only the following paragraph outside list: %s", md)
			}
			if !strings.Contains(md, "Same step paragraph") {
				t.Fatal("lost list text")
			}
		})
	}
}
