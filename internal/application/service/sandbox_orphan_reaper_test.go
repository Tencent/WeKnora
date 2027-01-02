package service

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
)

type orphanReaperConfigs []*types.TenantSandboxConfigEntity

func (c orphanReaperConfigs) ListAll(context.Context) ([]*types.TenantSandboxConfigEntity, error) {
	return c, nil
}

// orphanReaperProvider is one provider account holding every config's
// sandboxes, filtered by the same metadata the real adapters match on.
type orphanReaperProvider struct {
	sandboxes []sandbox.RemoteSandboxSummary
	deleted   []string
}

func (p *orphanReaperProvider) List(
	_ context.Context, filter sandbox.RemoteListFilter,
) ([]sandbox.RemoteSandboxSummary, error) {
	var out []sandbox.RemoteSandboxSummary
	for _, s := range p.sandboxes {
		match := true
		for k, v := range filter.Metadata {
			if s.Metadata[k] != v {
				match = false
				break
			}
		}
		if match {
			out = append(out, s)
		}
	}
	return out, nil
}

func (p *orphanReaperProvider) Delete(_ context.Context, sandboxID string) error {
	p.deleted = append(p.deleted, sandboxID)
	return nil
}

// deletedSessions reports every session in it as gone and all others as live.
type deletedSessions map[string]bool

func (d deletedSessions) SessionExists(_ context.Context, key sandbox.SessionSandboxKey) (bool, error) {
	return !d[key.SessionID], nil
}

func orphanReaperSandbox(sandboxID, configID, sessionID string) sandbox.RemoteSandboxSummary {
	return sandbox.RemoteSandboxSummary{
		ID:        sandboxID,
		State:     sandbox.RemoteStatePaused,
		StartedAt: time.Now().Add(-3 * time.Hour),
		Metadata: map[string]string{
			"weknora_tenant_id":         "7",
			"weknora_session_id":        sessionID,
			"weknora_sandbox_config_id": configID,
		},
	}
}

func orphanReaperConfig(id string, kind sandbox.SandboxType) *types.TenantSandboxConfigEntity {
	return &types.TenantSandboxConfigEntity{
		ID: id, TenantID: 7, Name: id, SandboxType: string(kind), Config: &types.TenantSandboxConfig{},
	}
}

func newTestSandboxOrphanReaper(
	configs orphanReaperConfigs, provider *orphanReaperProvider, sessions deletedSessions, client redis.UniversalClient,
) *SandboxOrphanReaper {
	return &SandboxOrphanReaper{
		configs: configs,
		clientFor: func(*types.TenantSandboxConfig) (sandbox.ConfigSandboxClient, error) {
			return provider, nil
		},
		bindings:   sandbox.NewMemorySessionSandboxBindingStore(),
		sessions:   sessions,
		redis:      client,
		grace:      sandboxOrphanDefaultGrace,
		maxDeletes: sandboxOrphanDefaultMaxDeletes,
		now:        time.Now,
	}
}

// Only Cube and E2B configs that are not mid-edit are swept, and within them
// only sandboxes whose session is gone.
func TestSandboxOrphanReaperSweepsRemoteConfigsOnly(t *testing.T) {
	cordonedAt := time.Now()
	cordoned := orphanReaperConfig("cfg-cordoned", sandbox.SandboxTypeE2B)
	cordoned.CordonedAt = &cordonedAt
	policy := orphanReaperConfig("cfg-policy", sandbox.SandboxTypeCube)
	policy.Name = types.SandboxWorkspacePolicyConfigName
	configs := orphanReaperConfigs{
		orphanReaperConfig("cfg-cube", sandbox.SandboxTypeCube),
		orphanReaperConfig("cfg-docker", sandbox.SandboxTypeDocker),
		cordoned,
		policy,
	}
	provider := &orphanReaperProvider{sandboxes: []sandbox.RemoteSandboxSummary{
		orphanReaperSandbox("sbx-orphan", "cfg-cube", "session-gone"),
		orphanReaperSandbox("sbx-live", "cfg-cube", "session-live"),
		orphanReaperSandbox("sbx-docker", "cfg-docker", "session-gone"),
		orphanReaperSandbox("sbx-cordoned", "cfg-cordoned", "session-gone"),
		orphanReaperSandbox("sbx-policy", "cfg-policy", "session-gone"),
	}}
	reaper := newTestSandboxOrphanReaper(configs, provider, deletedSessions{"session-gone": true}, nil)

	report, err := reaper.RunOnce(context.Background())

	require.NoError(t, err)
	require.Equal(t, SandboxOrphanReport{Configs: 1, Deleted: 1}, report)
	require.Equal(t, []string{"sbx-orphan"}, provider.deleted)
}

// With several replicas, the one that loses the lock skips the sweep.
func TestSandboxOrphanReaperSkipsWhileAnotherReplicaHoldsTheLock(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, server.Set(SandboxOrphanReaperLockKey, "other-replica"))
	provider := &orphanReaperProvider{sandboxes: []sandbox.RemoteSandboxSummary{
		orphanReaperSandbox("sbx-orphan", "cfg-cube", "session-gone"),
	}}
	reaper := newTestSandboxOrphanReaper(
		orphanReaperConfigs{orphanReaperConfig("cfg-cube", sandbox.SandboxTypeCube)},
		provider, deletedSessions{"session-gone": true}, client)

	report, err := reaper.RunOnce(context.Background())

	require.NoError(t, err)
	require.True(t, report.Skipped)
	require.Empty(t, provider.deleted)
}

