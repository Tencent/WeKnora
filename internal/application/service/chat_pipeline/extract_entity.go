package chatpipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// PluginExtractEntity is a plugin for extracting entities from user queries
// It uses historical dialog context and large language models to identify key entities in the user's original query
type PluginExtractEntity struct {
	modelService      interfaces.ModelService         // Model service for calling large language models
	template          *types.PromptTemplateStructured // Template for generating prompts
	knowledgeBaseRepo interfaces.KnowledgeBaseRepository
}

// NewPluginExtractEntity creates a new extract-entity plugin instance
// Also registers the plugin with the event manager
func NewPluginExtractEntity(
	eventManager *EventManager,
	modelService interfaces.ModelService,
	knowledgeBaseRepo interfaces.KnowledgeBaseRepository,
	config *config.Config,
) *PluginExtractEntity {
	res := &PluginExtractEntity{
		modelService:      modelService,
		template:          config.ExtractManager.ExtractEntity,
		knowledgeBaseRepo: knowledgeBaseRepo,
	}
	eventManager.Register(res)
	return res
}

// ActivationEvents returns the list of event types this plugin responds to.
func (p *PluginExtractEntity) ActivationEvents() []types.EventType {
	return []types.EventType{types.QUERY_UNDERSTAND}
}

// OnEvent processes triggered events
// When receiving a QUERY_UNDERSTAND event, it extracts entities from the query
func (p *PluginExtractEntity) OnEvent(ctx context.Context,
	eventType types.EventType, chatManage *types.ChatManage, next func() *PluginError,
) *PluginError {
	if strings.ToLower(os.Getenv("NEO4J_ENABLE")) != "true" {
		logger.Debugf(ctx, "skipping extract entity, neo4j is disabled")
		return next()
	}
	// QUERY_UNDERSTAND has already classified the turn. Entities only feed the
	// knowledge-base graph search, so a greeting or chit-chat turn that skips
	// KB retrieval must not pay for this second LLM call.
	if !chatManage.NeedsRetrieval() {
		logger.Debugf(ctx, "skipping extract entity, intent %q needs no KB retrieval", chatManage.Intent)
		return next()
	}
	// SearchTargets already include access checks and resolved document/tag
	// scopes. An empty scope must not fall back to the raw request's KB IDs.
	allKBIDs := chatManage.SearchTargets.GetAllKnowledgeBaseIDs()
	if len(allKBIDs) == 0 {
		return next()
	}

	// Prefer the rewritten query: it resolves pronouns and ellipsis from the
	// conversation, which the raw follow-up question lacks.
	query := chatManage.Query
	if rewritten := strings.TrimSpace(chatManage.RewriteQuery); rewritten != "" {
		query = rewritten
	}

	model, err := p.modelService.GetChatModel(chatManage.ChatModelContext(ctx), chatManage.ChatModelID)
	if err != nil {
		logger.Errorf(ctx, "Failed to get model, session_id: %s, error: %v", chatManage.SessionID, err)
		return next()
	}

	// Batch retrieve all knowledge bases
	kbs, err := p.knowledgeBaseRepo.GetKnowledgeBaseByIDs(ctx, allKBIDs)
	if err != nil {
		logger.Errorf(ctx, "failed to get knowledge bases: %v", err)
		return next()
	}

	// Check if any knowledge base has ExtractConfig enabled and collect their IDs
	enabledKBSet := make(map[string]struct{})
	for _, kb := range kbs {
		if kb.ExtractConfig != nil && kb.ExtractConfig.Enabled {
			enabledKBSet[kb.ID] = struct{}{}
		}
	}
	if len(enabledKBSet) == 0 {
		logger.Debugf(ctx, "no knowledge base has extract config enabled")
		return next()
	}

	// Save enabled knowledge base IDs for later use in search_entity
	enabledKBIDs := make([]string, 0, len(enabledKBSet))
	for id := range enabledKBSet {
		enabledKBIDs = append(enabledKBIDs, id)
	}
	chatManage.EntityKBIDs = enabledKBIDs

	template := &types.PromptTemplateStructured{
		Description: p.template.Description,
		Examples:    p.template.Examples,
	}
	extractor := NewExtractor(model, template)
	graph, err := extractor.Extract(ctx, query)
	if err != nil {
		logger.Errorf(ctx, "Failed to extract entities, session_id: %s, error: %v", chatManage.SessionID, err)
		return next()
	}
	nodes := []string{}
	for _, node := range graph.Node {
		nodes = append(nodes, node.Name)
	}
	logger.Debugf(ctx, "extracted node: %v", nodes)
	chatManage.Entity = nodes
	return next()
}

