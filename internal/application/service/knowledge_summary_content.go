package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// defaultMaxInputChars is the default maximum characters used as input for
// summary generation. The document profile (short summary, gist, topics,
// type, one question) is decided by the head of a document; 8k characters
// keeps the per-document cost a quarter of the previous 24k without changing
// what the profile can say.
const defaultMaxInputChars = 1024 * 8

// defaultSummaryMaxTokens bounds the JSON profile reply; every field is short.
const defaultSummaryMaxTokens = 1024

// documentSummaryResult is what one profiling call yields: the short summary
// stored in knowledge.Description plus the structured profile, when the model
// returned parseable JSON.
type documentSummaryResult struct {
	Summary string
	Profile *types.KnowledgeProfile
}

// documentProfileOutput mirrors the JSON contract of generate_summary.yaml.
type documentProfileOutput struct {
	Summary         string   `json:"summary"`
	Gist            string   `json:"gist"`
	Topics          []string `json:"topics"`
	DocType         string   `json:"doc_type"`
	TypicalQuestion string   `json:"typical_question"`
}

// normalizeSummaryReplyContent strips a UTF-8 BOM, the surrounding whitespace
// and one markdown code fence from a summary reply, so shape detection and
// parsing look at the same text. A fence without a newline carries no payload
// we can classify, so it normalizes to the empty string.
func normalizeSummaryReplyContent(content string) string {
	content = strings.TrimSpace(strings.TrimPrefix(content, "\uFEFF"))
	if rest, ok := strings.CutPrefix(content, "```"); ok {
		// Drop the fence's info string (```json) and the newline after it.
		idx := strings.IndexByte(rest, '\n')
		if idx < 0 {
			return ""
		}
		content = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest[idx+1:]), "```"))
	}
	return content
}

// summaryReplyIsJSONShaped reports whether the reply really is a structured
// JSON payload, either directly or inside a markdown code fence. Only such
// replies are held to the structured contract below; anything else is a
// legacy plain-text summary.
//
// An object opening ("{") always counts, parseable or not: half an object is
// exactly the reply that must never be stored as a summary. A bracket opening
// is ambiguous — "[1] …" and "[文档摘要] …" are prose with a leading citation,
// not broken JSON — so it only counts when the reply is a JSON array or opens
// an array of objects/strings.
func summaryReplyIsJSONShaped(content string) bool {
	content = normalizeSummaryReplyContent(content)
	if content == "" {
		return false
	}
	switch content[0] {
	case '{':
		return true
	case '[':
		var arr []json.RawMessage
		if json.Unmarshal([]byte(content), &arr) == nil {
			return true
		}
		first := strings.TrimLeft(content[1:], " \t\r\n")
		return strings.HasPrefix(first, "{") ||
			strings.HasPrefix(first, "[") ||
			strings.HasPrefix(first, `"`)
	default:
		return false
	}
}

