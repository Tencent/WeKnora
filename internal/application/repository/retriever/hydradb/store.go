package hydradb

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

// HydraDB rejects list properties and UNWIND batches over 1024 rows.
// Chunk ids and attribute lists are JSON strings. Writes and deletes stay at or under this cap.
const hydradbBatchSize = 1024

// SearchNode caps match the Neo4j adapter. Public SearchGraph uses types.GraphSearchMax*.
const (
	searchNodeMaxSeeds = 200
	searchNodeMaxRows  = 2000
)

// Neo4j graphSearchProjection keeps one extra item or character so the service can
// report clipping. HydraDB cannot substring in RETURN, so the same bounds are applied here.
const (
	graphSearchNameRunes      = types.GraphSearchMaxNameRunes + 1
	graphSearchKnowledgeRunes = 129
	graphSearchChunkItems     = 513
	graphSearchChunkRunes     = 129
	graphSearchAttributeItems = types.GraphSearchMaxAttributes + 1
	graphSearchAttributeRunes = types.GraphSearchMaxAttributeRunes + 1
	graphSearchTypeRunes      = 129
)

type storedNode struct {
	id         int64
	name       string
	kb         string
	kg         string
	chunks     []string
	attributes []string
}

func (n storedNode) toGraphNode() *types.GraphNode {
	return &types.GraphNode{
		Name:        n.name,
		Chunks:      append([]string{}, n.chunks...),
		Attributes:  append([]string{}, n.attributes...),
		ID:          strconv.FormatInt(n.id, 10),
		KnowledgeID: n.kg,
	}
}

func (n storedNode) inNamespace(ns types.NameSpace) bool {
	if ns.KnowledgeBase != "" && n.kb != ns.KnowledgeBase {
		return false
	}
	if ns.Knowledge != "" && n.kg != ns.Knowledge {
		return false
	}
	return ns.KnowledgeBase != "" || ns.Knowledge != ""
}

// hashKey is a stable non-negative id below 2^63. Parts are length-prefixed so
// boundaries cannot collide.
func hashKey(parts ...string) int64 {
	digest := sha256.New()
	var prefix [8]byte
	for _, part := range parts {
		binary.BigEndian.PutUint64(prefix[:], uint64(len(part)))
		digest.Write(prefix[:])
		digest.Write([]byte(part))
	}
	sum := digest.Sum(nil)
	value := binary.BigEndian.Uint64(sum[:8]) & 0x7fffffffffffffff
	return int64(value)
}

func nodeID(ns types.NameSpace, name string) int64 {
	return hashKey("node", ns.KnowledgeBase, ns.Knowledge, name)
}

func relationshipID(src, dst int64) int64 {
	return hashKey("rel", strconv.FormatInt(src, 10), strconv.FormatInt(dst, 10))
}

func relationIdentity(src, dst int64, kind string) string {
	id := hashKey("edge", strconv.FormatInt(src, 10), strconv.FormatInt(dst, 10), kind)
	return strconv.FormatInt(id, 10)
}

func splitBatches[T any](rows []T, size int) [][]T {
	if size < 1 || size > hydradbBatchSize {
		size = hydradbBatchSize
	}
	if len(rows) == 0 {
		return nil
	}
	out := make([][]T, 0, (len(rows)+size-1)/size)
	for start := 0; start < len(rows); start += size {
		end := start + size
		if end > len(rows) {
			end = len(rows)
		}
		out = append(out, rows[start:end])
	}
	return out
}

// mergeLists keeps the first-seen order and drops duplicates. Nil and empty inputs
// both produce an empty non-nil slice.
func mergeLists(base, extra []string) []string {
	seen := make(map[string]struct{}, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, item := range append(append([]string{}, base...), extra...) {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

func encodeList(items []string) string {
	if items == nil {
		items = []string{}
	}
	buf, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(buf)
}

func decodeList(value any) ([]string, error) {
	if value == nil {
		return []string{}, nil
	}
	text, ok := value.(string)
	if !ok {
		return nil, fmt.Errorf("list property has type %T", value)
	}
	if text == "" {
		return []string{}, nil
	}
	var items []string
	if err := json.Unmarshal([]byte(text), &items); err != nil {
		return nil, fmt.Errorf("list property: %w", err)
	}
	if items == nil {
		return []string{}, nil
	}
	return items, nil
}

func asString(value any) string {
	text, _ := value.(string)
	return text
}

func asInt64(value any) (int64, error) {
	switch n := value.(type) {
	case int64:
		return n, nil
	case int:
		return int64(n), nil
	case int32:
		return int64(n), nil
	default:
		return 0, fmt.Errorf("integer has type %T", value)
	}
}

func clipRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}

func clipList(items []string, count, runes int) []string {
	if len(items) > count {
		items = items[:count]
	}
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = clipRunes(item, runes)
	}
	return out
}

// filterOrdered keeps nodes whose name contains any query, exact names first,
// then shorter names, then name, document id, and node id.
func filterOrdered(nodes []storedNode, queries []string) []storedNode {
	type ranked struct {
		node  storedNode
		exact bool
	}
	matched := make([]ranked, 0)
	for _, node := range nodes {
		hit := false
		exact := false
		for _, query := range queries {
			if query == "" || !strings.Contains(node.name, query) {
				continue
			}
			hit = true
			if node.name == query {
				exact = true
			}
		}
		if hit {
			matched = append(matched, ranked{node: node, exact: exact})
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].exact != matched[j].exact {
			return matched[i].exact
		}
		leftLen := utf8.RuneCountInString(matched[i].node.name)
		rightLen := utf8.RuneCountInString(matched[j].node.name)
		if leftLen != rightLen {
			return leftLen < rightLen
		}
		if matched[i].node.name != matched[j].node.name {
			return matched[i].node.name < matched[j].node.name
		}
		if matched[i].node.kg != matched[j].node.kg {
			return matched[i].node.kg < matched[j].node.kg
		}
		return matched[i].node.id < matched[j].node.id
	})
	out := make([]storedNode, len(matched))
	for i, item := range matched {
		out[i] = item.node
	}
	return out
}