// Graph extraction can return many nodes and relations; 4096 tokens can truncate the JSON payload.
const entityExtractionMaxTokens = 8192

// ErrModelDeclined marks an LLM response that is prose rather than the
// requested structured output — typically a refusal for chunks that carry
// no extractable entities (table-of-contents pages, prompts with no content).
// Retrying the same input cannot change the outcome (issue #3600), so the
// async chunk-extraction task treats it as a skip. Other callers (the
// /initialization "try extract" endpoint, query-side entity extraction)
// keep reporting it as a failure.
var ErrModelDeclined = errors.New("model output is prose, not extractable structured content")

// previewDeclinedText truncates the model's prose for compact error logs.
func previewDeclinedText(s string) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) > 120 {
		return string(runes[:120]) + "…"
	}
	return string(runes)
}

// modelStoppedOnItsOwn reports whether finish_reason proves the model ended
// its answer by itself, which is the only case where a prose answer can be
// read as a refusal. Budget exhaustion (every spelling IsLengthFinishReason
// accepts), a stream that broke before the stop event ("incomplete"), and an
// adapter that reports no reason at all are treated as possible truncation.
func modelStoppedOnItsOwn(reason string) bool {
	r := strings.ToLower(strings.TrimSpace(reason))
	return r != "" && r != types.FinishReasonIncomplete && !IsLengthFinishReason(r)
}

// Extractor is a struct for extracting entities
type Extractor struct {
	chat     chat.Chat
	formater *Formater
	template *types.PromptTemplateStructured
	chatOpt  *chat.ChatOptions
}

// NewExtractor creates a new extractor
func NewExtractor(
	chatModel chat.Chat,
	template *types.PromptTemplateStructured,
) Extractor {
	think := false
	return Extractor{
		chat:     chatModel,
		formater: NewFormater(),
		template: template,
		chatOpt: &chat.ChatOptions{
			Temperature: 0.3,
			MaxTokens:   entityExtractionMaxTokens,
			Thinking:    &think,
		},
	}
}

// Extract extracts entities from content
func (e *Extractor) Extract(ctx context.Context, content string) (*types.GraphData, error) {
	generator := NewQAPromptGenerator(e.formater, e.template)

	// logger.Debugf(ctx, "chat system: %s", generator.System(ctx))
	// logger.Debugf(ctx, "chat user: %s", generator.User(ctx, content))

	modelCtx := types.WithLLMCallMetadata(ctx, "entity_extraction", "")
	chatResponse, err := e.chat.Chat(modelCtx, generator.Render(ctx, content), e.chatOpt)
	if err != nil {
		logger.Errorf(ctx, "failed to chat: %v", err)
		return nil, err
	}

	graph, err := e.formater.ParseGraph(ctx, chatResponse.Content)
	if err != nil {
		if errors.Is(err, ErrModelDeclined) && !modelStoppedOnItsOwn(chatResponse.FinishReason) {
			// The output budget ran out (or the stream broke) before any JSON
			// was written, e.g. the model spent it on prose "Step 1/Step 2"
			// reasoning. That is truncation, not a refusal: keep it retriable.
			// %v drops the ErrModelDeclined wrap on purpose.
			err = fmt.Errorf("graph extraction stopped before JSON (finish_reason=%q): %v",
				chatResponse.FinishReason, err)
		}
		logger.Errorf(ctx, "failed to parse graph: %v", err)
		return nil, err
	}
	// e.RemoveUnknownRelation(ctx, graph)
	return graph, nil
}

