package utils

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type downloadTestTransport func(*http.Request) (*http.Response, error)

func (f downloadTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type downloadTestBody struct {
	remaining int64
	read      int64
	closed    bool
	err       error
}

func (b *downloadTestBody) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if b.remaining == 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > b.remaining {
		n = b.remaining
	}
	clear(p[:int(n)])
	b.remaining -= n
	b.read += n
	return int(n), nil
}

func (b *downloadTestBody) Close() error {
	b.closed = true
	return nil
}

func TestDownloadBytesSizeLimit(t *testing.T) {
	const limit = int64(1024 * 1024)
	t.Setenv("MAX_FILE_SIZE_MB", "1")
	t.Setenv("SSRF_WHITELIST", "download.example")
	t.Setenv("SSRF_WHITELIST_EXTRA", "")
	ResetSSRFWhitelistForTest()
	t.Cleanup(ResetSSRFWhitelistForTest)
	originalClient := defaultHTTPClient
	t.Cleanup(func() { defaultHTTPClient = originalClient })

	tests := []struct {
		name          string
		contentLength int64
		size          int64
		status        int
		readErr       error
		wantErr       string
		wantRead      int64
	}{
		{name: "small body", contentLength: 4, size: 4, wantRead: 4},
		{name: "empty body"},
		{name: "exact limit", contentLength: limit, size: limit, wantRead: limit},
		{name: "exact limit without length", contentLength: -1, size: limit, wantRead: limit},
		{name: "oversized content length", contentLength: limit + 1, size: limit + 1, wantErr: "exceeds"},
		{
			name: "oversized stream without length", contentLength: -1, size: 2 * limit,
			wantErr: "exceeds", wantRead: limit + 1,
		},
		{
			name: "understated content length", contentLength: 1, size: 2 * limit,
			wantErr: "exceeds", wantRead: limit + 1,
		},
		{name: "HTTP failure", status: http.StatusNotFound, contentLength: 4, size: 4, wantErr: "HTTP 404"},
		{
			name: "read failure", contentLength: -1, readErr: errors.New("broken stream"),
			wantErr: "read body: broken stream",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := &downloadTestBody{remaining: tt.size, err: tt.readErr}
			status := tt.status
			if status == 0 {
				status = http.StatusOK
			}
			transport := downloadTestTransport(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode:    status,
					ContentLength: tt.contentLength,
					Body:          body,
					Header:        make(http.Header),
					Request:       req,
				}, nil
			})
			defaultHTTPClient = &http.Client{Transport: transport}

			data, err := DownloadBytes(context.Background(), "https://download.example/image.png")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				if data != nil {
					t.Fatal("failed download returned partial data")
				}
			} else if err != nil || int64(len(data)) != tt.size {
				t.Fatalf("download length = %d, error = %v, want %d bytes", len(data), err, tt.size)
			}
			if body.read != tt.wantRead {
				t.Errorf("read %d bytes, want %d", body.read, tt.wantRead)
			}
			if !body.closed {
				t.Error("response body was not closed")
			}
		})
	}
}

func TestDownloadBytesWithLimitBoundsReads(t *testing.T) {
	const global = int64(1 << 20)
	t.Setenv("MAX_FILE_SIZE_MB", "1")
	t.Setenv("SSRF_WHITELIST", "download.example")
	t.Setenv("SSRF_WHITELIST_EXTRA", "")
	ResetSSRFWhitelistForTest()
	t.Cleanup(ResetSSRFWhitelistForTest)
	originalClient := defaultHTTPClient
	t.Cleanup(func() { defaultHTTPClient = originalClient })
	for _, tc := range []struct {
		name                          string
		limit, length, size, wantRead int64
		wantErr                       string
	}{
		{name: "below caller limit", limit: 4, length: 3, size: 3, wantRead: 3},
		{name: "exact caller limit", limit: 4, length: 4, size: 4, wantRead: 4},
		{name: "exact limit unknown length", limit: 4, length: -1, size: 4, wantRead: 4},
		{name: "reject declared oversized body", limit: 4, length: 5, size: 5, wantErr: "exceeds"},
		{name: "stop unknown length", limit: 4, length: -1, size: 100, wantRead: 5, wantErr: "exceeds"},
		{name: "stop understated length", limit: 4, length: 1, size: 100, wantRead: 5, wantErr: "exceeds"},
		{name: "global cap declared", limit: 2 * global, length: global + 1, size: global + 1, wantErr: "exceeds"},
		{
			name: "global cap streamed", limit: 2 * global, length: -1,
			size: 2 * global, wantRead: global + 1, wantErr: "exceeds",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &downloadTestBody{remaining: tc.size}
			transport := downloadTestTransport(func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, ContentLength: tc.length, Body: body,
					Header: make(http.Header), Request: req}, nil
			})
			defaultHTTPClient = &http.Client{Transport: transport}
			data, err := DownloadBytesWithLimit(t.Context(), "https://download.example/image.png", tc.limit)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error=%v; want %q", err, tc.wantErr)
				}
				if data != nil {
					t.Fatal("failed download returned partial data")
				}
			} else if err != nil || int64(len(data)) != tc.size {
				t.Fatalf("length=%d error=%v", len(data), err)
			}
			if body.read != tc.wantRead {
				t.Errorf("read=%d; want %d", body.read, tc.wantRead)
			}
			if !body.closed {
				t.Error("response body not closed")
			}
		})
	}
}

func TestDownloadBytesWithLimitRejectsInvalidLimitBeforeRequest(t *testing.T) {
	originalClient := defaultHTTPClient
	t.Cleanup(func() { defaultHTTPClient = originalClient })
	defaultHTTPClient = &http.Client{Transport: downloadTestTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid limit must not issue an HTTP request")
		return nil, nil
	})}
	for _, limit := range []int64{0, -1} {
		data, err := DownloadBytesWithLimit(t.Context(), "https://download.example/image.png", limit)
		if err == nil || data != nil {
			t.Fatalf("limit=%d: data=%v error=%v", limit, data, err)
		}
	}
}

func TestDownloadBytesWithLimitPreservesRequestGuards(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "")
	t.Setenv("SSRF_WHITELIST_EXTRA", "")
	ResetSSRFWhitelistForTest()
	t.Cleanup(ResetSSRFWhitelistForTest)
	originalClient := defaultHTTPClient
	t.Cleanup(func() { defaultHTTPClient = originalClient })
	defaultHTTPClient = &http.Client{Transport: downloadTestTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid or canceled request must not reach transport")
		return nil, nil
	})}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := DownloadBytesWithLimit(canceled, "https://example.com/a", 4)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v; want cancellation", err)
	}
	for _, url := range []string{"file:///etc/hosts", "http://127.0.0.1/private"} {
		data, err := DownloadBytesWithLimit(t.Context(), url, 4)
		if err == nil || data != nil {
			t.Fatalf("url=%s: data=%v error=%v", url, data, err)
		}
	}
}
