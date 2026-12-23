package quality

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

const lease = 90 * time.Second

type ticket struct {
	Tenant     uint64 `json:"tenant_id"`
	Run        string `json:"run_id"`
	Test       string `json:"test_id"`
	Repeat     int    `json:"repeat"`
	Generation int    `json:"generation"`
}

func (s *Service) wake() {
	select {
	case s.pending <- struct{}{}:
	default:
	}
}

// Start dispatches persisted work and recovers expired leases.
func (s *Service) Start() {
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-ticker.C:
			case <-s.pending:
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			s.dispatch(ctx)
			cancel()
		}
	}()
	s.wake()
}

// Close stops new dispatch and waits briefly for the loop to exit.
func (s *Service) Close() error {
	close(s.stop)
	s.indexes.release("")
	select {
	case <-s.done:
		return nil
	case <-time.After(6 * time.Second):
		return errors.New("quality dispatcher shutdown timed out")
	}
}

func dbClock(tx *gorm.DB) (time.Time, error) {
	var unix int64
	q := "SELECT floor(extract(epoch FROM clock_timestamp()))::bigint"
	if tx.Name() == "sqlite" {
		q = "SELECT CAST(strftime('%s','now') AS INTEGER)"
	}
	err := tx.Raw(q).Scan(&unix).Error
	return time.Unix(unix, 0).UTC(), err
}

func itemsFor(tx *gorm.DB, r repo.Run) *gorm.DB {
	return repo.Scoped(tx.Model(&repo.Item{}), r.TenantID).Where("run_id=?", r.ID)
}

func release(tx *gorm.DB, r repo.Run) error {
	return repo.Scoped(tx, r.TenantID).Where("run_id=?", r.ID).Delete(&repo.Slot{}).Error
}

func terminate(tx *gorm.DB, r repo.Run, status, reason string) error {
	if err := cas(tx, &repo.Run{}, r.Row, map[string]any{"status": status, "verdict": "blocked"}); err != nil {
		return err
	}
	if err := itemsFor(tx, r).Where("status IN ?", []string{"pending", "running"}).Updates(map[string]any{
		"status": status, "error_code": reason, "lease_token": "", "lease_until": nil,
	}).Error; err != nil {
		return err
	}
	return release(tx, r)
}

func (s *Service) dispatch(ctx context.Context) {
	db := s.deps.Store.DB(ctx)
	var runs []repo.Run
	if err := db.Where("status IN ?", []string{"queued", "running", "cancelling"}).
		Order("updated_at").
		Limit(100).
		Find(&runs).
		Error; err != nil {
		return
	}
	for _, r := range runs {
		if ctx.Err() != nil {
			return
		}
		if r.Status == "cancelling" || time.Now().After(r.Deadline) || !FeaturesFor(r.TenantID).Evaluation ||
			!owned(db, r.TenantID, r.KBID) {
			status, why := "cancelled", "cancelled"
			if r.Status != "cancelling" {
				status, why = "failed", "disabled_or_deadline"
			}
			// Keep the tenant slot until an active external request has stopped or
			// its lease has expired. The heartbeat cancels work for a cancelling run.
			if r.Status == "cancelling" {
				now, err := dbClock(db)
				if err != nil {
					continue
				}
				var active int64
				if itemsFor(db, r).Where("status=? AND lease_until>?", "running", now).
					Count(&active).Error != nil || active > 0 {
					continue
				}
			}
			_ = db.Transaction(func(tx *gorm.DB) error { return terminate(tx, r, status, why) })
			s.indexes.release(r.ID)
			continue
		}
		var items []repo.Item
		if err := itemsFor(
			db,
			r,
		).Where("status IN ?", []string{"pending", "running"}).
			Order("created_at,id").
			Limit(1).
			Find(&items).
			Error; err != nil {
			continue
		}
		if len(items) == 0 {
			s.finalize(ctx, r)
			continue
		}
		item := items[0]
		if item.LeaseUntil != nil && item.LeaseUntil.After(time.Now()) {
			continue
		}
		t := ticket{r.TenantID, r.ID, item.TestID, item.RepeatNo, item.Attempt}
		// An enqueue failure is recoverable. In particular Lite can exit
		// between commit and this call. Persistent claims arbitrate duplicates.
		task := asynq.NewTask(types.TypeQualityEvaluate, data(t))
		_, _ = s.deps.Tasks.Enqueue(
			task,
			asynq.Queue(types.QueueMaintenance),
			asynq.TaskID("quality-"+item.ID+"-"+strconv.Itoa(item.Attempt)),
			asynq.Timeout(6*time.Minute),
			asynq.MaxRetry(0),
		)
	}
}