// RemoveUnknownRelation removes unknown relations from graph
func (e *Extractor) RemoveUnknownRelation(ctx context.Context, graph *types.GraphData) {
	relationType := make(map[string]bool)
	for _, tag := range e.template.Tags {
		relationType[tag] = true
	}

	relationNew := make([]*types.GraphRelation, 0)
	for _, relation := range graph.Relation {
		if _, ok := relationType[relation.Type]; ok {
			relationNew = append(relationNew, relation)
		} else {
			logger.Infof(ctx, "Unknown relation type %s with %v, ignore it", relation.Type, e.template.Tags)
		}
	}
	graph.Relation = relationNew
}

// QAPromptGenerator is a struct for generating QA prompts
type QAPromptGenerator struct {
	Formater        *Formater
	Template        *types.PromptTemplateStructured
	ExamplesHeading string
	QuestionHeading string
	QuestionPrefix  string
	AnswerPrefix    string
}

// NewQAPromptGenerator creates a new QA prompt generator
func NewQAPromptGenerator(formater *Formater, template *types.PromptTemplateStructured) *QAPromptGenerator {
	return &QAPromptGenerator{
		Formater:        formater,
		Template:        template,
		ExamplesHeading: "# Examples",
		QuestionHeading: "# Question",
		QuestionPrefix:  "Q: ",
		AnswerPrefix:    "A: ",
	}
}

// System generates a system prompt
func (qa *QAPromptGenerator) System(ctx context.Context) string {
	promptLines := []string{}

	if len(qa.Template.Tags) == 0 {
		promptLines = append(promptLines, qa.Template.Description)
	} else {
		tags, _ := json.Marshal(qa.Template.Tags)
		promptLines = append(promptLines, fmt.Sprintf(qa.Template.Description, string(tags)))
	}
	if len(qa.Template.Examples) > 0 {
		promptLines = append(promptLines, qa.ExamplesHeading)
		for _, example := range qa.Template.Examples {
			// Question
			promptLines = append(promptLines, fmt.Sprintf("%s%s", qa.QuestionPrefix, strings.TrimSpace(example.Text)))

			// Answer
			answer, err := qa.Formater.formatExtraction(example.Node, example.Relation)
			if err != nil {
				return ""
			}
			promptLines = append(promptLines, fmt.Sprintf("%s%s", qa.AnswerPrefix, answer))

			// new line
			promptLines = append(promptLines, "")
		}
	}
	return strings.Join(promptLines, "\n")
}

// User generates a user prompt
func (qa *QAPromptGenerator) User(ctx context.Context, question string) string {
	promptLines := []string{}
	promptLines = append(promptLines, qa.QuestionHeading)
	promptLines = append(promptLines, fmt.Sprintf("%s%s", qa.QuestionPrefix, question))
	promptLines = append(promptLines, qa.AnswerPrefix)
	return strings.Join(promptLines, "\n")
}

// Render renders a prompt
func (qa *QAPromptGenerator) Render(ctx context.Context, question string) []chat.Message {
	return []chat.Message{
		{
			Role:    "system",
			Content: qa.System(ctx),
		},
		{
			Role:    "user",
			Content: qa.User(ctx, question),
		},
	}
}

// FormatType is a type for format types
type FormatType string

const (
	// FormatTypeJSON is a format type for JSON
	FormatTypeJSON FormatType = "json"
	// FormatTypeYAML is a format type for YAML
	FormatTypeYAML FormatType = "yaml"
)

const (
	_FENCE_START   = "```"
	_LANGUAGE_TAG  = `(?P<lang>[A-Za-z0-9_+-]+)?`
	_FENCE_NEWLINE = `(?:\s*\n)?`
	_FENCE_BODY    = `(?P<body>[\s\S]*?)`
	_FENCE_END     = "```"
)

var _FENCE_RE = regexp.MustCompile(
	_FENCE_START + _LANGUAGE_TAG + _FENCE_NEWLINE + _FENCE_BODY + _FENCE_END,
)

