// Package runs retains evaluation state and exact invocation receipts.
// An interrupted invocation is never automatically replayed.
package runs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	// ErrConflict signals reuse with a different immutable configuration or an invalid state transition.
	ErrConflict = errors.New("evaluation idempotency configuration conflict")
	// ErrBusy signals that another owner or the global task cap prevents admission.
	ErrBusy = errors.New("evaluation execution capacity unavailable")
	// ErrFence signals that the worker no longer owns a live execution lease.
	ErrFence = errors.New("evaluation execution lease lost")
	// ErrPaused stops admission of the next invocation until resumed.
	ErrPaused = errors.New("evaluation paused")
	// ErrCanceled prevents further invocation after a cancel request.
	ErrCanceled = errors.New("evaluation canceled")
	// ErrUnknown refuses replay of an invocation whose outcome is not confirmed.
	ErrUnknown = errors.New("unresolved invocation; replay refused")
)

// LeaseDuration bounds ownership after the last successful heartbeat.
const LeaseDuration = 45 * time.Second

// Run retains one immutable evaluation configuration and its mutable lifecycle.
type Run struct {
	TenantID     uint64     `gorm:"primaryKey;autoIncrement:false" json:"-"`
	ID           string     `gorm:"primaryKey"                     json:"id"`
	Fingerprint  string     `                                      json:"fingerprint"`
	State        string     `                                      json:"state"`
	Control      string     `                                      json:"control"`
	Stage        string     `                                      json:"stage"`
	Owner        string     `                                      json:"-"`
	LeaseUntil   *time.Time `                                      json:"lease_until,omitempty"`
	ConfigJSON   string     `                                      json:"-"`
	SnapshotJSON string     `                                      json:"-"`
	Revision     int64      `                                      json:"revision"`
	KBID         string     `                                      json:"isolated_kb_id,omitempty"`
	KnowledgeID  string     `                                      json:"isolated_knowledge_id,omitempty"`
	Total        int        `                                      json:"total"`
	Finished     int        `                                      json:"finished"`
	StepBudget   int        `                                      json:"pipeline_step_budget"`
	StepsStarted int        `                                      json:"pipeline_steps_started"`
	ErrorCode    string     `                                      json:"error_code,omitempty"`
	CreatedAt    time.Time  `                                      json:"created_at"`
	UpdatedAt    time.Time  `                                      json:"updated_at"`
}

// TableName selects durable evaluation runs.
func (Run) TableName() string { return "evaluation_runs" }

// Item records one corpus or question invocation, including uncertain outcomes.
type Item struct {
	TenantID     uint64     `gorm:"primaryKey;autoIncrement:false"                   json:"-"`
	RunID        string     `gorm:"primaryKey"                                       json:"run_id"`
	Index        int        `gorm:"primaryKey;column:item_index;autoIncrement:false" json:"index"`
	InvocationID string     `                                                        json:"invocation_id"`
	State        string     `                                                        json:"state"`
	InputJSON    string     `                                                        json:"-"`
	OutcomeJSON  string     `                                                        json:"-"`
	ErrorCode    string     `                                                        json:"error_code,omitempty"`
	StartedAt    time.Time  `                                                        json:"started_at"`
	FinishedAt   *time.Time `                                                        json:"finished_at,omitempty"`
	LatencyMS    int64      `                                                        json:"latency_ms"`
}

// TableName selects the exact-invocation receipt table.
func (Item) TableName() string { return "evaluation_run_items" }

type admission struct {
	ID       int `gorm:"primaryKey"`
	Revision int64
}

func (admission) TableName() string { return "evaluation_run_admission" }

// Store uses native database transactions for admission and recovery fences.
type Store struct{ db *gorm.DB }

// New attaches to the application DB; migrations remain the runtime runner's responsibility.
func New(db *gorm.DB) *Store { return &Store{db: db} }

func scoped(tx *gorm.DB, tenant uint64, id string) *gorm.DB {
	return tx.Where("tenant_id=? AND id=?", tenant, id)
}

