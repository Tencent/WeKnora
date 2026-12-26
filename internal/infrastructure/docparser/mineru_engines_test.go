package docparser

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// The self-hosted MinerU API rejects legacy binary Office formats (they are
// absent from SUPPORTED_UPLOAD_SUFFIXES in MinerU's fast_api.py). Claiming
// them here would make an explicitly bound Word/Presentation group fail at
// parse time instead of falling back to the default routing that covers them.
func TestMinerUFileTypesExcludeLegacyBinaryOffice(t *testing.T) {
	engine := mineruEngine{}
	rejected := map[string]bool{"doc": true, "ppt": true, "xls": true}
	for _, ft := range engine.FileTypes(false) {
		if rejected[ft] {
			t.Fatalf("mineru engine must not claim %q: the self-hosted API rejects it", ft)
		}
	}
}

// engineDeclaresFileType is registered from init() as the types-layer hook;
// a saved rule pinning a type to an engine that no longer declares it must
// be ignored in favor of the default routing.
func TestResolveParserEngineIgnoresRuleForUndeclaredType(t *testing.T) {
	cfg := types.ChunkingConfig{
		ParserEngineRules: []types.ParserEngineRule{
			{FileTypes: []string{"doc", "docx"}, Engine: MinerUEngineName},
		},
	}

	if got := cfg.ResolveParserEngine("docx"); got != MinerUEngineName {
		t.Fatalf("declared type must keep the saved rule: got %q", got)
	}
	if got := cfg.ResolveParserEngine("doc"); got == MinerUEngineName {
		t.Fatalf("undeclared type must fall back to the default routing, got mineru")
	}
}

// The agent editor's chat-attachment policy is the same settings component
// as the knowledge-base parser page, so it saves the same rules and needs the
// same treatment for both chat-attachment resolvers.
func TestChatParserEngineResolversIgnoreRuleForUndeclaredType(t *testing.T) {
	rules := []types.ParserEngineRule{
		{FileTypes: []string{"doc", "docx"}, Engine: MinerUEngineName},
	}
	agent := &types.CustomAgentConfig{ChatParserEngineRules: rules}
	tenant := &types.ParserEngineConfig{ChatParserEngineRules: rules}

	resolvers := map[string]func(string) string{
		"agent":  agent.ResolveChatParserEngine,
		"tenant": tenant.ResolveChatParserEngine,
	}
	for name, resolve := range resolvers {
		if got := resolve("docx"); got != MinerUEngineName {
			t.Fatalf("%s: declared type must keep the saved rule: got %q", name, got)
		}
		if got := resolve("doc"); got == MinerUEngineName {
			t.Fatalf("%s: undeclared type must fall back to the default routing, got mineru", name)
		}
	}
}
