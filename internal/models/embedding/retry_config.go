package embedding

import (
	"context"
	"os"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/api"
)

// embeddingRetryPolicy keeps the shared transport retry semantics, but lets
// operators tune the budget for remote embedding calls. Ten retries bounds
// request amplification and keeps exponential backoff within duration limits.
func embeddingRetryPolicy() api.RetryPolicy {
	policy := retryPolicy()
	value := strings.TrimSpace(os.Getenv("WEKNORA_EMBED_MAX_RETRIES"))
	if value == "" {
		return policy
	}
	retries, err := strconv.Atoi(value)
	if err != nil || retries < 0 || retries > 10 {
		logger.Warnf(context.Background(),
			"[embedding] WEKNORA_EMBED_MAX_RETRIES must be an integer from 0 to 10; using %d", policy.MaxRetries)
		return policy
	}
	policy.MaxRetries = retries
	return policy
}