func (s *Store) transaction(ctx context.Context, fn func(*gorm.DB, time.Time) error) error {
	if s == nil || s.db == nil {
		return errors.New("evaluation storage unavailable")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Native row/write locking serializes cluster admission, not an
		// in-process semaphore or Redis fail-open budget.
		q := tx.Model(&admission{}).Where("id=1").UpdateColumn("revision", gorm.Expr("revision+1"))
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected != 1 {
			return errors.New("evaluation admission migration missing")
		}
		now := time.Now().UTC()
		if tx.Name() == "postgres" {
			if err := tx.Raw("SELECT clock_timestamp()").Scan(&now).Error; err != nil {
				return err
			}
		}
		return fn(tx, now)
	})
}

// Create fixes the tenant-scoped idempotency key and immutable configuration.
func (s *Store) Create(
	ctx context.Context,
	tenant uint64,
	key string,
	config any,
	total, steps int,
) (*Run, error) {
	if tenant == 0 || len(key) < 8 || len(key) > 128 || strings.TrimSpace(key) != key ||
		total < 1 ||
		total > 300 ||
		steps < total+1 ||
		steps > 301 {
		return nil, errors.New("invalid evaluation identity or pipeline budget")
	}
	raw, err := json.Marshal(config)
	if err != nil || len(raw) > 128*1024 {
		return nil, errors.New("invalid evaluation configuration")
	}
	digest := sha256.Sum256(raw)
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("%d:%s", tenant, key))).String()
	row := &Run{
		TenantID: tenant, ID: id, Fingerprint: hex.EncodeToString(digest[:]), ConfigJSON: string(raw),
		SnapshotJSON: "{}", State: "queued", Control: "run", Stage: "queued", Total: total, StepBudget: steps,
	}
	err = s.transaction(ctx, func(tx *gorm.DB, now time.Time) error {
		row.CreatedAt = now
		row.UpdatedAt = now
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(row).Error; err != nil {
			return err
		}
		var stored Run
		if err := scoped(tx, tenant, id).First(&stored).Error; err != nil {
			return err
		}
		if stored.Fingerprint != row.Fingerprint {
			return ErrConflict
		}
		*row = stored
		return nil
	})
	return row, err
}

func fence(tx *gorm.DB, tenant uint64, id, owner string, now time.Time) (*Run, error) {
	var row Run
	if err := scoped(tx, tenant, id).First(&row).Error; err != nil {
		return nil, err
	}
	if owner == "" || row.Owner != owner || row.LeaseUntil == nil || !row.LeaseUntil.After(now) ||
		(row.State != "running" && row.State != "paused") {
		return nil, ErrFence
	}
	return &row, nil
}