// parseDocumentSummaryOutput accepts both the structured JSON reply and a
// legacy plain-text summary (custom templates, older models). Plain text is
// stored as the summary with no profile, so nothing that worked before
// regresses; only the knowledge-base aggregation loses that document's topics.
//
// A reply that opens like JSON is held to the JSON contract instead: a broken
// object (output cut off at MaxTokens, an unescaped newline inside a string)
// or an object with no usable text returns errSummaryOutputNotParsable. The
// raw reply used to be stored as the summary, which put half a JSON object in
// knowledges.description, marked the summary completed so Asynq never retried
// it, and embedded the same fragment into the RAG index.
func parseDocumentSummaryOutput(content string) (*documentSummaryResult, error) {
	// Some providers prefix the reply with a UTF-8 BOM; TrimSpace alone would
	// leave it in place, hide the "{" and let half an object through as prose.
	content = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(content), "\uFEFF"))
	if content == "" {
		return nil, errEmptySummaryOutput
	}
	jsonShaped := summaryReplyIsJSONShaped(content)
	var out documentProfileOutput
	parseErr := common.ParseLLMJsonResponse(content, &out)
	if parseErr != nil && jsonShaped {
		// A model without response_format support can still emit ASCII
		// quotes inside string values without escaping them; the quote that
		// follows the quoted term then breaks the JSON mid-string. One
		// repair pass is worth trying before the reply is rejected.
		if repaired := common.RepairUnescapedQuotes(content); repaired != content {
			if common.ParseLLMJsonResponse(repaired, &out) == nil {
				parseErr = nil
			}
		}
	}
	if parseErr != nil {
		if jsonShaped {
			return nil, fmt.Errorf("%w: %w", errSummaryOutputNotParsable, parseErr)
		}
		// Legacy plain text: keep it as the summary with no profile.
		return &documentSummaryResult{Summary: content}, nil
	}
	summary := strings.TrimSpace(out.Summary)
	profile := (&types.KnowledgeProfile{
		Gist:            out.Gist,
		Topics:          out.Topics,
		DocType:         out.DocType,
		TypicalQuestion: out.TypicalQuestion,
	}).Normalize()
	if summary == "" && profile != nil {
		summary = profile.Gist
	}
	if summary == "" {
		if jsonShaped {
			// JSON without usable text is as unusable as broken JSON: the
			// caller must fail the attempt instead of storing the object.
			return nil, errSummaryOutputNotParsable
		}
		// Plain text that happened to contain balanced JSON punctuation.
		return &documentSummaryResult{Summary: content}, nil
	}
	return &documentSummaryResult{Summary: summary, Profile: profile}, nil
}

// buildSummaryChunkContent is the text embedded for the document-level
// summary chunk. The gist leads so the vector reflects the headline first.
func buildSummaryChunkContent(summary string, profile *types.KnowledgeProfile) string {
	summary = strings.TrimSpace(summary)
	if profile != nil {
		gist := strings.TrimSpace(profile.Gist)
		if gist != "" && !strings.EqualFold(gist, summary) {
			return "# Summary\n" + gist + "\n\n" + summary
		}
	}
	return "# Summary\n" + summary
}

// imageDominatedTextThreshold is the rune count below which a document is
// considered "image-dominated" — i.e. the body text is so sparse that we
// should fall back to full image enrichment (caption + OCR) for the summary
// LLM call. Above this threshold the document has enough native text that
// caption-only enrichment is preferable (OCR text from incidental figures
// would otherwise add noise without contributing to the main topic).
const imageDominatedTextThreshold = 200

// errInsufficientSummaryContent signals that getSummary refused to call the
// LLM because the document had no usable text after image markup was stripped
// (typical for scanned PDFs where VLM OCR yielded nothing). Callers should
// mark the knowledge's summary as failed instead of falling back to the first
// chunk's raw content (which would just be a bare image reference).
var (
	errInsufficientSummaryContent = errors.New("insufficient text content for summary generation")
	errEmptySummaryOutput         = errors.New("summary model returned empty output")
	// errSummaryOutputNotParsable marks a reply that is JSON-shaped but yields
	// no usable summary text — broken JSON (cut off at the completion budget,
	// unescaped newline) or an object without summary/gist. It is deliberately
	// not stored: the raw reply is not a summary.
	errSummaryOutputNotParsable = errors.New("summary model returned JSON without a usable summary")
	// errSummaryOutputTruncated marks a reply the provider stopped at the
	// completion budget, so its JSON can never be trusted as complete.
	errSummaryOutputTruncated = errors.New("summary model output was truncated at the completion budget")
)

const summaryFallbackMaxRunes = 500

// validateSummaryOutput rejects successful model responses that contain no
// user-visible text. It only looks at the content shape: a provider that
// stopped at the completion budget can still return usable text, and the older
// plain-text consumers (custom summary templates, table/column descriptions)
// deliberately keep whatever the model produced.
func validateSummaryOutput(response *types.ChatResponse) (string, error) {
	if response == nil {
		return "", errEmptySummaryOutput
	}
	content := strings.TrimSpace(tools.StripThinkBlocks(response.Content))
	if content == "" {
		return "", errEmptySummaryOutput
	}
	return content, nil
}

