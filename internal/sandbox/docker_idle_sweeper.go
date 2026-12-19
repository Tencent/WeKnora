// Idle reclamation for the docker backend.
//
// Every other backend gets this for free. Cube and E2B are told an idle
// timeout at creation and the provider pauses or kills the sandbox when it
// elapses, which is why SessionBoundManager never reaps anything itself. The
// Docker daemon has no such concept: a container runs until something stops
// it. Without a sweep, one abandoned session pins its memory and CPU share on
// the host forever.
//
// The sweep needs to know when a sandbox was last used, and Docker exposes no
// exec timestamps. Labels cannot help either — they are immutable after
// create. So each exec touches an activity marker file inside the container
// (folded into the exec wrapper, costing no extra round-trip), and the sweep
// reads its mtime with a single HEAD /archive call per container.
//
// Deleting an idle container needs no coordination with the binding store: the
// lifecycle already treats a sandbox the provider no longer has as replaceable
// (see CanReplaceRemoteBinding), which is exactly how an E2B sandbox reaped by
// its own TTL is handled.

package sandbox

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// dockerIdleTTLLabel records the TTL each container was created with, so a
// sweep uses the original TTL even when several configs share a daemon.
const dockerIdleTTLLabel = "com.weknora.sandbox.idle-ttl-seconds"

// dockerSweepBudget bounds one sweep so a wedged daemon cannot leave a
// goroutine hanging around forever.
const dockerSweepBudget = 2 * time.Minute

// Detached PTYs can survive a failed terminal teardown. Give live execs an
// extra idle interval, bounded so a shell without heartbeats cannot pin a
// container forever. Longer foreground commands also refresh the marker.
const dockerExecIdleGrace = DefaultDockerIdleTTL

// Prevent overlapping maintenance runs from sweeping the same endpoint while
// the previous pass still has time left in its budget.
const dockerSweepMinInterval = dockerSweepBudget

// dockerSweepThrottle records the last sweep per daemon endpoint in this process.
var dockerSweepThrottle = struct {
	mu   sync.Mutex
	last map[string]time.Time
}{last: make(map[string]time.Time)}

// dockerIdleSweeper reclaims containers that have not executed anything for
// longer than their TTL.
type dockerIdleSweeper struct {
	client *DockerRemoteClient
	ttl    time.Duration

	// now is injected by tests.
	now func() time.Time
}

func newDockerIdleSweeper(cli *DockerRemoteClient, ttl time.Duration) *dockerIdleSweeper {
	return &dockerIdleSweeper{client: cli, ttl: ttl, now: time.Now}
}

// SweepDockerIdleContainers runs a maintenance pass against the stored Docker
// endpoints, including those that have seen no requests since startup.
func SweepDockerIdleContainers(ctx context.Context, configs []*types.TenantSandboxConfigEntity) {
	if !DockerBackendEnabled() {
		return
	}
	sweepers := make(map[string]*dockerIdleSweeper)
	legacyTTL := make(map[string]time.Duration)
	for _, row := range configs {
		if row == nil || row.SandboxType != string(SandboxTypeDocker) || row.Config == nil {
			continue
		}
		cfg, err := ResolveEffectiveConfig(row.Config, DefaultConfig())
		if err != nil {
			logger.Warnf(ctx, "[sandbox] docker idle sweep: resolve config %s: %v", row.ID, err)
			continue
		}
		if cfg.Type != SandboxTypeDocker {
			continue
		}
		adapter, err := NewDockerRemoteClient(cfg)
		if err != nil {
			logger.Warnf(ctx, "[sandbox] docker idle sweep: build client for config %s: %v", row.ID, err)
			continue
		}
		// Credentials and dial policies must stay separate, but clients of
		// the same daemon can see the same unlabeled legacy containers.
		endpoint := adapter.settings.Endpoint
		legacyTTL[endpoint.Host] = max(legacyTTL[endpoint.Host], cfg.DockerIdleTTL)
		key := endpoint.key()
		if old := sweepers[key]; old == nil || old.client.settings.HTTPTimeout < adapter.settings.HTTPTimeout {
			sweepers[key] = newDockerIdleSweeper(adapter, cfg.DockerIdleTTL)
		}
	}
	for _, sweeper := range sweepers {
		if !DockerBackendEnabled() {
			return
		}
		sweeper.ttl = legacyTTL[sweeper.client.settings.Endpoint.Host]
		sweeper.run(ctx)
	}
}

func (s *dockerIdleSweeper) run(ctx context.Context) {
	if ctx.Err() != nil || !s.claimSweep() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, dockerSweepBudget)
	defer cancel()
	host := s.client.settings.Endpoint.Host
	logger.Infof(ctx, "[sandbox] docker idle sweep started on %s", host)
	reclaimed, err := s.sweep(ctx)
	if err != nil {
		logger.Warnf(ctx, "[sandbox] docker idle sweep failed on %s after reclaiming %d container(s): %v",
			host, reclaimed, err)
		return
	}
	logger.Infof(ctx, "[sandbox] docker idle sweep reclaimed %d container(s) on %s", reclaimed, host)
}

