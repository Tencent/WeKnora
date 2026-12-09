package native

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestReferenceConnectorUsesTrustedScopeForBatchAndStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reference.json")
	manifest := `[
		{"tenant_id":1,"knowledge_base_id":"kb","source_id":"ref","external_document_id":"doc",` +
		`"identity_namespace":"corp","file_name":"note.md","content":"Trusted note"},
		{"tenant_id":2,"knowledge_base_id":"kb","source_id":"ref","external_document_id":"hidden",` +
		`"identity_namespace":"corp","file_name":"hidden.md","content":"Other tenant"}
	]`
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	registry := datasource.NewConnectorRegistry()
	if err := registry.Register(NewReferenceConnector(path)); err != nil {
		t.Fatal(err)
	}
	connector, err := registry.Get(ReferenceConnectorType)
	if err != nil {
		t.Fatal(err)
	}
	config := &types.DataSourceConfig{}
	unscoped := context.Background()
	if _, err := connector.FetchAll(unscoped, config, nil); err == nil {
		t.Fatal("unscoped fetch was accepted")
	}
	ctx := WithReferenceSource(
		unscoped,
		&types.DataSource{Type: ReferenceConnectorType, TenantID: 1, KnowledgeBaseID: "kb", ID: "ref"},
	)
	items, err := connector.FetchAll(ctx, config, nil)
	if err != nil || len(items) != 1 || items[0].ExternalID != "doc" || string(items[0].Content) != "Trusted note" ||
		len(items[0].Metadata) != 0 {
		t.Fatalf("scoped batch = %#v, %v", items, err)
	}
	if _, err := connector.FetchAll(ctx, config, []string{"hidden"}); err == nil {
		t.Fatal("cross-tenant resource selection was accepted")
	}
	if _, _, err := connector.FetchIncremental(ctx, nil, nil); !errors.Is(err, datasource.ErrInvalidConfig) {
		t.Fatalf("missing configuration returned %v", err)
	}
	invalidConfig := &types.DataSourceConfig{Settings: map[string]any{"path": "another-manifest.json"}}
	if _, err := connector.FetchAll(ctx, invalidConfig, nil); !errors.Is(err, datasource.ErrInvalidConfig) {
		t.Fatalf("caller-supplied path returned %v", err)
	}
	for _, source := range []*types.DataSource{
		{Type: ReferenceConnectorType, TenantID: 1, KnowledgeBaseID: "other", ID: "ref"},
		{Type: ReferenceConnectorType, TenantID: 1, KnowledgeBaseID: "kb", ID: "other"},
	} {
		if _, err := connector.FetchAll(WithReferenceSource(unscoped, source), config, nil); err == nil {
			t.Fatalf("unexpected documents for %#v", source)
		}
	}
	stream := &collectReferenceItems{}
	if _, err := connector.(datasource.StreamingConnector).FetchStream(ctx, config, nil, stream); err != nil ||
		len(stream.items) != 1 || stream.items[0].ExternalID != "doc" {
		t.Fatalf("scoped stream = %#v, %v", stream.items, err)
	}
	stream.err = errors.New("stop ingestion")
	if _, err := connector.(datasource.StreamingConnector).FetchStream(ctx, config, nil, stream); !errors.Is(
		err,
		stream.err,
	) {
		t.Fatalf("stream failure was not propagated: %v", err)
	}
}

type collectReferenceItems struct {
	items []types.FetchedItem
	err   error
}

func (c *collectReferenceItems) Emit(_ context.Context, item types.FetchedItem) error {
	c.items = append(c.items, item)
	return c.err
}

func (*collectReferenceItems) Checkpoint(context.Context, *types.SyncCursor) error { return nil }
