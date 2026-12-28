package dingtalk

import (
	"fmt"
	"strings"
	"testing"
)

// The skip reason must name WeKnora's own sync download limit and carry the
// numbers from the transfer that failed, instead of a hard-coded "64 MiB" that
// reads like a DingTalk platform restriction and goes stale as soon as the
// limit is configured differently.
func TestTooLargeReasonNamesWeKnoraLimitAndAnnouncedSize(t *testing.T) {
	err := fmt.Errorf("download DingTalk document: %w: %d bytes announced, limit is %d bytes",
		errDocumentTooLarge, int64(96<<20), int64(32<<20))

	item := failedDocument("res-1", "ws-1", node{ID: "n1", Name: "big.pdf"}, err)

	if got := item.Metadata["error_reason_code"]; got != "dingtalk_document_too_large" {
		t.Fatalf("error_reason_code = %q", got)
	}
	reason := item.Metadata["error_reason"]
	if strings.Contains(reason, "64 MiB") {
		t.Fatalf("reason still hard-codes the default limit: %q", reason)
	}
	if !strings.Contains(reason, "WeKnora") {
		t.Fatalf("reason does not say whose limit it is: %q", reason)
	}
	if !strings.Contains(reason, fmt.Sprint(int64(96<<20))) {
		t.Fatalf("reason does not carry the announced size: %q", reason)
	}
	if !strings.Contains(reason, fmt.Sprint(int64(32<<20))) {
		t.Fatalf("reason does not carry the effective limit: %q", reason)
	}
}

func TestTooLargeReasonCarriesLimitFromStreamedBody(t *testing.T) {
	err := fmt.Errorf("download DingTalk document: %w of %d bytes", errDocumentTooLarge, int64(8<<20))

	item := failedDocument("res-1", "ws-1", node{ID: "n1", Name: "big.pdf"}, err)

	reason := item.Metadata["error_reason"]
	if !strings.Contains(reason, "WeKnora") {
		t.Fatalf("reason does not say whose limit it is: %q", reason)
	}
	if !strings.Contains(reason, fmt.Sprint(int64(8<<20))) {
		t.Fatalf("reason does not carry the effective limit: %q", reason)
	}
}

func TestOtherDocumentFailuresKeepTheirReason(t *testing.T) {
	item := failedDocument("res-1", "ws-1", node{ID: "n1"}, fmt.Errorf("boom"))

	if got := item.Metadata["error_reason_code"]; got != "dingtalk_document_failed" {
		t.Fatalf("error_reason_code = %q", got)
	}
	if got := item.Metadata["error_reason"]; got != "DingTalk document could not be read; retry on the next sync" {
		t.Fatalf("error_reason = %q", got)
	}
}
