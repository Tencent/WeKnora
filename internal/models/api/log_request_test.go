package api

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/sirupsen/logrus"
)

func loggedRequest(level logrus.Level) string {
	var out bytes.Buffer
	l := logrus.New()
	l.SetOutput(&out)
	l.SetLevel(level)
	ctx := context.WithValue(context.Background(), types.LoggerContextKey, logrus.NewEntry(l))
	body := []byte(`{"messages":[{"role":"user","content":"CONFIDENTIAL CHUNK"}]}`)
	LogRequest(ctx, "http://llm/v1/chat/completions", "m", body, true)
	return out.String()
}

// LLM_DEBUG_LOG is read once at process start, so each case runs this test
// binary again with its own value.
func TestLogRequestBodyNeedsLLMDebugLog(t *testing.T) {
	if want := os.Getenv("LOG_REQUEST_TEST_CHILD"); want != "" {
		if got := logger.LLMDebugEnabled(); got != (want == "on") {
			t.Fatalf("LLMDebugEnabled() = %v in the %q case", got, want)
		}
		for _, level := range []logrus.Level{logrus.InfoLevel, logrus.DebugLevel} {
			s := loggedRequest(level)
			if !strings.Contains(s, "bytes=") {
				t.Errorf("%s: the summary line is missing, got %q", level, s)
			}
			wantBody := want == "on" && level == logrus.DebugLevel
			if strings.Contains(s, "CONFIDENTIAL CHUNK") != wantBody {
				t.Errorf("%s: body logged = %v, want %v, got %q", level, !wantBody, wantBody, s)
			}
		}
		return
	}

	for name, value := range map[string]string{"off": "", "on": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestLogRequestBodyNeedsLLMDebugLog$")
			cmd.Env = append(os.Environ(), "LOG_REQUEST_TEST_CHILD="+name, "LLM_DEBUG_LOG="+value)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}
