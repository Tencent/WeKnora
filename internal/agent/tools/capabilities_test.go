package tools

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestToolRequirementSatisfiedBy(t *testing.T) {
	require.True(t, ToolRequirement{}.SatisfiedBy(types.KBCapabilities{}))
	req := ToolRequirement{
		AllOf: []KBCapability{CapWiki, CapGraph},
		AnyOf: []KBCapability{CapVector, CapKeyword},
	}
	require.False(t, req.SatisfiedBy(types.KBCapabilities{Wiki: true, Vector: true}))
	require.False(t, req.SatisfiedBy(types.KBCapabilities{Graph: true, Keyword: true}))
	require.False(t, req.SatisfiedBy(types.KBCapabilities{Wiki: true, Graph: true}))
	require.True(t, req.SatisfiedBy(types.KBCapabilities{Wiki: true, Graph: true, Keyword: true}))
}
