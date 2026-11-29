// Package feishusafety implements fail-closed admission for explicitly marked
// legacy Feishu background work. It does not govern interactive model traffic.
package feishusafety

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

var (
	// ErrClosed indicates that the distributed safety gate cannot allow work.
	ErrClosed = errors.New("feishu safety gate closed")
	// ErrSourceAdmissionChanged still denies the request. It identifies a known
	// source-local withdrawal, never Redis/control loss or an unknown failure.
	ErrSourceAdmissionChanged = fmt.Errorf("%w: source admission changed", ErrClosed)
	// ErrBudgetBusy indicates that a known local allocation is temporarily full.
	ErrBudgetBusy = errors.New("feishu safety budget busy")
	// ErrControlTemporarilyUnavailable denies work while the normal-service
	// controller retries a dependency observation. It never grants permission.
	ErrControlTemporarilyUnavailable = fmt.Errorf(
		"%w: control dependency temporarily unavailable", context.DeadlineExceeded)
	// ErrEmbeddingTemporarilyUnavailable rejects a drained request that timed
	// out before response headers while the shared runtime fence stayed healthy.
	ErrEmbeddingTemporarilyUnavailable = fmt.Errorf(
		"%w: embedding response headers temporarily unavailable", context.DeadlineExceeded)
	// ErrSourceValidationUnavailable cancels a request without consuming its response. A separate atomic
	// Redis check has confirmed that the shared controller remains healthy.
	ErrSourceValidationUnavailable = fmt.Errorf(
		"%w: source verification temporarily unavailable", context.DeadlineExceeded)
)

// BudgetBusyError distinguishes known local backpressure without exposing
// source contents or changing the shared admission limits.
type BudgetBusyError struct{ Reason string }

func (e *BudgetBusyError) Error() string { return ErrBudgetBusy.Error() + ": " + e.Reason }
func (e *BudgetBusyError) Unwrap() error { return ErrBudgetBusy }

// Config budgets belong to ONE shared gateway allocation, not to each worker.
// TokenBoundVerified requires an administrator-verified tokenizer contract:
// input tokens <= UTF-8 input bytes + TokenOverhead per input. Unknown contracts
// must not activate the gate. This does not assert that the gateway has capacity.
type Config struct {
	Namespace          string
	EndpointHost       string
	InFlight           int
	RPM                int
	RPS                int
	TPM                int
	WaitBudgetDuration time.Duration
	TokenBoundVerified bool
	TokenOverhead      int
}

// Guard coordinates a deployment-scoped, fail-closed Redis safety allocation.
type Guard struct {
	client                   redis.UniversalClient
	config                   Config
	fingerprint              string
	prefix                   string
	localClosed              atomic.Bool
	dependencySuspended      atomic.Bool
	providerFailureIsolation atomic.Bool
	recoveryRequired         atomic.Bool
	automaticServiceRequired atomic.Bool
	approvedSourceValidator  atomic.Pointer[approvedSourceValidator]
}

// New validates explicit budgets and constructs a closed-by-default guard.
func New(client redis.UniversalClient, config Config) (*Guard, error) {
	if client == nil || config.Namespace == "" || len(config.Namespace) > 100 ||
		strings.ContainsAny(config.Namespace, "{} \t\r\n") ||
		config.EndpointHost == "" ||
		config.InFlight < 1 ||
		config.InFlight > 1000 ||
		config.RPM < 1 ||
		config.RPM > 10000 ||
		config.RPS < 1 ||
		config.RPS > 10000 ||
		config.WaitBudgetDuration <= 0 ||
		config.WaitBudgetDuration > 65*time.Second ||
		config.TPM < 1 ||
		config.TPM > 1000000000 ||
		!config.TokenBoundVerified ||
		config.TokenOverhead < 0 ||
		config.TokenOverhead > 1000000 {
		return nil, fmt.Errorf("%w: missing verified budget or token contract", ErrClosed)
	}
	raw, _ := json.Marshal(config)
	sum := sha256.Sum256(raw)
	return &Guard{
		client:      client,
		config:      config,
		fingerprint: hex.EncodeToString(sum[:]),
		prefix:      "feishu:safety:{" + config.Namespace + "}:",
	}, nil
}