func recoverExpired(tx *gorm.DB, now time.Time) error {
	var rows []Run
	if err := tx.
		Where("state IN ? AND lease_until<=?", []string{"running", "paused"}, now).Find(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		if err := tx.Model(&Item{}).
			Where("tenant_id=? AND run_id=? AND state='running'", r.TenantID, r.ID).
			Updates(map[string]any{"state": "unknown", "error_code": "owner_interrupted"}).Error; err != nil {
			return err
		}
		if err := scoped(tx.Model(&Run{}), r.TenantID, r.ID).Updates(map[string]any{
			"state": "needs_review", "error_code": "owner_interrupted",
			"updated_at": now, "revision": gorm.Expr("revision+1"),
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

// Claim acquires a fenced execution slot under the cluster-wide task cap.
func (s *Store) Claim(ctx context.Context, tenant uint64, id string) (*Run, error) {
	var row *Run
	err := s.transaction(ctx, func(tx *gorm.DB, now time.Time) error {
		if err := recoverExpired(tx, now); err != nil {
			return err
		}
		var r Run
		if err := scoped(tx, tenant, id).First(&r).Error; err != nil {
			return err
		}
		if r.State != "queued" {
			return ErrBusy
		}
		var active int64
		if err := tx.Model(&Run{}).Where("state IN ? AND lease_until>?", []string{"running", "paused"}, now).
			Count(&active).Error; err != nil {
			return err
		}
		if active >= 2 {
			return ErrBusy
		}
		r.Owner = uuid.NewString()
		until := now.Add(LeaseDuration)
		r.LeaseUntil = &until
		r.State = "running"
		r.Control = "run"
		r.UpdatedAt = now
		r.Revision++
		if err := tx.Save(&r).Error; err != nil {
			return err
		}
		row = &r
		return nil
	})
	return row, err
}

// Heartbeat renews ownership and observes administrator controls.
func (s *Store) Heartbeat(ctx context.Context, tenant uint64, id, owner string) (string, error) {
	var control string
	err := s.transaction(ctx, func(tx *gorm.DB, now time.Time) error {
		r, err := fence(tx, tenant, id, owner, now)
		if err != nil {
			return err
		}
		control = r.Control
		state := r.State
		switch control {
		case "pause":
			var active int64
			if err := tx.Model(&Item{}).
				Where("tenant_id=? AND run_id=? AND state='running'", tenant, id).Count(&active).Error; err != nil {
				return err
			}
			if active == 0 {
				state = "paused"
			}
		case "run":
			state = "running"
		}
		return scoped(tx.Model(&Run{}), tenant, id).Updates(map[string]any{
			"lease_until": now.Add(LeaseDuration), "updated_at": now, "state": state,
		}).Error
	})
	return control, err
}

// Update persists an allow-listed progress snapshot under the current lease.
func (s *Store) Update(
	ctx context.Context,
	tenant uint64,
	id, owner string,
	values map[string]any,
) error {
	for k := range values {
		switch k {
		case "stage", "snapshot_json", "revision", "kb_id", "knowledge_id", "finished":
		default:
			return errors.New("invalid run update")
		}
	}
	return s.transaction(ctx, func(tx *gorm.DB, now time.Time) error {
		if _, err := fence(tx, tenant, id, owner, now); err != nil {
			return err
		}
		values["updated_at"] = now
		return scoped(tx.Model(&Run{}), tenant, id).Updates(values).Error
	})
}

// SealCorpus permanently isolates a historical corpus under the existing run
// lease. No names, caller-supplied KB or creator impersonation grant access.
func (s *Store) SealCorpus(ctx context.Context, tenant uint64, id, owner, kb string) error {
	return s.transaction(ctx, func(tx *gorm.DB, now time.Time) error {
		row, err := fence(tx, tenant, id, owner, now)
		if err != nil {
			return err
		}
		if kb == "" || row.KBID != kb {
			return ErrFence
		}
		result := tx.Exec("UPDATE knowledge_bases SET type='evaluation',is_temporary=true WHERE id=? AND tenant_id=?",
			kb, tenant)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrFence
		}
		return nil
	})
}

// Begin persists admission before a call or returns its exact completed receipt.
func (s *Store) Begin(
	ctx context.Context,
	tenant uint64,
	id, owner string,
	index int,
	input string,
) (*Item, bool, error) {
	if index < -1 || len(input) > 2*1024*1024 || !json.Valid([]byte(input)) {
		return nil, false, errors.New("invalid evaluation item")
	}
	var item Item
	cached := false
	err := s.transaction(ctx, func(tx *gorm.DB, now time.Time) error {
		r, err := fence(tx, tenant, id, owner, now)
		if err != nil {
			return err
		}
		if r.Control == "cancel" {
			return ErrCanceled
		}
		if r.Control == "pause" {
			return ErrPaused
		}
		if index >= r.Total {
			return errors.New("item outside dataset")
		}
		q := tx.Where("tenant_id=? AND run_id=? AND item_index=?", tenant, id, index).First(&item)
		if q.Error == nil {
			if item.InputJSON != input {
				return ErrConflict
			}
			if item.State == "completed" {
				cached = true
				return nil
			}
			return ErrUnknown
		}
		if !errors.Is(q.Error, gorm.ErrRecordNotFound) {
			return q.Error
		}
		if r.StepsStarted >= r.StepBudget {
			return errors.New("evaluation pipeline step budget exhausted")
		}
		item = Item{
			TenantID: tenant, RunID: id, Index: index, InvocationID: uuid.NewString(),
			State: "running", InputJSON: input, OutcomeJSON: "{}", StartedAt: now,
		}
		if err := tx.Create(&item).Error; err != nil {
			return err
		}
		return scoped(tx.Model(&Run{}), tenant, id).Updates(map[string]any{
			"steps_started": gorm.Expr("steps_started+1"), "state": "running", "updated_at": now,
		}).Error
	})
	return &item, cached, err
}

// Complete settles only the original invocation; late responses cannot reassign work.
func (s *Store) Complete(ctx context.Context, item *Item, outcome string, callErr error) error {
	if len(outcome) > 4*1024*1024 || !json.Valid([]byte(outcome)) {
		return errors.New("invalid evaluation outcome")
	}
	return s.transaction(ctx, func(tx *gorm.DB, now time.Time) error {
		var current Item
		if err := tx.Where("tenant_id=? AND run_id=? AND item_index=?", item.TenantID, item.RunID, item.Index).
			First(&current).Error; err != nil {
			return err
		}
		if current.InvocationID != item.InvocationID {
			return ErrFence
		}
		if current.State == "completed" {
			if current.OutcomeJSON == outcome && callErr == nil {
				return nil
			}
			return ErrConflict
		}
		state, code := "completed", ""
		if callErr != nil {
			state = "unknown"
			code = "pipeline_outcome_unconfirmed"
		}
		// Retain a late response for the exact original invocation even after
		// lease loss. Never resurrect or reassign its task.
		return tx.Model(&Item{}).
			Where("tenant_id=? AND run_id=? AND item_index=? AND invocation_id=?",
				item.TenantID, item.RunID, item.Index, item.InvocationID).
			Updates(map[string]any{
				"state": state, "error_code": code, "outcome_json": outcome, "finished_at": now,
				"latency_ms": now.Sub(current.StartedAt).Milliseconds(),
			}).
			Error
	})
}

// Finish derives a terminal state from controls and all retained invocation receipts.
func (s *Store) Finish(ctx context.Context, tenant uint64, id, owner string, success bool) error {
	return s.transaction(ctx, func(tx *gorm.DB, now time.Time) error {
		r, err := fence(tx, tenant, id, owner, now)
		if err != nil {
			return err
		}
		var unknown, done, indexed int64
		if err := tx.Model(&Item{}).
			Where("tenant_id=? AND run_id=? AND state<>'completed'", tenant, id).Count(&unknown).Error; err != nil {
			return err
		}
		if err := tx.Model(&Item{}).
			Where(
				"tenant_id=? AND run_id=? AND state='completed' AND item_index>=0", tenant, id,
			).Count(&done).Error; err != nil {
			return err
		}
		if err := tx.Model(&Item{}).
			Where(
				"tenant_id=? AND run_id=? AND state='completed' AND item_index=-1", tenant, id,
			).Count(&indexed).Error; err != nil {
			return err
		}
		state, code := "failed", "execution_failed"
		if r.Control == "cancel" {
			state = "canceled"
			code = "canceled"
		}
		if unknown > 0 {
			state = "needs_review"
			code = "invocation_outcome_unconfirmed"
		}
		if success && r.Control != "cancel" && unknown == 0 && int(done) == r.Total && indexed == 1 {
			state = "succeeded"
			code = ""
		}
		return scoped(tx.Model(&Run{}), tenant, id).Updates(map[string]any{
			"state": state, "error_code": code, "finished": done, "lease_until": nil, "owner": "",
			"updated_at": now, "revision": gorm.Expr("revision+1"),
		}).Error
	})
}

// Control requests pause, safe resume or cancellation without clearing outcomes.
func (s *Store) Control(ctx context.Context, tenant uint64, id, action string) error {
	if action != "pause" && action != "resume" && action != "cancel" {
		return errors.New("unsupported evaluation action")
	}
	return s.transaction(ctx, func(tx *gorm.DB, now time.Time) error {
		if err := recoverExpired(tx, now); err != nil {
			return err
		}
		var r Run
		if err := scoped(tx, tenant, id).First(&r).Error; err != nil {
			return err
		}
		v := map[string]any{"updated_at": now}
		switch action {
		case "cancel":
			if r.State == "succeeded" {
				return ErrConflict
			}
			if r.State == "canceled" {
				return nil
			}
			v["control"] = "cancel"
			if r.State == "queued" {
				v["state"] = "canceled"
			}
		case "pause":
			if r.State != "running" && r.State != "paused" {
				return ErrConflict
			}
			v["control"] = "pause"
		case "resume":
			var unresolved int64
			if err := tx.Model(&Item{}).
				Where("tenant_id=? AND run_id=? AND state<>'completed'", tenant, id).
				Count(&unresolved).Error; err != nil {
				return err
			}
			if unresolved > 0 && r.State != "running" && r.State != "paused" {
				return ErrUnknown
			}
			if r.State == "succeeded" || r.State == "canceled" {
				return ErrConflict
			}
			v["control"] = "run"
			if r.State == "needs_review" || r.State == "failed" {
				v["state"] = "queued"
			}
		}
		return scoped(tx.Model(&Run{}), tenant, id).Updates(v).Error
	})
}

// Get recovers interrupted ownership and loads a tenant-scoped run.
func (s *Store) Get(ctx context.Context, tenant uint64, id string) (*Run, error) {
	var row Run
	err := s.transaction(ctx, func(tx *gorm.DB, now time.Time) error {
		if err := recoverExpired(tx, now); err != nil {
			return err
		}
		return scoped(tx, tenant, id).First(&row).Error
	})
	return &row, err
}

// List returns bounded history and marks expired owners for review.
func (s *Store) List(ctx context.Context, tenant uint64, limit int) ([]Run, error) {
	rows, _, err := s.ListPage(ctx, tenant, limit, "")
	return rows, err
}

// ListPage uses a tenant-owned immutable anchor; new runs cannot shift older
// pages. It retains the same expired-lease recovery as List, without replay.
func (s *Store) ListPage(ctx context.Context, tenant uint64, limit int, before string) ([]Run, string, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	var rows []Run
	err := s.transaction(ctx, func(tx *gorm.DB, now time.Time) error {
		if err := recoverExpired(tx, now); err != nil {
			return err
		}
		query := tx.Where("tenant_id=?", tenant)
		if before != "" {
			var anchor Run
			if err := scoped(tx, tenant, before).First(&anchor).Error; err != nil {
				return err
			}
			query = query.Where("(created_at < ? OR (created_at = ? AND id < ?))",
				anchor.CreatedAt, anchor.CreatedAt, anchor.ID)
		}
		return query.
			Order("created_at DESC,id DESC").
			Limit(limit + 1).
			Find(&rows).
			Error
	})
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = rows[len(rows)-1].ID
	}
	return rows, next, nil
}

// Items returns all retained receipts for a tenant-scoped run.
func (s *Store) Items(ctx context.Context, tenant uint64, id string) ([]Item, error) {
	if _, err := s.Get(ctx, tenant, id); err != nil {
		return nil, err
	}
	var rows []Item
	err := s.db.WithContext(ctx).
		Where("tenant_id=? AND run_id=?", tenant, id).
		Order("item_index").
		Find(&rows).
		Error
	return rows, err
}

// ItemsPage bounds private source text in each administrator response.
func (s *Store) ItemsPage(
	ctx context.Context,
	tenant uint64,
	id string,
	offset int,
) ([]Item, error) {
	if offset < 0 || offset > 300 {
		return nil, errors.New("invalid item offset")
	}
	if _, err := s.Get(ctx, tenant, id); err != nil {
		return nil, err
	}
	var rows []Item
	err := s.db.WithContext(ctx).Where("tenant_id=? AND run_id=?", tenant, id).
		Order("item_index").Offset(offset).Limit(20).Find(&rows).Error
	return rows, err
}
