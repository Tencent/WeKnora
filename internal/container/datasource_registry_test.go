package container

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestConnectorRegistryIncludesDingTalk(t *testing.T) {
	registry, err := initConnectorRegistry()
	if err != nil {
		t.Fatalf("initConnectorRegistry() error = %v", err)
	}
	connector, err := registry.Get(types.ConnectorTypeDingTalk)
	if err != nil {
		t.Fatalf("DingTalk connector is not registered: %v", err)
	}
	if connector.Type() != types.ConnectorTypeDingTalk {
		t.Fatalf("connector.Type() = %q", connector.Type())
	}
}

func TestConnectorRegistryIncludesDingTalkDrive(t *testing.T) {
	registry, err := initConnectorRegistry()
	if err != nil {
		t.Fatal(err)
	}
	connector, err := registry.Get(types.ConnectorTypeDingTalkDrive)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := connector.(datasource.FullStreamingConnector); !ok {
		t.Fatal("DingTalk Drive must support resumable full sync with deletion reconciliation")
	}
	metadata := datasource.ConnectorMetadataRegistry[connector.Type()]
	if metadata.Type != types.ConnectorTypeDingTalkDrive {
		t.Fatalf("missing metadata: %+v", metadata)
	}
}

func TestConnectorRegistryIncludesWecomDrive(t *testing.T) {
	registry, err := initConnectorRegistry()
	if err != nil {
		t.Fatal(err)
	}
	connector, err := registry.Get(types.ConnectorTypeWecomDrive)
	if err != nil {
		t.Fatalf("WeCom Drive connector is not registered: %v", err)
	}
	if stream, ok := connector.(datasource.ItemFailureIsolatingConnector); !ok || !stream.IsolatesItemIngestFailures() {
		t.Fatal("WeCom Drive must retry rejected items independently")
	}
}

func TestConnectorRegistryIncludesSeafile(t *testing.T) {
	registry, err := initConnectorRegistry()
	if err != nil {
		t.Fatalf("initConnectorRegistry() error = %v", err)
	}
	connector, err := registry.Get(types.ConnectorTypeSeafile)
	if err != nil {
		t.Fatalf("Seafile connector is not registered: %v", err)
	}
	if connector.Type() != types.ConnectorTypeSeafile {
		t.Fatalf("connector.Type() = %q", connector.Type())
	}
	if _, ok := connector.(datasource.FullStreamingConnector); !ok {
		t.Fatal("Seafile connector must implement datasource.FullStreamingConnector")
	}
}

func TestConnectorRegistryIncludesNextcloud(t *testing.T) {
	registry, err := initConnectorRegistry()
	if err != nil {
		t.Fatal(err)
	}
	connector, err := registry.Get(types.ConnectorTypeNextcloud)
	if err != nil {
		t.Fatalf("Nextcloud connector is not registered: %v", err)
	}
	if _, ok := connector.(datasource.FullStreamingConnector); !ok {
		t.Fatal("Nextcloud must support resumable full sync with deletion reconciliation")
	}
}

func TestConnectorRegistryMetadataMatchesRegisteredConnectors(t *testing.T) {
	registry, err := initConnectorRegistry()
	if err != nil {
		t.Fatal(err)
	}

	advertised := make(map[string]bool)
	for _, meta := range registry.Metadata() {
		if _, err := registry.Get(meta.Type); err != nil {
			t.Errorf("%q is advertised but not registered: %v", meta.Type, err)
		}
		advertised[meta.Type] = true
	}
	for _, connectorType := range registry.List() {
		if !advertised[connectorType] {
			t.Errorf("%q is registered but has no entry in datasource.ConnectorMetadataRegistry", connectorType)
		}
	}
}
