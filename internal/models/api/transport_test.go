package api

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestWithLLMTimeout_NoParentDeadline_AppliesDefault(t *testing.T) {
	ctx, cancel := WithLLMTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	dl, ok := ctx.Deadline()
	if !ok {
		t.Fatalf("expected deadline to be set when parent has none")
	}
	if remaining := time.Until(dl); remaining <= 0 || remaining > 50*time.Millisecond {
		t.Fatalf("unexpected remaining duration: %v", remaining)
	}
}

func TestWithLLMTimeout_ShorterParentDeadline_Respected(t *testing.T) {
	parent, parentCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer parentCancel()

	ctx, cancel := WithLLMTimeout(parent, 10*time.Second)
	defer cancel()

	dl, _ := ctx.Deadline()
	if remaining := time.Until(dl); remaining > 30*time.Millisecond {
		t.Fatalf("parent shorter deadline should be respected, got remaining=%v", remaining)
	}
}

func TestWithLLMTimeout_LongerParentDeadline_NotTruncated(t *testing.T) {
	parent, parentCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer parentCancel()

	ctx, cancel := WithLLMTimeout(parent, 50*time.Millisecond)
	defer cancel()

	dl, ok := ctx.Deadline()
	if !ok {
		t.Fatalf("deadline must be set")
	}
	if remaining := time.Until(dl); remaining < 5*time.Second {
		t.Fatalf("parent longer deadline should NOT be truncated by default, got remaining=%v", remaining)
	}
}

func TestEnvDurationSeconds(t *testing.T) {
	const key = "WEKNORA_TEST_TIMEOUT_SECONDS"

	t.Run("unset returns fallback", func(t *testing.T) {
		os.Unsetenv(key)
		if got := envDurationSeconds(key, 7*time.Second); got != 7*time.Second {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("valid value parsed", func(t *testing.T) {
		t.Setenv(key, "42")
		if got := envDurationSeconds(key, 1*time.Second); got != 42*time.Second {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("invalid falls back", func(t *testing.T) {
		t.Setenv(key, "not-a-number")
		if got := envDurationSeconds(key, 9*time.Second); got != 9*time.Second {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("non-positive falls back", func(t *testing.T) {
		t.Setenv(key, "0")
		if got := envDurationSeconds(key, 9*time.Second); got != 9*time.Second {
			t.Fatalf("got %v", got)
		}
		t.Setenv(key, "-5")
		if got := envDurationSeconds(key, 9*time.Second); got != 9*time.Second {
			t.Fatalf("got %v", got)
		}
	})
}

func TestHTTPTransportIdlePool(t *testing.T) {
	if httpTransport.MaxIdleConnsPerHost < 64 {
		t.Fatalf("MaxIdleConnsPerHost = %d, want >= 64 for concurrent Wiki/VLM traffic",
			httpTransport.MaxIdleConnsPerHost)
	}
	if httpTransport.MaxIdleConns < httpTransport.MaxIdleConnsPerHost {
		t.Fatalf("MaxIdleConns = %d, want >= MaxIdleConnsPerHost (%d)",
			httpTransport.MaxIdleConns, httpTransport.MaxIdleConnsPerHost)
	}
}

func TestFormatResponseSnippet(t *testing.T) {
	got := FormatResponseSnippet([]byte("{\n  \"choices\": [],\n  \"id\": \"req-1\"\n}"))
	if got != `{"choices":[],"id":"req-1"}` {
		t.Fatalf("FormatResponseSnippet = %q", got)
	}
	longCN := `{"msg":"` + strings.Repeat("中文", 200) + `"}`
	cut := FormatResponseSnippet([]byte(longCN))
	if !utf8.ValidString(cut) {
		t.Fatalf("FormatResponseSnippet split UTF-8 rune: %q", cut)
	}
	if !strings.Contains(cut, "...(") || len([]rune(cut)) >= len([]rune(longCN)) {
		t.Fatalf("FormatResponseSnippet did not truncate long body: %q", cut)
	}
}
