package router

// tenant_admission.go — per-scope (tenant / user) admission control for
// document:process tasks.
//
// Dynamic quota: each scope's in-flight ceiling is not constant but computed as
//   M_dyn = floor(core / N_active),  N_active = number of active scopes
// A global active set (weknora:adm:active, a Redis SET) tracks N.
//
// Effect:
//   - Single scope → N=1 → M_dyn=core → fills the entire asynq core (elastic
//     full utilization, solving single-user starvation).
//   - Multiple scopes → N grows → M_dyn tightens → each scope gets >=1 slot,
//     eliminating cross-actor starvation.
//   - Heavy tenant A continuously feeds + tenant B arrives → N+1 → A's
//     subsequent admits are throttled → B is guaranteed a slot (bounded wait).
//
// Design:
//  1. admitScript/releaseScript add active-set operations (SCARD/SADD/SREM) and
//     dynamic M computation.
//  2. The controller struct gains core / activeSetKey / ss fields.
//  3. MAX_INFLIGHT / USER_MAX_INFLIGHT semantics change from "constant hard
//     limit" to "absolute ceiling"; -1 (default) means no ceiling (pure dynamic
//     floor(core/N)). A positive value caps each scope at min(M_dyn, ceiling).
//  4. core is read via SystemSettingService.GetInt, same source as
//     NewCoreAsynqServer (DB asynq.core_concurrency → env → default), so UI
//     concurrency changes keep admission core == asynq core.
//  5. admitKeys / releaseAndDrainKeys gain a label parameter (for active-set
//     SADD/SREM).
//
// Wiring: one line in container.go (must(router.ProvideTenantAdmissionWiring(container)))
// and one line in router/task.go (mux.Use(TenantAdmissionReleaseMiddleware())).
// No changes to config.go / types / service / knowledge_create.go.
//
// Dependencies (all already in go.mod): asynq / go-redis / uuid / dig / config /
// types / interfaces / logger + stdlib.
//
// Granularity (resolveScope):
//   - tenant → scope = TenantID, key weknora:adm:inflight:<tid> / hold:<tid>
//   - user   → scope = userID, key weknora:adm:inflight:user:<uid> / hold:user:<uid>
//     userID source: explicit payload field "user_id" → then "lf_user_id"
//     (filled when Langfuse is on). If user mode but userID is empty (Langfuse
//     off), resolveScope degrades to tenant scope (graceful, no crash).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"go.uber.org/dig"
)

// ----------------------------------------------------------------------------
// Constants
// ----------------------------------------------------------------------------

const (
	admitKeyPrefix = "weknora:adm:inflight:"
	holdKeyPrefix  = "weknora:adm:hold:"
	userKeyTag     = "user:"
	// activeSetKey: global active-scope set (Redis SET). Stores scope labels that
	// currently have in-flight or held tasks. N_active = SCARD(this). All scopes
	// share one key.
	activeSetKey = "weknora:adm:active"

	counterTTL = 30 * time.Minute // in-flight counter / hold list / active-set entry TTL (absorbs zombie scopes)
	holdTTL    = 24 * time.Hour   // hold list overall stagnation backstop (extreme backlog cap; housekeeping marks failed)

	// Ceiling defaults: -1 = unlimited (pure dynamic floor(core/N)). A positive
	// value caps each scope at min(floor(core/N), ceiling), preventing a single
	// scope from consuming the entire core when N=1.
	defaultMaxInflight     = -1
	defaultUserMaxInflight = -1
	defaultCore            = 8 // matches asynq core default (types/task.go:178 / system_setting.go:251)

	// coreSettingKey / coreEnvName: same source as NewCoreAsynqServer
	// (router/task.go:165-176). Read via SystemSettingService.GetInt → DB
	// asynq.core_concurrency → env WEKNORA_ASYNQ_CORE_CONCURRENCY → default.
	// Ensures admission core == asynq core after UI concurrency changes.
	coreSettingKey = "asynq.core_concurrency"
	coreEnvName    = "WEKNORA_ASYNQ_CORE_CONCURRENCY"
)

const (
	granularityTenant = "tenant"
	granularityUser   = "user"
)

// ----------------------------------------------------------------------------
// Lua scripts (dynamic M + active set)
// ----------------------------------------------------------------------------

