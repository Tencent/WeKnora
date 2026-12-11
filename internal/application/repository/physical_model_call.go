package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"gorm.io/gorm"
)

type physicalModelRecorder struct {
	db    *gorm.DB
	owner string
}

// NewPhysicalModelRecorder has no background worker and never changes an
// unfinished record into a fabricated failure on startup. Unfinished records
// identify uncertain outcomes, including crashes before/after network dispatch.
func NewPhysicalModelRecorder(db *gorm.DB) physicalcall.Recorder {
	var owner [16]byte
	if _, err := rand.Read(owner[:]); err != nil {
		return &physicalModelRecorder{db: db}
	}
	return &physicalModelRecorder{db: db, owner: hex.EncodeToString(owner[:])}
}

func (r *physicalModelRecorder) Start(ctx context.Context, call physicalcall.Started) error {
	if r.db == nil || r.owner == "" {
		return physicalcall.ErrLedgerUnavailable
	}
	metadata, err := json.Marshal(call.Metadata)
	if err != nil {
		return physicalcall.ErrLedgerUnavailable
	}
	// Serialize admission for exact inputs, including across worker restarts.
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := admitWikiRecoveryBudget(tx, call); err != nil {
			return err
		}
		if err := denyUncertainWikiReplay(tx, call.Metadata); err != nil {
			return err
		}
		if call.Metadata.ReplayKey != "" {
			lock := fmt.Sprintf("physical:%d:%s", call.Metadata.TenantID, call.Metadata.ReplayKey)
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?,0))", lock).Error; err != nil {
				return err
			}
			if call.Metadata.GenerationID != "" {
				var count int64
				if err := tx.Raw(`SELECT count(*) FROM (SELECT checkpoint_key FROM wiki_generation_checkpoints
 WHERE checkpoint_key=? AND tenant_id=? AND owner_token=? AND state='generating' FOR UPDATE) owned`,
					call.Metadata.GenerationID, call.Metadata.TenantID, call.Metadata.GenerationOwner,
				).Scan(&count).Error; err != nil {
					return err
				}
				if count != 1 {
					return physicalcall.ErrOutcomeUnknown
				}
			}
			var prior []struct {
				PhysicalCallID    string
				ProviderRequestID string
				Outcome           string
			}
			res := tx.Raw(`SELECT physical_call_id,COALESCE(provider_request_id,'') provider_request_id,outcome
 FROM physical_model_calls WHERE tenant_id=? AND metadata->>'replay_key'=?
	AND NOT (`+physicalRetrySafeSQL+`) ORDER BY request_started_at LIMIT 17`,
				call.Metadata.TenantID, call.Metadata.ReplayKey).Scan(&prior)
			if res.Error != nil {
				return res.Error
			}
			var rebuilt []string
			for _, previous := range prior {
				allowed, err := allowKnownWikiResultRebuild(tx, call.Metadata, previous.PhysicalCallID)
				if err != nil {
					return err
				}
				if !allowed || len(prior) > 16 {
					return &physicalcall.ReplayBlockedError{
						PhysicalCallID: previous.PhysicalCallID, ProviderRequestID: previous.ProviderRequestID,
						Outcome: previous.Outcome,
					}
				}
				rebuilt = append(rebuilt, previous.PhysicalCallID)
			}
			if len(rebuilt) > 0 {
				// Append provenance of the deliberate extra charge; never edit or
				// erase the original paid evidence. A new unresolved/repeated call
				// is not in the reviewed list and still blocks another dispatch.
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(metadata, &fields); err != nil {
					return err
				}
				fields["rebuilt_known_result_calls"], err = json.Marshal(rebuilt)
				if err != nil {
					return err
				}
				metadata, err = json.Marshal(fields)
				if err != nil {
					return err
				}
			}
		}
		// One committed insert is a prerequisite to sending the HTTP attempt.
		return tx.Exec(`INSERT INTO physical_model_calls
 (physical_call_id,owner_instance_id,tenant_id,logical_operation_id,model_id,metadata,
request_started_at)
 VALUES (?,?,?,?,?,CAST(? AS jsonb),?)`, call.PhysicalCallID, r.owner, call.Metadata.TenantID,
			call.Metadata.LogicalOperationID, call.Metadata.ModelID, string(metadata), call.StartedAt).Error
	})
}

// NULL usage remains unknown; explicit rejection is safe only with no generation
// tokens. A gateway 408/5xx can follow paid processing and is deliberately absent.
const physicalRetrySafeSQL = `outcome='request_not_sent' OR
 (outcome='http_error' AND body_complete=true AND COALESCE(http_status,0) IN (400,401,403,404,422,429)
 AND COALESCE(input_tokens,0)=0 AND COALESCE(output_tokens,0)=0 AND COALESCE(cached_input_tokens,0)=0)`

