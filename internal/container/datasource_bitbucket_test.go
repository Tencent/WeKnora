package container

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConnectorRegistryIncludesBitbucketCloud(t *testing.T) {
	registry, err := initConnectorRegistry()
	require.NoError(t, err)
	connector, err := registry.Get("bitbucket")
	require.NoError(t, err, "Bitbucket Cloud must be selectable as a data source")
	require.Equal(t, "bitbucket", connector.Type())
}