// admitScript performs atomic admission.
//
//	KEYS[1]=scope_counter  KEYS[2]=scope_hold  KEYS[3]=active_set
//	ARGV[1]=ceiling(-1=unlimited) ARGV[2]=payload ARGV[3]=counterTTL(taskStateTTL)
//	ARGV[4]=core ARGV[5]=scope_label ARGV[6]=holdTTL
//
// The hold list and the counter/active-set use different TTLs, each serving its
// own purpose:
//   - hold list (pending work that must survive reliably) uses holdTTL (24h,
//     ARGV[6]): even slow draining does not silently lose the payload — the
//     earlier misuse of ARGV[3]=counterTTL=30min caused held tasks to expire
//     and vanish 30min after a bulk upload.
//   - counter/active-set (in-flight state, zombie-scope absorption) uses
//     taskStateTTL (ARGV[3], >= DocumentProcessTimeout): guarantees the
//     counter/active-set do not evaporate mid-flight during a long task
//     (default 2h).
//
// Flow:
//  1. hold non-empty -> always RPUSH to the tail (strict per-scope FIFO, no
//     queue-jumping); register the active set
//  2. hold empty -> N=SCARD(active); M_dyn=floor(core/N), no less than 1; if
//     ceiling>=0 then min(M_dyn, ceiling)
//  3. counter < M_dyn -> INCR + register active set + admit; otherwise RPUSH
//     to tail + register active set
//
// Active-set registration is idempotent (SADD) with TTL renewal; N reflects
// "scopes that have backlog".
var admitScript = redis.NewScript(`
local held = redis.call('LLEN', KEYS[2])
if held > 0 then
  redis.call('RPUSH', KEYS[2], ARGV[2])
  redis.call('EXPIRE', KEYS[2], tonumber(ARGV[6]))
  redis.call('SADD', KEYS[3], ARGV[5])
  redis.call('EXPIRE', KEYS[3], tonumber(ARGV[3]))
  return 0
end
local n = redis.call('SCARD', KEYS[3])
local mdyn = 1
if n > 0 then
  mdyn = math.floor(tonumber(ARGV[4]) / n)
  if mdyn < 1 then mdyn = 1 end
end
local ceil = tonumber(ARGV[1])
if ceil >= 0 and mdyn > ceil then mdyn = ceil end
local c = tonumber(redis.call('GET', KEYS[1]) or '0')
if c < mdyn then
  redis.call('INCR', KEYS[1])
  redis.call('EXPIRE', KEYS[1], tonumber(ARGV[3]))
  redis.call('SADD', KEYS[3], ARGV[5])
  redis.call('EXPIRE', KEYS[3], tonumber(ARGV[3]))
  return 1
else
  redis.call('RPUSH', KEYS[2], ARGV[2])
  redis.call('EXPIRE', KEYS[2], tonumber(ARGV[6]))
  redis.call('SADD', KEYS[3], ARGV[5])
  redis.call('EXPIRE', KEYS[3], tonumber(ARGV[3]))
  return 0
end
`)

// releaseScript atomically releases and drains one held item.
//
//	KEYS[1]=scope_counter  KEYS[2]=scope_hold  KEYS[3]=active_set
//	ARGV[1]=scope_label ARGV[2]=taskStateTTL
//
// After backfill INCR, renews counter/active-set TTL to taskStateTTL, preventing
// slow-drain / long-task mid-flight evaporation. Negative counter is clamped to
// 0 via SET 0 + EXPIRE (not bare SET, which would clear the key's TTL). The
// still-in-flight (cv>0) branch also renews TTL — every release refreshes
// in-flight state lifetime.
//
// Flow:
//  1. DECR counter; if <0 force to 0 and renew TTL
//  2. LPOP hold: if item -> INCR backfill + renew TTL, return payload for re-enqueue
//  3. No item (hold empty): counter==0 -> SREM active set (scope drained, N-1);
//     else cv>0 still in-flight -> renew TTL
var releaseScript = redis.NewScript(`
local c = redis.call('DECR', KEYS[1])
if tonumber(c) < 0 then
  redis.call('SET', KEYS[1], '0')
  redis.call('EXPIRE', KEYS[1], tonumber(ARGV[2]))
end
local item = redis.call('LPOP', KEYS[2])
if item then
  redis.call('INCR', KEYS[1])
  redis.call('EXPIRE', KEYS[1], tonumber(ARGV[2]))
  redis.call('EXPIRE', KEYS[3], tonumber(ARGV[2]))
  return item
end
local cv = tonumber(redis.call('GET', KEYS[1]) or '0')
if cv == 0 and redis.call('LLEN', KEYS[2]) == 0 then
  redis.call('SREM', KEYS[3], ARGV[1])
else
  redis.call('EXPIRE', KEYS[1], tonumber(ARGV[2]))
  redis.call('EXPIRE', KEYS[3], tonumber(ARGV[2]))
end
return false
`)

// decrOnlyScript decrements the in-flight counter without draining the hold
// list.
//
//	KEYS[1]=scope_counter  KEYS[2]=scope_hold  KEYS[3]=active_set
//	ARGV[1]=scope_label ARGV[2]=taskStateTTL
//
// Use cases:
//  1. Rollback when admit succeeds but inner.Enqueue fails (replaces the bare
//     Decr in rollbackKey): undoes the INCR and SREMs the active set when the
//     scope drains — otherwise a -1 drift and zombie active-set entry would
//     depress other scopes' M_dyn.
//  2. releaseAndDrainKeys when the asynq client is unbound: never LPOPs a
//     payload that cannot be enqueued (silent task loss).
var decrOnlyScript = redis.NewScript(`
local c = redis.call('DECR', KEYS[1])
if tonumber(c) < 0 then
  redis.call('SET', KEYS[1], '0')
  redis.call('EXPIRE', KEYS[1], tonumber(ARGV[2]))
end
local cv = tonumber(redis.call('GET', KEYS[1]) or '0')
if cv == 0 and redis.call('LLEN', KEYS[2]) == 0 then
  redis.call('SREM', KEYS[3], ARGV[1])
else
  redis.call('EXPIRE', KEYS[1], tonumber(ARGV[2]))
  redis.call('EXPIRE', KEYS[3], tonumber(ARGV[2]))
end
return cv
`)

