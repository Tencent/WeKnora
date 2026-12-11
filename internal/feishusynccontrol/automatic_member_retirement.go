package feishusynccontrol

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Every APP container uses its hostname as the Asynq/worker identity. A rebuilt
// container therefore registers a new `workers` hash member and cannot remove
// the member left by its predecessor: nothing in the ordinary loop retires it.
// The predecessor's lease expires, but the membership hash keeps growing, so the
// sole-member identity proof (`HLEN(workers)==1`) can never hold again and every
// later restart stays outbound-closed with `controller not ready`.
//
// This is evidence-based convergence, not a bypass: a member is retired only
// when its lease is expired, no live Asynq registration exists for its
// host:pid, no live joining/draining lifecycle remains, and its admitted
// incarnation does not conflict. Stops, permits, queues, source registrations,
// cursors and audit streams are untouched. One CAS audits first and aborts on
// any concurrent change, so a live peer can never be silently shrunk away.
const retireExpiredMembersLua = `
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
local current=ARGV[1]
local candCount=tonumber(ARGV[3])
if not candCount or candCount<1 or candCount>64 then
 return redis.error_reply('RETIREMENT_INPUT_INVALID') end
-- Plain ARGV pairs keep this script free of any JSON dependency: the fleet
-- also runs Redis builds whose Lua sandbox does not expose cjson.
local cands={}
local i=4
for _=1,candCount do
 if not ARGV[i] or not ARGV[i+1] then return redis.error_reply('RETIREMENT_INPUT_INVALID') end
 table.insert(cands,{id=ARGV[i],value=ARGV[i+1]})
 i=i+2
end
local snapCount=tonumber(ARGV[i])
if not snapCount or snapCount<1 then return redis.error_reply('RETIREMENT_INPUT_INVALID') end
i=i+1
local snap={}
for _=1,snapCount do
 if not ARGV[i] or not ARGV[i+1] then return redis.error_reply('RETIREMENT_INPUT_INVALID') end
 snap[ARGV[i]]=ARGV[i+1]
 i=i+2
end
if i<=#ARGV then return redis.error_reply('RETIREMENT_INPUT_INVALID') end
local expected=0
for _,_ in pairs(snap) do expected=expected+1 end
if redis.call('HLEN',KEYS[1])~=expected then return redis.error_reply('RETIREMENT_MEMBERSHIP_CHANGED') end
for id,value in pairs(snap) do
 if redis.call('HGET',KEYS[1],id)~=value then return redis.error_reply('RETIREMENT_MEMBERSHIP_CHANGED') end
end
if not snap[current] then return redis.error_reply('RETIREMENT_CURRENT_ABSENT') end
if (redis.call('GET',KEYS[6]) or '0')~=ARGV[2] then return redis.error_reply('RETIREMENT_REVISION_CHANGED') end
if redis.call('EXISTS',KEYS[9])~=0 then return redis.error_reply('RETIREMENT_PERMIT_PRESENT') end
-- Only an absent/expired Asynq registration proves the process is gone. The
-- registry score is epoch seconds; now is milliseconds.
local live={}
local keys=redis.call('ZRANGE',KEYS[8],0,-1,'WITHSCORES')
for i=1,#keys,2 do
 local score=tonumber(keys[i+1])
 if score and score>now/1000 then
  local hostpid=string.match(keys[i],'^asynq:servers:{(.-):[^:]+}$')
  if hostpid then live[hostpid]=true end
 end
end
local ids={}
for _,c in ipairs(cands) do
 local id=c.id
 if type(id)~='string' or id==current or not snap[id] then
  return redis.error_reply('RETIREMENT_INPUT_INVALID') end
 if c.value~=snap[id] then return redis.error_reply('RETIREMENT_MEMBERSHIP_CHANGED') end
 local lease=redis.call('ZSCORE',KEYS[2],id)
 if not lease then return redis.error_reply('RETIREMENT_MEMBER_LEASE_MISSING') end
 if tonumber(lease)>now-1000 then return redis.error_reply('RETIREMENT_MEMBER_STILL_LIVE') end
 if live[id] then return redis.error_reply('RETIREMENT_CONSUMER_STILL_LIVE') end
 local joining=redis.call('ZSCORE',KEYS[3],id)
 if joining and tonumber(joining)>now then return redis.error_reply('RETIREMENT_MEMBER_JOINING') end
 local draining=redis.call('ZSCORE',KEYS[4],id)
 if draining and tonumber(draining)>now then return redis.error_reply('RETIREMENT_MEMBER_DRAINING') end
 local admitted=redis.call('HGET',KEYS[5],id)
 if admitted and admitted~=snap[id] then return redis.error_reply('RETIREMENT_ADMITTED_CONFLICT') end
 table.insert(ids,id)
end
-- Audit precedes every mutation; a failed XADD aborts the whole script.
redis.call('XADD',KEYS[7],'*','event','expired_worker_retired','reason','expired_member_lease',
 'actor','automatic_service','worker_id',current,'retired',table.concat(ids,','),
 'previous_revision',ARGV[2],'retired_count',tostring(#ids))
redis.call('XADD',KEYS[10],'*','event','automatic_service_member_retired',
 'worker_id',current,'retired',table.concat(ids,','),'previous_revision',ARGV[2])
for _,id in ipairs(ids) do
 redis.call('HDEL',KEYS[1],id);redis.call('ZREM',KEYS[2],id)
 redis.call('ZREM',KEYS[3],id);redis.call('ZREM',KEYS[4],id);redis.call('HDEL',KEYS[5],id)
end
redis.call('INCR',KEYS[6])
return 1`