// claimSweep reports whether this caller won the right to sweep now.
func (s *dockerIdleSweeper) claimSweep() bool {
	key := s.client.settings.Endpoint.key()
	now := s.now()
	dockerSweepThrottle.mu.Lock()
	defer dockerSweepThrottle.mu.Unlock()
	if last, ok := dockerSweepThrottle.last[key]; ok &&
		now.Sub(last) < dockerSweepMinInterval {
		return false
	}
	dockerSweepThrottle.last[key] = now
	return true
}

// sweep deletes every managed container idle beyond its own TTL and reports
// how many went away.
func (s *dockerIdleSweeper) sweep(ctx context.Context) (int, error) {
	summaries, err := s.client.List(ctx, RemoteListFilter{})
	if err != nil {
		return 0, err
	}
	reclaimed := 0
	for _, summary := range summaries {
		select {
		case <-ctx.Done():
			return reclaimed, ctx.Err()
		default:
		}
		if !s.canReclaim(ctx, summary) {
			continue
		}
		if !DockerBackendEnabled() {
			return reclaimed, nil
		}
		if err := s.client.Delete(ctx, summary.ID); err != nil {
			// One undeletable container must not stop the sweep; the next
			// pass will try again.
			logger.Warnf(ctx, "[sandbox] docker idle sweep: delete %s: %v", summary.ID, err)
			continue
		}
		reclaimed++
	}
	return reclaimed, nil
}

// canReclaim checks for live execs only on expired candidates. A command
// can outlive its TTL, even when another replica started it. Re-read the
// marker after inspect to catch commands that just started or finished.
func (s *dockerIdleSweeper) canReclaim(ctx context.Context, summary RemoteSandboxSummary) bool {
	if s.overdueBy(ctx, summary) <= 0 {
		return false
	}
	info, err := s.client.api.ContainerInspect(ctx, summary.ID, client.ContainerInspectOptions{})
	if err != nil {
		if !cerrdefs.IsNotFound(err) {
			logger.Warnf(ctx, "[sandbox] docker idle sweep: inspect %s: %v", summary.ID, err)
		}
		return false
	}
	if info.Container.ID != summary.ID || info.Container.State == nil {
		return false
	}
	overdue := s.overdueBy(ctx, summary)
	if len(info.Container.ExecIDs) != 0 {
		return overdue > dockerExecIdleGrace
	}
	return overdue > 0
}

// overdueBy returns a positive duration only when the marker confirms expiry.
func (s *dockerIdleSweeper) overdueBy(ctx context.Context, summary RemoteSandboxSummary) time.Duration {
	ttl := s.ttlFor(summary)
	now := s.now().UTC()
	// A freshly created container may still have its snapshot's old marker
	// before the entrypoint gets a chance to touch it.
	if ttl <= 0 || now.Sub(summary.StartedAt) <= ttl {
		return 0
	}
	lastUsed := s.lastActivity(ctx, summary)
	if lastUsed.IsZero() || !lastUsed.Before(now) {
		return 0
	}
	return now.Sub(lastUsed) - ttl
}

// ttlFor prefers the TTL stamped on the container at creation over this
// client's own configuration.
func (s *dockerIdleSweeper) ttlFor(summary RemoteSandboxSummary) time.Duration {
	if raw, ok := summary.Metadata[dockerIdleTTLLabel]; ok {
		if seconds, err := strconv.Atoi(raw); err == nil {
			return time.Duration(seconds) * time.Second
		}
	}
	return s.ttl
}

// lastActivity returns when the container last ran a command, falling back to
// when it started for a sandbox that has not executed anything yet.
//
// The marker lives inside the container and has to be writable by the account
// the execs run as, so its mtime is attacker-influenced: a script can
// `touch -d` it. A timestamp in the future is the one form of that which
// would disable reclamation permanently, so it is refused outright and the
// container falls back to its start time. Backdating only makes a sandbox look
// idle sooner, which costs the container that did it and nothing else.
func (s *dockerIdleSweeper) lastActivity(
	ctx context.Context,
	summary RemoteSandboxSummary,
) time.Time {
	stat, err := s.client.api.ContainerStatPath(ctx, summary.ID,
		client.ContainerStatPathOptions{Path: dockerActivityMarker})
	if cerrdefs.IsNotFound(err) {
		return summary.StartedAt.UTC()
	}
	if err != nil {
		logger.Warnf(ctx, "[sandbox] docker idle sweep: read activity for %s: %v", summary.ID, err)
		return time.Time{}
	}
	marker := stat.Stat.Mtime.UTC()
	if marker.After(s.now().UTC().Add(dockerActivityClockSkew)) {
		logger.Warnf(ctx,
			"[sandbox] docker idle sweep: container %s reports activity at %s, "+
				"which is in the future; falling back to its start time",
			summary.ID, marker.Format(time.RFC3339),
		)
		return summary.StartedAt.UTC()
	}
	return marker
}

// dockerActivityClockSkew is how far ahead of WeKnora the daemon's clock may
// run before a marker is treated as forged. The marker is stamped by the
// daemon host while the comparison happens here, and the two are not
// necessarily the same machine.
const dockerActivityClockSkew = 2 * time.Minute