// requeueRollbackScript compensates for releaseScript's LPOP+INCR.
//
//	KEYS[1]=scope_counter  KEYS[2]=scope_hold
//	ARGV[1]=payload ARGV[2]=holdTTL
//
// releaseScript has already atomically LPOPed the payload (irreversibly
// removed from hold) and INCRemented the counter to backfill. If the subsequent
// Go-side Enqueue fails, the payload is in neither hold nor asynq -> the task
// is silently lost forever and the counter is inflated by +1, locking the
// scope. This script RPUSHes the payload back to the hold tail (preserving
// FIFO tail order, waiting for the next release to drain), EXPIREs hold, and
// DECRement to undo the backfill INCR. Pushed to the tail rather than the head:
// the task has already been "selected" once, so pushing to the tail guarantees
// it does not jump ahead of other held tasks.
var requeueRollbackScript = redis.NewScript(`
redis.call('RPUSH', KEYS[2], ARGV[1])
redis.call('EXPIRE', KEYS[2], tonumber(ARGV[2]))
local c = redis.call('DECR', KEYS[1])
if tonumber(c) < 0 then
  redis.call('SET', KEYS[1], '0')
end
return c
`)

// renewScript is a heartbeat TTL renewal.
//
//	KEYS[1]=scope_counter  KEYS[2]=active_set
//	ARGV[1]=scope_label ARGV[2]=taskStateTTL
//
// Purpose: the release middleware, on a non-terminal attempt (one that will be
// retried), does not release/drain (otherwise each attempt would release a slot
// and drain a held payload -> over-admission). Instead it only renews the
// counter/active-set TTL, guaranteeing the in-flight state does not evaporate
// mid-flight across the multi-attempt retry chain. EXPIRE on a non-existent key
// is a no-op (it does not resurrect it), so it cannot fabricate ghost quota;
// SADD is idempotent, ensuring active-set membership is not lost.
var renewScript = redis.NewScript(`
redis.call('SADD', KEYS[2], ARGV[1])
redis.call('EXPIRE', KEYS[2], tonumber(ARGV[2]))
if redis.call('EXISTS', KEYS[1]) == 1 then
  redis.call('EXPIRE', KEYS[1], tonumber(ARGV[2]))
end
return 1
`)

// ----------------------------------------------------------------------------
// Wiring (dig) — container.go only needs one call to ProvideTenantAdmissionWiring
// ----------------------------------------------------------------------------

// ProvideTenantAdmissionWiring registers the 3 providers required by admission
// control, for a one-line call from the redis branch of container.go:
// must(router.ProvideTenantAdmissionWiring(container)).
//
// The 3 providers:
//  1. NewAsyncqClient              — concrete *asynq.Client (wrapped by the
//     decorator; no longer dig.As(TaskEnqueuer))
//  2. NewTenantAdmissionController — the controller (writes the package-level
//     singleton at construction, read by the release middleware)
//  3. NewTenantAdmissionEnqueuer   — the decorator, dig.As(interfaces.TaskEnqueuer)
//     (s.task receives it)
func ProvideTenantAdmissionWiring(c *dig.Container) error {
	if err := c.Provide(NewAsyncqClient); err != nil {
		return fmt.Errorf("tenant-admission: provide NewAsyncqClient: %w", err)
	}
	if err := c.Provide(NewTenantAdmissionController); err != nil {
		return fmt.Errorf("tenant-admission: provide controller: %w", err)
	}
	if err := c.Provide(NewTenantAdmissionEnqueuer, dig.As(new(interfaces.TaskEnqueuer))); err != nil {
		return fmt.Errorf("tenant-admission: provide enqueuer: %w", err)
	}
	return nil
}

// ----------------------------------------------------------------------------
// Controller + package-level singleton
// ----------------------------------------------------------------------------

// admissionSingleton is written by NewTenantAdmissionController at construction
// and read by the release middleware TenantAdmissionReleaseMiddleware() — task.go
// does not need to stuff the controller into AsynqTaskParams. In redis mode the
// controller is constructed before RunAsynqServer, so the singleton is ready.
// Lite mode does not register this wiring -> singleton is nil -> the middleware
// passes through (and Lite has no asynq server).
var admissionSingleton atomic.Pointer[TenantAdmissionController]

// TenantAdmissionController encapsulates all admission-control state and Redis
// interactions.
type TenantAdmissionController struct {
	rdb             *redis.Client
	cfg             *config.Config
	client          *asynq.Client
	enabled         bool
	maxInflight     int // ceiling: absolute in-flight cap per tenant scope, -1 = unlimited
	userMaxInflight int // ceiling: absolute in-flight cap per user scope, -1 = unlimited
	granularity     string
	core            int // asynq core concurrency (numerator of dynamic M=floor(core/N)), read same-source as asynq
	activeSetKey    string
	// taskStateTTL: lifetime of counter/active-set entries (>= DocumentProcessTimeout).
	// counter and active-set EXPIRE use taskStateTTL (>= DocumentProcessTimeout +
	// margin), guaranteeing that during a single long task (default 2h) the
	// counter/active-set do not evaporate mid-flight. The hold list independently
	// uses holdTTL (24h).
	taskStateTTL time.Duration
	// ss: system-setting service. core is read through it, fully same-source as
	// NewCoreAsynqServer (DB asynq.core_concurrency -> env WEKNORA_ASYNQ_CORE_CONCURRENCY
	// -> default), guaranteeing admission core == asynq core after UI concurrency
	// changes. When nil (Lite or injection failure) it falls back to parseIntEnv
	// (still via env), keeping the elastic build compilable/runnable without the
	// service.
	ss interfaces.SystemSettingService
}

