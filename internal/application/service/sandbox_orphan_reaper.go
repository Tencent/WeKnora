package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Tencent/WeKnora/internal/common/redislock"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// SandboxOrphanReaperEnvVar opts a deployment into the scheduled sweep.
	// It deletes billable provider resources, so it is off unless set to true.
	//
	// Sandbox metadata does not name the deployment. Two deployments sharing a
	// provider account and config IDs (a staging copy of the production
	// database, say) see each other's sandboxes, and each would reap the
	// other's as unbound. Such deployments must leave this off.
	SandboxOrphanReaperEnvVar = "WEKNORA_SANDBOX_ORPHAN_REAPER"
	// SandboxOrphanReaperInterval is how often the container runs the sweep.
	SandboxOrphanReaperInterval = time.Hour
	// SandboxOrphanReaperLockKey makes one replica sweep at a time.
	SandboxOrphanReaperLockKey = "weknora:sandbox:orphan-reaper:lock"
	// SandboxOrphanReaperGraceEnvVar overrides how long a new sandbox is left
	// alone, as a Go duration such as "90m" or "2h".
	SandboxOrphanReaperGraceEnvVar = "WEKNORA_SANDBOX_ORPHAN_REAPER_GRACE"
	// SandboxOrphanReaperMaxDeletesEnvVar overrides how many sandboxes one
	// sweep may delete across all configs.
	SandboxOrphanReaperMaxDeletesEnvVar = "WEKNORA_SANDBOX_ORPHAN_REAPER_MAX_DELETES"

	// sandboxOrphanDefaultGrace leaves a sandbox alone for its first hour,
	// covering the window between provider create and the binding write.
	sandboxOrphanDefaultGrace = time.Hour
	// sandboxOrphanMinGrace is the shortest grace accepted. Below it a sandbox
	// still bootstrapping could be swept before its binding is written; zero
	// would disable the age check altogether.
	sandboxOrphanMinGrace = 10 * time.Minute
	// sandboxOrphanDefaultMaxDeletes caps one sweep. A real backlog drains
	// over a few hours; a sweep that misjudges every sandbox (say, a session
	// lookup that reports "gone" for everything) stops after this many.
	sandboxOrphanDefaultMaxDeletes = 100
	sandboxOrphanLockLease         = 5 * time.Minute
)

// SandboxOrphanReaperEnabled reports whether SandboxOrphanReaperEnvVar is true.
func SandboxOrphanReaperEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv(SandboxOrphanReaperEnvVar)), "true")
}

// SandboxOrphanReaperGrace reads SandboxOrphanReaperGraceEnvVar. Unset means
// the one-hour default; an unparsable value or one under ten minutes is
// logged and also falls back to the default.
func SandboxOrphanReaperGrace() time.Duration {
	raw := strings.TrimSpace(os.Getenv(SandboxOrphanReaperGraceEnvVar))
	if raw == "" {
		return sandboxOrphanDefaultGrace
	}
	grace, err := time.ParseDuration(raw)
	if err != nil || grace < sandboxOrphanMinGrace {
		logger.Warnf(context.Background(),
			"[sandbox-orphan] %s=%q is not a duration of at least %s; using %s",
			SandboxOrphanReaperGraceEnvVar, raw, sandboxOrphanMinGrace, sandboxOrphanDefaultGrace)
		return sandboxOrphanDefaultGrace
	}
	return grace
}

// SandboxOrphanReaperMaxDeletes reads SandboxOrphanReaperMaxDeletesEnvVar.
// Unset means 100; a value that is not a positive integer is logged and also
// falls back to 100. There is deliberately no "unlimited" setting.
func SandboxOrphanReaperMaxDeletes() int {
	raw := strings.TrimSpace(os.Getenv(SandboxOrphanReaperMaxDeletesEnvVar))
	if raw == "" {
		return sandboxOrphanDefaultMaxDeletes
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 1 {
		logger.Warnf(context.Background(),
			"[sandbox-orphan] %s=%q is not a positive integer; using %d",
			SandboxOrphanReaperMaxDeletesEnvVar, raw, sandboxOrphanDefaultMaxDeletes)
		return sandboxOrphanDefaultMaxDeletes
	}
	return limit
}

// sandboxOrphanConfigSource is the housekeeping slice of the config repository.
type sandboxOrphanConfigSource interface {
	ListAll(ctx context.Context) ([]*types.TenantSandboxConfigEntity, error)
}

// SandboxOrphanReport is one sweep's outcome, logged as metrics.
type SandboxOrphanReport struct {
	Configs, Deleted, Failed int
	// Skipped means another replica held the lock.
	Skipped bool
	// Capped means the sweep stopped at its delete limit; the rest waits for
	// the next sweep.
	Capped bool
}

// SandboxOrphanReaper deletes per-session remote sandboxes that no binding
// and no live session own any more. See sandbox.ReapOrphanSandboxes for how
// one config is swept and sandbox.OrphanGuard for why a live session's
// unbound sandbox is kept.
type SandboxOrphanReaper struct {
	configs    sandboxOrphanConfigSource
	clientFor  func(*types.TenantSandboxConfig) (sandbox.ConfigSandboxClient, error)
	bindings   sandbox.SessionSandboxBindingStore
	sessions   sandbox.SessionExistenceChecker
	redis      redis.UniversalClient
	grace      time.Duration
	maxDeletes int
	now        func() time.Time
}

// NewSandboxOrphanReaper wires the sweep from the config service's repository
// and client factory. A nil redis client runs unlocked, which is only correct
// for a single process; that is also the only setup with a memory binding
// store, so the two always agree.
func NewSandboxOrphanReaper(
	configs *TenantSandboxConfigService,
	bindings sandbox.SessionSandboxBindingStore,
	sessions sandbox.SessionExistenceChecker,
	client redis.UniversalClient,
) *SandboxOrphanReaper {
	if configs == nil || bindings == nil {
		return nil
	}
	return &SandboxOrphanReaper{
		configs:    configs.repo,
		clientFor:  configs.clientFor,
		bindings:   bindings,
		sessions:   sessions,
		redis:      client,
		grace:      SandboxOrphanReaperGrace(),
		maxDeletes: SandboxOrphanReaperMaxDeletes(),
		now:        time.Now,
	}
}

// RunOnce performs one sweep unless another replica holds the lock. The lock
// is renewed for the sweep's duration; a lost lock ends the sweep.
func (r *SandboxOrphanReaper) RunOnce(ctx context.Context) (SandboxOrphanReport, error) {
	if r.redis == nil {
		return r.sweep(ctx)
	}
	token, err := redislock.NewToken()
	if err != nil {
		return SandboxOrphanReport{}, err
	}
	acquired, err := redislock.TryAcquire(ctx, r.redis, SandboxOrphanReaperLockKey, token, sandboxOrphanLockLease)
	if err != nil {
		return SandboxOrphanReport{}, err
	}
	if !acquired {
		return SandboxOrphanReport{Skipped: true}, nil
	}
	sweepCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		ticker := time.NewTicker(sandboxOrphanLockLease / 3)
		defer ticker.Stop()
		for {
			select {
			case <-sweepCtx.Done():
				return
			case <-ticker.C:
				renewed, err := redislock.Renew(
					sweepCtx, r.redis, SandboxOrphanReaperLockKey, token, sandboxOrphanLockLease)
				if err != nil || !renewed {
					cancel()
					return
				}
			}
		}
	}()
	defer func() {
		releaseCtx, releaseCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer releaseCancel()
		_, _ = redislock.Release(releaseCtx, r.redis, SandboxOrphanReaperLockKey, token)
	}()
	return r.sweep(sweepCtx)
}

