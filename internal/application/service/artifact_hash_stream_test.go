package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type artifactHashReader struct {
	io.Reader
	closed bool
}

func (r *artifactHashReader) Close() error { r.closed = true; return nil }

type artifactHashFiles struct {
	interfaces.FileService
	open func() (io.ReadCloser, error)
}

func (f artifactHashFiles) GetFile(context.Context, string) (io.ReadCloser, error) { return f.open() }

type artifactHashFailingReader struct{}

func (artifactHashFailingReader) Read(p []byte) (int, error) {
	copy(p, "partial")
	return min(len(p), len("partial")), errors.New("broken stream")
}

func TestHashStoredArtifactStreamsAndCloses(t *testing.T) {
	for _, tc := range []struct{ name, content string }{
		{"empty", ""}, {"text", "hello"}, {"binary", "\x00\xff\x01\x80"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &artifactHashReader{Reader: strings.NewReader(tc.content)}
			collector := &ArtifactCollector{fileService: artifactHashFiles{
				open: func() (io.ReadCloser, error) { return reader, nil },
			}}
			expected := sha256.Sum256([]byte(tc.content))
			got := collector.hashStoredArtifact(t.Context(), types.MessageArtifact{URL: "fixture://file"})
			require.Equal(t, hex.EncodeToString(expected[:]), got)
			require.True(t, reader.closed)
		})
	}
}

func TestHashStoredArtifactDiscardsPartialHash(t *testing.T) {
	reader := &artifactHashReader{Reader: artifactHashFailingReader{}}
	collector := &ArtifactCollector{fileService: artifactHashFiles{
		open: func() (io.ReadCloser, error) { return reader, nil },
	}}
	require.Empty(t, collector.hashStoredArtifact(t.Context(), types.MessageArtifact{URL: "fixture://file"}))
	require.True(t, reader.closed)
}

// A streaming backend can reject unbounded read requests without allocating
// a whole file. Hashing must work with a fixed-size buffer for large objects.
func TestHashStoredArtifactUsesBoundedReadBuffers(t *testing.T) {
	reader := &artifactHashReader{Reader: &artifactHashBoundedReader{remaining: 8 << 20}}
	collector := &ArtifactCollector{fileService: artifactHashFiles{
		open: func() (io.ReadCloser, error) { return reader, nil },
	}}
	got := collector.hashStoredArtifact(t.Context(), types.MessageArtifact{URL: "fixture://file"})
	expected := sha256.Sum256(make([]byte, 8<<20))
	require.Equal(t, hex.EncodeToString(expected[:]), got)
	require.True(t, reader.closed)
}

type artifactHashBoundedReader struct{ remaining int64 }

func (r *artifactHashBoundedReader) Read(p []byte) (int, error) {
	if len(p) > 64<<10 {
		return 0, errors.New("read buffer exceeds streaming backend budget")
	}
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := min(int64(len(p)), r.remaining)
	clear(p[:n])
	r.remaining -= n
	return int(n), nil
}

type artifactHashZeroReader struct{}

func (artifactHashZeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

var artifactHashBenchmarkResult string

func BenchmarkHashStoredArtifact(b *testing.B) {
	collector := &ArtifactCollector{fileService: artifactHashFiles{
		open: func() (io.ReadCloser, error) {
			return io.NopCloser(io.LimitReader(artifactHashZeroReader{}, 8<<20)), nil
		},
	}}
	b.ReportAllocs()
	b.SetBytes(8 << 20)
	for b.Loop() {
		artifactHashBenchmarkResult = collector.hashStoredArtifact(
			b.Context(), types.MessageArtifact{URL: "fixture://file"},
		)
	}
}

func TestHashStoredArtifactUnavailableFile(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reader io.ReadCloser
		err    error
	}{
		{name: "open failure", err: errors.New("unavailable")},
		{name: "missing reader"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			collector := &ArtifactCollector{fileService: artifactHashFiles{
				open: func() (io.ReadCloser, error) { return tc.reader, tc.err },
			}}
			require.Empty(t, collector.hashStoredArtifact(t.Context(), types.MessageArtifact{URL: "fixture://file"}))
		})
	}
}