func TestSandboxOrphanReaperReleasesItsLock(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	reaper := newTestSandboxOrphanReaper(nil, &orphanReaperProvider{}, nil, client)

	report, err := reaper.RunOnce(context.Background())

	require.NoError(t, err)
	require.False(t, report.Skipped)
	require.False(t, server.Exists(SandboxOrphanReaperLockKey))
}

func TestSandboxOrphanReaperIsOffByDefault(t *testing.T) {
	t.Setenv(SandboxOrphanReaperEnvVar, "")
	require.False(t, SandboxOrphanReaperEnabled())
	t.Setenv(SandboxOrphanReaperEnvVar, "true")
	require.True(t, SandboxOrphanReaperEnabled())
}

func TestSandboxOrphanReaperGrace(t *testing.T) {
	cases := []struct {
		name, value string
		want        time.Duration
	}{
		{"unset uses the default", "", time.Hour},
		{"valid override", "90m", 90 * time.Minute},
		{"surrounding spaces", " 2h ", 2 * time.Hour},
		{"minimum is accepted", "10m", 10 * time.Minute},
		{"below the minimum falls back", "5m", time.Hour},
		{"zero falls back instead of disabling the age check", "0s", time.Hour},
		{"negative falls back", "-1h", time.Hour},
		{"unparsable falls back", "one hour", time.Hour},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(SandboxOrphanReaperGraceEnvVar, tc.value)
			require.Equal(t, tc.want, SandboxOrphanReaperGrace())
		})
	}
}

// A sandbox younger than the configured grace survives even when its session
// is gone.
func TestSandboxOrphanReaperHonorsConfiguredGrace(t *testing.T) {
	fresh := orphanReaperSandbox("sbx-fresh", "cfg-cube", "session-gone")
	fresh.StartedAt = time.Now().Add(-2 * time.Hour)
	provider := &orphanReaperProvider{sandboxes: []sandbox.RemoteSandboxSummary{fresh}}
	reaper := newTestSandboxOrphanReaper(
		orphanReaperConfigs{orphanReaperConfig("cfg-cube", sandbox.SandboxTypeCube)},
		provider, deletedSessions{"session-gone": true}, nil)
	reaper.grace = 3 * time.Hour

	report, err := reaper.RunOnce(context.Background())

	require.NoError(t, err)
	require.Zero(t, report.Deleted)
	require.Empty(t, provider.deleted)
}

func TestSandboxOrphanReaperMaxDeletes(t *testing.T) {
	cases := []struct {
		name, value string
		want        int
	}{
		{"unset uses the default", "", 100},
		{"valid override", "500", 500},
		{"surrounding spaces", " 20 ", 20},
		{"one is accepted", "1", 1},
		{"zero falls back instead of meaning unlimited", "0", 100},
		{"negative falls back", "-5", 100},
		{"unparsable falls back", "many", 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(SandboxOrphanReaperMaxDeletesEnvVar, tc.value)
			require.Equal(t, tc.want, SandboxOrphanReaperMaxDeletes())
		})
	}
}

// The limit is one budget for the whole sweep, not one per config: a sweep
// that misjudges every sandbox must stop at the limit however many configs
// the deployment has.
func TestSandboxOrphanReaperStopsAtTheDeleteLimitAcrossConfigs(t *testing.T) {
	provider := &orphanReaperProvider{sandboxes: []sandbox.RemoteSandboxSummary{
		orphanReaperSandbox("sbx-a1", "cfg-a", "session-gone"),
		orphanReaperSandbox("sbx-a2", "cfg-a", "session-gone"),
		orphanReaperSandbox("sbx-b1", "cfg-b", "session-gone"),
		orphanReaperSandbox("sbx-b2", "cfg-b", "session-gone"),
		orphanReaperSandbox("sbx-c1", "cfg-c", "session-gone"),
	}}
	reaper := newTestSandboxOrphanReaper(
		orphanReaperConfigs{
			orphanReaperConfig("cfg-a", sandbox.SandboxTypeCube),
			orphanReaperConfig("cfg-b", sandbox.SandboxTypeE2B),
			orphanReaperConfig("cfg-c", sandbox.SandboxTypeCube),
		},
		provider, deletedSessions{"session-gone": true}, nil)
	reaper.maxDeletes = 3

	report, err := reaper.RunOnce(context.Background())

	require.NoError(t, err)
	require.True(t, report.Capped)
	require.Equal(t, 3, report.Deleted)
	require.Equal(t, 2, report.Configs, "cfg-c is not visited once the budget is spent")
	require.Equal(t, []string{"sbx-a1", "sbx-a2", "sbx-b1"}, provider.deleted)
}

func TestSandboxOrphanReaperUnderTheLimitIsNotCapped(t *testing.T) {
	provider := &orphanReaperProvider{sandboxes: []sandbox.RemoteSandboxSummary{
		orphanReaperSandbox("sbx-a1", "cfg-a", "session-gone"),
	}}
	reaper := newTestSandboxOrphanReaper(
		orphanReaperConfigs{orphanReaperConfig("cfg-a", sandbox.SandboxTypeCube)},
		provider, deletedSessions{"session-gone": true}, nil)
	reaper.maxDeletes = 3

	report, err := reaper.RunOnce(context.Background())

	require.NoError(t, err)
	require.False(t, report.Capped)
	require.Equal(t, 1, report.Deleted)
}