// Fingerprint identifies the complete local budget and token-bound policy.
func (g *Guard) Fingerprint() string { return g.fingerprint }

// CloseLocal stops this process during a fenced graceful departure without
// clearing or creating a deployment-global trip latch.
func (g *Guard) CloseLocal() { g.localClosed.Store(true) }

// SuspendDependency withdraws local execution until a complete controller Step
// succeeds. Clearing this flag never clears localClosed or a distributed trip.
func (g *Guard) SuspendDependency(waiting bool) { g.dependencySuspended.Store(waiting) }

// DependencySuspended reports a temporary wait, excluding permanent local stops.
func (g *Guard) DependencySuspended() bool {
	return !g.localClosed.Load() && g.dependencySuspended.Load()
}

// PermitKey is exposed for the controller to issue short-lived permissions ONLY
// after validating the complete expected worker inventory and metric freshness.
func (g *Guard) PermitKey() string      { return g.prefix + "permit" }
func (g *Guard) key(name string) string { return g.prefix + name }

var checkScript = redis.NewScript(`
if redis.call('EXISTS',KEYS[2]) == 1 then return redis.error_reply('SAFETY_TRIPPED') end
if redis.call('GET',KEYS[1]) ~= ARGV[1] or redis.call('PTTL',KEYS[1]) <= 0 then
 return redis.error_reply('SAFETY_NO_PERMIT')
end
local raw=redis.call('GET',KEYS[3])
local required=redis.call('GET',KEYS[4])
local normal=false
` + automaticServiceGateLua(8, 9, 10, 11, 12, 2, 3, 4, 5, 6, 8, 9, 10) + `
local normalraw=redis.call('GET',KEYS[6])
if normalraw and not normal then
 local n=cjson.decode(normalraw)
 local registered=redis.call('HGET',KEYS[7],ARGV[2])
 if n.active==true and n.authorization.id==ARGV[3] and n.authorization.guard_fingerprint==ARGV[1] and
  registered and (ARGV[8]=='true' or ARGV[8]=='1') then
  local source=cjson.decode(registered)
  normal=source.plan==ARGV[3] and source.source_id==ARGV[2] and source.config_sha256==ARGV[4]
 end
end
if not normal and (required or (ARGV[7]=='true' or ARGV[7]=='1')) and not raw then return
redis.error_reply('RECOVERY_MISSING') end
if not normal and raw then
 local s=cjson.decode(raw)
 if not required or required~=s.plan_sha256 then return redis.error_reply('RECOVERY_BINDING_MISSING') end
 local now=redis.call('TIME'); local ms=now[1]*1000+math.floor(now[2]/1000)
 local p=s.steady_policy and s.steady_policy.plan
 local steady=p and ((s.version==2 and not p.release_shared_queue) or
  (s.version==3 and p.release_shared_queue==true and
   type(p.shared_checkpoint_id)=='string' and #p.shared_checkpoint_id==36 and
   type(p.shared_checkpoint_sha256)=='string' and #p.shared_checkpoint_sha256==64))
 if (s.version~=1 and not steady) or not s.expires_ms or s.expires_ms<=ms then
  return redis.error_reply('RECOVERY_EXPIRED') end
 if s.steady_policy and (redis.call('GET',KEYS[5])~=s.continuity_id or
  redis.call('PTTL',KEYS[5])<=0) then return redis.error_reply('STEADY_HEALTH_EXPIRED') end
 if s.phase=='approved_sources' then
  local entry=s.approved_sources and s.approved_sources[ARGV[2]]
  local config_ok=entry and (entry.config_sha256==ARGV[4] or
   (entry.reconciliation==true and type(entry.normal_config_sha256)=='string' and
    #entry.normal_config_sha256==64 and entry.normal_config_sha256==ARGV[4]))
  if not config_ok or s.continuity_id~=ARGV[3] or
   (ARGV[8]~='true' and ARGV[8]~='1') then return redis.error_reply('APPROVED_SOURCE_DENIED') end
 elseif s.source_id~=ARGV[2] or s.config_sha256~=ARGV[4] then return
redis.error_reply('RECOVERY_SOURCE_DENIED') end
 if s.phase=='approved_sources' then
  -- Live authority was checked by the server validator before this atomic gate.
 elseif s.phase=='admit' then
  if s.plan_id~=ARGV[3] or ARGV[5]~='' then return redis.error_reply('RECOVERY_ADMISSION_DENIED') end
 elseif s.phase=='running' then
  if s.plan_id~=ARGV[3] or s.run_id~=ARGV[5] or tostring(s.generation)~=ARGV[6] then
   return redis.error_reply('RECOVERY_RUN_DENIED')
  end
 else return redis.error_reply('RECOVERY_FROZEN') end
end
return 1`)