// NewTenantAdmissionController is the dig constructor. All knobs are read via
// os.Getenv and depend on no field of cfg.KnowledgeBase -> zero changes to
// config.go. When rdb is nil (Lite) enabled is forced false (lazy pass-through).
// cfg is only used for config.DocumentProcessTimeout (mirroring the Timeout of
// docProcessTaskOptions when re-enqueueing held items). With ss injected, core
// is read same-source as NewCoreAsynqServer (DB->env->default), eliminating
// divergence after UI concurrency changes.
func NewTenantAdmissionController(rdb *redis.Client, cfg *config.Config, ss interfaces.SystemSettingService) *TenantAdmissionController {
	c := &TenantAdmissionController{
		rdb:          rdb,
		cfg:          cfg,
		ss:           ss,
		granularity:  granularityTenant,
		activeSetKey: activeSetKey,
	}

	// All knobs are env-only (except core, see below).
	c.enabled = parseBoolEnv("WEKNORA_TENANT_ADMISSION_ENABLED", false)
	// core is read same-source as asynq: prefer SystemSettingService.GetInt
	// (DB asynq.core_concurrency -> env -> default), identical to
	// NewCoreAsynqServer. When ss is nil (Lite/injection failure) it falls back
	// to env. Guarantees that after a UI concurrency change, on restart
	// admission core == asynq core.
	if ss != nil {
		c.core = int(ss.GetInt(context.Background(), coreSettingKey, coreEnvName, int64(defaultCore)))
	} else {
		c.core = parseIntEnv(coreEnvName, defaultCore)
	}
	if c.core < 1 {
		c.core = defaultCore
	}
	// ceiling: -1 = unlimited (default, pure dynamic floor(core/N)); positive = absolute cap
	c.maxInflight = parseCeilEnv("WEKNORA_TENANT_ADMISSION_MAX_INFLIGHT", defaultMaxInflight)
	c.userMaxInflight = parseCeilEnv("WEKNORA_TENANT_ADMISSION_USER_MAX_INFLIGHT", defaultUserMaxInflight)
	if g := strings.TrimSpace(os.Getenv("WEKNORA_TENANT_ADMISSION_GRANULARITY")); g != "" {
		switch strings.ToLower(g) {
		case "user", "u":
			c.granularity = granularityUser
		case "tenant", "t":
			c.granularity = granularityTenant
		default:
			logger.Warnf(context.Background(),
				"[TenantAdmission] unknown WEKNORA_TENANT_ADMISSION_GRANULARITY=%q, defaulting to tenant", g)
		}
	}

	// Compute c.taskStateTTL (>= DocumentProcessTimeout + margin). The
	// counter/active-set TTL must be >= the longest single task runtime
	// (DocumentProcessTimeout); otherwise a long task's counter key expires
	// mid-parse -> a new admit sees counter=0 and breaks through M_dyn. A 30min
	// margin covers adjacent attempt intervals; long multi-attempt chains are
	// covered by the release middleware's non-terminal heartbeat renewal.
	c.taskStateTTL = config.DocumentProcessTimeout(c.cfg)
	if c.taskStateTTL < counterTTL {
		c.taskStateTTL = counterTTL
	}
	c.taskStateTTL += 30 * time.Minute

	// No more "maxInflight<=0 falls back to default" logic: -1 is a valid
	// "unlimited" value.
	if c.enabled && rdb == nil {
		c.enabled = false
		logger.Warnf(context.Background(),
			"[TenantAdmission] enabled but redis client is nil (Lite mode); disabling, falling back to original logic")
	}
	if c.enabled {
		scope := "per-tenant"
		if c.granularity == granularityUser {
			scope = "per-user(global)"
		}
		ceilDesc := "unlimited(=core)"
		if c.maxInflight >= 0 {
			ceilDesc = strconv.Itoa(c.maxInflight)
		}
		uCeilDesc := "unlimited(=core)"
		if c.userMaxInflight >= 0 {
			uCeilDesc = strconv.Itoa(c.userMaxInflight)
		}
		coreSrc := "env-fallback"
		if ss != nil {
			coreSrc = "same-source(DB→env→default)"
		}
		logger.Infof(context.Background(),
			"[TenantAdmission] admission ENABLED (elastic), granularity=%s, core=%d (%s), M_dyn=floor(core/N), "+
				"ceiling(tenant)=%s, ceiling(user)=%s",
			scope, c.core, coreSrc, ceilDesc, uCeilDesc)
	}

	admissionSingleton.Store(c) // for the release middleware to read
	return c
}

func (c *TenantAdmissionController) bindClient(client *asynq.Client) { c.client = client }
func (c *TenantAdmissionController) Enabled() bool                   { return c != nil && c.enabled }

// ----------------------------------------------------------------------------
// Key construction (per granularity)
// ----------------------------------------------------------------------------

func counterKey(tenantID uint64) string   { return admitKeyPrefix + strconv.FormatUint(tenantID, 10) }
func holdKey(tenantID uint64) string      { return holdKeyPrefix + strconv.FormatUint(tenantID, 10) }
func userCounterKey(userID string) string { return admitKeyPrefix + userKeyTag + userID }
func userHoldKey(userID string) string    { return holdKeyPrefix + userKeyTag + userID }

// ----------------------------------------------------------------------------
// Scope resolution (shared by admit-side and release-side, guaranteeing same key)
// ----------------------------------------------------------------------------

func decodeDocProcessTenant(payload []byte) (uint64, bool) {
	var p types.DocumentProcessPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return 0, false
	}
	return p.TenantID, true
}

