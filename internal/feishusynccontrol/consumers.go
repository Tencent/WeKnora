package feishusynccontrol

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
)

// SyncConsumers reads Asynq's actual Redis-backed server heartbeat registry.
// It does not turn the presence of a controller into proof of a live consumer.
// Asynq's own heartbeat/expiry interval bounds detection of consumer-only loss;
// independent controller lease loss is detected after two seconds.
func SyncConsumers(client redis.UniversalClient) func(context.Context) ([]string, error) {
	return syncConsumersForQueues(client, false)
}

// ApprovedConsumers attests the actual additional consumer lane, rather than
// assuming a healthy shared sync consumer also subscribes to continuation.
func ApprovedConsumers(client redis.UniversalClient) func(context.Context) ([]string, error) {
	return syncConsumersForQueues(client, true)
}

func syncConsumersForQueues(
	client redis.UniversalClient,
	approved bool,
) func(context.Context) ([]string, error) {
	return func(ctx context.Context) (resultIDs []string, probeErr error) {
		ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		defer cancel()
		evidence := newConsumerEvidence(ctx, client, approved)
		defer func() {
			evidence.ElapsedMS = time.Since(evidence.started).Milliseconds()
			evidence.ProbeClass = consumerReadClass(probeErr)
		}()
		if err := client.Ping(ctx).Err(); err != nil {
			return nil, &probeFailure{stage: "redis_ping", cause: err}
		}
		probe := &consumerProbeRedis{UniversalClient: client, ctx: ctx, evidence: evidence}
		servers, err := readConsumerServers(ctx, probe)
		if err == nil {
			err = probe.failure
		}
		if err != nil {
			return nil, &probeFailure{stage: "asynq_inspection", cause: err}
		}
		var ids []string
		for _, server := range servers {
			if approved && server.Queues[ApprovedSyncQueue] > 0 && server.Queues["sync"] < 1 {
				return nil, &probeFailure{stage: "asynq_consumer", cause: errConsumerInactive}
			}
			if server.Queues["sync"] > 0 {
				if approved && server.Queues[ApprovedSyncQueue] < 1 {
					return nil, ErrNotReady
				}
				if server.Status != "active" || server.Concurrency < 1 {
					return nil, &probeFailure{stage: "asynq_consumer", cause: errConsumerInactive}
				}
				ids = append(ids, fmt.Sprintf("%s:%d", server.Host, server.PID))
				if id, e := uuid.Parse(server.ID); e == nil && id.String() == server.ID &&
					len(evidence.ConsumerServerIDs) < consumerEvidenceLimit {
					evidence.ConsumerServerIDs = append(evidence.ConsumerServerIDs, server.ID)
				}
			}
		}
		if len(ids) == 0 {
			return nil, &probeFailure{stage: "asynq_consumer", cause: errConsumerAbsent}
		}
		return ids, nil
	}
}

// Queue health needs server subscriptions, not active task payloads. The SDK
// Inspector also reads every worker hash (including Wiki payloads) and cleans
// its registry. Keep this bounded probe read-only and independent of task load.
// Decode through the pinned dependency's registered descriptor, not a second
// protobuf schema. The controller still validates the exact raw metadata,
// membership, lease and subscription in its final atomic health/renewal CAS.
func readConsumerServers(ctx context.Context, probe *consumerProbeRedis) ([]*asynq.ServerInfo, error) {
	keys, err := probe.ZRangeByScore(ctx, "asynq:servers", &redis.ZRangeBy{
		Min: strconv.FormatInt(time.Now().Unix(), 10), Max: "+inf", Count: consumerEvidenceLimit + 1,
	}).Result()
	if err != nil {
		return nil, err
	}
	if len(keys) > consumerEvidenceLimit {
		probe.evidence.Truncated = true
		return nil, ErrNotReady
	}
	desc, err := protoregistry.GlobalFiles.FindDescriptorByName("asynq.ServerInfo")
	if err != nil {
		return nil, err
	}
	message, ok := desc.(protoreflect.MessageDescriptor)
	if !ok {
		return nil, ErrNotReady
	}
	var servers []*asynq.ServerInfo
	for _, key := range keys {
		raw, err := probe.Get(ctx, key).Result()
		if err != nil {
			continue // The caller rejects retained transport failures.
		}
		if len(raw) > 2048 {
			return nil, ErrNotReady
		}
		msg := dynamicpb.NewMessage(message)
		if proto.Unmarshal([]byte(raw), msg) != nil {
			continue // Match the SDK's malformed-metadata handling.
		}
		fields := message.Fields()
		server := &asynq.ServerInfo{
			ID:          msg.Get(fields.ByName("server_id")).String(),
			Host:        msg.Get(fields.ByName("host")).String(),
			PID:         int(msg.Get(fields.ByName("pid")).Int()),
			Concurrency: int(msg.Get(fields.ByName("concurrency")).Int()),
			Status:      msg.Get(fields.ByName("status")).String(),
			Queues:      map[string]int{},
		}
		msg.Get(fields.ByName("queues")).Map().Range(func(k protoreflect.MapKey, v protoreflect.Value) bool {
			server.Queues[k.String()] = int(v.Int())
			return true
		})
		servers = append(servers, server)
	}
	return servers, nil
}

// Keep metadata reads on the probe's caller deadline. Borrowing another
// controller Step's context can cancel a healthy source's inspection midway.
// Retain skipped read errors so an incomplete registry is never attested.
type consumerProbeRedis struct {
	redis.UniversalClient
	ctx      context.Context
	failure  error
	evidence *consumerEvidence
}

func (c *consumerProbeRedis) remember(err error) {
	if err != nil && err != redis.Nil && !redis.HasErrorPrefix(err, "NOSCRIPT") && c.failure == nil {
		c.failure = err
	}
}

func (c *consumerProbeRedis) Get(_ context.Context, key string) *redis.StringCmd {
	result := c.UniversalClient.Get(c.ctx, key)
	if c.evidence != nil {
		c.evidence.read(key, result.Val(), result.Err())
	}
	c.remember(result.Err())
	return result
}
