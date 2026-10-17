package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// ---------------------------------------------------------------------------
// Test doubles for the attribute-observed multimodal path.
// ---------------------------------------------------------------------------

// attrsVLMCall records one Predict invocation so a test can assert which
// prompt a step used and how many images it carried.
type attrsVLMCall struct {
	prompt string
	images int
}

type attrsFakeVLM struct {
	calls []attrsVLMCall
	reply func(prompt string, images int) (string, error)
}

func (f *attrsFakeVLM) Predict(_ context.Context, imgBytes [][]byte, prompt string) (string, error) {
	f.calls = append(f.calls, attrsVLMCall{prompt: prompt, images: len(imgBytes)})
	if f.reply == nil {
		return "", nil
	}
	return f.reply(prompt, len(imgBytes))
}

// PredictWithOptions is the per-call form; a fake answers it exactly as Predict
// does, since the tests pin the prompt and the call count, not the switch.
func (f *attrsFakeVLM) PredictWithOptions(
	_ context.Context, imgBytes [][]byte, prompt string, _ *vlm.PredictOptions,
) (string, error) {
	return f.Predict(context.Background(), imgBytes, prompt)
}

func (f *attrsFakeVLM) GetModelName() string { return "attrs-fake-vlm" }
func (f *attrsFakeVLM) GetModelID() string   { return "attrs-fake-vlm-id" }

var _ vlm.VLM = (*attrsFakeVLM)(nil)

// attrsFileService serves every read from memory so readImageBytes resolves
// a local:// reference without touching disk or the network.
type attrsFileService struct {
	interfaces.FileService
	body []byte
	err  error
	gets []string
}

func (s *attrsFileService) GetFile(_ context.Context, filePath string) (io.ReadCloser, error) {
	s.gets = append(s.gets, filePath)
	if s.err != nil {
		return nil, s.err
	}
	return io.NopCloser(bytes.NewReader(s.body)), nil
}

// attrsTenantRepo reports "no tenant" so resolveFileServiceForPayload falls
// back to the service's default FileService.
type attrsTenantRepo struct {
	interfaces.TenantRepository
}

func (r *attrsTenantRepo) GetTenantByID(_ context.Context, _ uint64) (*types.Tenant, error) {
	return nil, nil
}

type attrsChunkRepo struct {
	interfaces.ChunkRepository
	created []*types.Chunk
}

func (r *attrsChunkRepo) CreateChunks(_ context.Context, chunks []*types.Chunk) error {
	r.created = append(r.created, chunks...)
	return nil
}

// ListChunksByKnowledgeIDAndTypes mirrors the repository query the retry repair
// runs: this knowledge's chunks restricted to the requested types.
func (r *attrsChunkRepo) ListChunksByKnowledgeIDAndTypes(
	_ context.Context, tenantID uint64, knowledgeID string, chunkTypes []types.ChunkType,
) ([]*types.Chunk, error) {
	wanted := make(map[types.ChunkType]bool, len(chunkTypes))
	for _, chunkType := range chunkTypes {
		wanted[chunkType] = true
	}
	var out []*types.Chunk
	for _, chunk := range r.created {
		if chunk.TenantID == tenantID && chunk.KnowledgeID == knowledgeID && wanted[chunk.ChunkType] {
			out = append(out, chunk)
		}
	}
	return out, nil
}

func (r *attrsChunkRepo) DeleteChunks(_ context.Context, tenantID uint64, ids []string) error {
	doomed := make(map[string]bool, len(ids))
	for _, id := range ids {
		doomed[id] = true
	}
	kept := r.created[:0]
	for _, chunk := range r.created {
		if doomed[chunk.ID] && chunk.TenantID == tenantID {
			continue
		}
		kept = append(kept, chunk)
	}
	r.created = kept
	return nil
}

func (r *attrsChunkRepo) UpdateChunk(_ context.Context, chunk *types.Chunk) error {
	for i, c := range r.created {
		if c.ID == chunk.ID {
			r.created[i] = chunk
			return nil
		}
	}
	return fmt.Errorf("chunk %s not found", chunk.ID)
}

type attrsChunkService struct {
	interfaces.ChunkService
	repo *attrsChunkRepo
}

func (s *attrsChunkService) GetRepository() interfaces.ChunkRepository { return s.repo }