// Check requires a live matching controller permit and an absent stop latch.
func (g *Guard) Check(ctx context.Context) error {
	if g == nil || g.localClosed.Load() {
		return ErrClosed
	}
	if g.DependencySuspended() {
		return ErrControlTemporarilyUnavailable
	}
	scope, _ := ctx.Value(scopeKey{}).(Scope)
	i := recoveryIdentity(ctx)
	return g.checkRuntimeWithValidation(ctx, func() (bool, error) {
		return g.checkApprovedSource(ctx, scope.SourceID, i)
	})
}

func (g *Guard) checkRuntime(ctx context.Context, validated bool) error {
	return g.checkRuntimeWithValidation(ctx, func() (bool, error) { return validated, nil })
}

func (g *Guard) checkRuntimeWithValidation(ctx context.Context, validate func() (bool, error)) error {
	scope, _ := ctx.Value(scopeKey{}).(Scope)
	i := recoveryIdentity(ctx)
	return g.withConsumerReadBoundary(ctx, validate, func(validated bool, metadata string) error {
		return checkScript.Run(ctx,
			g.client,
			[]string{
				g.PermitKey(),
				g.key("trip"),
				g.key("recovery"),
				g.key("recovery_required"),
				g.key("steady_health"),
				g.key("normal_service"),
				g.key("normal_sources"),
				g.key("system_service"),
				g.key("system_sources"),
				g.key("workers"),
				g.key("leases"),
				g.key("membership_revision"),
			},

			g.fingerprint, scope.SourceID, i.Plan, i.Config, i.Run, i.Generation,
			g.recoveryRequired.Load(), validated, g.automaticServiceRequired.Load(), metadata).Err()
	}, func(err error) error { return g.automaticAdmissionError(ctx, err) })
}

// Trip closes this process immediately, persists a latch, removes the permit and
// records a bounded, content-free reason. It never clears itself automatically.
func (g *Guard) Trip(ctx context.Context, reason string) error {
	return g.TripUsing(ctx, g.client, reason)
}

// TripUsing permits the controller to persist the same latch through its
// isolated transport when the business pool is unavailable. The caller must
// supply a client for the same Redis endpoint and DB; no namespace is replaced.
// The ordinary Trip path and budget client remain unchanged.
func (g *Guard) TripUsing(ctx context.Context, client redis.UniversalClient, reason string) error {
	return g.tripUsingEvidence(ctx, client, reason, "")
}

func (g *Guard) tripUsingEvidence(
	ctx context.Context,
	client redis.UniversalClient,
	reason, evidence string,
) error {
	return g.tripUsingDetails(ctx, client, reason, evidence, "")
}

