package im

import (
	"testing"
	"time"
)

func TestValidateWebhookTimestamp(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)

	if err := ValidateWebhookTimestamp(now.Unix(), now); err != nil {
		t.Fatalf("expected current unix seconds to pass, got %v", err)
	}
	if err := ValidateWebhookTimestamp(now.UnixMilli(), now); err != nil {
		t.Fatalf("expected current unix millis to pass, got %v", err)
	}
	if err := ValidateWebhookTimestamp(now.Add(-4*time.Minute).Unix(), now); err != nil {
		t.Fatalf("expected 4m old timestamp to pass, got %v", err)
	}
	if err := ValidateWebhookTimestamp(now.Add(-6*time.Minute).Unix(), now); err == nil {
		t.Fatal("expected 6m old timestamp to be rejected")
	}
	if err := ValidateWebhookTimestamp(now.Add(6*time.Minute).UnixMilli(), now); err == nil {
		t.Fatal("expected 6m future millisecond timestamp to be rejected")
	}
	if err := ValidateWebhookTimestamp(0, now); err == nil {
		t.Fatal("expected zero timestamp to be rejected")
	}
	if err := ValidateWebhookTimestampString("not-a-number", now); err == nil {
		t.Fatal("expected non-numeric timestamp to be rejected")
	}
}
