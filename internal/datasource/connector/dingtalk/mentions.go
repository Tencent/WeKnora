package dingtalk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// Only a server operator may select a local DWS profile. A data source cannot
// request a different profile or extend its allowed list of documents.
func mentionProfiles(ctx context.Context, operator string) (map[string]string, error) {
	raw := os.Getenv("DINGTALK_MENTION_PROFILES")
	tenant, ok := types.TenantIDFromContext(ctx)
	if raw == "" || !ok || tenant == 0 {
		return nil, nil
	}
	var scopes []struct {
		Tenant   uint64 `json:"tenant_id"`
		Operator string `json:"operator_id"`
		Node     string `json:"node_id"`
		Profile  string `json:"profile"`
	}
	invalid := errors.New("invalid DINGTALK_MENTION_PROFILES")
	if err := json.Unmarshal([]byte(raw), &scopes); err != nil {
		return nil, invalid
	}
	profiles := make(map[string]string)
	for _, scope := range scopes {
		if scope.Tenant != tenant || scope.Operator != operator {
			continue
		}
		if scope.Node == "" || strings.TrimSpace(scope.Profile) == "" ||
			strings.Contains(scope.Profile, ",") || profiles[scope.Node] != "" {
			return nil, invalid
		}
		profiles[scope.Node] = scope.Profile
	}
	return profiles, nil
}

// The Blocks API may omit mentions entirely. Read JSONML only after the normal
// Blocks request has succeeded, and never put CLI output in sync errors.
func supplementMentions(ctx context.Context, profile, nodeID string, blocks []json.RawMessage) error {
	run, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(run, "dws", "--profile="+profile, "doc", "block", "list",
		"--node="+nodeID, "--content-format=jsonml", "--format=json")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("cannot start dws for DingTalk mentions")
	}
	// A wrapper may leave descendants holding stdout after its own process is
	// killed. Close the read end on cancellation so ReadAll cannot wait for EOF.
	stop := context.AfterFunc(run, func() { _ = stdout.Close() })
	defer stop()
	data, err := io.ReadAll(io.LimitReader(stdout, maxResponseBytes+1))
	if err != nil || len(data) > maxResponseBytes {
		cancel()
		_ = cmd.Wait()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("incomplete or oversized DingTalk JSONML response")
	}
	if err := cmd.Wait(); err != nil || run.Err() != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("DingTalk mention lookup failed; check dws access and profile")
	}
	return mergeMentions(blocks, data)
}

var errAlignment = errors.New("DingTalk JSONML does not match document blocks")

func mergeMentions(blocks []json.RawMessage, data []byte) error {
	var doc struct {
		Success    bool
		HasMore    bool
		TotalCount int
		Blocks     []struct {
			BlockID string
			JSONML  string
		}
	}
	if json.Unmarshal(data, &doc) != nil || !doc.Success || doc.HasMore ||
		doc.TotalCount != len(blocks) || len(doc.Blocks) != len(blocks) {
		return errAlignment
	}
	for i, src := range doc.Blocks {
		if !strings.Contains(src.JSONML, "mention") {
			continue
		}
		var base struct {
			ID string
			block
		}
		if json.Unmarshal(blocks[i], &base) != nil || base.ID == "" || base.ID != src.BlockID {
			return errAlignment
		}
		if base.BlockType != "paragraph" && base.BlockType != "table" {
			continue
		}
		var root []any
		if json.Unmarshal([]byte(src.JSONML), &root) != nil || len(root) < 2 {
			return errAlignment
		}
		switch base.BlockType {
		case "paragraph":
			if root[0] != "p" {
				return errAlignment
			}
			original := base.Paragraph.Text
			formatted := false
			if len(base.Children) > 0 {
				var plain strings.Builder
				for _, child := range base.Children {
					var part inline
					if json.Unmarshal(child, &part) != nil {
						return errAlignment
					}
					plain.WriteString(part.Text)
				}
				original = plain.String()
				visible, comparable, err := formattedParagraphText(base.Children, 0)
				if err != nil {
					return err
				}
				if !comparable {
					// A valid non-text inline cannot be aligned without risking loss
					// of its content. Still reject malformed JSONML, then keep the
					// source block unchanged and supplement the remaining blocks.
					if _, _, err := mentionStrings(root); err != nil {
						return err
					}
					continue
				}
				if renderInlines(base.Children, 0, map[string]struct{}{}) != escapeText(original) {
					// Link labels live in child runs rather than the top-level Text field.
					original = visible
					formatted = true
				}
			}
			text, err := mentionText(root, original)
			if err != nil {
				return err
			}
			// Keep the original formatting. A matching formatted paragraph must
			// not prevent other blocks in this document from being supplemented.
			if formatted || text == original {
				continue
			}
			base.Paragraph.Text, base.Children = text, nil
		case "table":
			rows := parseTableCells(base.Table.Cells)
			if root[0] != "table" || len(root)-2 != len(rows) {
				return errAlignment
			}
			for r, row := range rows {
				tr, ok := root[r+2].([]any)
				if !ok || len(tr) != len(row)+2 || tr[0] != "tr" {
					return errAlignment
				}
				for c, original := range row {
					cell, ok := tr[c+2].([]any)
					if !ok || len(cell) < 2 || cell[0] != "tc" {
						return errAlignment
					}
					value, err := mentionText(cell, original)
					if err != nil {
						return err
					}
					row[c] = value
				}
			}
			base.Table.Cells, _ = json.Marshal(rows)
		}
		encoded, err := json.Marshal(base)
		if err != nil {
			return err
		}
		blocks[i] = encoded
	}
	return nil
}

