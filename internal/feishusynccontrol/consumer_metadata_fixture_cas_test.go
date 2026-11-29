package feishusynccontrol

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
)

// These are deterministic fixture-write tests, not native consumer-health or
// production Redis claims. The existing native SQL/Asynq test remains required.
func TestConsumerMetadataFixturePreservesConcurrentHeartbeat(t *testing.T) {
	for _, mode := range []string{"newer-metadata", "refreshed-ttl"} {
		t.Run(mode, func(t *testing.T) {
			server := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
			t.Cleanup(func() { require.NoError(t, client.Close()) })
			ctx := context.Background()
			desc, err := protoregistry.GlobalFiles.FindDescriptorByName("asynq.ServerInfo")
			require.NoError(t, err)
			message := dynamicpb.NewMessage(desc.(protoreflect.MessageDescriptor))
			message.Set(message.Descriptor().Fields().ByName("host"), protoreflect.ValueOfString("synthetic-host"))
			raw, err := proto.Marshal(message)
			require.NoError(t, err)
			raw = protowire.AppendTag(raw, 20000, protowire.VarintType)
			raw = protowire.AppendVarint(raw, 1)
			key := "synthetic:consumer-metadata"
			require.NoError(t, client.Set(ctx, key, raw, 10*time.Second).Err())
			newer := append([]byte(nil), raw...)
			newer = protowire.AppendTag(newer, 20001, protowire.VarintType)
			newer = protowire.AppendVarint(newer, 2)
			reorderActualConsumerMetadata(t, client, key, func() {
				if mode == "newer-metadata" {
					require.NoError(t, client.Set(ctx, key, newer, 30*time.Second).Err())
				} else {
					require.NoError(t, client.PExpire(ctx, key, 30*time.Second).Err())
				}
			})
			if mode == "newer-metadata" {
				require.Equal(t, string(newer), client.Get(ctx, key).Val(),
					"fixture must not overwrite a newer heartbeat")
			}
			require.Greater(t, client.PTTL(ctx, key).Val(), 29*time.Second,
				"fixture must preserve a heartbeat TTL extension")
		})
	}
}
