package im

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// WebhookMaxTimestampSkew matches dedupTTL so a captured signed webhook payload
// cannot be replayed after its message-ID deduplication entry expires.
const WebhookMaxTimestampSkew = dedupTTL

// ValidateWebhookTimestamp validates a Unix timestamp (seconds or milliseconds)
// against now with a ±WebhookMaxTimestampSkew window.
func ValidateWebhookTimestamp(raw int64, now time.Time) error {
	if raw <= 0 {
		return fmt.Errorf("missing or invalid webhook timestamp")
	}
	var ts time.Time
	// Values >= 1e12 represent Unix milliseconds (post-2001); smaller positive
	// values represent Unix seconds.
	if raw >= 1_000_000_000_000 {
		ts = time.UnixMilli(raw)
	} else {
		ts = time.Unix(raw, 0)
	}
	skew := now.Sub(ts)
	if skew < 0 {
		skew = -skew
	}
	if skew > WebhookMaxTimestampSkew {
		return fmt.Errorf("webhook timestamp outside allowed %s window", WebhookMaxTimestampSkew)
	}
	return nil
}

// ValidateWebhookTimestampString parses a decimal Unix timestamp string (seconds
// or milliseconds) and validates it against now.
func ValidateWebhookTimestampString(raw string, now time.Time) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("missing webhook timestamp")
	}
	parsed, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid webhook timestamp %q: %w", trimmed, err)
	}
	return ValidateWebhookTimestamp(parsed, now)
}