func (s *Service) owner(ctx context.Context, r repo.Run) (context.Context, Actor, error) {
	a := Actor{Tenant: r.TenantID, User: r.OwnerID}
	f := FeaturesFor(a.Tenant)
	if !f.Evaluation || r.Mode == "index" && !f.Index || r.Mode == "quick_answer" && !f.Answers {
		return ctx, a, ErrDenied
	}
	u, err := s.deps.Users.GetUserByID(ctx, a.User)
	if err != nil || u == nil || u.ID != a.User || !u.IsActive {
		return ctx, a, ErrDenied
	}
	m, err := s.deps.Members.GetMembership(ctx, a.User, a.Tenant)
	if err != nil || m == nil || m.Status != types.TenantMemberStatusActive ||
		!m.Role.HasPermission(types.TenantRoleAdmin) {
		return ctx, a, ErrDenied
	}
	tenant, err := s.deps.Tenants.GetTenantByID(ctx, a.Tenant)
	if err != nil || tenant == nil || tenant.ID != a.Tenant {
		return ctx, a, ErrDenied
	}
	a.Role = m.Role
	ctx = context.WithValue(ctx, types.TenantIDContextKey, a.Tenant)
	ctx = context.WithValue(ctx, types.UserIDContextKey, a.User)
	ctx = context.WithValue(ctx, types.TenantRoleContextKey, a.Role)
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)
	ctx = context.WithValue(ctx, types.UserContextKey, u)
	ctx = types.WithCaller(ctx, types.Caller{TenantID: a.Tenant, UserID: a.User, Role: a.Role})
	ctx = types.WithPrincipal(
		ctx,
		types.Principal{Type: types.PrincipalWebUser, ID: a.User, ActingVia: "quality:" + r.ID},
	)
	if _, err := s.OwnKB(ctx, a.Tenant, r.KBID); err != nil {
		return ctx, a, err
	}
	return isolated(ctx), a, nil
}

// A single durable run slot and the first unfinished row serialize pairs
// for each tenant, even with many Redis workers or repeated Lite delivery.
func claim(tx *gorm.DB, t ticket) (repo.Run, repo.Item, error) {
	var r repo.Run
	var it repo.Item
	if err := repo.ByID(tx.Clauses(clause.Locking{Strength: "UPDATE"}), t.Tenant, t.Run).
		Where("status IN ?", []string{"queued", "running"}).
		Take(&r).
		Error; err != nil {
		return r, it, err
	}
	now, err := dbClock(tx)
	if err != nil || now.After(r.Deadline) {
		return r, it, ErrConflict
	}
	if err := itemsFor(
		tx,
		r,
	).Where("status IN ?", []string{"pending", "running"}).
		Order("created_at,id").
		Take(&it).
		Error; err != nil {
		return r, it, err
	}
	if it.TestID != t.Test || it.RepeatNo != t.Repeat || it.LeaseUntil != nil && it.LeaseUntil.After(now) {
		return r, it, ErrConflict
	}
	if it.Attempt >= 3 {
		return r, repo.Item{}, cas(
			tx,
			&repo.Item{},
			it.Row,
			map[string]any{"status": "failed", "error_code": "attempt_limit", "lease_token": "", "lease_until": nil},
		)
	}
	if r.Status == "queued" {
		if err := cas(tx, &repo.Run{}, r.Row, map[string]any{"status": "running"}); err != nil {
			return r, it, err
		}
		r.Version++
		r.Status = "running"
	}
	token := uuid.NewString()
	until := now.Add(lease)
	err = cas(
		tx,
		&repo.Item{},
		it.Row,
		map[string]any{"lease_until": until, "lease_token": token, "attempt": it.Attempt + 1, "status": "running"},
	)
	it.LeaseToken = token
	it.LeaseUntil = &until
	it.Attempt++
	it.Status = "running"
	it.Version++
	return r, it, err
}