// Formater is a struct for formatting entities
type Formater struct {
	attributeSuffix string
	formatType      FormatType
	useFences       bool
	nodePrefix      string

	relationSource string
	relationTarget string
	relationPrefix string
}

// NewFormater creates a new formater
func NewFormater() *Formater {
	return &Formater{
		attributeSuffix: "_attributes",
		formatType:      FormatTypeJSON,
		useFences:       true,
		nodePrefix:      "entity",
		relationSource:  "entity1",
		relationTarget:  "entity2",
		relationPrefix:  "relation",
	}
}

// formatExtraction formats extraction
func (f *Formater) formatExtraction(nodes []*types.GraphNode, relations []*types.GraphRelation) (string, error) {
	items := make([]map[string]interface{}, 0)
	for _, node := range nodes {
		item := map[string]interface{}{
			f.nodePrefix: node.Name,
		}
		if len(node.Attributes) > 0 {
			item[fmt.Sprintf("%s%s", f.nodePrefix, f.attributeSuffix)] = node.Attributes
		}
		items = append(items, item)
	}
	for _, relation := range relations {
		item := map[string]interface{}{
			f.relationSource: relation.Node1,
			f.relationTarget: relation.Node2,
			f.relationPrefix: relation.Type,
		}
		items = append(items, item)
	}
	formatted := ""
	switch f.formatType {
	default:
		formattedBytes, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return "", err
		}
		formatted = string(formattedBytes)
	}
	if f.useFences {
		formatted = f.addFences(formatted)
	}
	return formatted, nil
}

func (f *Formater) parseOutput(ctx context.Context, text string) ([]map[string]interface{}, error) {
	if text == "" {
		return nil, errors.New("empty or invalid input string")
	}
	content := f.extractContent(ctx, text)
	// logger.Debugf(ctx, "Extracted content: %s", content)
	if content == "" {
		return nil, errors.New("empty or invalid input string")
	}

	var parsed interface{}
	var err error
	if f.formatType == FormatTypeJSON {
		err = json.Unmarshal([]byte(content), &parsed)
	}
	if err != nil {
		// Distinguish "the model answered in prose" (e.g. it declined to
		// extract a table-of-contents chunk with a Chinese "抱歉…" refusal)
		// from "the model produced JSON that is malformed/truncated". A
		// refusal contains no JSON structure at all; retrying the exact
		// same input can never succeed, so callers treat it as a terminal
		// skip instead of a retriable failure (issue #3600). Check the whole
		// response, not just the extracted fence: a prose fence followed by a
		// JSON one is a parse problem, not a refusal.
		if !strings.ContainsAny(text, "{[") {
			return nil, fmt.Errorf("%w: %s", ErrModelDeclined, previewDeclinedText(content))
		}
		return nil, fmt.Errorf("failed to parse %s content: %s", strings.ToUpper(string(f.formatType)), err.Error())
	}
	if parsed == nil {
		return nil, fmt.Errorf("content must be a list of extractions or a dict")
	}

	var items []interface{}
	if parsedMap, ok := parsed.(map[string]interface{}); ok {
		items = []interface{}{parsedMap}
	} else if parsedList, ok := parsed.([]interface{}); ok {
		items = parsedList
	} else {
		return nil, fmt.Errorf("expected list or dict, got %T", parsed)
	}

	itemsList := make([]map[string]interface{}, 0)
	skipped := 0
	for _, item := range items {
		if itemMap, ok := item.(map[string]interface{}); ok {
			itemsList = append(itemsList, itemMap)
		} else {
			skipped++
		}
	}
	// A stray null/string among valid objects must not discard the valid
	// ones; only an array with no object at all is an error.
	if len(itemsList) == 0 && skipped > 0 {
		return nil, fmt.Errorf("each item in the sequence must be a mapping")
	}
	if skipped > 0 {
		logger.Warnf(ctx, "graph extraction: skipped %d non-object item(s), kept %d", skipped, len(itemsList))
	}
	return itemsList, nil
}

