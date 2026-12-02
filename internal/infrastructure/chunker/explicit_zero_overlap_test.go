package chunker

import (
	"strings"
	"testing"
)

func TestZeroOverlapDoesNotDuplicateIndexedSource(t *testing.T) {
	text := strings.Repeat("编号00123，比例12.50%，日期2026-12-03。\n", 30)
	source := []rune(text)
	for _, strategy := range []string{"", "auto"} {
		for _, diagnostic := range []bool{false, true} {
			cfg := SplitterConfig{ChunkSize: 80, ChunkOverlap: 0, Strategy: strategy}
			var chunks []Chunk
			if diagnostic {
				chunks, _ = SplitWithDiagnostics(text, cfg)
			} else {
				chunks = Split(text, cfg)
			}
			if len(chunks) < 2 {
				t.Fatal("expected a split document")
			}
			for i, chunk := range chunks {
				if chunk.Start < 0 || chunk.End > len(source) || chunk.End <= chunk.Start {
					t.Fatalf("invalid source range: %+v", chunk)
				}
				if string(source[chunk.Start:chunk.End]) != chunk.Content {
					t.Fatalf("source identity lost: %+v", chunk)
				}
				if i > 0 && chunk.Start < chunks[i-1].End {
					t.Fatalf("strategy=%q diagnostics=%v: zero overlap duplicated source at %d",
						strategy, diagnostic, i)
				}
			}
		}
	}
}

func TestNormalizeSplitterConfig_PreservesExplicitZeroOverlap(t *testing.T) {
	// Wiki-only / atomic FAQ presets store ChunkSize>0 with ChunkOverlap=0.
	cfg := NormalizeSplitterConfig(SplitterConfig{ChunkSize: 2048, ChunkOverlap: 0})
	if cfg.ChunkSize != 2048 {
		t.Fatalf("chunk size: got %d want 2048", cfg.ChunkSize)
	}
	if cfg.ChunkOverlap != 0 {
		t.Fatalf("explicit zero overlap rewritten to %d", cfg.ChunkOverlap)
	}
}

func TestEnsureDefaults_PreservesExplicitZeroOverlap(t *testing.T) {
	cfg := ensureDefaults(SplitterConfig{ChunkSize: 512, ChunkOverlap: 0})
	if cfg.ChunkOverlap != 0 {
		t.Fatalf("explicit zero overlap rewritten to %d", cfg.ChunkOverlap)
	}
	if cfg.ChunkSize != 512 {
		t.Fatalf("chunk size: got %d want 512", cfg.ChunkSize)
	}
}

func TestNormalizeSplitterConfig_EmptyStillDefaultsOverlap(t *testing.T) {
	cfg := NormalizeSplitterConfig(SplitterConfig{})
	if cfg.ChunkOverlap != DefaultChunkOverlap {
		t.Fatalf("empty config overlap: got %d want %d", cfg.ChunkOverlap, DefaultChunkOverlap)
	}
}