func holder(tx *gorm.DB, it repo.Item, now time.Time) *gorm.DB {
	return repo.ByID(tx.Model(&repo.Item{}), it.TenantID, it.ID).
		Where("run_id=? AND status='running' AND lease_token=? AND lease_until>?", it.RunID, it.LeaseToken, now).
		Where("EXISTS (?)", repo.ByID(tx.Model(&repo.Run{}), it.TenantID, it.RunID).
			Select("1").Where("status='running' AND deadline>?", now))
}

func (s *Service) heartbeat(ctx context.Context, cancel context.CancelFunc, it repo.Item, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			db := s.deps.Store.DB(ctx)
			now, err := dbClock(db)
			if err != nil {
				cancel()
				return
			}
			res := holder(db, it, now).UpdateColumn("lease_until", now.Add(lease))
			if res.Error != nil || res.RowsAffected != 1 {
				cancel()
				return
			}
		}
	}
}

func commitItem(tx *gorm.DB, it repo.Item, result Result, reason string) error {
	now, err := dbClock(tx)
	if err != nil {
		return err
	}
	changes := map[string]any{"lease_token": "", "lease_until": nil, "error_code": reason}
	switch reason {
	case "":
		changes["status"] = "succeeded"
		changes["result"] = data(result)
	case "stale", "revoked", "needs_relabel", "unsupported_context", "no_effect":
		changes["status"] = "skipped"
	case "unavailable":
		if it.Attempt < 3 {
			changes["status"] = "pending"
			changes["lease_until"] = now.Add(time.Duration(it.Attempt*10) * time.Second)
		} else {
			changes["status"] = "failed"
		}
	default:
		changes["status"] = "failed"
	}
	db := holder(tx, it, now).Updates(changes)
	if db.Error != nil {
		return db.Error
	}
	if db.RowsAffected != 1 {
		return ErrStale
	}
	return nil
}

// Once the external call has returned, an obsolete worker may acknowledge
// cancellation only for its own lease. It can never release a replacement lease.
func acknowledgeCancellation(db *gorm.DB, it repo.Item) {
	repo.ByID(db.Model(&repo.Item{}), it.TenantID, it.ID).
		Where("status=? AND lease_token=?", "running", it.LeaseToken).
		Where("EXISTS (?)", repo.ByID(db.Model(&repo.Run{}), it.TenantID, it.RunID).
			Select("1").Where("status=?", "cancelling")).
		Updates(map[string]any{"status": "cancelled", "lease_token": "", "lease_until": nil, "error_code": "cancelled"})
}

// Handle claims adjacent arms and commits only while holding a valid lease.
func (s *Service) Handle(ctx context.Context, task *asynq.Task) error {
	var t ticket
	if json.Unmarshal(task.Payload(), &t) != nil || t.Tenant == 0 || t.Run == "" || t.Test == "" || t.Repeat < 1 {
		return asynq.SkipRetry
	}
	defer s.wake()
	for range 2 {
		var r repo.Run
		var item repo.Item
		db := s.deps.Store.DB(ctx)
		err := db.Transaction(func(tx *gorm.DB) error { var e error; r, item, e = claim(tx, t); return e })
		if err != nil || item.ID == "" {
			return nil
		}
		retries := 0
		if item.Attempt > 1 {
			retries = 1
		}
		emitQualityMetric(
			logger.Fields{
				"quality_queue_age_seconds":  max(0, time.Since(item.CreatedAt).Seconds()),
				"quality_item_retries_total": retries,
			},
		)
		callCtx, cancel := context.WithTimeout(ctx, 150*time.Second)
		done := make(chan struct{})
		go s.heartbeat(callCtx, cancel, item, done)
		result, why := s.execute(callCtx, r, item)
		cancel()
		<-done
		if err := db.Transaction(func(tx *gorm.DB) error { return commitItem(tx, item, result, why) }); err != nil {
			acknowledgeCancellation(db, item)
			s.indexes.release(r.ID)
			return nil
		}
		if why == "denied" || why == "stale" {
			s.indexes.release(r.ID)
			_ = db.Transaction(func(tx *gorm.DB) error { return terminate(tx, r, "failed", why) })
			return nil
		}
		if why == "unavailable" {
			return nil
		}
	}
	return nil
}