func (f *Formater) ParseGraph(ctx context.Context, text string) (*types.GraphData, error) {
	matchData, err := f.parseOutput(ctx, text)
	if err != nil {
		// A prose refusal comes back wrapped in ErrModelDeclined; the caller
		// decides whether that is a skip (async chunk task) or a failure.
		return nil, err
	}
	if len(matchData) == 0 {
		logger.Debugf(ctx, "received empty extraction data.")
		return &types.GraphData{}, nil
	}
	// mm, _ := json.Marshal(matchData)
	// logger.Debugf(ctx, "Parsed graph data: %s", string(mm))

	var nodes []*types.GraphNode
	var relations []*types.GraphRelation

	for _, group := range matchData {
		group = f.normalizeGraphGroup(group)
		switch {
		case group[f.nodePrefix] != nil:
			attributes := make([]string, 0)
			attributesKey := f.nodePrefix + f.attributeSuffix
			if attr, ok := group[attributesKey].([]interface{}); ok {
				for _, v := range attr {
					attributes = append(attributes, fmt.Sprintf("%v", v))
				}
			}
			nodes = append(nodes, &types.GraphNode{
				Name:       fmt.Sprintf("%v", group[f.nodePrefix]),
				Attributes: attributes,
			})
		case group[f.relationSource] != nil && group[f.relationTarget] != nil:
			relations = append(relations, &types.GraphRelation{
				Node1: fmt.Sprintf("%v", group[f.relationSource]),
				Node2: fmt.Sprintf("%v", group[f.relationTarget]),
				Type:  fmt.Sprintf("%v", group[f.relationPrefix]),
			})
		default:
			logger.Warnf(ctx, "Unsupported graph group: %v", group)
			continue
		}
	}
	graph := &types.GraphData{
		Node:     nodes,
		Relation: relations,
	}
	f.rebuildGraph(ctx, graph)
	return graph, nil
}

// normalizeGraphGroup maps the graph schemas LLMs commonly emit onto the
// canonical keys ParseGraph understands (Tencent/WeKnora#2256). Before this,
// only `entity` / `entity1` / `entity2` / `relation` were recognised and
// every other valid schema hit "Unsupported graph group" and was silently
// dropped — the chunk task still reported done, so the loss was invisible.
//
// Aliases (canonical wins when both are present):
//   - source: subject, head_entity, head, source
//   - target: object, tail_entity, tail, target
//   - type: predicate, relation_type, relationship_type, type
//   - node attributes: attributes, attrs (besides entity_attributes)
//
// Endpoints may also be nested objects — {"head": {"text": "Alice",
// "type": "person", "attrs": [...]}} — whose text (or name) is the node.
func (f *Formater) normalizeGraphGroup(group map[string]interface{}) map[string]interface{} {
	if group == nil {
		return group
	}
	out := make(map[string]interface{}, len(group))
	for k, v := range group {
		out[k] = v
	}
	// Flatten nested endpoint objects on the canonical keys first.
	for _, key := range []string{f.relationSource, f.relationTarget} {
		if text, ok := graphEndpointText(out[key]); ok {
			out[key] = text
		}
	}
	fill := func(dst string, aliases ...string) {
		if out[dst] != nil {
			return
		}
		for _, alias := range aliases {
			v, ok := out[alias]
			if !ok || v == nil {
				continue
			}
			if text, isObject := graphEndpointText(v); isObject {
				out[dst] = text
			} else {
				out[dst] = v
			}
			return
		}
	}
	fill(f.relationSource, "subject", "head_entity", "head", "source")
	fill(f.relationTarget, "object", "tail_entity", "tail", "target")
	fill(f.relationPrefix, "predicate", "relation_type", "relationship_type", "type")
	if out[f.nodePrefix+f.attributeSuffix] == nil {
		for _, alias := range []string{"attributes", "attrs"} {
			if v, ok := out[alias]; ok && v != nil {
				out[f.nodePrefix+f.attributeSuffix] = v
				break
			}
		}
	}
	return out
}