// decodeDocProcessUser extracts userID from the payload (used in user mode).
// Zero-invasion key point: try explicit "user_id" (an optional field of plan B)
// first, then "lf_user_id" (TracingContext.LangfuseUserID, types/tracing.go:40,
// filled in by InjectTracing when Langfuse is on). Both use map decoding (not
// typed p.UserID), so it compiles even when no field is added. If both keys are
// missing/empty -> return false; the caller resolveScope degrades to tenant
// granularity.
func decodeDocProcessUser(payload []byte) (string, bool) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(payload, &m); err != nil {
		return "", false
	}
	for _, key := range []string{"user_id", "lf_user_id"} {
		if v, ok := m[key]; ok {
			var s string
			if err := json.Unmarshal(v, &s); err == nil {
				s = strings.TrimSpace(s)
			}
			if s != "" {
				return s, true
			}
		}
	}
	return "", false
}

// resolveScope derives (counter key, hold key, ceiling, label, ok) from
// granularity + payload. The returned cap is the ceiling (-1 = unlimited); the
// real in-flight limit is computed dynamically inside admitScript via
// floor(core/N). In user mode with an empty userID it degrades to tenant
// granularity, avoiding an empty user crowding one key.
func (c *TenantAdmissionController) resolveScope(payload []byte) (ck, hk string, ceiling int, label string, ok bool) {
	if c.granularity == granularityUser {
		uid, uok := decodeDocProcessUser(payload)
		if uok && uid != "" {
			return userCounterKey(uid), userHoldKey(uid), c.userMaxInflight, userKeyTag + uid, true
		}
		logger.Warnf(context.Background(),
			"[TenantAdmission] user-mode but payload userID empty/missing (Langfuse off?); falling back to tenant scope")
	}
	tid, tok := decodeDocProcessTenant(payload)
	if !tok {
		return "", "", 0, "", false
	}
	return counterKey(tid), holdKey(tid), c.maxInflight, strconv.FormatUint(tid, 10), true
}

// ----------------------------------------------------------------------------
// Shared primitives (script execution; the two granularities differ only in key / ceiling / label)
// ----------------------------------------------------------------------------

// admitKeys adds ceiling/label parameters and internally passes activeSetKey/core to Lua.
func (c *TenantAdmissionController) admitKeys(ctx context.Context, ck, hk string, ceiling int, label string, payload []byte) (bool, error) {
	if c.rdb == nil {
		return true, nil
	}
	// Pass 6 ARGVs aligned with admitScript: ARGV[3]=taskStateTTL (counter/active
	// lifetime), ARGV[6]=holdTTL (hold-list lifetime 24h). The two are separated:
	// hold survives reliably, in-flight state covers long tasks.
	n, err := admitScript.Run(ctx, c.rdb,
		[]string{ck, hk, c.activeSetKey},
		ceiling, payload, int64(c.taskStateTTL.Seconds()), c.core, label, int64(holdTTL.Seconds()),
	).Int64()
	if err != nil {
		// fail-open: Redis jitter does not block uploads; releaseScript clamps <0 to 0, absorbing ghost DECRs.
		logger.Errorf(ctx, "[TenantAdmission] admit script failed for key %s (fail-open): %v", ck, err)
		return true, nil
	}
	return n == 1, nil
}

// rollbackKey now uses decrOnlyScript (clamp + SREM).
// The original implementation only did a bare Decr: it did not clamp negatives
// -> counter drifted to -1/-2...; it did not SREM the active set -> zombie scope
// entries kept depressing other scopes' M_dyn=floor(core/N). decrOnlyScript clamps
// to 0 and SREMs when drained, which is self-consistent.
// Use case: when admit grants (INCR) but inner.Enqueue fails, undo that INCR. No
// payload is involved (the task was never enqueued).
func (c *TenantAdmissionController) rollbackKey(ctx context.Context, ck, hk, label string) {
	if c.rdb == nil {
		return
	}
	if _, err := decrOnlyScript.Run(ctx, c.rdb,
		[]string{ck, hk, c.activeSetKey},
		label, int64(c.taskStateTTL.Seconds()),
	).Result(); err != nil && !errors.Is(err, redis.Nil) {
		logger.Errorf(ctx, "[TenantAdmission] rollback decrOnly failed for key %s: %v", ck, err)
	}
}