// validateStructuredSummaryDocument is the validator for the document-summary
// entry point (getSummary). On top of validateSummaryOutput it rejects a reply
// the provider cut off at the completion budget — but only when the reply was
// producing a structured summary, because that is the case where the truncated
// text is half a JSON object. A plain-text summary that hit the budget is
// still usable text and keeps the legacy fallback.
//
// The shape is judged before the finish reason, so "finish_reason=length" can
// never turn a plain-text reply into a failure on its own.
func validateStructuredSummaryDocument(response *types.ChatResponse) (string, error) {
	content, err := validateSummaryOutput(response)
	if err != nil {
		return "", err
	}
	structured := summaryReplyIsJSONShaped(content)
	if structured && chatpipeline.IsLengthFinishReason(response.FinishReason) {
		return "", errSummaryOutputTruncated
	}
	return content, nil
}

// firstTextChunkSummaryFallback preserves the existing deterministic fallback:
// use the first already-ordered text chunk and cap it by runes so Chinese and
// emoji are never cut in the middle of a UTF-8 sequence.
func firstTextChunkSummaryFallback(textChunks []*types.Chunk) string {
	if len(textChunks) == 0 || textChunks[0] == nil {
		return ""
	}
	fallback := strings.TrimSpace(textChunks[0].Content)
	runes := []rune(fallback)
	if len(runes) > summaryFallbackMaxRunes {
		fallback = string(runes[:summaryFallbackMaxRunes])
	}
	return fallback
}

// checkSufficientSummaryContent returns errInsufficientSummaryContent if the
// given content does not carry enough real text (after stripping image markup)
// for an LLM summary call, and logs a warning at the call site. Returns nil
// when the content passes the threshold.
//
// Extracted so the threshold gate can be unit-tested without standing up the
// full ProcessSummaryGeneration dependency graph.
func checkSufficientSummaryContent(ctx context.Context, knowledgeID, content string) error {
	realTextLen := realTextRuneCount(content)
	if realTextLen < minTextContentRunes {
		logger.GetLogger(ctx).Warnf(
			"summary content check: knowledge %s has insufficient text after stripping image markup "+
				"(real_text_runes=%d, min=%d); skipping LLM call",
			knowledgeID, realTextLen, minTextContentRunes,
		)
		return errInsufficientSummaryContent
	}
	return nil
}

// sortChunksForSummary orders chunks for document reconstruction. Parser
// StartAt offsets stay authoritative until any chunk has been manually edited;
// after that ChunkIndex is the safer reading order.
func sortChunksForSummary(chunks []*types.Chunk) []*types.Chunk {
	sorted := make([]*types.Chunk, len(chunks))
	copy(sorted, chunks)
	edited := false
	for _, chunk := range sorted {
		if chunk.ContentRevision > 0 {
			edited = true
			break
		}
	}
	sort.Slice(sorted, func(i, j int) bool {
		if edited {
			if sorted[i].ChunkIndex != sorted[j].ChunkIndex {
				return sorted[i].ChunkIndex < sorted[j].ChunkIndex
			}
			return sorted[i].ID < sorted[j].ID
		}
		return sorted[i].StartAt < sorted[j].StartAt
	})
	return sorted
}