// Recover visible text when it can be compared, and distinguish valid non-text
// content from malformed inline structure. Check all children even after an
// incomparable element so it cannot mask a malformed sibling or nested run.
func formattedParagraphText(children []json.RawMessage, depth int) (string, bool, error) {
	if depth > maxRenderDepth {
		return "", false, errAlignment
	}
	var plain strings.Builder
	comparable := true
	for _, raw := range children {
		var part inline
		if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) || json.Unmarshal(raw, &part) != nil {
			return "", false, errAlignment
		}
		switch strings.ToLower(strings.TrimSpace(part.ElementType)) {
		case "", "text":
			plain.WriteString(part.Text)
		case "link":
			label, canCompare, err := formattedParagraphText(part.Children, depth+1)
			if err != nil {
				return "", false, errAlignment
			}
			// The renderer uses the URL as a fallback label for an empty link.
			// Leave the paragraph intact when that display text cannot be aligned.
			comparable = comparable && canCompare && label != ""
			plain.WriteString(label)
		default:
			comparable = false
			if len(part.Children) > 0 {
				if _, _, err := formattedParagraphText(part.Children, depth+1); err != nil {
					return "", false, err
				}
			}
		}
	}
	return plain.String(), comparable, nil
}

// Only use display names. Neither login IDs nor other attributes belong in
// Markdown, item metadata, or diagnostics.
func mentionStrings(root []any) (string, string, error) {
	var plain, full strings.Builder
	var walk func([]any, int) error
	walk = func(node []any, depth int) error {
		if len(node) < 2 || depth > maxRenderDepth {
			return errAlignment
		}
		attrs, hasAttrs := node[1].(map[string]any)
		if node[0] == "span" && attrs["data-type"] == "mention" {
			name, _ := attrs["name"].(string)
			name = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(name), "@"))
			if name == "" || strings.ContainsAny(name, "\r\n\x00") {
				return errAlignment
			}
			full.WriteString("@" + name)
			return nil
		}
		if node[0] == "p" && full.Len() > 0 {
			plain.WriteByte('\n')
			full.WriteByte('\n')
		}
		start := 1
		if hasAttrs {
			start = 2
		}
		for _, child := range node[start:] {
			switch x := child.(type) {
			case string:
				plain.WriteString(x)
				full.WriteString(x)
			case []any:
				if err := walk(x, depth+1); err != nil {
					return err
				}
			default:
				return errAlignment
			}
		}
		return nil
	}
	if err := walk(root, 0); err != nil {
		return "", "", err
	}
	return plain.String(), full.String(), nil
}

func mentionText(root []any, original string) (string, error) {
	plain, full, err := mentionStrings(root)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(original) == strings.TrimSpace(full) {
		return original, nil
	}
	if strings.TrimSpace(original) != strings.TrimSpace(plain) {
		return "", errAlignment
	}
	return full, nil
}