func (g *Guard) tripUsingDetails(
	ctx context.Context, client redis.UniversalClient, reason, evidence, admissionCode string,
) error {
	g.localClosed.Store(true)
	if client == nil {
		return ErrClosed
	}
	if len(reason) > 128 ||
		strings.IndexFunc(
			reason,
			func(r rune) bool { return r != '_' && (r < 'a' || r > 'z') && (r < '0' || r > '9') },
		) >= 0 {
		reason = "unspecified_safety_stop"
	}
	return redis.NewScript(`
local first=redis.call('SET',KEYS[1],ARGV[1],'NX')
redis.call('DEL',KEYS[2])
if first then
 redis.call('XADD',KEYS[3],'MAXLEN','~',1000,'*','event','trip','reason',ARGV[1],
  'http_evidence',ARGV[2],'admission_code',ARGV[3])
elseif ARGV[1]=='operator_emergency_stop' then
 -- First-cause preservation must not hide a later independent operator stop.
 redis.call('XADD',KEYS[3],'MAXLEN','~',1000,'*','event','emergency_stop','reason',ARGV[1])
end
return 1`).
		// Stop must not depend on an EVALSHA/NOSCRIPT round trip. A stalled
		// cache probe could exhaust the deadline before the latch was written.
		Eval(ctx, client, []string{g.key("trip"), g.PermitKey(), g.key("audit")}, reason, evidence, admissionCode).
		Err()
}

// Snapshot contains no API credentials or document contents. tpm_used is the
// conservative LOCAL reserved upper bound, never the gateway's observed usage.
func (g *Guard) Snapshot(ctx context.Context) (map[string]interface{}, error) {
	values, err := redis.NewScript(`
local t=redis.call('TIME')
local now=t[1]*1000+math.floor(t[2]/1000)
redis.call('ZREMRANGEBYSCORE',KEYS[4],'-inf',now-60000)
local entries=redis.call('ZRANGE',KEYS[4],0,-1)
local tokens=0
for _,v in ipairs(entries) do tokens=tokens+tonumber(string.match(v,':(%d+)$')) end
return {redis.call('GET',KEYS[1]) or '',redis.call('PTTL',KEYS[1]),
 redis.call('GET',KEYS[2]) or '',redis.call('HLEN',KEYS[3]),
 #entries,tokens,redis.call('ZCOUNT',KEYS[4],now-1000,'+inf')}`).
		Run(ctx, g.client, []string{g.PermitKey(), g.key("trip"), g.key("inflight"), g.key("window")}).
		Slice()
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"fingerprint":                   g.fingerprint,
		"permit_fingerprint":            values[0],
		"permit_ttl_ms":                 values[1],
		"trip":                          values[2],
		"inflight":                      values[3],
		"window_entries":                values[4],
		"rpm_used":                      values[4],
		"tpm_used":                      values[5],
		"rps_used":                      values[6],
		"token_usage_basis":             "verified_utf8_upper_bound",
		"upstream_observed_token_usage": "UNKNOWN",
	}, nil
}