func (s *attrsChunkService) GetChunkByIDOnly(_ context.Context, id string) (*types.Chunk, error) {
	for _, c := range s.repo.created {
		if c.ID == id {
			return c, nil
		}
	}
	return nil, fmt.Errorf("chunk %s not found", id)
}

// newAttrsTestService wires a service whose file reads come from memory and
// whose knowledge base has no embedding pipeline, which makes indexChunks take
// its "nothing to index" path: the chunks are persisted and marked indexed
// without touching a retrieval engine. That keeps the test focused on the image
// pipeline rather than on the retrieval engine.
func newAttrsTestService(fileSvc interfaces.FileService, repo *attrsChunkRepo) *ImageMultimodalService {
	return &ImageMultimodalService{
		chunkService: &attrsChunkService{repo: repo},
		kbService:    &orphanKBService{kb: &types.KnowledgeBase{ID: "kb-1"}},
		tenantRepo:   &attrsTenantRepo{},
		fileSvc:      fileSvc,
	}
}

// runProcessImage drives one image through the pipeline and returns the trace
// map the per-image span is closed with — the same map Handle owns.
func runProcessImage(
	t *testing.T,
	svc *ImageMultimodalService,
	payload *types.ImageMultimodalPayload,
	fake *attrsFakeVLM,
) types.JSONMap {
	t.Helper()
	out := types.JSONMap{}
	err := svc.processImage(context.Background(), payload, fake, types.VLMConfig{}, noopSpanTracker{}, out)
	if err != nil {
		t.Fatalf("processImage: %v", err)
	}
	return out
}

// persistedAttrCounts counts a single observed attribute value written onto
// each persisted chunk — how the "the observation is stored, not just logged"
// contract is checked.
func persistedAttrCounts(t *testing.T, chunks []*types.Chunk, key string) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, chunk := range chunks {
		var infos []types.ImageInfo
		if err := json.Unmarshal([]byte(chunk.ImageInfo), &infos); err != nil {
			t.Fatalf("decode chunk image_info: %v", err)
		}
		for _, info := range infos {
			if info.Attrs.Attrs == nil {
				counts["<unset>"]++
				continue
			}
			if v, ok := info.Attrs.Attrs[key]; ok {
				counts[fmt.Sprint(v)]++
			} else {
				counts["<unset>"]++
			}
		}
	}
	return counts
}

