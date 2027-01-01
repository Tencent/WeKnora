package api

// RerankCompat is the overlay form (every field optional) of the rerank
// settings. JSON keys are the documented names used in models.json and
// config/models.json.
type RerankCompat struct {
	Path             *string     `json:"path,omitempty"`
	SendTopN         *bool       `json:"send_top_n,omitempty"`
	SendReturnDocs   *bool       `json:"send_return_documents,omitempty"`
	ScoreScale       *ScoreScale `json:"score_scale,omitempty"`
	Truncate         *string     `json:"truncate,omitempty"`
	MaxDocuments     *int        `json:"max_documents,omitempty"`
	MaxQueryChars    *int        `json:"max_query_chars,omitempty"`
	MaxDocumentChars *int        `json:"max_document_chars,omitempty"`
	MaxRequestChars  *int        `json:"max_request_chars,omitempty"`
	MaxConcurrency   *int        `json:"max_concurrency,omitempty"`
	RequestTimeout   *int        `json:"request_timeout_seconds,omitempty"`
	// AcceptsTruncatePromptTokens marks a vLLM-class runtime.
	AcceptsTruncatePromptTokens *bool `json:"accepts_truncate_prompt_tokens,omitempty"`
	// UnsupportedReason marks a model this build cannot call.
	UnsupportedReason *string        `json:"unsupported_reason,omitempty"`
	ExtraBody         map[string]any `json:"extra_body,omitempty"`
	ImageField        *string        `json:"image_field,omitempty"`
	MaxImageBatchSize *int           `json:"max_image_batch_size,omitempty"`
	MaxImageBytes     *int           `json:"max_image_bytes,omitempty"`
	ImageMIMETypes    []string       `json:"image_mime_types,omitempty"`
}

// RerankSettings is the resolved (fully defaulted) form.
type RerankSettings struct {
	// Path is appended to the base URL by protocols that use one. Vendors
	// whose default base URL already names the full endpoint leave it empty.
	Path string
	// SendTopN asks for every document back by naming their count. Omitting
	// it means "all", which is what every protocol here does by default.
	SendTopN bool
	// SendReturnDocs asks the vendor to echo the document text. Callers index
	// into their own slice, so this is off unless a vendor needs it.
	SendReturnDocs bool
	// ScoreScale says what the returned numbers mean. See ScoreScale:
	// getting this wrong makes a relevance threshold meaningless.
	ScoreScale ScoreScale
	// Truncate is the vendor's server-side truncation setting for
	// over-long input ("END" on NIM). Empty sends nothing.
	Truncate string
	// Limits carry the documented per-request ceilings. MaxQueryChars is
	// checked on its own rather than through BatchLimits: the query is not an
	// item to be split, so an over-long one cannot be made to fit by batching.
	MaxDocuments     int
	MaxQueryChars    int
	MaxDocumentChars int
	MaxRequestChars  int
	// MaxConcurrency bounds in-flight batches when the input is split. 0
	// means the caller's default.
	MaxConcurrency int
	// RequestTimeout caps one request, in seconds. 0 uses the rerank
	// client's default (see rerank.newRerankHTTPClient).
	RequestTimeout int
	// AcceptsTruncatePromptTokens reports that this vendor is a vLLM-class
	// runtime, which is the only kind that implements the
	// `truncate_prompt_tokens` extension. It is not part of the Cohere shape
	// and appears in no managed vendor's schema, so it must never be sent to
	// one: that is how an undocumented field ends up on every request.
	AcceptsTruncatePromptTokens bool
	// UnsupportedReason is set on a catalog entry naming a rerank dialect no
	// protocol package implements. Resolve refuses it rather than letting a
	// request go out shaped for a different protocol, which surfaces as a
	// decode error far from its cause.
	UnsupportedReason string
	// TruncatePromptTokens is the budget the operator opted into on this row,
	// honoured only where AcceptsTruncatePromptTokens is set. It is a row
	// setting rather than a vendor fact because one runtime serves models
	// with different context windows. Zero sends nothing.
	TruncatePromptTokens int
	ExtraBody            map[string]any
	// ImageInput is how this endpoint takes image documents, for the models
	// whose catalog input lists image. Image documents are sent in requests
	// of their own, at most ImageBatchLimit per request; each is scored
	// against the query on its own, so their scores compare with the text
	// documents' as any two batches do.
	ImageInput
}

// DefaultRerankMaxDocuments is the conservative per-request cap applied
// when a rerank vendor declares no MaxDocuments and no MaxRequestChars.
// Without it the whole candidate set goes out in one request (Tencent/WeKnora#3559):
// the vendor's single-request ceiling is hit with an HTTP 400 and the rerank
// is silently skipped, and whether that happens depends only on whether the
// catalog row happened to carry a number. 100 is the Cohere per-search unit
// and sits below the declared ceilings of the first-party vendors that do
// state one (128-512), so it bounds the blast radius without pretending to
// be a vendor fact. Jina and SiliconFlow stay undeclared on purpose: neither
// publishes a per-request document cap (Jina batches internally by tokens;
// SiliconFlow's reference states no maximum), so inventing a number for them
// would be worse than the conservative default.
const DefaultRerankMaxDocuments = 100

// BatchLimits renders the documented ceilings for SplitBatches.
func (s RerankSettings) BatchLimits() BatchLimits {
	limits := BatchLimits{
		MaxItems:      s.MaxDocuments,
		MaxItemRunes:  s.MaxDocumentChars,
		MaxTotalRunes: s.MaxRequestChars,
	}
	if limits.MaxItems <= 0 && limits.MaxTotalRunes <= 0 {
		limits.MaxItems = DefaultRerankMaxDocuments
	}
	return limits
}

// DefaultRerank is the protocol baseline: ask for every document, expect a
// 0..1 relevance score, enforce no ceiling the vendor did not state.
func DefaultRerank() RerankSettings {
	return RerankSettings{
		ScoreScale: ScoreProbability,
	}
}