func (r *SandboxOrphanReaper) sweep(ctx context.Context) (SandboxOrphanReport, error) {
	var report SandboxOrphanReport
	configs, err := r.configs.ListAll(ctx)
	if err != nil {
		return report, fmt.Errorf("list sandbox configs: %w", err)
	}
	guard := &sandbox.OrphanGuard{Bindings: r.bindings, Sessions: r.sessions}
	// Bindings are keyed by tenant, so one snapshot serves all of its configs.
	boundByTenant := map[uint64]map[string]struct{}{}
	var failures []error
	for _, entity := range configs {
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)
			break
		}
		if report.Deleted >= r.maxDeletes {
			report.Capped = true
			break
		}
		if !r.sweepable(entity) {
			continue
		}
		report.Configs++
		deleted, err := r.sweepConfig(ctx, entity, guard, boundByTenant, r.maxDeletes-report.Deleted)
		report.Deleted += deleted
		if report.Deleted >= r.maxDeletes {
			report.Capped = true
		}
		if err != nil {
			report.Failed++
			failures = append(failures, fmt.Errorf("config %s: %w", entity.ID, err))
			logger.Warnf(ctx, "[sandbox-orphan] sweep config %s of workspace %d: %v",
				entity.ID, entity.TenantID, err)
		}
	}
	logger.Infof(ctx, "[sandbox-orphan] configs=%d deleted=%d failed=%d capped=%t",
		report.Configs, report.Deleted, report.Failed, report.Capped)
	if report.Capped {
		logger.Warnf(ctx, "[sandbox-orphan] stopped at the %d-delete limit (%s); the rest waits for the next sweep",
			r.maxDeletes, SandboxOrphanReaperMaxDeletesEnvVar)
	}
	return report, errors.Join(failures...)
}

// sweepable keeps the sweep to remote backends whose sandboxes pause instead
// of dying. Docker has its own idle sweep. A cordoned config is mid-edit: its
// owner is inventorying or releasing sandboxes with the old credentials.
func (r *SandboxOrphanReaper) sweepable(entity *types.TenantSandboxConfigEntity) bool {
	if entity == nil || entity.Config == nil || types.IsSandboxWorkspacePolicyRow(entity) {
		return false
	}
	if entity.IsCordoned(r.now(), types.SandboxCordonLease) {
		return false
	}
	switch sandbox.SandboxType(entity.SandboxType) {
	case sandbox.SandboxTypeCube, sandbox.SandboxTypeE2B:
		return true
	default:
		return false
	}
}

func (r *SandboxOrphanReaper) sweepConfig(
	ctx context.Context,
	entity *types.TenantSandboxConfigEntity,
	guard *sandbox.OrphanGuard,
	boundByTenant map[uint64]map[string]struct{},
	maxDeletes int,
) (int, error) {
	client, err := r.clientFor(entity.Config)
	if err != nil {
		return 0, fmt.Errorf("build client: %w", err)
	}
	if client == nil {
		return 0, nil
	}
	bound, ok := boundByTenant[entity.TenantID]
	if !ok {
		bound, err = sandbox.BoundSandboxIDs(ctx, r.bindings, entity.TenantID)
		if err != nil {
			return 0, fmt.Errorf("read bindings: %w", err)
		}
		boundByTenant[entity.TenantID] = bound
	}
	return sandbox.ReapOrphanSandboxes(ctx, sandbox.OrphanReaperDeps{
		Client:     client,
		BoundIDs:   bound,
		TenantID:   entity.TenantID,
		ConfigID:   entity.ID,
		Grace:      r.grace,
		Guard:      guard,
		MaxDeletes: maxDeletes,
		Now:        r.now,
	})
}