// releaseAndDrainKeys adds a label parameter (releaseScript/decrOnlyScript SREM
// the active set based on it).
// Three fixes:
//   - ARGV[2]=taskStateTTL: counter/active-set renewal lifetime covers long tasks
//     (mid-flight evaporation).
//   - When the client is unbound, use decrOnlyScript (only DECR to return quota,
//     never LPOP) — otherwise releaseScript would pop a payload with nowhere to
//     Enqueue -> the task is silently lost forever (nil-client branch).
//   - On Enqueue failure call requeueRollbackScript: RPUSH the payload back to
//     the hold tail + DECR to undo releaseScript's backfill INCR. The payload is
//     not lost and the counter is not inflated +1 to lock the scope (Enqueue-fail
//     branch).
func (c *TenantAdmissionController) releaseAndDrainKeys(ctx context.Context, ck, hk, label string) error {
	if c.rdb == nil {
		return nil
	}
	// When the client is unbound, use decrOnlyScript: return quota only, do not
	// drain hold. Otherwise releaseScript would LPOP a payload but c.client==nil
	// cannot Enqueue -> silent permanent loss.
	if c.client == nil {
		if _, err := decrOnlyScript.Run(ctx, c.rdb,
			[]string{ck, hk, c.activeSetKey},
			label, int64(c.taskStateTTL.Seconds()),
		).Result(); err != nil && !errors.Is(err, redis.Nil) {
			logger.Errorf(ctx, "[TenantAdmission] decrOnly release (nil-client) failed for key %s: %v", ck, err)
			return err
		}
		return nil
	}
	res, err := releaseScript.Run(ctx, c.rdb, []string{ck, hk, c.activeSetKey},
		label, int64(c.taskStateTTL.Seconds()),
	).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil
		}
		logger.Errorf(ctx, "[TenantAdmission] release script failed for key %s: %v", ck, err)
		return err
	}
	if res == nil {
		return nil
	}
	var payload []byte
	switch v := res.(type) {
	case string:
		payload = []byte(v)
	case []byte:
		payload = v
	default:
		return fmt.Errorf("[TenantAdmission] unexpected release result type %T for key %s", res, ck)
	}
	info, err := c.client.Enqueue(asynq.NewTask(types.TypeDocumentProcess, payload, c.docProcessOpts()...))
	if err != nil {
		// releaseScript has already atomically LPOPed the payload (out of hold)
		// + INCRemented (backfill). On Enqueue failure the payload is in neither
		// hold nor asynq -> silent permanent loss + counter inflated +1 locking
		// the scope. requeueRollbackScript: RPUSH the payload back to the hold
		// tail (preserving FIFO tail order, no queue-jumping) + DECR to undo the
		// backfill. Pushed to the tail rather than the head: the task was already
		// "selected" once, so pushing to the tail waits for the next release to
		// drain, without jumping ahead of other held tasks.
		if _, rbErr := requeueRollbackScript.Run(ctx, c.rdb,
			[]string{ck, hk},
			payload, int64(holdTTL.Seconds()),
		).Result(); rbErr != nil && !errors.Is(rbErr, redis.Nil) {
			logger.Errorf(ctx, "[TenantAdmission] requeueRollback ALSO failed for scope %s: %v (payload LOST, will housekeep to failed)", label, rbErr)
		} else {
			logger.Warnf(ctx, "[TenantAdmission] re-enqueue failed for scope %s: %v — payload rolled back to hold tail, will retry on next drain", label, err)
		}
		return err
	}
	logger.Infof(ctx, "[TenantAdmission] released 1 held doc to 'default' queue for scope %s (asynq id=%s)", label, info.ID)
	return nil
}

// docProcessOpts mirrors the effective option set of service.documentProcessTaskOptions(cfg, MaxRetry(3)).
func (c *TenantAdmissionController) docProcessOpts() []asynq.Option {
	return []asynq.Option{
		asynq.Queue(types.QueueDefault),
		asynq.Timeout(config.DocumentProcessTimeout(c.cfg)),
		asynq.MaxRetry(3),
	}
}

// ----------------------------------------------------------------------------
// Enqueuer decorator (admit side)
// ----------------------------------------------------------------------------

type tenantAdmissionEnqueuer struct {
	inner *asynq.Client
	ctrl  *TenantAdmissionController
}

func NewTenantAdmissionEnqueuer(real *asynq.Client, ctrl *TenantAdmissionController) interfaces.TaskEnqueuer {
	ctrl.bindClient(real)
	return &tenantAdmissionEnqueuer{inner: real, ctrl: ctrl}
}

func (e *tenantAdmissionEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	if !e.ctrl.Enabled() || task.Type() != types.TypeDocumentProcess {
		return e.inner.Enqueue(task, opts...)
	}
	ck, hk, ceiling, label, ok := e.ctrl.resolveScope(task.Payload())
	if !ok {
		logger.Warnf(context.Background(),
			"[TenantAdmission] cannot resolve scope from doc:process payload, passing through")
		return e.inner.Enqueue(task, opts...)
	}
	admit, err := e.ctrl.admitKeys(context.Background(), ck, hk, ceiling, label, task.Payload())
	if err != nil {
		return e.inner.Enqueue(task, opts...)
	}
	if admit {
		info, enqErr := e.inner.Enqueue(task, opts...)
		if enqErr != nil {
			e.ctrl.rollbackKey(context.Background(), ck, hk, label)
			return nil, enqErr
		}
		return info, nil
	}
	return heldTaskInfo(label, task), nil
}

// heldTaskInfo constructs a synthetic TaskInfo (a held task is not really in
// asynq, so it has no real asynq id).
// Use a full uuid rather than uuid[:8]: under high-concurrency bulk uploads the
// [:8] (32-bit) collision probability is non-negligible, and duplicate synthetic
// IDs would interfere with log attribution and asynq-inspector cancellation
// scans by task ID. A full uuid (122-bit) has no such concern.
func heldTaskInfo(label string, task *asynq.Task) *asynq.TaskInfo {
	return &asynq.TaskInfo{
		ID:    fmt.Sprintf("held:%s:%s", label, uuid.New().String()),
		Queue: types.QueueDefault,
		Type:  task.Type(),
	}
}

// ----------------------------------------------------------------------------
// Release middleware (release side) — one line in task.go: mux.Use(TenantAdmissionReleaseMiddleware())
// ----------------------------------------------------------------------------

