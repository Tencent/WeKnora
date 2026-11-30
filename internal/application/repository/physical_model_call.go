package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	// One committed insert is a prerequisite to sending the HTTP attempt.
	return r.db.WithContext(ctx).Exec(`INSERT INTO physical_model_calls
 (physical_call_id,owner_instance_id,tenant_id,logical_operation_id,model_id,metadata,
request_started_at)
 VALUES (?,?,?,?,?,CAST(? AS jsonb),?)`, call.PhysicalCallID, r.owner, call.Metadata.TenantID,
		call.Metadata.LogicalOperationID, call.Metadata.ModelID, string(metadata), call.StartedAt).Error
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
		return errors.New("physical call terminal ownership conflict")
	}
	return nil
}
