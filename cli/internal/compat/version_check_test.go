package compat_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/cli/internal/compat"
	sdk "github.com/Tencent/WeKnora/client"
)

type fakeProbeClient struct {
	info *sdk.SystemInfo
	err  error
}

func (f *fakeProbeClient) GetSystemInfo(ctx context.Context) (*sdk.SystemInfo, error) {
	return f.info, f.err
}

func TestProbe_Success(t *testing.T) {
	c := &fakeProbeClient{info: &sdk.SystemInfo{Version: "1.2.3"}}
	got, err := compat.Probe(context.Background(), c)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if got.ServerVersion != "1.2.3" {
		t.Errorf("ServerVersion = %q, want %q", got.ServerVersion, "1.2.3")
	}
	if got.ProbedAt.IsZero() {
		t.Error("ProbedAt should be set")
	}
}

func TestProbe_Error(t *testing.T) {
	c := &fakeProbeClient{err: errors.New("HTTP error 500: down")}
	_, err := compat.Probe(context.Background(), c)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestProbe_MissingSystemInfo(t *testing.T) {
	for name, body := range map[string]string{
		"absent data": `{"success":true}`,
		"null data":   `{"success":true,"data":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/system/info" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, body)
			}))
			t.Cleanup(server.Close)

			got, err := compat.Probe(context.Background(), sdk.NewClient(server.URL))
			if got != nil || err == nil || !strings.Contains(err.Error(), "missing data") {
				t.Fatalf("Probe() = (%v, %v), want a missing data error", got, err)
			}
		})
	}
}