// TenantAdmissionReleaseMiddleware is exported and parameterless, reading the
// package-level singleton. RunAsynqServer in task.go only needs to add one line:
// mux.Use(TenantAdmissionReleaseMiddleware()). nil/disabled/non-doc:process all
// pass through. The scope used for release is decided by resolveScope(payload),
// the same key as when the task was admitted.
//
// Terminal-state gating: asynq retries rerun the entire mux chain, and this
// middleware's defer fires on every attempt. If every attempt released
// (DECR + LPOP backfill enqueue), one failed retry would release a slot and
// drain a held payload -> the same task would be counted as multiple releases
// -> over-admission (breaking through M_dyn). Fix: release only on a terminal
// state:
//   - err==nil (success)
//   - errors.Is(err, asynq.SkipRetry)
//   - GetRetryCount >= GetMaxRetry (asynq will not retry)
//
// A non-terminal attempt switches to a heartbeat renewScript: it only renews the
// counter/active-set TTL, with no DECR and no drain, keeping the "still occupies
// one slot" accounting unchanged across the multi-attempt retry chain and
// preventing the in-flight state from evaporating mid-flight.
//
// releaseCtx creation timing: moved inside the defer. The original implementation
// created releaseCtx before next.ProcessTask, but a doc:process handler often
// takes minutes to ~2h (DocumentProcessTimeout defaults to 2h). By the time the
// handler returns and the defer runs, releaseCtx has already expired ->
// releaseScript/renewScript all hit "context deadline exceeded" -> the counter is
// never DECRed and hold is never drained -> each completed document leaks one
// in-flight quota -> the scope counter is pinned -> subsequent uploads all go to
// hold (root cause of accumulation). The 10s budget is measured from "actually
// performing the release" rather than "before the handler call"; the non-terminal
// heartbeat renew is revived along with it.
func TenantAdmissionReleaseMiddleware() asynq.MiddlewareFunc {
	ctrl := admissionSingleton.Load()
	return func(next asynq.Handler) asynq.Handler {
		return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
			c := ctrl
			if c == nil {
				c = admissionSingleton.Load() // defensive: re-load once in case construction is later than middleware creation
			}
			if c == nil || !c.Enabled() || t.Type() != types.TypeDocumentProcess {
				return next.ProcessTask(ctx, t)
			}
			ck, hk, _, label, ok := c.resolveScope(t.Payload())
			var rErr error // must be declared here so the defer closure below captures it by reference
			defer func() {
				if !ok {
					return
				}
				// releaseCtx creation is moved inside the defer: the 10s budget is
				// measured from "actually performing the release", not "before the
				// handler call". The original implementation created it before
				// next.ProcessTask, but a doc:process handler often takes minutes
				// to ~2h, so by the time the handler returns and the defer runs
				// releaseCtx has already expired -> releaseScript/renewScript all
				// hit "context deadline exceeded" -> the counter is never DECRed
				// and hold is never drained -> each completed document leaks one
				// in-flight quota -> the scope counter is pinned -> subsequent
				// uploads all go to hold.
				releaseCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				// Terminal-state determination. asynq's retry decision is made by
				// the server after the handler returns, based on
				// err+retryCount+maxRetry+SkipRetry; the three values available in
				// the defer precisely predict that decision.
				rc, _ := asynq.GetRetryCount(ctx)
				maxRC, _ := asynq.GetMaxRetry(ctx)
				terminal := rErr == nil || errors.Is(rErr, asynq.SkipRetry) || rc >= maxRC
				if terminal {
					if err := c.releaseAndDrainKeys(releaseCtx, ck, hk, label); err != nil {
						logger.Errorf(ctx, "[TenantAdmission] post-process release failed for scope %s: %v", label, err)
					}
					return
				}
				// Non-terminal (will retry): heartbeat renewal only, no release, no drain.
				if _, rerr := renewScript.Run(releaseCtx, c.rdb,
					[]string{ck, c.activeSetKey},
					label, int64(c.taskStateTTL.Seconds()),
				).Result(); rerr != nil && !errors.Is(rerr, redis.Nil) {
					logger.Warnf(ctx, "[TenantAdmission] non-terminal heartbeat renew failed for scope %s (retry %d/%d): %v", label, rc, maxRC, rerr)
				}
			}()
			rErr = next.ProcessTask(ctx, t)
			return rErr
		})
	}
}

// ----------------------------------------------------------------------------
// Env-parsing helpers
// ----------------------------------------------------------------------------

func parseBoolEnv(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		logger.Warnf(context.Background(), "[TenantAdmission] invalid %s=%q, using default %v", key, v, def)
		return def
	}
	return b
}

func parseIntEnv(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		logger.Warnf(context.Background(), "[TenantAdmission] invalid %s=%q, using default %d", key, v, def)
		return def
	}
	return n
}

// parseCeilEnv parses a ceiling knob: -1 = unlimited; a positive integer (>=1)
// = absolute cap. It rejects 0 (semantically meaningless: a per-scope cap of 0
// = everything held = starvation). Empty -> def; invalid/0/negative (except -1)
// -> def. Dedicated to maxInflight/userMaxInflight (def=-1).
func parseCeilEnv(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || (n != -1 && n < 1) {
		logger.Warnf(context.Background(), "[TenantAdmission] invalid %s=%q (expect -1 or >=1), using default %d", key, v, def)
		return def
	}
	return n
}