// graphEndpointText reads the display text out of a nested endpoint object
// such as {"text": "Alice", "type": "person"}. It reports false for anything
// that is not such an object, so scalar values pass through unchanged.
func graphEndpointText(v interface{}) (string, bool) {
	m, ok := v.(map[string]interface{})
	if !ok {
		return "", false
	}
	for _, key := range []string{"text", "name"} {
		if s, ok := m[key].(string); ok && s != "" {
			return s, true
		}
	}
	return "", false
}

func (f *Formater) rebuildGraph(ctx context.Context, graph *types.GraphData) {
	nodeMap := make(map[string]*types.GraphNode)
	nodes := make([]*types.GraphNode, 0, len(graph.Node))
	for _, node := range graph.Node {
		if prenode, ok := nodeMap[node.Name]; ok {
			logger.Infof(ctx, "Duplicate node ID: %s, merge attribute", node.Name)
			// 修复panic：检查Attributes是否为nil
			if node.Attributes == nil {
				node.Attributes = make([]string, 0)
			}
			if prenode.Attributes != nil {
				node.Attributes = append(node.Attributes, prenode.Attributes...)
			}
			continue
		}
		nodeMap[node.Name] = node
		nodes = append(nodes, node)
	}

	relations := make([]*types.GraphRelation, 0, len(graph.Relation))
	for _, relation := range graph.Relation {
		if relation.Node1 == relation.Node2 {
			logger.Infof(ctx, "Duplicate relation, ignore it")
			continue
		}

		if _, ok := nodeMap[relation.Node1]; !ok {
			node := &types.GraphNode{Name: relation.Node1}
			nodes = append(nodes, node)
			nodeMap[relation.Node1] = node
			logger.Infof(ctx, "Add unknown source node ID: %s", relation.Node1)
		}
		if _, ok := nodeMap[relation.Node2]; !ok {
			node := &types.GraphNode{Name: relation.Node2}
			nodes = append(nodes, node)
			nodeMap[relation.Node2] = node
			logger.Infof(ctx, "Add unknown target node ID: %s", relation.Node2)
		}

		relations = append(relations, relation)
	}
	*graph = types.GraphData{
		Node:     nodes,
		Relation: relations,
	}
}

func (f *Formater) extractContent(ctx context.Context, text string) string {
	if !f.useFences {
		return strings.TrimSpace(text)
	}
	validTags := map[FormatType]map[string]struct{}{
		FormatTypeYAML: {"yaml": {}, "yml": {}},
		FormatTypeJSON: {"json": {}},
	}
	matches := _FENCE_RE.FindAllStringSubmatch(text, -1)
	var candidates []string
	for _, match := range matches {
		lang := match[1]
		body := match[2]
		if f.isValidLanguageTag(lang, validTags) {
			candidates = append(candidates, body)
		}
	}
	switch {
	case len(candidates) == 1:
		return strings.TrimSpace(candidates[0])

	case len(candidates) > 1:
		logger.Warnf(ctx, "multiple candidates found: %d", len(candidates))
		return strings.TrimSpace(candidates[0])

	case len(matches) == 1:
		logger.Debugf(ctx, "no candidate found, use first match without language tag: %s", matches[0][1])
		return strings.TrimSpace(matches[0][2])

	case len(matches) > 1:
		logger.Warnf(ctx, "multiple matches found: %d", len(matches))
		return strings.TrimSpace(matches[0][2])

	default:
		// Fallback strategies for cases where the fence regex fails to match.
		// This commonly happens when:
		//   1. The LLM output is truncated (no closing fence) — issue #1113 Pattern 3.
		//   2. The opening fence is malformed or surrounded by unexpected content,
		//      so the non-greedy regex falls back to the raw text — issue #1113 Pattern 1.
		// Without these fallbacks, the raw text (including backticks) is passed to
		// json.Unmarshal and fails with `invalid character '`'`.
		if extracted := stripFencesAndExtract(text, f.formatType); extracted != "" {
			logger.Debugf(ctx, "no fence match, recovered content via fallback (%d bytes)", len(extracted))
			return extracted
		}
		logger.Warnf(ctx, "no match found")
		return strings.TrimSpace(text)
	}
}

