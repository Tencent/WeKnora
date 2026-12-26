package api

import (
	"context"
	"encoding/base64"
	"fmt"
)

// EmbeddingAPI names an embedding wire protocol. Like RerankAPI it is its own
// type, so a chat row's extra_config.api cannot name an embedding dialect and
// pass validation.
type EmbeddingAPI string

// The embedding protocols WeKnora speaks.
const (
	// EmbeddingOpenAI is POST {base}/embeddings with {model, input[]} answering
	// {data: [{embedding, index}]} — the shape OpenAI defined and every
	// compatible gateway copied. Jina, NVIDIA, Azure and WeKnora Cloud speak
	// it too, with their own optional fields, URL or credential.
	EmbeddingOpenAI EmbeddingAPI = "openai-embeddings"
	// EmbeddingDashScope is Alibaba Model Studio's native multimodal shape:
	// input.contents, parameters.dimension, output.embeddings.
	EmbeddingDashScope EmbeddingAPI = "dashscope-embeddings"
	// EmbeddingArk is Volcengine Ark's multimodal shape, which fuses every
	// input into one vector and therefore embeds one text per request.
	EmbeddingArk EmbeddingAPI = "ark-embeddings"
	// EmbeddingGoogle is Gemini's batchEmbedContents.
	EmbeddingGoogle EmbeddingAPI = "google-embeddings"
	// EmbeddingVoyage is Voyage AI's POST /embeddings: the OpenAI shape plus
	// input_type and output_dimension, answered in an envelope whose failures
	// are {"detail": "..."}.
	EmbeddingVoyage EmbeddingAPI = "voyage-embeddings"
	// EmbeddingVoyageContextualized is Voyage's /contextualizedembeddings,
	// where the input is a list of documents and each answers with its
	// chunk vectors.
	EmbeddingVoyageContextualized EmbeddingAPI = "voyage-contextualized-embeddings"
	// EmbeddingVoyageMultimodal is Voyage's /multimodalembeddings: every input
	// is a {"content": [...]} of text and image parts and yields one vector.
	EmbeddingVoyageMultimodal EmbeddingAPI = "voyage-multimodal-embeddings"
)

// Known reports whether the value names a protocol this build implements.
func (a EmbeddingAPI) Known() bool {
	switch a {
	case EmbeddingOpenAI, EmbeddingDashScope, EmbeddingArk, EmbeddingGoogle,
		EmbeddingVoyage, EmbeddingVoyageContextualized, EmbeddingVoyageMultimodal:
		return true
	}
	return false
}

// EmbedInputType distinguishes the two sides of a retrieval pair. Several
// vendors score them differently and want to be told which one they are
// embedding; the field they want it in differs, so the catalog names it.
type EmbedInputType string

const (
	// EmbedDocument is text being indexed.
	EmbedDocument EmbedInputType = "document"
	// EmbedQuery is text being searched with.
	EmbedQuery EmbedInputType = "query"
)

// Embedder is what every embedding protocol package implements. Callers pass
// the whole batch; splitting it to the vendor's documented ceiling is the
// shared layer's job, not the protocol's.
type Embedder interface {
	Embed(ctx context.Context, texts []string, kind EmbedInputType) ([][]float32, error)
}

// EmbedImage is one image to embed. It travels inline rather than as a URL:
// the object store WeKnora reads images from is usually not reachable from
// the vendor, and every multimodal vendor in the catalog accepts base64.
type EmbedImage struct {
	Data     []byte
	MIMEType string
}

// Base64 is the image in standard base64, Gemini's inlineData form.
func (i EmbedImage) Base64() string { return base64.StdEncoding.EncodeToString(i.Data) }

// DataURI is the data:{mime};base64,{data} form Ark, DashScope and Jina
// document.
func (i EmbedImage) DataURI() string { return "data:" + i.MIMEType + ";base64," + i.Base64() }

// ImageEmbedder is implemented by the protocols that can carry an image.
// Whether a given model maps images into the space of its text vectors is
// the catalog entry's input, not the protocol's, so the caller checks that
// first. Callers pass a batch within EmbeddingsSettings.ImageBatchLimit.
type ImageEmbedder interface {
	// AcceptsImages reports whether this endpoint can carry an image at all.
	AcceptsImages() bool
	EmbedImages(ctx context.Context, images []EmbedImage, kind EmbedInputType) ([][]float32, error)
}

// PlaceEmbeddings puts returned vectors back in the order the texts were
// sent, using the index each vendor reports, and refuses a response that does
// not cover every input.
//
// Both halves matter. A vendor is free to answer out of order, so the index
// has to be honoured rather than assumed — and reading the wrong field for it
// silently collapses a whole batch onto slot 0, which is what
// Tencent/WeKnora#3484 was. An unfilled slot then reaches the index as an
// empty vector, where it is stored and poisons retrieval without anything
// failing, so a gap is an error instead. So is an index reported twice: one
// of the two vectors belongs to some other input.
//
// A gateway that merges concurrent requests server-side may number this
// request's inputs within the merged batch: Xinference answers a five-input
// request with indices 5..9 instead of 0..4. When the reply covers exactly
// the requested count with one contiguous run of unique indices, that run is
// rebased onto zero. A gapped run, a duplicate, or a wrong count is still an
// error.
func PlaceEmbeddings(want, got int, at func(i int) (int, []float32)) ([][]float32, error) {
	indices := make([]int, got)
	vectors := make([][]float32, got)
	minIndex := 0
	for i := 0; i < got; i++ {
		indices[i], vectors[i] = at(i)
		if i == 0 || indices[i] < minIndex {
			minIndex = indices[i]
		}
	}
	offset := 0
	if got == want && got > 0 && minIndex > 0 {
		unique := make(map[int]struct{}, got)
		maxIndex := minIndex
		for _, index := range indices {
			if _, dup := unique[index]; dup {
				return nil, fmt.Errorf("embedding index %d returned twice", index)
			}
			unique[index] = struct{}{}
			if index > maxIndex {
				maxIndex = index
			}
		}
		if maxIndex-minIndex+1 == want {
			offset = minIndex
		}
	}
	out := make([][]float32, want)
	seen := make([]bool, want)
	for i := 0; i < got; i++ {
		index := indices[i] - offset
		if index < 0 || index >= want {
			return nil, fmt.Errorf("embedding index %d out of range for %d inputs", indices[i], want)
		}
		if seen[index] {
			return nil, fmt.Errorf("embedding index %d returned twice", indices[i])
		}
		seen[index] = true
		out[index] = vectors[i]
	}
	for i, vector := range out {
		if len(vector) == 0 {
			return nil, fmt.Errorf("no embedding returned for input %d of %d", i, want)
		}
	}
	return out, nil
}
