package vlm

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// TestRemoteAPIVLMMultiContentDropsImages pins the silent-image-loss probe: a
// row whose Chat Completions compat pins supports_multi_content=false makes
// every Predict lose its images in the request builder. The probe must report
// exactly that so the caption pipeline can flag it on the image span.
func TestRemoteAPIVLMMultiContentDropsImages(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	server := newVLMChatTestServer(t, new(map[string]interface{}))
	defer server.Close()

	pinned, err := NewRemoteAPIVLM(&Config{
		BaseURL:   server.URL,
		ModelName: "vlm-test",
		APIKey:    "sk-test",
		Provider:  "generic",
		Spec: &types.ModelSpecOverride{
			Compat: map[string]any{"supports_multi_content": false},
		},
	})
	if err != nil {
		t.Fatalf("NewRemoteAPIVLM(pinned): %v", err)
	}
	if !pinned.MultiContentDropsImages() {
		t.Fatal("MultiContentDropsImages() = false, want true for a supports_multi_content=false row")
	}

	defaults, err := NewRemoteAPIVLM(&Config{
		BaseURL:   server.URL,
		ModelName: "vlm-test",
		APIKey:    "sk-test",
		Provider:  "generic",
	})
	if err != nil {
		t.Fatalf("NewRemoteAPIVLM(defaults): %v", err)
	}
	if defaults.MultiContentDropsImages() {
		t.Fatal("MultiContentDropsImages() = true, want false for default settings")
	}
}

// The wrappers must stay transparent to the probe or a traced/debugged VLM
// hides the silent loss again.
func TestVLMWrappersForwardMultiContentProbe(t *testing.T) {
	dropping := vlmProbeFixture{drops: true}
	plain := vlmProbeFixture{drops: false}

	if got := (&debugVLM{inner: dropping}).MultiContentDropsImages(); !got {
		t.Fatal("debugVLM lost the probe")
	}
	if got := (&langfuseVLM{inner: dropping}).MultiContentDropsImages(); !got {
		t.Fatal("langfuseVLM lost the probe")
	}
	wrapped, err := wrapVLMConcurrency(dropping, 1, nil)
	if err != nil {
		t.Fatalf("wrapVLMConcurrency: %v", err)
	}
	probe, ok := wrapped.(interface{ MultiContentDropsImages() bool })
	if !ok {
		t.Fatal("concurrencyVLM dropped the probe entirely")
	}
	if !probe.MultiContentDropsImages() {
		t.Fatal("concurrencyVLM lost the probe")
	}
	if (&debugVLM{inner: plain}).MultiContentDropsImages() {
		t.Fatal("debugVLM invented the probe")
	}
}

// vlmProbeFixture is a minimal VLM double carrying only the probe.
type vlmProbeFixture struct {
	VLM
	drops bool
}

func (f vlmProbeFixture) MultiContentDropsImages() bool { return f.drops }