var acquireScript = redis.NewScript(`
if redis.call('EXISTS',KEYS[2]) == 1 then return redis.error_reply('SAFETY_TRIPPED') end
if redis.call('GET',KEYS[1]) ~= ARGV[1] or redis.call('PTTL',KEYS[1]) <= 0 then
 return redis.error_reply('SAFETY_NO_PERMIT')
end
local raw=redis.call('GET',KEYS[5])
local required=redis.call('GET',KEYS[6])
local normal=false
` + automaticServiceGateLua(10, 11, 12, 13, 14, 8, 9, 10, 11, 12, 14, 15, 16) + `
local normalraw=redis.call('GET',KEYS[8])
if normalraw and not normal then
 local n=cjson.decode(normalraw)
 local registered=redis.call('HGET',KEYS[9],ARGV[8])
 if n.active==true and n.authorization.id==ARGV[9] and n.authorization.guard_fingerprint==ARGV[1] and
  registered and (ARGV[14]=='true' or ARGV[14]=='1') then
  local source=cjson.decode(registered)
  normal=source.plan==ARGV[9] and source.source_id==ARGV[8] and source.config_sha256==ARGV[10]
 end
end
if not normal and (required or (ARGV[13]=='true' or ARGV[13]=='1')) and not raw then return
redis.error_reply('RECOVERY_MISSING') end
if not normal and raw then
 local s=cjson.decode(raw)
 if not required or required~=s.plan_sha256 then return redis.error_reply('RECOVERY_BINDING_MISSING') end
 local now=redis.call('TIME'); local ms=now[1]*1000+math.floor(now[2]/1000)
 local p=s.steady_policy and s.steady_policy.plan
 local steady=p and ((s.version==2 and not p.release_shared_queue) or
  (s.version==3 and p.release_shared_queue==true and
   type(p.shared_checkpoint_id)=='string' and #p.shared_checkpoint_id==36 and
   type(p.shared_checkpoint_sha256)=='string' and #p.shared_checkpoint_sha256==64))
 if (s.version~=1 and not steady) or not s.expires_ms or s.expires_ms<=ms then
  return redis.error_reply('RECOVERY_EXPIRED') end
 if s.steady_policy and (redis.call('GET',KEYS[7])~=s.continuity_id or
  redis.call('PTTL',KEYS[7])<=0) then return redis.error_reply('STEADY_HEALTH_EXPIRED') end
 if s.phase=='approved_sources' then
  local entry=s.approved_sources and s.approved_sources[ARGV[8]]
  local config_ok=entry and (entry.config_sha256==ARGV[10] or
   (entry.reconciliation==true and type(entry.normal_config_sha256)=='string' and
    #entry.normal_config_sha256==64 and entry.normal_config_sha256==ARGV[10]))
  if not config_ok or s.continuity_id~=ARGV[9] or
   (ARGV[14]~='true' and ARGV[14]~='1') then return redis.error_reply('APPROVED_SOURCE_DENIED') end
 elseif s.source_id~=ARGV[8] or s.config_sha256~=ARGV[10] then return
redis.error_reply('RECOVERY_SOURCE_DENIED') end
 if s.phase=='approved_sources' then
  -- Shared RPM/RPS/TPM limits below still apply to every approved source.
 elseif s.phase=='admit' then
  if s.plan_id~=ARGV[9] or ARGV[11]~='' then return redis.error_reply('RECOVERY_ADMISSION_DENIED') end
 elseif s.phase=='running' then
  if s.plan_id~=ARGV[9] or s.run_id~=ARGV[11] or tostring(s.generation)~=ARGV[12] then
   return redis.error_reply('RECOVERY_RUN_DENIED')
  end
 else return redis.error_reply('RECOVERY_FROZEN') end
end
local t=redis.call('TIME'); local now=t[1]*1000+math.floor(t[2]/1000)
redis.call('ZREMRANGEBYSCORE',KEYS[4],'-inf',now-60000)
local entries=redis.call('ZRANGE',KEYS[4],0,-1); local tokens=0
for _,v in ipairs(entries) do tokens=tokens+tonumber(string.match(v,':(%d+)$')) end
if redis.call('HLEN',KEYS[3]) >= tonumber(ARGV[2]) then return redis.error_reply('SAFETY_INFLIGHT_BUDGET') end
if redis.call('ZCOUNT',KEYS[4],now-1000,'+inf') >= tonumber(ARGV[7]) then
 return redis.error_reply('SAFETY_RPS_BUDGET')
end
if #entries >= tonumber(ARGV[3]) then return redis.error_reply('SAFETY_RPM_BUDGET') end
if tokens+tonumber(ARGV[4]) > tonumber(ARGV[5]) then return redis.error_reply('SAFETY_TPM_BUDGET') end
redis.call('HSET',KEYS[3],ARGV[6],now)
redis.call('ZADD',KEYS[4],now,ARGV[6]..':'..ARGV[4]); return 1`)