// getSummary generates a summary for knowledge content using an AI model
func (s *knowledgeService) getSummary(ctx context.Context,
	summaryModel chat.Chat, knowledge *types.Knowledge, chunks []*types.Chunk,
) (*documentSummaryResult, error) {
	// Get knowledge info from the first chunk
	if len(chunks) == 0 {
		return nil, fmt.Errorf("no chunks provided for summary generation")
	}

	// Determine max input chars from config
	maxInputChars := defaultMaxInputChars
	if s.config.Conversation.Summary != nil && s.config.Conversation.Summary.MaxInputChars > 0 {
		maxInputChars = s.config.Conversation.Summary.MaxInputChars
	}

	// Sort chunks for reconstruction. Parser offsets remain authoritative until
	// any chunk has been manually edited; after that ChunkIndex is safer.
	sortedChunks := sortChunksForSummary(chunks)

	// Reconstruct the document before enriching it with image info. Enrichment
	// must happen AFTER reconstruction because StartAt is based on original
	// document offsets; enriched (longer) content would break the positioning.
	chunkContents := ""
	hasEditedChunk := false
	for _, chunk := range sortedChunks {
		if chunk.ContentRevision > 0 {
			hasEditedChunk = true
			break
		}
	}
	if hasEditedChunk {
		// Parser offsets describe the immutable source. Once a replacement has
		// changed length they can no longer be applied to the effective content;
		// concatenate current chunks instead of truncating at stale offsets.
		parts := make([]string, 0, len(sortedChunks))
		for _, chunk := range sortedChunks {
			if chunk.IsEnabled && strings.TrimSpace(chunk.Content) != "" {
				parts = append(parts, chunk.Content)
			}
		}
		chunkContents = strings.Join(parts, "\n\n")
	} else {
		// Synthetic table headers are not represented in StartAt/EndAt. Match
		// real text overlap instead of slicing by source offsets.
		chunkContents = searchutil.MergeTextChunks(sortedChunks, "")
	}

	// Collect image_info from image_ocr/image_caption children and enrich
	chunkIDs := make([]string, len(sortedChunks))
	for i, c := range sortedChunks {
		chunkIDs[i] = c.ID
	}
	imageInfoMap := searchutil.CollectImageInfoByChunkIDs(ctx, s.chunkRepo, knowledge.TenantID, chunkIDs)
	mergedImageInfo := searchutil.MergeImageInfoJSON(imageInfoMap)
	if mergedImageInfo != "" {
		// For image-dominated documents (e.g. a docx whose only payload is a
		// single embedded picture, or a screenshot-only file), captions alone
		// often carry too little signal — the real content lives in OCR text.
		// Detect that case by measuring the document's real (non-image-markup)
		// text BEFORE enrichment, and switch to full enrichment (caption + OCR)
		// when the body is essentially empty. Text-heavy documents stay on the
		// caption-only path to avoid OCR noise (page headers/footers/watermarks
		// from many figures diluting the main topic).
		if realTextRuneCount(chunkContents) < imageDominatedTextThreshold {
			// Caption + OCR (no URL/original wrappers — those are pure noise
			// for the summary LLM and have been observed to trigger the
			// "image reference with no extracted text" refusal heuristic).
			chunkContents = searchutil.EnrichContentCaptionAndOCR(chunkContents, mergedImageInfo)
		} else {
			chunkContents = searchutil.EnrichContentCaptionOnly(chunkContents, mergedImageInfo)
		}
	}

	// Apply length limit: sample long content to fit within maxInputChars
	chunkContents = sampleLongContent(chunkContents, maxInputChars)

	logger.GetLogger(ctx).Infof("getSummary: content length=%d chars (max=%d) for knowledge %s",
		len([]rune(chunkContents)), maxInputChars, knowledge.ID)

	// Bail out before the LLM call when there is not enough actual text to
	// summarise. We deliberately do not pass filename/file-type metadata to the
	// LLM: scanned PDFs frequently carry filenames like "MX5280.pdf" (the
	// scanner model), and feeding that to the model would invite it to
	// hallucinate a scanner manual instead of admitting the document had no
	// extractable text.
	if err := checkSufficientSummaryContent(ctx, knowledge.ID, chunkContents); err != nil {
		return nil, err
	}

	// User-authored metadata is trusted document context. Internal ingestion
	// metadata remains excluded because it contains IDs and pipeline controls.
	contentWithMetadata := chunkContents
	if custom := knowledge.CustomMetadataText(); custom != "" {
		contentWithMetadata = "Document metadata:\n" + custom + "\n\nDocument content:\n" + chunkContents
	}
	contentWithMetadata = sampleLongContent(contentWithMetadata, maxInputChars)

	// Determine max output tokens from config
	maxTokens := defaultSummaryMaxTokens
	if s.config.Conversation.Summary != nil && s.config.Conversation.Summary.MaxCompletionTokens > 0 {
		maxTokens = s.config.Conversation.Summary.MaxCompletionTokens
	}

	// Generate summary using AI model
	summaryPrompt := types.RenderPromptPlaceholders(
		s.config.Conversation.GenerateSummaryPrompt,
		types.PlaceholderValues{"language": types.LanguageNameFromContext(ctx)},
	)
	thinking := false
	modelCtx := types.WithLLMCallMetadata(ctx, "document_summary", "")
	// Structured output is requested only for the declared strict-JSON
	// profile contract (template output_format: "json", e.g. the built-in
	// generate_summary.yaml template): a broken reply then permanently fails
	// the post-processing step, and OpenAI-compatible providers (vLLM guided
	// decoding and similar) constrain the reply to valid JSON, which keeps
	// models that write unescaped ASCII quotes inside Chinese string values
	// from breaking the object mid-string. A custom summary template answers
	// in prose on purpose and parseDocumentSummaryOutput keeps that legacy
	// path working, so its request must stay free-form: providers that
	// validate response_format would 400 a prompt without "json" in it, and
	// guided decoding would trap a prose template into JSON-only replies.
	// Providers without response_format support ignore the option either way.
	var format json.RawMessage
	if s.config.Conversation.GenerateSummaryPromptOutputFormat == "json" {
		format = utils.GenerateSchema[documentProfileOutput]()
	}
	summary, err := summaryModel.Chat(modelCtx, []chat.Message{
		{
			Role:    "system",
			Content: summaryPrompt,
		},
		{
			Role:    "user",
			Content: contentWithMetadata,
		},
	}, &chat.ChatOptions{
		Temperature: 0.3,
		MaxTokens:   maxTokens,
		Thinking:    &thinking,
		Format:      format,
	})
	if err != nil {
		logger.GetLogger(ctx).WithField("error", err).Errorf("GetSummary failed")
		return nil, err
	}
	content, err := validateStructuredSummaryDocument(summary)
	if err != nil {
		logger.GetLogger(ctx).WithField("error", err).Warnf("GetSummary returned no usable content")
		return nil, err
	}
	result, err := parseDocumentSummaryOutput(content)
	if err != nil {
		logger.GetLogger(ctx).WithField("error", err).Warnf("GetSummary returned unusable content")
		return nil, err
	}
	logger.GetLogger(ctx).WithField("summary", result.Summary).
		WithField("has_profile", result.Profile != nil).Infof("GetSummary success")
	return result, nil
}

