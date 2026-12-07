package tools

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestReadDocumentKeepsCanonicalResourceReferences(t *testing.T) {
	const handle = "AbCdEfGhIjKlMnOpQrStUv"
	canonical := types.BuildResourcePath(handle)
	tool, repo := newReadDocumentFixture(1)
	repo.ordered[0].Content = "see " + canonical + " and " + canonical
	image, err := json.Marshal([]types.ImageInfo{{URL: canonical}, {URL: "https://example.test/plain.png"}})
	if err != nil {
		t.Fatal(err)
	}
	repo.ordered[0].ImageInfo = string(image)

	result, err := tool.Execute(t.Context(), json.RawMessage(`{"id":"doc-1"}`))
	if err != nil || !result.Success {
		t.Fatalf("read failed: result=%+v err=%v", result, err)
	}
	refs, _ := result.Data["resource_references"].([]map[string]interface{})
	if len(refs) != 1 || refs[0]["url"] != canonical {
		t.Fatalf("resource_references = %#v, want one canonical url", result.Data["resource_references"])
	}
}
