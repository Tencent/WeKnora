// Package errors: parse stage error codes.
//
// These constants are the stable wire format the frontend uses to map a
// failure to a localized "what to do about it" message. Adding a new code
// is non-breaking; renaming an existing one requires a coordinated
// frontend release because the i18n keys are looked up by code.
//
// Codes are SCREAMING_SNAKE so they survive JSON case transforms and look
// distinct from Go identifiers in logs/dashboards.
package errors

const (
	// ErrCodeDocReaderTimeout — DocReader RPC exceeded
	// WEKNORA_DOCREADER_CALL_TIMEOUT (default 30m). Suggest splitting
	// large files or checking docreader load.
	ErrCodeDocReaderTimeout = "DOCREADER_TIMEOUT"

	// ErrCodeDocReaderUnavailable — no DocReader configured for the
	// requested file type / engine, or the service refused connection.
	ErrCodeDocReaderUnavailable = "DOCREADER_UNAVAILABLE"

	// ErrCodeDocReaderParseFailed — DocReader returned an explicit parse
	// error (encoding, corrupted file, OCR engine crash, ...).
	ErrCodeDocReaderParseFailed = "DOCREADER_PARSE_FAILED"

	// ErrCodeChunkingFailed — text chunking step itself failed (rare;
	// usually only on extreme-size inputs).
	ErrCodeChunkingFailed = "CHUNKING_FAILED"

	// ErrCodeEmbeddingRateLimit — embedding provider returned 429 or
	// equivalent. Suggest retrying later or scaling out.
	ErrCodeEmbeddingRateLimit = "EMBEDDING_RATE_LIMIT"

	// ErrCodeModelBudgetExceeded — workspace model budget exceeded.
	ErrCodeModelBudgetExceeded = "MODEL_BUDGET_EXCEEDED"

	// ErrCodeModelUnpriced — model pricing is missing for an enforced budget.
	ErrCodeModelUnpriced = "MODEL_UNPRICED"

	// ErrCodeEmbeddingProviderFail — non-rate-limit embedding error
	// (auth, model not found, bad input). Usually permanent without
	// config changes.
	ErrCodeEmbeddingProviderFail = "EMBEDDING_PROVIDER_FAIL"

	// ErrCodeVectorStoreWriteFailed — chunks embedded fine but the
	// vector DB write failed (quota, connectivity, schema mismatch).
	ErrCodeVectorStoreWriteFailed = "VECTORSTORE_WRITE_FAILED"

	// ErrCodeStorageQuotaExceeded — the tenant's storage quota cannot
	// absorb the index this document would add. Not a failure of the
	// embedding provider or the vector store: the write was never
	// attempted. Retrying cannot help until the quota is raised or
	// other documents are removed, so the UI must say so instead of
	// offering a plain "retry".
	ErrCodeStorageQuotaExceeded = "STORAGE_QUOTA_EXCEEDED"

	// ErrCodeMultimodalVLMFailed — a single image's OCR or caption call
	// failed. Note: per-image failures don't fail the whole parent;
	// see image_multimodal.go finalize-on-last-attempt.
	ErrCodeMultimodalVLMFailed = "MULTIMODAL_VLM_FAILED"

	// ErrCodeMultimodalAllFailed — every image task hit dead-letter.
	// The parent still completes (caption / OCR is optional content),
	// but stage status is marked failed so the UI can warn.
	ErrCodeMultimodalAllFailed = "MULTIMODAL_ALL_FAILED"

	// ErrCodeTaskTimeout — asynq retry budget exhausted. Used by the
	// dead-letter callback when promoting a task failure into a stage
	// failure. Distinct from DocReaderTimeout: this is the asynq-level
	// timeout (whole task), not the docreader-call-level timeout.
	ErrCodeTaskTimeout = "TASK_TIMEOUT"

	// ErrCodeTaskStalled — housekeeping found no progress for longer than
	// the stale threshold with nothing left queued, and failed the row.
	ErrCodeTaskStalled = "TASK_STALLED"

	// ErrCodeUnknown — fallback when a wrapped error doesn't classify.
	// The full message is still recorded in error_detail so operators
	// can debug; the UI shows a generic "see admin" hint.
	ErrCodeUnknown = "UNKNOWN"
)