// stripFencesAndExtract attempts to recover a parseable payload from an LLM
// response when the strict fence regex fails. It handles three common cases:
//
//  1. Truncated responses with an opening ```lang fence but no closing fence
//     (LLM hit max_tokens mid-output).
//  2. Responses where the JSON/YAML body is preceded or followed by prose
//     and the fences are present but malformed.
//  3. Responses with no fences at all but a recognizable JSON object/array
//     embedded in surrounding text.
//
// It returns an empty string when no plausible payload can be recovered, so
// callers can fall back to their own behavior.
func stripFencesAndExtract(text string, format FormatType) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}

	// Case 1: opening fence present (with or without language tag) but no
	// matching closing fence. Take everything after the first fence and
	// strip any trailing backticks.
	if idx := strings.Index(trimmed, "```"); idx >= 0 {
		rest := trimmed[idx+3:]
		// Drop optional language tag on the same line.
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			firstLine := strings.TrimSpace(rest[:nl])
			// A pure language tag is short and alphanumeric-ish.
			if firstLine == "" || isLikelyLanguageTag(firstLine) {
				rest = rest[nl+1:]
			}
		}
		// If there is a closing fence somewhere, cut at it.
		if end := strings.Index(rest, "```"); end >= 0 {
			rest = rest[:end]
		}
		rest = strings.TrimSpace(rest)
		rest = strings.Trim(rest, "`")
		rest = strings.TrimSpace(rest)
		if rest != "" {
			return rest
		}
	}

	// Case 2: no usable fence found, but the payload may still contain a
	// JSON object/array. Extract the outermost {...} or [...] substring.
	if format == FormatTypeJSON {
		if extracted := extractJSONLike(trimmed); extracted != "" {
			return extracted
		}
	}

	return ""
}

// isLikelyLanguageTag reports whether s looks like a markdown fence language
// tag (e.g. "json", "yaml", "yml", "go"). It must be short and contain only
// characters typical for a language identifier.
func isLikelyLanguageTag(s string) bool {
	if s == "" || len(s) > 16 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '+':
		default:
			return false
		}
	}
	return true
}

// extractJSONLike returns the outermost JSON object or array substring from s,
// or an empty string if none is found. It picks whichever bracket type appears
// first in the input, which mirrors what the LLM is most likely to have
// produced. The returned slice is not validated as JSON; callers must still
// json.Unmarshal it.
func extractJSONLike(s string) string {
	objStart := strings.IndexByte(s, '{')
	arrStart := strings.IndexByte(s, '[')
	var open, closeCh byte
	var start int
	switch {
	case objStart < 0 && arrStart < 0:
		return ""
	case objStart < 0:
		open, closeCh, start = '[', ']', arrStart
	case arrStart < 0:
		open, closeCh, start = '{', '}', objStart
	case objStart < arrStart:
		open, closeCh, start = '{', '}', objStart
	default:
		open, closeCh, start = '[', ']', arrStart
	}
	// Find matching close, respecting string literals so braces/brackets
	// inside JSON strings don't unbalance the count.
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch c {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case open:
			depth++
		case closeCh:
			depth--
			if depth == 0 {
				return strings.TrimSpace(s[start : i+1])
			}
		}
	}
	return ""
}

func (f *Formater) addFences(content string) string {
	content = strings.TrimSpace(content)
	return fmt.Sprintf("```%s\n%s\n```", f.formatType, content)
}

func (f *Formater) isValidLanguageTag(lang string, validTags map[FormatType]map[string]struct{}) bool {
	if lang == "" {
		return true
	}
	tag := strings.TrimSpace(strings.ToLower(lang))
	validSet, ok := validTags[f.formatType]
	if !ok {
		return false
	}
	_, exists := validSet[tag]
	return exists
}
