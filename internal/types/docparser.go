package types

import "strings"

// MaxInlineDocumentImages is the number of Markdown data-URI images the parser
// stores in one pass. Producers must use a file export when a document exceeds
// this budget, rather than leave unprocessed base64 in searchable content.
const MaxInlineDocumentImages = 30

// ReadRequest is the unified transport-agnostic request for document reading.
// Set FileContent for file mode, URL for URL mode.
type ReadRequest struct {
	FileContent           []byte
	FileName              string
	FileType              string
	URL                   string
	Title                 string
	ParserEngine          string
	RequestID             string
	ParserEngineOverrides map[string]string
}

// ReadResult is the transport-agnostic result of document reading.
type ReadResult struct {
	MarkdownContent string
	ImageRefs       []ImageRef
	ImageDirPath    string
	Metadata        map[string]string
	Error           string
	IsAudio         bool   // true when the result contains raw audio data needing ASR transcription
	AudioData       []byte // raw audio bytes for ASR processing
	// SourceBlocks map rune ranges of MarkdownContent back to positions in
	// the original file. Optional: engines that know no positions leave it
	// empty.
	SourceBlocks []SourceBlock
}

// ImageRef represents an image reference extracted from the document.
type ImageRef struct {
	Filename    string
	OriginalRef string
	MimeType    string
	StorageKey  string
	ImageData   []byte // inline image bytes (universal fallback for cross-machine deployments)
	// SourceLocators preserve positions known by the parser independently of
	// searchable text, including drawings on pages with no text blocks.
	SourceLocators SourceLocators
	// IsOriginal marks references that point to the originally uploaded file
	// itself (e.g. when the user uploads a standalone image). Such references
	// must not be dropped by the icon/size filter — otherwise a small image
	// upload would be silently discarded before multimodal processing.
	IsOriginal bool
}

// ConvertPreviewRequest asks the docreader to rewrite a document into a copy
// the in-browser previewer can render (today: DOCX EMF/WMF media -> PNG).
// The bytes are already authorized by the caller; the docreader does not read
// storage.
type ConvertPreviewRequest struct {
	FileContent []byte
	FileName    string
	FileType    string
	RequestID   string
}

// ConvertPreviewResult is the transport-agnostic result of a preview
// conversion. When Converted is false the caller must keep serving the
// original file; Error is only set for a fatal conversion failure (and then
// FileContent is empty too).
type ConvertPreviewResult struct {
	FileContent   []byte
	Converted     bool
	SkippedReason string
	Warnings      []string
	Error         string
}

// ParserEngineInfo describes a registered parser engine.
type ParserEngineInfo struct {
	Name              string   `json:"Name" extensions:"x-agent=engine"`
	Description       string   `json:"Description" extensions:"x-agent=description"`
	FileTypes         []string `json:"FileTypes" extensions:"x-agent=file_types"`
	Available         bool     `json:"Available" extensions:"x-agent=available"`
	UnavailableReason string   `json:"UnavailableReason" extensions:"x-agent=unavailable_reason"`
}

// --- Internal types used by chunking pipeline ---

type DocParserStorageConfig struct {
	Provider        string
	Region          string
	BucketName      string
	AccessKeyID     string
	SecretAccessKey string
	AppID           string
	PathPrefix      string
	Endpoint        string
}

type DocParserVLMConfig struct {
	ModelName     string
	BaseURL       string
	APIKey        string
	InterfaceType string
}

type ParsedChunk struct {
	Content string
	// ContextHeader is an optional context string (e.g. a Markdown heading
	// breadcrumb) that should be prepended at embedding time but is NOT
	// part of the stored Content. Lets retrieval pipelines see section
	// context without breaking End-Start == len(Content) invariants.
	ContextHeader string
	Seq           int
	Start         int
	End           int
	Images        []ParsedImage
	ChunkID       string // populated by processChunks with the actual DB UUID

	// ParentIndex is set when using parent-child chunking strategy.
	// -1 (or unset/0 for flat chunks) means this is a top-level chunk.
	// >= 0 means this is a child chunk referencing the parent at this index
	// in the ParentChunks slice of ProcessChunksOptions.
	ParentIndex int

	// SourceLocators point back into the original file.
	SourceLocators SourceLocators
}

// EmbeddingContent returns the text that should be sent to the embedding
// model: ContextHeader (if any) prepended to Content. Mirrors
// chunker.Chunk.EmbeddingContent so the choice is consistent across the
// chunker output and the indexing pipeline. Surrounding whitespace on
// Content is trimmed so leading/trailing newlines from boundary slicing
// don't dilute the embedded vector.
func (c ParsedChunk) EmbeddingContent() string {
	body := strings.TrimSpace(c.Content)
	if c.ContextHeader == "" {
		return body
	}
	return c.ContextHeader + "\n\n" + body
}

// ParsedParentChunk represents a parent chunk in the parent-child strategy.
// Parent chunks are stored in DB for context retrieval but NOT vector-indexed.
type ParsedParentChunk struct {
	Content        string
	Seq            int
	Start          int
	End            int
	SourceLocators SourceLocators
}

type ParsedImage struct {
	URL         string
	Caption     string
	OCRText     string
	OriginalURL string
	Start       int
	End         int
}
