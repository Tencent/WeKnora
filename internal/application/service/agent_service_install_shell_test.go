package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// stubInstallShellExecutor records the options the install executor is
// asked for, so a test can prove the difference between the two shell_exec
// wirings rather than merely that one was registered.
type stubInstallShellExecutor struct {
	calls []sandbox.ShellExecOptions
}

func (s *stubInstallShellExecutor) ExecShellCommandWithOptions(
	_ context.Context, _ string, _ string, opts sandbox.ShellExecOptions,
) (*sandbox.ExecuteResult, error) {
	s.calls = append(s.calls, opts)
	return &sandbox.ExecuteResult{ExitCode: 0}, nil
}

func installShellToolContext() context.Context {
	return tools.WithToolExecContext(context.Background(), &tools.ToolExecContext{SessionID: "sess-1"})
}

func TestInstallerAgentGetsSkillsDirectoryWithoutRoot(t *testing.T) {
	privileged := &stubInstallShellExecutor{}
	ordinary := &stubShellExecutor{}
	mgr := &capableManager{
		typ:          sandbox.SandboxTypeE2B,
		shell:        ordinary,
		installShell: privileged,
	}
	config := &types.AgentConfig{}
	config.EnableSkillInstallMode(types.BuiltinSkillInstallerID, sandbox.SkillsImageRoot+"/pptx")
	registry := tools.NewToolRegistry()

	(&agentService{}).registerSandboxShellTool(context.Background(), registry, mgr, config, tools.HostApprovals{})

	result, err := registry.ExecuteTool(installShellToolContext(), tools.ToolShellExec,
		json.RawMessage(`{"command":"pip install -r requirements.txt","work_dir":"`+
			sandbox.SkillsImageRoot+`/sk-1"}`))

	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.False(t, ordinary.called,
		"the installer must not fall through to the ordinary executor")
	require.Len(t, privileged.calls, 1)
	require.False(t, privileged.calls[0].AsRoot) //nolint:staticcheck // Verify the legacy root flag stays off.
	require.True(t, privileged.calls[0].AllowSkillsRoot)
	require.Equal(t, sandbox.SkillsImageRoot+"/sk-1", privileged.calls[0].WorkDir)
}

func TestOrdinaryAgentUsesSessionShellForSandboxPaths(t *testing.T) {
	for _, workDir := range []string{"", sandbox.SessionWorkspaceRoot, sandbox.SessionWorkspaceRoot + "/scratch"} {
		t.Run(workDir, func(t *testing.T) {
			installer := &stubInstallShellExecutor{}
			ordinary := &stubShellExecutor{}
			mgr := &capableManager{
				typ:          sandbox.SandboxTypeE2B,
				shell:        ordinary,
				installShell: installer,
			}
			registry := tools.NewToolRegistry()
			(&agentService{}).registerSandboxShellTool(
				context.Background(), registry, mgr, &types.AgentConfig{}, tools.HostApprovals{},
			)

			args, err := json.Marshal(tools.ShellExecInput{Command: "ls", WorkDir: workDir})
			require.NoError(t, err)
			result, err := registry.ExecuteTool(installShellToolContext(), tools.ToolShellExec, args)
			require.NoError(t, err)
			require.True(t, result.Success, result.Error)
			require.True(t, ordinary.called)
			require.Empty(t, installer.calls,
				"a sandbox path must not switch ordinary calls to the install executor")
		})
	}
}

func TestInstallModeIsRefusedToEveryAgentButTheInstaller(t *testing.T) {
	config := &types.AgentConfig{}

	config.EnableSkillInstallMode("some-tenant-agent", sandbox.SkillsImageRoot+"/pptx")

	require.False(t, config.SkillInstallMode())
}

func TestInstallModeSurvivesNoJSONRoundTrip(t *testing.T) {
	// The flag must be unreachable from stored agent records and API payloads:
	// both arrive as JSON.
	var config types.AgentConfig
	require.NoError(t, json.Unmarshal(
		[]byte(`{"skill_install_mode":true,"SkillInstallMode":true}`), &config))

	require.False(t, config.SkillInstallMode())
}

func TestInstallerAgentConfigTurnsOnInstallMode(t *testing.T) {
	config := installerAgentConfig(&types.CustomAgent{
		ID:     types.BuiltinSkillInstallerID,
		Config: types.CustomAgentConfig{AllowedTools: []string{tools.ToolShellExec}},
	}, "cfg-1", sandbox.SkillsImageRoot+"/pptx")

	require.True(t, config.SkillInstallMode())
	require.Equal(t, "none", config.MCPSelectionMode,
		"empty MCPSelectionMode defaults to all tenant MCP tools during a skill install")
	require.NotNil(t, config.MemoryEnabled)
	require.False(t, *config.MemoryEnabled,
		"nil MemoryEnabled inherits the workspace and would register search_memory")
	require.False(t, config.WebSearchEnabled)
}

func TestInstallerAgentConfigKeepsMCPOffWhenThePlatformYAMLEnablesIt(t *testing.T) {
	memoryOn := true
	config := installerAgentConfig(&types.CustomAgent{
		ID: types.BuiltinSkillInstallerID,
		Config: types.CustomAgentConfig{
			AllowedTools:     []string{tools.ToolShellExec},
			MCPSelectionMode: "all",
			WebSearchEnabled: true,
			MemoryEnabled:    &memoryOn,
		},
	}, "cfg-1", sandbox.SkillsImageRoot+"/pptx")

	require.Equal(t, "none", config.MCPSelectionMode)
	require.False(t, config.WebSearchEnabled)
	require.NotNil(t, config.MemoryEnabled)
	require.False(t, *config.MemoryEnabled)
}

func TestInstallerAgentConfigLeavesInstallModeOffForAnotherAgent(t *testing.T) {
	config := installerAgentConfig(&types.CustomAgent{
		ID:     "agent-42",
		Config: types.CustomAgentConfig{AllowedTools: []string{tools.ToolShellExec}},
	}, "cfg-1", sandbox.SkillsImageRoot+"/pptx")

	require.False(t, config.SkillInstallMode())
}