var retireExpiredMembers = redis.NewScript(retireExpiredMembersLua)

type retirementCandidate struct {
	ID    string
	Value string
}

// isSystemIdentityBlocked reports the exact health reply produced when the
// retained membership registry holds more than the single current worker.
func isSystemIdentityBlocked(err error) bool {
	var reply redis.Error
	if !errors.As(err, &reply) {
		return false
	}
	return strings.TrimPrefix(reply.Error(), "ERR ") == "SYSTEM_IDENTITY_CHANGED"
}

// serverWorkerID extracts `host:pid` from `asynq:servers:{host:pid:serverID}`.
func serverWorkerID(key string) (string, bool) {
	if !strings.HasPrefix(key, "asynq:servers:{") || !strings.HasSuffix(key, "}") {
		return "", false
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(key, "asynq:servers:{"), "}")
	var hostpid string
	if i := strings.LastIndex(inner, ":"); i > 0 {
		hostpid = inner[:i]
	} else {
		return "", false
	}
	if hostpid == "" || strings.ContainsAny(hostpid, "{} \t\r\n") {
		return "", false
	}
	return hostpid, true
}

// retireExpiredMembersIfIdentityBlocked converges provably dead roster members
// only after the authoritative health read has actually been blocked by them.
// It retires at most once per controller Step; the caller re-probes at most
// once, so no retry loop or unbounded Redis traffic is introduced.
func (s *automaticService) retireExpiredMembersIfIdentityBlocked(ctx context.Context) (int, error) {
	if s == nil || s.c == nil || s.c.Config.WorkerID == "" {
		return 0, nil
	}
	c := s.c
	// The convergence write stays inside the caller's Step deadline, so a
	// shutdown/cancellation never produces a post-cancel roster mutation. A
	// truncated attempt changes nothing: every read is a precondition of the
	// single atomic CAS, and the next Step simply retries.
	probeCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	members, err := c.Client.HGetAll(probeCtx, c.prefix+"workers").Result()
	if err != nil {
		return 0, err
	}
	if len(members) < 2 || len(members) > 64 {
		return 0, nil
	}
	if _, ok := members[c.Config.WorkerID]; !ok {
		return 0, nil
	}
	deadline := time.Now().UnixMilli() - 1000
	registry, err := c.Client.ZRangeWithScores(probeCtx, "asynq:servers", 0, -1).Result()
	if err != nil {
		return 0, err
	}
	live := make(map[string]bool, len(registry))
	nowSeconds := float64(time.Now().Unix())
	for _, row := range registry {
		if row.Score <= nowSeconds {
			continue
		}
		if key, ok := row.Member.(string); ok {
			if hostpid, ok := serverWorkerID(key); ok {
				live[hostpid] = true
			}
		}
	}
	candidates := make([]retirementCandidate, 0, len(members)-1)
	admitted, err := c.Client.HGetAll(probeCtx, c.prefix+"admitted").Result()
	if err != nil {
		return 0, err
	}
	for id, value := range members {
		if id == c.Config.WorkerID || live[id] {
			continue
		}
		// A differing admitted incarnation is ambiguity, not evidence of death.
		if incarnation, ok := admitted[id]; ok && incarnation != value {
			continue
		}
		lease, err := c.Client.ZScore(probeCtx, c.prefix+"leases", id).Result()
		if errors.Is(err, redis.Nil) {
			continue // No lease evidence: never retire on presence alone.
		}
		if err != nil {
			return 0, err
		}
		if lease > float64(deadline) {
			continue // Still renewing: a live peer is not ours to retire.
		}
		candidates = append(candidates, retirementCandidate{ID: id, Value: value})
	}
	if len(candidates) == 0 {
		return 0, nil
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].ID < candidates[j].ID })
	revision, err := c.Client.Get(probeCtx, c.prefix+"membership_revision").Result()
	if err != nil {
		return 0, err
	}
	args := make([]any, 0, 3+2*len(candidates)+1+2*len(members))
	args = append(args, c.Config.WorkerID, revision, len(candidates))
	for _, candidate := range candidates {
		args = append(args, candidate.ID, candidate.Value)
	}
	args = append(args, len(members))
	for id, value := range members {
		args = append(args, id, value)
	}
	err = retireExpiredMembers.Run(probeCtx, c.Client, []string{
		c.prefix + "workers",
		c.prefix + "leases",
		c.prefix + "joining",
		c.prefix + "draining",
		c.prefix + "admitted",
		c.prefix + "membership_revision",
		c.prefix + "control_audit",
		"asynq:servers",
		c.Guard.PermitKey(),
		c.prefix + "system_journal",
	}, args...).Err()
	if err != nil {
		return 0, err
	}
	return len(candidates), nil
}