func wikiGenerationRetrySafe(tx *gorm.DB, tenant uint64, generation string) (bool, error) {
	var unsafe int64
	err := tx.Table("physical_model_calls").Where(
		"tenant_id=? AND metadata->>'generation_id'=? AND NOT ("+physicalRetrySafeSQL+")", tenant, generation,
	).Count(&unsafe).Error
	return unsafe == 0, err
}

func (r *physicalModelRecorder) RequestWritten(
	ctx context.Context,
	id string,
	at time.Time,
	class string,
) error {
	if r.db == nil || r.owner == "" {
		return physicalcall.ErrLedgerUnavailable
	}
	result := r.db.WithContext(ctx).Exec(`UPDATE physical_model_calls SET
 request_written_at=CASE WHEN ?='' THEN COALESCE(request_written_at,?) ELSE request_written_at
END,
 request_write_error_class=NULLIF(?,'') WHERE physical_call_id=? AND owner_instance_id=?`,
		class, at, class, id, r.owner)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return physicalcall.ErrLedgerUnavailable
	}
	return nil
}

func (r *physicalModelRecorder) ResponseHeaders(ctx context.Context, h physicalcall.Headers) error {
	if r.db == nil || r.owner == "" {
		return physicalcall.ErrLedgerUnavailable
	}
	result := r.db.WithContext(ctx).
		Exec(`UPDATE physical_model_calls SET response_headers_received_at=?,http_status=?,
provider_request_id=NULLIF(?,''),outcome='response_headers_received' WHERE physical_call_id=?
AND owner_instance_id=? AND response_received_at IS NULL`,
			h.ReceivedAt, h.HTTPStatus, h.ProviderRequestID, h.PhysicalCallID, r.owner)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return physicalcall.ErrLedgerUnavailable
	}
	return nil
}

func (r *physicalModelRecorder) Finish(ctx context.Context, result physicalcall.Finished) error {
	if r.db == nil || r.owner == "" {
		return physicalcall.ErrLedgerUnavailable
	}
	// A normalized, numeric-only projection, never the provider response body.
	var providerUsage any
	if result.Usage.InputTokens != nil || result.Usage.OutputTokens != nil || result.Usage.CachedInputTokens != nil {
		raw, err := json.Marshal(result.Usage)
		if err != nil {
			return physicalcall.ErrLedgerUnavailable
		}
		providerUsage = string(raw)
	}
	res := r.db.WithContext(ctx).Exec(`UPDATE physical_model_calls SET
 response_received_at=?,outcome=?,http_status=?,provider_request_id=NULLIF(?,''),
error_class=NULLIF(?,''),
 input_tokens=?,output_tokens=?,cached_input_tokens=?,provider_usage=CAST(? AS jsonb),
response_hash=NULLIF(?,''),body_complete=?
 WHERE physical_call_id=? AND owner_instance_id=? AND response_received_at IS NULL`,
		result.FinishedAt, result.Outcome, result.HTTPStatus, result.ProviderRequestID, result.ErrorClass,
		result.Usage.InputTokens, result.Usage.OutputTokens, result.Usage.CachedInputTokens,
		providerUsage, result.ResponseHash,
		result.BodyComplete, result.PhysicalCallID, r.owner)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		// Commit acknowledgement loss must not discard known usage. Only the
		// exact same owner and terminal evidence is an idempotent write.
		var committed int64
		err := r.db.WithContext(ctx).Raw(`SELECT count(*) FROM physical_model_calls
 WHERE physical_call_id=? AND owner_instance_id=? AND response_received_at=? AND outcome=?
 AND body_complete=? AND error_class IS NOT DISTINCT FROM NULLIF(?,'') AND http_status IS NOT DISTINCT FROM ?
 AND provider_request_id IS NOT DISTINCT FROM NULLIF(?,'') AND response_hash IS NOT DISTINCT FROM NULLIF(?,'')
 AND input_tokens IS NOT DISTINCT FROM ? AND output_tokens IS NOT DISTINCT FROM ?
 AND cached_input_tokens IS NOT DISTINCT FROM ?`,
			result.PhysicalCallID, r.owner, result.FinishedAt, result.Outcome,
			result.BodyComplete, result.ErrorClass, result.HTTPStatus,
			result.ProviderRequestID, result.ResponseHash,
			result.Usage.InputTokens, result.Usage.OutputTokens, result.Usage.CachedInputTokens).Scan(&committed).Error
		if err == nil && committed == 1 {
			return nil
		}
		return errors.New("physical call terminal ownership conflict")
	}
	return nil
}
