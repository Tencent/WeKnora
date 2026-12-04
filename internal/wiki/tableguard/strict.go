// Package tableguard compares stored exact table facts without model calls.
package tableguard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	tableast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

var (
	// ErrChanged refuses loss or mutation of an existing contextual table fact.
	ErrChanged = errors.New("strict Wiki table facts changed; retained page requires explicit review")
	// ErrUnsupported refuses a table whose exact fields cannot be proved.
	ErrUnsupported = errors.New("strict Wiki table shape is ambiguous or unsupported")
)

func inline(node ast.Node, source []byte) string {
	type reference struct {
		Kind   string
		Target string
		Title  string
		Start  int
		End    int
	}
	var out strings.Builder
	var refs []reference
	pending := map[ast.Node]int{}
	_ = ast.Walk(node, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			if index, ok := pending[n]; ok {
				refs[index].End = out.Len()
			}
			return ast.WalkContinue, nil
		}
		mark := func(kind, target, title string) {
			pending[n] = len(refs)
			refs = append(refs, reference{Kind: kind, Target: target, Title: title, Start: out.Len()})
		}
		switch v := n.(type) {
		case *ast.Text:
			out.Write(v.Value(source))
			if v.SoftLineBreak() || v.HardLineBreak() {
				out.WriteByte(' ')
			}
		case *ast.String:
			out.Write(v.Value)
		case *ast.Link:
			mark("link", string(v.Destination), string(v.Title))
		case *ast.Image:
			mark("image", string(v.Destination), string(v.Title))
		case *ast.CodeSpan:
			mark("code", "", "")
		case *ast.AutoLink:
			mark("autolink", string(v.URL(source)), "")
			out.Write(v.Label(source))
			refs[pending[n]].End = out.Len()
			return ast.WalkSkipChildren, nil
		case *ast.RawHTML:
			mark("html", "", "")
			for i := 0; i < v.Segments.Len(); i++ {
				segment := v.Segments.At(i)
				out.Write(segment.Value(source))
			}
			refs[pending[n]].End = out.Len()
		}
		return ast.WalkContinue, nil
	})
	raw := out.String()
	left := len(raw) - len(strings.TrimLeftFunc(raw, unicode.IsSpace))
	for i := range refs {
		refs[i].Start -= left
		refs[i].End -= left
	}
	// Separate typed references prevent a plain literal from imitating a link
	// marker. Only outer table padding is normalized; all cell values survive.
	encoded, _ := json.Marshal(struct {
		Text       string
		References []reference
	}{strings.TrimSpace(raw), refs})
	return string(encoded)
}

func sourceWidth(source []byte, node ast.Node) int {
	pos := node.Pos()
	if pos < 0 || pos > len(source) {
		return 0
	}
	start := bytes.LastIndexByte(source[:pos], '\n') + 1
	end := bytes.IndexByte(source[pos:], '\n')
	if end < 0 {
		end = len(source)
	} else {
		end += pos
	}
	line := strings.TrimSpace(string(source[start:end]))
	width := 1
	for i := 0; i < len(line); i++ {
		if line[i] == '\\' && i+1 < len(line) {
			i++
			continue
		}
		if line[i] == '|' {
			width++
			if i == 0 {
				width--
			}
			if i == len(line)-1 {
				width--
			}
		}
	}
	return width
}

func tableFacts(content string) (map[string]int, error) {
	source := []byte(content)
	doc := goldmark.New(goldmark.WithExtensions(extension.Table)).Parser().Parse(text.NewReader(source))
	facts := map[string]int{}
	var headings [6]string
	ordinals := map[string]int{}
	add := func(value any) { raw, _ := json.Marshal(value); facts[string(raw)]++ }
	err := ast.Walk(doc, func(node ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		if h, ok := node.(*ast.Heading); ok {
			headings[h.Level-1] = inline(h, source)
			for i := h.Level; i < len(headings); i++ {
				headings[i] = ""
			}
		}
		if block, ok := node.(*ast.HTMLBlock); ok {
			for i := 0; i < block.Lines().Len(); i++ {
				segment := block.Lines().At(i)
				if bytes.Contains(bytes.ToLower(segment.Value(source)), []byte("<table")) {
					return ast.WalkStop, ErrUnsupported
				}
			}
		}
		if node.Kind() != tableast.KindTable {
			return ast.WalkContinue, nil
		}
		var section []string
		for _, h := range headings {
			section = append(section, h)
		}
		sectionJSON, _ := json.Marshal(section)
		sectionKey := string(sectionJSON)
		ordinal := ordinals[sectionKey]
		ordinals[sectionKey]++
		header := node.FirstChild()
		if header == nil || sourceWidth(source, header) != header.ChildCount() {
			return ast.WalkStop, ErrUnsupported
		}
		var columns []string
		for cell := header.FirstChild(); cell != nil; cell = cell.NextSibling() {
			columns = append(columns, inline(cell, source))
		}
		add([]any{"table", section, ordinal, columns})
		for row := header.NextSibling(); row != nil; row = row.NextSibling() {
			if sourceWidth(source, row) != len(columns) || row.ChildCount() != len(columns) {
				return ast.WalkStop, ErrUnsupported
			}
			var cells []string
			for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
				cells = append(cells, inline(cell, source))
			}
			add([]any{"row", section, ordinal, columns, cells})
		}
		return ast.WalkSkipChildren, nil
	})
	return facts, err
}

// Check requires every old contextual row occurrence and header to survive.
// Appending facts and reordering rows are allowed; merging duplicates is not.
// Refusal messages never copy private cell values.
func Check(existing, candidate string) error {
	if existing == candidate {
		return nil
	}
	before, err := tableFacts(existing)
	if err != nil {
		return err
	}
	after, err := tableFacts(candidate)
	if err != nil {
		return err
	}
	missing := 0
	for fact, count := range before {
		if after[fact] < count {
			missing += count - after[fact]
		}
	}
	if missing > 0 {
		return fmt.Errorf("%w: %d facts missing", ErrChanged, missing)
	}
	return nil
}
