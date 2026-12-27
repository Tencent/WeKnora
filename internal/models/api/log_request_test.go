package api

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/sirupsen/logrus"
)

func TestLogRequestKeepsThePromptOutOfInfo(t *testing.T) {
	var out bytes.Buffer
	l := logrus.New()
	l.SetOutput(&out)
	ctx := context.WithValue(context.Background(), types.LoggerContextKey, logrus.NewEntry(l))
	body := []byte(`{"messages":[{"role":"user","content":"CONFIDENTIAL CHUNK"}]}`)

	l.SetLevel(logrus.InfoLevel)
	LogRequest(ctx, "http://llm/v1/chat/completions", "m", body, true)
	if s := out.String(); !strings.Contains(s, "bytes=") || strings.Contains(s, "CONFIDENTIAL CHUNK") {
		t.Fatalf("INFO must name the request without its content, got %q", s)
	}

	out.Reset()
	l.SetLevel(logrus.DebugLevel)
	LogRequest(ctx, "http://llm/v1/chat/completions", "m", body, true)
	if !strings.Contains(out.String(), "CONFIDENTIAL CHUNK") {
		t.Fatalf("DEBUG still shows the body for troubleshooting, got %q", out.String())
	}
}
