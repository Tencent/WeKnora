package docparser

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// probeReader records how many Reads are in flight at once and holds each one
// open until the test releases it, which is what makes the gate's cap
// observable instead of a timing guess.
type probeReader struct {
	entered chan struct{}
	release chan struct{}
	closeCh sync.Once

	mu     sync.Mutex
	active int
	peak   int
}

func newProbeReader(t *testing.T) *probeReader {
	t.Helper()
	p := &probeReader{entered: make(chan struct{}, 64), release: make(chan struct{})}
	t.Cleanup(p.close)
	return p
}

func (p *probeReader) close() {
	p.closeCh.Do(func() { close(p.release) })
}

func (p *probeReader) Read(context.Context, *types.ReadRequest) (*types.ReadResult, error) {
	p.mu.Lock()
	p.active++
	if p.active > p.peak {
		p.peak = p.active
	}
	p.mu.Unlock()

	p.entered <- struct{}{}
	<-p.release

	p.mu.Lock()
	p.active--
	p.mu.Unlock()
	return &types.ReadResult{}, nil
}

func (p *probeReader) peakConcurrency() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.peak
}

// withLocalGovernor installs a fresh in-process governor for the duration of
// the test and restores the package state afterwards — the governor is
// process-wide, so leaking it would change how later tests behave.
func withLocalGovernor(t *testing.T) {
	t.Helper()
	previous := ParseMaxConcurrency()
	t.Cleanup(func() {
		SetParseMaxConcurrency(previous)
		limiter.SetGovernor(nil, 0)
	})
	limiter.SetGovernor(limiter.NewLocalLimiter(), 0)
}

func awaitEnter(t *testing.T, entered <-chan struct{}) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a parse to enter the reader")
	}
}

func TestGatedParseReaderCapsConcurrency(t *testing.T) {
	withLocalGovernor(t)
	SetParseMaxConcurrency(1)

	probe := newProbeReader(t)
	reader := gateParseReader(MinerUEngineName, probe)

	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = reader.Read(context.Background(), &types.ReadRequest{})
		}()
	}

	awaitEnter(t, probe.entered)
	select {
	case <-probe.entered:
		t.Fatal("gate admitted a second concurrent parse while the limit is 1")
	case <-time.After(150 * time.Millisecond):
	}

	probe.close()
	wg.Wait()
	if got := probe.peakConcurrency(); got != 1 {
		t.Fatalf("peak concurrency = %d, want 1", got)
	}
}

func TestGatedParseReaderPassesThroughWhenDisabled(t *testing.T) {
	withLocalGovernor(t)
	SetParseMaxConcurrency(0)

	probe := newProbeReader(t)
	reader := gateParseReader(MinerUEngineName, probe)

	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = reader.Read(context.Background(), &types.ReadRequest{})
		}()
	}
	for range 3 {
		awaitEnter(t, probe.entered)
	}

	probe.close()
	wg.Wait()
	if got := probe.peakConcurrency(); got != 3 {
		t.Fatalf("peak concurrency = %d, want 3 (a non-positive limit disables gating)", got)
	}
}

// Docreader-bound reads are already bounded by the Python worker pool; gating
// them here would only add a second, redundant queue.
func TestGateParseReaderLeavesDocreaderPathAlone(t *testing.T) {
	remote := &stubRemote{}
	for _, engine := range []string{"", BuiltinEngineName, SimpleEngineName, AnydocEngineName, "markitdown"} {
		if got := gateParseReader(engine, remote); got != interfaces.DocReader(remote) {
			t.Errorf("engine %q was wrapped, want the docreader client untouched", engine)
		}
	}
}

// Each engine gets its own budget, so a saturated MinerU cannot starve the
// cloud readers.
func TestGatedParseReaderBudgetsArePerEngine(t *testing.T) {
	withLocalGovernor(t)
	SetParseMaxConcurrency(1)

	mineru := newProbeReader(t)
	weknora := newProbeReader(t)
	gatedMinerU := gateParseReader(MinerUEngineName, mineru)
	gatedWeKnora := gateParseReader(WeKnoraCloudEngineName, weknora)

	go func() { _, _ = gatedMinerU.Read(context.Background(), &types.ReadRequest{}) }()
	awaitEnter(t, mineru.entered)

	go func() { _, _ = gatedWeKnora.Read(context.Background(), &types.ReadRequest{}) }()
	awaitEnter(t, weknora.entered)
}

// NewReader is the single choke point every caller goes through, so the gate
// belongs there rather than at each call site.
func TestNewReaderGatesEnginesCalledDirectlyFromGo(t *testing.T) {
	withLocalGovernor(t)
	deps := ReaderDeps{
		WeKnoraCloudCredentials: func(context.Context) *types.WeKnoraCloudCredentials {
			return &types.WeKnoraCloudCredentials{AppID: "app", AppSecret: "secret"}
		},
	}

	for _, engine := range []string{
		MinerUEngineName,
		MinerUCloudEngineName,
		WeKnoraCloudEngineName,
		PaddleOCRVLEngineName,
		PaddleOCRVLCloudEngineName,
	} {
		reader, err := NewReader(context.Background(), engine, "pdf", false, deps)
		if err != nil {
			t.Fatalf("NewReader(%s): %v", engine, err)
		}
		if _, ok := reader.(*gatedParseReader); !ok {
			t.Errorf("NewReader(%s) = %T, want *gatedParseReader", engine, reader)
		}
	}
}
