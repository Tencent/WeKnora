package feishusynccontrol

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Exercise the actual migration CAS. Synthetic retired state is a test fixture,
// never an operational permission: live SQL receipt checks are tested separately.
func TestAutomaticServiceRetiredReservationRepairCAS(t *testing.T) {
	for _, fault := range []string{
		"none", "current_version", "same_runtime", "same_incarnation", "different_policy",
		"unknown_cause", "missing_evidence", "inflight", "active", "permit", "emergency_stop",
	} {
		t.Run(fault, func(t *testing.T) {
			ctx := context.Background()
			server := miniredis.RunT(t)
			r := redis.NewClient(&redis.Options{Addr: server.Addr()})
			t.Cleanup(func() { _ = r.Close() })
			p := "feishu:safety:{retired-test}:"
			worker, value := "current:1", strings.Repeat("c", 64)+":"+uuid.NewString()
			metaKey := "asynq:servers:{" + worker + ":" + uuid.NewString() + "}"
			require.NoError(t, server.Set(metaKey, "complete consumer metadata"))
			server.SetTTL(metaKey, 10*time.Second)
			require.NoError(t, r.HSet(ctx, p+"workers", worker, value).Err())
			require.NoError(t, r.ZAdd(ctx, p+"leases", redis.Z{
				Score: float64(time.Now().Add(time.Hour).UnixMilli()), Member: worker,
			}).Err())
			require.NoError(t, r.ZAdd(ctx, "asynq:servers", redis.Z{
				Score: float64(time.Now().Add(time.Hour).Unix()), Member: metaKey,
			}).Err())
			require.NoError(t, server.Set(p+"membership_revision", "7"))
			prior := systemServiceState{
				Version: 1, Namespace: p, Epoch: uuid.NewString(), Phase: "normal",
				RuntimeSHA: strings.Repeat("a", 40), WorkerValue: strings.Repeat("b", 64) + ":" + uuid.NewString(),
				GuardFingerprint: strings.Repeat("f", 64),
			}
			next := systemServiceState{
				Version: 1, Namespace: p, Epoch: uuid.NewString(), Phase: "canary",
				RuntimeSHA: strings.Repeat("d", 40), WorkerID: worker, WorkerValue: value, MembershipRevision: "7",
				GuardFingerprint: prior.GuardFingerprint, WireRetryOwnerVersion: 1,
			}
			cause := "reservation_mismatch"
			evidence := 1
			switch fault {
			case "current_version":
				prior.WireRetryOwnerVersion = 1
			case "same_runtime":
				prior.RuntimeSHA = next.RuntimeSHA
			case "same_incarnation":
				prior.WorkerValue = next.WorkerValue
			case "different_policy":
				next.GuardFingerprint = strings.Repeat("e", 64)
			case "unknown_cause":
				cause = "unclassified"
			case "missing_evidence":
				evidence = 0
			case "inflight":
				require.NoError(t, r.HSet(ctx, p+"inflight", "old-call", "retained").Err())
			case "active":
				require.NoError(t, r.LPush(ctx, "asynq:{approved_sync}:active", "original-task").Err())
			case "permit":
				require.NoError(t, server.Set(p+"permit", "original"))
			}
			trip := "embedding_budget_or_state_unavailable"
			require.NoError(t, server.Set(p+"trip", trip))
			oldJSON, err := json.Marshal(prior)
			require.NoError(t, err)
			newJSON, err := json.Marshal(next)
			require.NoError(t, err)
			require.NoError(t, server.Set(p+"system_service", string(oldJSON)))
			require.NoError(t, r.XAdd(ctx, &redis.XAddArgs{
				Stream: p + "audit", ID: "1000-0",
				Values: map[string]any{"event": "trip", "reason": trip, "admission_code": cause},
			}).Err())
			require.NoError(t, r.XAdd(ctx, &redis.XAddArgs{
				Stream: p + "control_audit", ID: "900-0",
				Values: map[string]any{"event": "heartbeat"},
			}).Err())
			if fault == "emergency_stop" {
				require.NoError(t, r.XAdd(ctx, &redis.XAddArgs{
					Stream: p + "audit", ID: "1100-0",
					Values: map[string]any{"event": "emergency_stop", "reason": "operator_emergency_stop"},
				}).Err())
			}
			meta, err := json.Marshal(map[string]string{metaKey: redisCASDigest("complete consumer metadata")})
			require.NoError(t, err)
			receipt, err := json.Marshal(map[string]any{
				"prior_guard_id": "1000-0", "prior_control_id": "900-0",
				"reservation_retry_owner_repair": evidence,
			})
			require.NoError(t, err)
			keys := []string{
				p + "workers", p + "leases", p + "membership_revision", p + "admitted", "asynq:servers",
				p + "trip", p + "system_service", p + "normal_service", p + "recovery", p + "observation_required",
				p + "inflight", "asynq:{approved_sync}:active", "asynq:{sync}:active", p + "system_journal",
				p + "audit", p + "control_audit", p + "recovery_required", p + "permit",
				p + "system_commit:" + next.Epoch,
			}
			err = migrateSystemService.Run(ctx, r, keys, worker, value, "7", string(meta), trip, string(oldJSON),
				"", "", "", string(newJSON), strings.Repeat("a", 64), string(receipt),
				"1000-0", "900-0", "", "", "1000-0").Err()
			if fault == "none" {
				require.NoError(t, err)
				require.False(t, server.Exists(p+"trip"))
				require.Equal(t, string(newJSON), r.Get(ctx, p+"system_service").Val())
				require.False(t, server.Exists(p+"permit"), "migration is not a permit; Canary still required")
				require.EqualValues(t, 1, r.XLen(ctx, p+"audit").Val(), "original incident retained")
			} else {
				require.Error(t, err)
				require.Equal(t, trip, r.Get(ctx, p+"trip").Val())
				require.Equal(t, string(oldJSON), r.Get(ctx, p+"system_service").Val())
			}
		})
	}
}
