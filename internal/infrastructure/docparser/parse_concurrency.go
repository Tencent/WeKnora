package docparser

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync/atomic"

	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// Heavyweight parsing backends called directly from Go — self-hosted MinerU,
// MinerU Cloud, WeKnora Cloud, and both PaddleOCR-VL flavors — are reached over
// HTTP by the readers this package builds. Those calls never enter the Python
// docreader, so DOCREADER_*_MAX_WORKERS cannot bound them: a batch import of
// large documents issues one concurrent parse per in-flight knowledge task and
// saturates the backend, which then answers 409/503 and fails the whole batch
// (issue #1256).
//
// Gating these engines at reader construction — the one place every caller
// funnels through (the knowledge pipeline and temporary/chat-attachment
// documents both go via NewReader) — keeps the backend inside its capacity
// without scattering semaphores across call sites. Keys are per engine and endpoint, so a
// saturated MinerU deployment cannot consume the budget set aside for, say,
// WeKnora Cloud.
//
// The semaphore itself is the process-wide (Redis-backed, or in-process in Lite
// mode) governor from internal/models/limiter, shared with the model clients.

// parseMaxConcurrencyDefault is the per-engine cap applied when
// docparse.max_concurrency is unset. It mirrors DOCREADER_GRPC_MAX_WORKERS,
// the closest existing precedent for how many parses a deployment runs at
// once. Operators whose backend is smaller (a single MinerU box, say) should
// lower it; 0 or negative disables gating.
const parseMaxConcurrencyDefault = 4

// parseLimiterKeyPrefix namespaces the parse semaphores so they can never
// collide with the per-model semaphores sharing the same governor.
const parseLimiterKeyPrefix = "docparse:"

// DefaultParseMaxConcurrency is the built-in per-engine parse cap. Exported so
// the system-setting registry seeds the same value it documents.
const DefaultParseMaxConcurrency = parseMaxConcurrencyDefault

// gatedParseEngines are the engines whose readers call a heavyweight backend
// directly from Go. Engines that route through the Python docreader (builtin,
// markitdown, ...) are deliberately absent: their concurrency is already
// bounded by the docreader's own worker pool, and gating them here would only
// add a second, redundant queue.
var gatedParseEngines = map[string]bool{
	MinerUEngineName:           true,
	MinerUCloudEngineName:      true,
	WeKnoraCloudEngineName:     true,
	PaddleOCRVLEngineName:      true,
	PaddleOCRVLCloudEngineName: true,
}

// parseMaxConcurrency holds the live per-engine limit. It is read on every
// gated Read so the system-setting bridge can retune it without a restart,
// matching how model.max_concurrency reaches limiter.SetGlobalLimit.
var parseMaxConcurrency atomic.Int64

func init() {
	parseMaxConcurrency.Store(parseMaxConcurrencyDefault)
}

// SetParseMaxConcurrency installs the process-wide per-engine parse limit.
// Called by the system-setting bridge at preload and after a settings change.
// A non-positive value disables gating (every call passes through).
func SetParseMaxConcurrency(limit int) {
	parseMaxConcurrency.Store(int64(limit))
}

// ParseMaxConcurrency reports the active per-engine parse limit.
func ParseMaxConcurrency() int {
	return int(parseMaxConcurrency.Load())
}

// gateParseReader wraps r so every Read holds its engine's concurrency slot.
// Non-gated engines and a nil reader are returned untouched, which keeps the
// docreader client (and the identity the routing tests assert) unchanged.
func gateParseReader(engine string, r interfaces.DocReader) interfaces.DocReader {
	if r == nil || !gatedParseEngines[engine] {
		return r
	}
	key := parseLimiterKeyPrefix + engine
	// Use the effective endpoint from the reader, after defaults and trailing
	// slash normalization. Do not expose tenant URLs in Redis or metrics.
	var endpoint string
	switch reader := r.(type) {
	case *MinerUReader:
		endpoint = reader.endpoint
	case *PaddleOCRVLReader:
		endpoint = reader.endpoint
	case *PaddleOCRVLCloudReader:
		endpoint = reader.baseURL
	}
	if endpoint != "" {
		key += fmt.Sprintf(":%x", sha256.Sum256([]byte(endpoint)))
	}
	return &gatedParseReader{engine: engine, key: key, inner: r}
}

// gatedParseReader holds one engine slot for the duration of each Read. The
// slot is held across the whole call — these parses run for minutes, and the
// Redis lease's heartbeat (limiter.hold) is what keeps a long parse from being
// mistaken for a dead holder.
type gatedParseReader struct {
	engine string
	key    string
	inner  interfaces.DocReader
}

func (g *gatedParseReader) Read(
	ctx context.Context, req *types.ReadRequest,
) (*types.ReadResult, error) {
	reader, release := AcquireParseSlot(ctx, g)
	defer release()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return reader.Read(ctx, req)
}

// AcquireParseSlot waits under the caller's deadline and unwraps the reader
// so a per-call timeout can start after admission without acquiring twice.
// The caller must defer release and check ctx.Err() before starting the read.
func AcquireParseSlot(ctx context.Context, reader interfaces.DocReader) (interfaces.DocReader, func()) {
	if gated, ok := reader.(*gatedParseReader); ok {
		return gated.inner, limiter.GateResource(ctx, gated.key, ParseMaxConcurrency())
	}
	return reader, func() {}
}