func equalCounts(got, want map[string]int) bool {
	if len(got) != len(want) {
		return false
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

// countCallsWith returns how many recorded calls used a prompt containing
// needle, which is how a test tells the observe round from the OCR round.
func countCallsWith(calls []attrsVLMCall, needle string) int {
	n := 0
	for _, c := range calls {
		if strings.Contains(c.prompt, needle) {
			n++
		}
	}
	return n
}

// observedAttrs builds a complete attribute table — the shape the parser
// produces from an observe round the model answered in full.
func observedAttrs(text string, dataVisual bool) types.ImageAttrs {
	return types.ImageAttrs{Attrs: map[string]any{
		"contain.text":        text,
		"contain.data_visual": dataVisual,
	}}
}

// ---------------------------------------------------------------------------
// Prompt / parser / decision unit tests
// ---------------------------------------------------------------------------

func TestBuildImageAttrsPrompt(t *testing.T) {
	t.Parallel()
	got := buildImageAttrsPrompt(context.Background(), types.VLMConfig{
		DescriptionLanguage: "English",
		CustomInstructions:  "Focus on alarm codes.",
	}, false)

	for _, want := range []string{
		"in English",
		"contain.text:",
		"contain.data_visual:",
		"DESCRIPTION:",
		"Focus on alarm codes.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("attrs prompt missing %q:\n%s", want, got)
		}
	}

	// Every attribute the parser understands must be offered to the model,
	// otherwise a label the prompt never mentions can never be produced. The
	// exception is an on-demand attribute when nothing is switched on to
	// consume it: it must be absent, not merely ignored, because the whole
	// point of asking on demand is that an unused knowledge base sees the
	// prompt it saw before the attribute existed.
	for _, spec := range types.ImageAttrRegistry {
		mentioned := strings.Contains(got, spec.Name)
		if !spec.WantsInjection(false) {
			if mentioned {
				t.Errorf("on-demand attribute %q leaked into a prompt with no active consumer", spec.Name)
			}
			continue
		}
		if !mentioned {
			t.Errorf("attrs prompt does not mention attribute %q", spec.Name)
		}
	}

	// With the consumer switched on, every attribute must be asked for.
	withOnDemand := buildImageAttrsPrompt(context.Background(), types.VLMConfig{}, true)
	for _, spec := range types.ImageAttrRegistry {
		if !strings.Contains(withOnDemand, spec.Name) {
			t.Errorf("prompt with active consumers is missing attribute %q", spec.Name)
		}
	}

	ctx := context.WithValue(context.Background(), types.LanguageContextKey, "ko-KR")
	if got := buildImageAttrsPrompt(ctx, types.VLMConfig{}, false); !strings.Contains(got, "in Korean") {
		t.Errorf("attrs prompt should fall back to the context language:\n%s", got)
	}
}

// TestDecideOCR pins the pure OCR decision: a block of text, a data visual, or
// an attribute the observation did not answer for all trigger OCR; sparse (a
// logo) and an explicit absence do not. The decision is a function of observed
// attributes and the policy only — no model, no repo.
func TestDecideOCR(t *testing.T) {
	t.Parallel()
	def := types.DefaultImageActions()

	cases := []struct {
		name  string
		attrs types.ImageAttrs
		want  bool
	}{
		{"block of text", observedAttrs("block", false), true},
		{"sparse logo", observedAttrs("sparse", false), false},
		{"data visual", observedAttrs("sparse", true), true},
		{"none", observedAttrs("none", false), false},
		// Incomplete observations: the parser leaves an unanswered attribute
		// absent, so the conservative clause has to carry the decision — these
		// must never be read as a confident negative.
		{
			"unobserved text is conservative",
			types.ImageAttrs{Attrs: map[string]any{"contain.data_visual": false}},
			true,
		},
		{
			"unobserved data visual is conservative",
			types.ImageAttrs{Attrs: map[string]any{"contain.text": "none"}},
			true,
		},
		{"empty observation is conservative", types.ImageAttrs{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DecideOCR(tc.attrs, def, true); got != tc.want {
				t.Errorf("DecideOCR = %v, want %v", got, tc.want)
			}
		})
	}

	// The same table with the clause turned off flips the conservative path for
	// all three incomplete cases above: the clause is an argument, not part of
	// the policy.
	for _, attrs := range []types.ImageAttrs{
		{Attrs: map[string]any{"contain.data_visual": false}},
		{Attrs: map[string]any{"contain.text": "none"}},
		{},
	} {
		if DecideOCR(attrs, def, false) {
			t.Errorf("with the clause off an incomplete observation (%v) must not trigger OCR", attrs.Attrs)
		}
	}
	// A condition that matches still decides on its own, clause or no clause.
	if !DecideOCR(types.ImageAttrs{Attrs: map[string]any{"contain.text": "block"}}, def, false) {
		t.Error("an observed block of text must run OCR even with the clause off")
	}
}

// ---------------------------------------------------------------------------
// Pipeline execution
// ---------------------------------------------------------------------------

// TestProcessImageObservesAndDescribes pins the attribute pipeline: one observe
// round returns both attributes and a description, the observation is persisted
// with the image, and an attribute the policy keeps still gets its OCR round.
func TestProcessImageObservesAndDescribes(t *testing.T) {
	t.Parallel()

	fileSvc := &attrsFileService{body: testPNG(t)}
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(fileSvc, repo)

	fake := &attrsFakeVLM{}
	fake.reply = func(prompt string, _ int) (string, error) {
		if strings.Contains(prompt, "OCR assistant") {
			return "Q1 Q2 Q3", nil
		}
		return "contain.text: block\ncontain.data_visual: false\nDESCRIPTION: A pricing table.", nil
	}

	payload := &types.ImageMultimodalPayload{
		TenantID:        1,
		KnowledgeID:     "k-1",
		KnowledgeBaseID: "kb-1",
		ImageURL:        "local://img/0.png",
		ChunkID:         "chunk-a",
		ImagePipelineParams: map[string]any{
			observeCaptionKey: true,
		},
		ImageAttrsEnabled: true,
		ImageActions:      types.DefaultImageActions(),
	}
	out := runProcessImage(t, svc, payload, fake)

	attrs, ok := out["image_attrs"].(map[string]any)
	if !ok {
		t.Fatalf("image_attrs = %v, want the observed attribute map", out["image_attrs"])
	}
	if attrs["contain.text"] != "block" {
		t.Errorf("contain.text = %v, want block", attrs["contain.text"])
	}
	// The decision is the OCR result now: a value that means "it ran" says the
	// policy allowed it.
	if got := out[keyOCRResult]; got == "skipped_attr_policy" || got == "skipped_observation_failed" {
		t.Errorf("ocr.result = %v, want a value that means OCR ran", got)
	}
	if got, _ := out[keyOCRResult].(string); strings.HasPrefix(got, "skipped_") {
		t.Errorf("a block of text must be OCR'd, got ocr_status=%v", got)
	}
	// One observe call (never the legacy caption prompt) plus one OCR call.
	if n := countCallsWith(fake.calls, "OCR assistant"); n != 1 {
		t.Errorf("OCR calls = %d, want 1", n)
	}
	if n := countCallsWith(fake.calls, "contain.text:"); n != 1 {
		t.Errorf("observe calls = %d, want 1", n)
	}
	if len(repo.created) != 2 {
		t.Fatalf("persisted chunks = %d, want OCR + caption", len(repo.created))
	}
	for _, chunk := range repo.created {
		var images []types.ImageInfo
		if err := json.Unmarshal([]byte(chunk.ImageInfo), &images); err != nil || len(images) != 1 {
			t.Fatalf("invalid image info: %v", err)
		}
		if images[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256(fileSvc.body)) {
			t.Fatal("stored image fingerprint does not identify the bytes sent to OCR")
		}
	}
	if got := persistedAttrCounts(t, repo.created, "contain.text"); !equalCounts(got, map[string]int{"block": 2}) {
		t.Errorf("persisted contain.text = %v, want block on both chunks", got)
	}
}

// TestProcessImageMarksObservationFailed pins the defensive signal: when the
// model answers in prose and ignores the attribute protocol (e.g. a user
// custom instruction derails the format), the pipeline must flag
// observation_failed in the trace instead of passing an empty attribute table
// off as a confident read. Nothing is invented to fill the table, so the
// pipeline's ocr_on_unobserved setting carries the decision (OCR on, its
// declared default) and the image is not lost — only the observation is
// recorded as having failed.
func TestProcessImageMarksObservationFailed(t *testing.T) {
	t.Parallel()

	fileSvc := &attrsFileService{body: testPNG(t)}
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(fileSvc, repo)

	fake := &attrsFakeVLM{}
	fake.reply = func(prompt string, _ int) (string, error) {
		if strings.Contains(prompt, "OCR assistant") {
			return "some text", nil
		}
		// Prose only — no contain.text: / contain.data_visual: lines.
		return "这是一张示意图，展示了系统整体的数据流向与模块划分。", nil
	}

	payload := &types.ImageMultimodalPayload{
		TenantID:        1,
		KnowledgeID:     "k-1",
		KnowledgeBaseID: "kb-1",
		ImageURL:        "local://img/0.png",
		ChunkID:         "chunk-a",
		ImagePipelineParams: map[string]any{
			observeCaptionKey: true,
		},
		ImageAttrsEnabled: true,
		ImageActions:      types.DefaultImageActions(),
	}
	out := runProcessImage(t, svc, payload, fake)

	// Two dimensions, two keys: nothing was observed about the image, and the
	// description came anyway — which is exactly what a prose answer looks like.
	if got := out[keyObservationResult]; got != "none" {
		t.Errorf("observation.result = %v, want none for a prose-only answer", got)
	}
	if got := out[keyObservationCaptionResult]; got != "done" {
		t.Errorf("observation.caption_result = %v, want done (the prose was kept)", got)
	}
	// No attribute is invented for the unanswered questions: the table stays
	// empty, and the conservative clause is what keeps OCR running.
	if attrs, ok := out["image_attrs"].(map[string]any); !ok || len(attrs) != 0 {
		t.Errorf("image_attrs = %v, want an empty table for a prose-only answer", out["image_attrs"])
	}
	if n := countCallsWith(fake.calls, "OCR assistant"); n != 1 {
		t.Errorf("OCR calls = %d, want 1 (the conservative clause must still extract)", n)
	}
	// And the description was kept, so the answer was not unreadable.
	if got := out["observation_status"]; got == "unparsed" {
		t.Errorf("a prose answer carrying a description must not read as unparsed")
	}
}

// TestProcessImageSkipsOCRForQuietAttr is the payoff of the feature: an image
// whose observed text is absent (none) must not cost an OCR call, and its
// description must survive as the only child chunk.
func TestProcessImageSkipsOCRForQuietAttr(t *testing.T) {
	t.Parallel()

	fileSvc := &attrsFileService{body: testPNG(t)}
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(fileSvc, repo)

	fake := &attrsFakeVLM{}
	fake.reply = func(prompt string, _ int) (string, error) {
		if strings.Contains(prompt, "OCR assistant") {
			return "SHOULD-NOT-BE-ASKED", nil
		}
		return "contain.text: none\ncontain.data_visual: false\nDESCRIPTION: A plain divider rule.", nil
	}

	payload := &types.ImageMultimodalPayload{
		TenantID:        1,
		KnowledgeID:     "k-1",
		KnowledgeBaseID: "kb-1",
		ImageURL:        "local://img/0.png",
		ChunkID:         "chunk-a",
		// The ceiling stays on; the observation is what vetoes.
		ImagePipelineParams: map[string]any{
			observeCaptionKey: true,
		},
		ImageAttrsEnabled: true,
		ImageActions:      types.DefaultImageActions(),
	}
	out := runProcessImage(t, svc, payload, fake)

	if n := countCallsWith(fake.calls, "OCR assistant"); n != 0 {
		t.Fatalf("a quiet image must not be OCR'd, got %d OCR call(s)", n)
	}
	if got := out[keyOCRResult]; got != "skipped_attr_policy" {
		t.Errorf("ocr_status = %v, want skipped_attr_policy", got)
	}

	if len(repo.created) != 1 {
		t.Fatalf("persisted chunks = %d, want 1 (caption only)", len(repo.created))
	}
	if got := repo.created[0].ChunkType; got != types.ChunkTypeImageCaption {
		t.Errorf("persisted chunk type = %v, want the caption chunk", got)
	}
	if got := repo.created[0].Content; !strings.Contains(got, "A plain divider rule.") {
		t.Errorf("persisted caption chunk missing the description: %q", got)
	}
}

// TestProcessImageKeepsAttrsButDropsCaptionWhenCaptionsAreOff pins how the two
// whole-task switches compose in the attribute pipeline: the observe round is
// not optional, because the observation is what the OCR policy reads — but when
// captions are turned off the description that round produced must not be
// stored, or the switch would be a no-op on this path.
func TestProcessImageKeepsAttrsButDropsCaptionWhenCaptionsAreOff(t *testing.T) {
	t.Parallel()

	fileSvc := &attrsFileService{body: testPNG(t)}
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(fileSvc, repo)

	fake := &attrsFakeVLM{}
	fake.reply = func(prompt string, _ int) (string, error) {
		if strings.Contains(prompt, "OCR assistant") {
			return "OCR-TEXT", nil
		}
		return "contain.text: block\ncontain.data_visual: true\nDESCRIPTION: A bar chart of quarterly revenue.", nil
	}

	payload := &types.ImageMultimodalPayload{
		TenantID:        1,
		KnowledgeID:     "k-1",
		KnowledgeBaseID: "kb-1",
		ImageURL:        "local://img/0.png",
		ChunkID:         "chunk-a",
		ImagePipelineParams: map[string]any{
			observeCaptionKey: false,
		},
		ImageAttrsEnabled: true,
		ImageActions:      types.DefaultImageActions(),
	}
	out := runProcessImage(t, svc, payload, fake)

	attrs, ok := out["image_attrs"].(map[string]any)
	if !ok {
		t.Fatalf("image_attrs = %v, want the observed attribute map", out["image_attrs"])
	}
	if attrs["contain.data_visual"] != true {
		t.Errorf("contain.data_visual = %v, want true (needed even without captions)",
			attrs["contain.data_visual"])
	}
	if got := out[keyObservationCaptionResult]; got != resultSkippedDisabled {
		t.Errorf("observation.caption_result = %v, want %v", got, resultSkippedDisabled)
	}
	if got, present := out["caption_preview"]; present {
		t.Errorf("a caption must not be recorded when captions are off, got %v", got)
	}
	if n := countCallsWith(fake.calls, "OCR assistant"); n != 1 {
		t.Errorf("OCR calls = %d, want 1 (data visual keeps OCR)", n)
	}
	if len(repo.created) != 1 {
		t.Fatalf("persisted chunks = %d, want the OCR chunk alone", len(repo.created))
	}
	if got := repo.created[0].ChunkType; got != types.ChunkTypeImageOCR {
		t.Errorf("persisted chunk type = %v, want the OCR chunk", got)
	}
}

// TestProcessImageProseAnswerIsStillCaptionedAndOCRed pins the safety half of
// the observation contract. A model that answers the question in prose, without
// the attribute protocol, has still described the image: the prose becomes the
// caption, no attribute is claimed, and the conservative clause decides OCR the
// safe way. A missed block of text costs more than one extra call.
func TestProcessImageProseAnswerIsStillCaptionedAndOCRed(t *testing.T) {
	t.Parallel()

	fileSvc := &attrsFileService{body: testPNG(t)}
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(fileSvc, repo)

	fake := &attrsFakeVLM{}
	fake.reply = func(prompt string, _ int) (string, error) {
		if strings.Contains(prompt, "OCR assistant") {
			return "OCR-TEXT", nil
		}
		// The model ignored the label protocol.
		return "Sure! Here is a picture of a pump.", nil
	}

	payload := &types.ImageMultimodalPayload{
		TenantID:        1,
		KnowledgeID:     "k-1",
		KnowledgeBaseID: "kb-1",
		ImageURL:        "local://img/0.png",
		ChunkID:         "chunk-a",
		ImagePipelineParams: map[string]any{
			observeCaptionKey: true,
		},
		ImageAttrsEnabled: true,
		ImageActions:      types.DefaultImageActions(),
	}
	out := runProcessImage(t, svc, payload, fake)

	attrs, _ := out["image_attrs"].(map[string]any)
	if len(attrs) != 0 {
		t.Errorf("image_attrs = %v, want nothing claimed for a prose answer", attrs)
	}
	if n := countCallsWith(fake.calls, "OCR assistant"); n != 1 {
		t.Errorf("OCR calls = %d, want 1 (the conservative clause must not skip OCR)", n)
	}
	if got, _ := out[keyOCRResult].(string); strings.HasPrefix(got, "skipped_") {
		t.Errorf("OCR must not be reported skipped, got ocr_status=%v", got)
	}
	if got := out[keyOCRResult]; got == "skipped_attr_policy" {
		t.Errorf("ocr.result = %v; the conservative clause must keep OCR running", got)
	}
	if got := out["observation_status"]; got == "unparsed" {
		t.Error("prose is a description: the answer must not read as unparsed")
	}
	if len(repo.created) != 2 {
		t.Fatalf("persisted chunks = %d, want OCR + caption", len(repo.created))
	}
	for _, chunk := range repo.created {
		var images []types.ImageInfo
		if err := json.Unmarshal([]byte(chunk.ImageInfo), &images); err != nil || len(images) != 1 {
			t.Fatalf("invalid image info: %v", err)
		}
		if images[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256(fileSvc.body)) {
			t.Fatal("stored image fingerprint does not identify the bytes sent to OCR")
		}
	}
}

// TestProcessImageLabelOnlyAnswerKeepsAttrsWithoutCaption covers the one reply
// the parser reports as unusable: attributes and nothing else. The attributes
// are real information and are kept — they are what the OCR policy reads — but
// the raw reply must never become the caption, or "contain.text: block" ends up
// in the index as the image's description.
func TestProcessImageLabelOnlyAnswerKeepsAttrsWithoutCaption(t *testing.T) {
	t.Parallel()

	fileSvc := &attrsFileService{body: testPNG(t)}
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(fileSvc, repo)

	fake := &attrsFakeVLM{}
	fake.reply = func(prompt string, _ int) (string, error) {
		if strings.Contains(prompt, "OCR assistant") {
			return "OCR-TEXT", nil
		}
		// Truncated answer: the attributes arrived, the description never did.
		return "contain.text: block\ncontain.data_visual: true", nil
	}

	payload := &types.ImageMultimodalPayload{
		TenantID:        1,
		KnowledgeID:     "k-1",
		KnowledgeBaseID: "kb-1",
		ImageURL:        "local://img/0.png",
		ChunkID:         "chunk-a",
		ImagePipelineParams: map[string]any{
			observeCaptionKey: true,
		},
		ImageAttrsEnabled: true,
		ImageActions:      types.DefaultImageActions(),
	}
	out := runProcessImage(t, svc, payload, fake)

	// The attribute lines came, the description line did not.
	if got := out[keyObservationCaptionResult]; got != "empty" {
		t.Errorf("observation.caption_result = %v, want empty (no description line)", got)
	}
	if got := out[keyObservationResult]; got == "none" || got == "failed" {
		t.Errorf("observation.result = %v, want the attributes it did answer", got)
	}
	if n := countCallsWith(fake.calls, "OCR assistant"); n != 1 {
		t.Errorf("OCR calls = %d, want 1 (block + data visual keep OCR)", n)
	}
	if len(repo.created) != 1 {
		t.Fatalf("persisted chunks = %d, want OCR only", len(repo.created))
	}
	if got := repo.created[0].ChunkType; got != types.ChunkTypeImageOCR {
		t.Errorf("persisted chunk type = %v, want the OCR chunk", got)
	}
	if got := repo.created[0].Content; strings.Contains(got, "contain.text") {
		t.Errorf("protocol line leaked into the index: %q", got)
	}
}

// TestProcessImageCaptionOCRPipeline pins the upstream behaviour the master
// switch falls back to (PipelineCaptionOCR): no attribute observation, the
// plain caption prompt, and OCR for every image regardless of any action policy.
func TestProcessImageCaptionOCRPipeline(t *testing.T) {
	t.Parallel()

	fileSvc := &attrsFileService{body: testPNG(t)}
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(fileSvc, repo)

	fake := &attrsFakeVLM{}
	fake.reply = func(prompt string, _ int) (string, error) {
		if strings.Contains(prompt, "OCR assistant") {
			return "PLAIN-OCR", nil
		}
		return "A pump on a bench.", nil
	}

	payload := &types.ImageMultimodalPayload{
		TenantID:        1,
		KnowledgeID:     "k-1",
		KnowledgeBaseID: "kb-1",
		ImageURL:        "local://img/0.png",
		ChunkID:         "chunk-a",
		ImagePipelineParams: map[string]any{
			manualCaptionKey: true,
			manualOCRKey:     true,
		},
		ImageAttrsEnabled: false,
		// An action table is present but must be ignored: caption+OCR mode has
		// no observation to feed it.
		ImageActions: types.DefaultImageActions(),
	}
	out := runProcessImage(t, svc, payload, fake)

	if n := countCallsWith(fake.calls, "contain.text:"); n != 0 {
		t.Errorf("caption+OCR mode must not observe, got %d observe call(s)", n)
	}
	if n := countCallsWith(fake.calls, "OCR assistant"); n != 1 {
		t.Errorf("OCR calls = %d, want 1 (caption+OCR mode OCRs every image)", n)
	}
	if _, present := out["image_attrs"]; present {
		t.Errorf("caption+OCR mode must not record attributes, got %v", out["image_attrs"])
	}

	if len(repo.created) != 2 {
		t.Fatalf("persisted chunks = %d, want OCR + caption", len(repo.created))
	}
	for _, chunk := range repo.created {
		var images []types.ImageInfo
		if err := json.Unmarshal([]byte(chunk.ImageInfo), &images); err != nil || len(images) != 1 {
			t.Fatalf("invalid image info: %v", err)
		}
		if images[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256(fileSvc.body)) {
			t.Fatal("stored image fingerprint does not identify the bytes sent to OCR")
		}
	}
}

// Unreadable storage must return its cause so Handle retries before finalizing.
func TestProcessImageReturnsUnreadableImageError(t *testing.T) {
	t.Parallel()

	fileSvc := &attrsFileService{err: fmt.Errorf("object is gone")}
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(fileSvc, repo)

	fake := &attrsFakeVLM{}
	payload := &types.ImageMultimodalPayload{
		TenantID:        1,
		KnowledgeID:     "k-1",
		KnowledgeBaseID: "kb-1",
		ImageURL:        "local://img/0.png",
		ChunkID:         "chunk-a",
		ImagePipelineParams: map[string]any{
			observeCaptionKey: true,
		},
		ImageAttrsEnabled: true,
		ImageActions:      types.DefaultImageActions(),
	}

	out := types.JSONMap{}
	err := svc.processImage(context.Background(), payload, fake, types.VLMConfig{}, noopSpanTracker{}, out)
	if !errors.Is(err, fileSvc.err) {
		t.Fatalf("storage error was swallowed: %v", err)
	}

	if got := out["outcome"]; got != "skipped_unreadable_image" {
		t.Errorf("skipped = %v, want unreadable_image", got)
	}
	if len(fake.calls) != 0 {
		t.Errorf("no VLM call should be made for an unreadable image, got %d", len(fake.calls))
	}
	if len(repo.created) != 0 {
		t.Errorf("no chunk should be persisted, got %d", len(repo.created))
	}
}