func (g *Guard) tryBegin(ctx context.Context, tokens int) (func(), error) {
	ctx = context.WithValue(ctx, recoveryOutboundKey{}, true)
	if err := g.Check(ctx); err != nil {
		return nil, err
	}
	id := uuid.NewString()
	scope, _ := ctx.Value(scopeKey{}).(Scope)
	identity := recoveryIdentity(ctx)
	err := g.withConsumerReadBoundary(ctx, func() (bool, error) {
		return g.checkApprovedSource(ctx, scope.SourceID, identity)
	}, func(validated bool, metadata string) error {
		return acquireScript.Run(
			ctx,
			g.client,
			[]string{
				g.PermitKey(),
				g.key("trip"),
				g.key("inflight"),
				g.key("window"),
				g.key("recovery"),
				g.key("recovery_required"),
				g.key("steady_health"),
				g.key("normal_service"),
				g.key("normal_sources"),
				g.key("system_service"),
				g.key("system_sources"),
				g.key("workers"),
				g.key("leases"),
				g.key("membership_revision"),
			},
			g.fingerprint,
			g.config.InFlight,
			g.config.RPM,
			tokens,
			g.config.TPM,
			id,
			g.config.RPS,
			scope.SourceID,
			identity.Plan,
			identity.Config,
			identity.Run,
			identity.Generation,
			g.recoveryRequired.Load(), validated, g.automaticServiceRequired.Load(), metadata,
		).
			Err()
	}, func(err error) error {
		if strings.Contains(err.Error(), "_BUDGET") {
			reason := "unknown"
			for _, kind := range []string{"INFLIGHT", "RPS", "RPM", "TPM"} {
				if strings.Contains(err.Error(), "SAFETY_"+kind+"_BUDGET") {
					reason = strings.ToLower(kind)
				}
			}
			return &BudgetBusyError{Reason: reason}
		}
		return g.automaticAdmissionError(ctx, err)
	})
	if err != nil {
		return nil, err
	}
	// No automatic expiry: a crashed worker retains its slot until an operator
	// proves it drained. Reclaiming a lease while a remote request lives is unsafe.
	return func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = g.client.HDel(releaseCtx, g.key("inflight"), id).Err()
	}, nil
}

func (g *Guard) begin(ctx context.Context, tokens int) (func(), error) {
	if tokens > g.config.TPM {
		return nil, fmt.Errorf("%w: single request exceeds token allocation", ErrClosed)
	}
	deadline := time.NewTimer(g.config.WaitBudgetDuration)
	defer deadline.Stop()
	for {
		release, err := g.tryBegin(ctx, tokens)
		if !errors.Is(err, ErrBudgetBusy) {
			return release, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			// Known backpressure is different from an unconfirmed Redis/permit
			// state. Recheck the gate before returning a retryable local refusal.
			if err := g.Check(ctx); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("%w: budget wait expired", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

type (
	scopeKey struct{}
	// Scope identifies a legacy Feishu background execution.
	Scope struct{ SourceID string }
)

// WithScope marks background execution for the independent outbound gate.
func WithScope(ctx context.Context, sourceID string) context.Context {
	return context.WithValue(ctx, scopeKey{}, Scope{SourceID: sourceID})
}

// Scoped reports whether this execution requires the Feishu safety gate.
func Scoped(ctx context.Context) bool { _, ok := ctx.Value(scopeKey{}).(Scope); return ok }

var installed atomic.Pointer[Guard]

// InstallDefault installs the process-wide guard used by marked transports.
func InstallDefault(g *Guard) { installed.Store(g) }

// Default returns the installed guard, or nil when none was configured.
func Default() *Guard { return installed.Load() }

// Check enforces the default gate only for marked background executions.
func Check(ctx context.Context) error {
	if !Scoped(ctx) {
		return nil
	}
	return Default().Check(ctx)
}