// sampleLongContent returns content that fits within maxChars.
// For short content (≤ maxChars), it is returned as-is.
// For long content, it samples: head (60%), tail (20%), and evenly-spaced middle (20%),
// joined by "[...content omitted...]" markers so the LLM knows content was skipped.
func sampleLongContent(content string, maxChars int) string {
	runes := []rune(content)
	if len(runes) <= maxChars {
		return content
	}

	const omitMarker = "\n\n[...content omitted...]\n\n"
	omitRunes := len([]rune(omitMarker))

	// Reserve space for two omit markers (head→middle, middle→tail)
	usable := maxChars - 2*omitRunes
	if usable < 100 {
		// Fallback: just truncate
		return string(runes[:maxChars])
	}

	headLen := usable * 60 / 100
	tailLen := usable * 20 / 100
	midLen := usable - headLen - tailLen

	head := string(runes[:headLen])
	tail := string(runes[len(runes)-tailLen:])

	// Sample middle portion: take a contiguous block from the center of the document
	midStart := len(runes)/2 - midLen/2
	if midStart < headLen {
		midStart = headLen
	}
	midEnd := midStart + midLen
	if midEnd > len(runes)-tailLen {
		midEnd = len(runes) - tailLen
		midStart = midEnd - midLen
		if midStart < headLen {
			midStart = headLen
		}
	}
	middle := string(runes[midStart:midEnd])

	return head + omitMarker + middle + omitMarker + tail
}
