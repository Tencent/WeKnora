package errors

// These source-reparse codes use the existing lower-case source failure format.
// A stage label identifies where work stopped, not a proven provider/root cause.
const (
	ErrCodeEmbeddingStageTimeout            = "embedding_stage_timeout"
	ErrCodeEmbeddingStageInterrupted        = "embedding_stage_interrupted"
	ErrCodeEmbeddingStageFailed             = "embedding_stage_failed"
	ErrCodeSourceDNSVerificationUnavailable = "source_dns_verification_unavailable"
)