// ----------------------------------------------------------------------------
// Robustness notes (design self-consistency, for review)
// ----------------------------------------------------------------------------
//
// 1. Timeout-budget protection: a held task is never passed to asynq.Enqueue
//    -> asynq never sees it -> it is not pending/active -> the Timeout (counted
//    from dequeue) never starts. Timing only begins once releaseAndDrainKeys
//    actually enqueues it and it is dequeued. So queuing does not eat the
//    timeout budget and cannot cause a false timeout from queuing.
//
// 2. Dynamic quota and cross-actor fairness: M_dyn = floor(core / N_active).
//    A single scope alone -> N=1 -> M_dyn=core -> fills core (elastic full).
//    K scopes contending -> N=K -> each scope ~= floor(core/K) -> total usage
//    ~= core, eliminating cross-actor starvation. Heavy tenant A continuously
//    feeding + B arrives -> N+1 -> A's *subsequent* new admits are throttled to
//    floor(core/(N+1)) -> B is guaranteed a slot (already-running A tasks cannot
//    be preempted, but new admits are limited; B has bounded wait, not
//    starvation). ceiling (MAX_INFLIGHT, default -1=unlimited) can further cap a
//    single scope; the default of no cap = pure dynamic.
//
// 3. Strict per-scope FIFO: admitScript first checks LLEN and, if hold is
//    non-empty, RPUSHes to the tail; release LPOPs from the head. In tenant
//    mode "same scope = same space" -> multiple users in one space share one
//    key with FIFO (the blind-spot root cause); switching to user mode gives
//    each user an independent key so they do not FIFO-block each other (the
//    fix).
//
// 4. Counter consistency: admit grants INCR (1); a real enqueue failure is
//    undone by rollbackKey DECR; completion releaseAndDrainKeys does DECR (1)
//    and, if it drains a held item, INCR (1). Each task that truly enters asynq
//    is matched by exactly one INCR + one final DECR. releaseScript clamps <0
//    to 0, absorbing any drift (fail-open ghost DECR, counter expiry,
//    granularity-switch wrong-key DECR). Both sides use resolveScope to
//    guarantee the same key.
//
// 5. Active-set self-healing: weknora:adm:active is a Redis SET whose entries
//    carry counterTTL (30m). A scope draining normally -> releaseScript SREMs
//    it (N drops by 1 immediately, M_dyn widens immediately). A scope exiting
//    abnormally (node crash / task canceled without triggering release) -> the
//    entry's TTL expires and disappears -> N self-decreases -> conservative,
//    not broken. A temporarily too-high N -> too-low M_dyn -> tilts toward
//    fairness, self-healing.
//
// 6. Node restart / held-item loss: the hold list is in Redis (same DB as
//    asynq), so a single-node restart does not lose it; holdTTL (24h) is the
//    overall stagnation backstop. Even if a held item is lost completely, the
//    corresponding knowledge row is still processing and housekeeping marks it
//    failed, so the user can retry (same semantics as the existing enqueue-fail
//    path; no new data state is introduced).
//
// 7. Canceled / superseded held documents: when the item is later enqueued and
//    dequeued by a worker, the ProcessDocument entry guard intercepts it
//    (ParseStatus Deleting/Cancelled, attemptSuperseded). asynq-inspector
//    cancellation by task ID is ineffective against synthetic IDs (held:...)
//    (no such asynq task exists), but the state-machine guard is sufficient.
//
// 8. Isolation from other task types: only TypeDocumentProcess goes through
//    admission; postprocess/enrichment/wiki/maintenance/ManualProcess etc. each
//    have their own independent queue/pool and are unaffected.
//
// 9. Granularity switching (tenant<->user): env-controlled, takes effect on
//    restart. Before switching, wait for in-flight tasks to drain; switching
//    mid-flight means a task admitted before the switch may DECR the wrong key
//    on release -> drift (releaseScript clamps <0 to 0 + counterTTL
//    self-heals, so it does not break or lose data). This is an operable
//    boundary. Active-set labels do not collide across the two granularities
//    (user: prefix).
//
// 10. User mode + empty userID (Langfuse off / system tasks): lf_user_id is
//     empty -> resolveScope degrades to tenant granularity. So a user-mode
//     deployment with Langfuse off only globally degrades to tenant granularity
//     (dynamic M is still computed from the tenant scope's N), no fake
//     fairness. To force strict per-user even with Langfuse off, add an
//     explicit UserID field (plan B, optional).
//
// 11. Singleton timing: admissionSingleton is written when
//     NewTenantAdmissionController is constructed. In redis mode the controller
//     is constructed before RunAsynqServer (KnowledgeService depends on
//     TaskEnqueuer -> decorator -> controller, built during container
//     construction), so the singleton is ready when RunAsynqServer calls
//     TenantAdmissionReleaseMiddleware(). Lite mode does not register this
//     wiring -> singleton nil -> middleware passes through (and Lite has no
//     asynq server, so RunAsynqServer is not called).
//
// 12. core consistency (core improvement of this revision): core is read via
//     SystemSettingService.GetInt, same-source as NewCoreAsynqServer (DB
//     asynq.core_concurrency -> env WEKNORA_ASYNQ_CORE_CONCURRENCY -> default
//     8), same key, same env, same default, same precedence. A UI concurrency
//     change -> on restart admission core == asynq core, never diverging. When
//     ss is nil (Lite / injection failure) it falls back to parseIntEnv (env),
//     still consistent with Lite asynq (which also reads env). So this revision
//     needs no manual env sync by ops; UI scaling up or down is safe (pinned to
//     the "admission core == asynq core" invariant).