func (s *Service) execute(ctx context.Context, r repo.Run, it repo.Item) (Result, string) {
	started := time.Now()
	ctx, a, err := s.owner(ctx, r)
	if err != nil {
		return Result{}, "denied"
	}
	d, err := loadTest(s.deps.Store.DB(ctx), a, it.TestID, it.TestRev)
	if err != nil || d.Test.KBID != r.KBID {
		return Result{}, "revoked"
	}
	var spec Spec
	var f, other Frozen
	var m Manifest
	var metrics Metrics
	raw := r.Baseline
	if it.Arm == "candidate" {
		raw = r.Candidate
	}
	if json.Unmarshal(raw, &f) != nil || json.Unmarshal(r.Manifest, &m) != nil ||
		json.Unmarshal(r.Metrics, &metrics) != nil ||
		json.Unmarshal(d.Version.Spec, &spec) != nil {
		return Result{}, "invalid_snapshot"
	}
	if it.Arm == "candidate" && json.Unmarshal(r.Baseline, &other) == nil &&
		f.hash(it.TestID) == other.hash(it.TestID) {
		return Result{}, "no_effect"
	}
	targets, err := s.ResolveScope(ctx, a.Tenant, spec.Scope)
	if err != nil || Fingerprint(targets) != m.Scope[it.TestID] {
		return Result{}, "stale"
	}
	if ok, err := s.checkManifest(ctx, a, r, false); err != nil || !ok {
		return Result{}, "stale"
	}
	if err := s.validateSpec(ctx, a, &spec); err != nil {
		return Result{}, "needs_relabel"
	}
	plan := Plan{Query: spec.Question, Profile: r.Profile, Effective: f.Effective[it.TestID], Targets: targets}
	var result Result
	switch r.Mode {
	case "retrieval":
		probe, e := s.run(ctx, a, plan)
		err = e
		if err == nil {
			result = evaluate(spec, probe, metrics.K)
		}
	case "quick_answer":
		result, err = s.runAnswer(ctx, a, spec, plan, f, metrics.K)
	case "index":
		result, err = s.runIndex(ctx, a, spec, plan, f, metrics.K, it)
	default:
		return Result{}, "unsupported_context"
	}
	if ctx.Err() != nil {
		return Result{}, "timeout"
	}
	switch err {
	case nil:
	case ErrMissing, ErrDenied:
		return Result{}, "denied"
	case ErrStale:
		return Result{}, "needs_relabel"
	case ErrInvalid, ErrConflict:
		return Result{}, "unsupported_context"
	default:
		return Result{}, "unavailable"
	}
	if _, _, err := s.owner(ctx, r); err != nil {
		return Result{}, "denied"
	}
	if _, err := loadTest(s.deps.Store.DB(ctx), a, it.TestID, it.TestRev); err != nil {
		return Result{}, "revoked"
	}
	if result.Tool != nil {
		plan.Effective.ResolvedMode = result.Tool.Mode
	}
	result.Config = f.executionHash(plan.Effective)
	result.Scope = m.Scope[it.TestID]
	result.Elapsed = time.Since(started).Milliseconds()
	if len(data(result)) > 256<<10 {
		return Result{}, "result_too_large"
	}
	return result, ""
}
