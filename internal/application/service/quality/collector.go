package quality

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// Sampling selects disabled, summary or sampled detail capture.
type Sampling struct {
	Mode string `json:"mode"`
}

// Sampling returns the tenant setting, defaulting to off.
func (s *Service) Sampling(ctx context.Context, a Actor) (repo.Setting, error) {
	if !FeaturesFor(a.Tenant).Studio {
		return repo.Setting{}, ErrMissing
	}
	var r repo.Setting
	err := repo.ByID(s.deps.Store.DB(ctx), a.Tenant, "sampling").Take(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return repo.Setting{Mode: "off"}, nil
	}
	return r, err
}

// SetSampling persists the new mode and refreshes the local cache.
func (s *Service) SetSampling(ctx context.Context, a Actor, w Write, opt Sampling) (Receipt, error) {
	if !FeaturesFor(a.Tenant).Studio {
		return Receipt{}, ErrMissing
	}
	if !allowed(opt.Mode, "off", "summary", "sampled") || opt.Mode != "off" && len(TraceKey(a.Tenant)) == 0 {
		return Receipt{}, ErrInvalid
	}
	out, err := s.write(ctx, a, w, "sampling", "sampling", opt, func(tx *gorm.DB) (Receipt, error) {
		row := repo.Setting{Row: repo.Row{TenantID: a.Tenant, ID: "sampling", Version: w.Version}, Mode: opt.Mode}
		if w.Version == 0 {
			row.Version = 1
			db := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
			if db.Error != nil {
				return Receipt{}, db.Error
			}
			if db.RowsAffected != 1 {
				return Receipt{}, ErrStale
			}
		} else if err := cas(tx, &row, row.Row, map[string]any{"mode": opt.Mode}); err != nil {
			return Receipt{}, err
		}
		return Receipt{"sampling", w.Version + 1}, nil
	})
	if err == nil {
		s.deps.Collector.refresh(ctx)
	}
	return out, err
}

// Collector buffers bounded online snapshots without making chat wait for storage.
type Collector struct {
	store      *repo.Store
	window     traceWindow
	modes      atomic.Pointer[map[uint64]string]
	q          chan batch
	queued     atomic.Int64
	dropped    atomic.Uint64
	stop, done chan struct{}
}
type batch struct {
	stored, capped bool
	row            repo.Trace
	calls          []repo.TraceDetail
	bytes          int64
}

// Capture saves the input identities before in-place merging.
type Capture struct {
	collector *Collector
	recorder  *trace.Recorder
	row       repo.Trace
	failed    atomic.Bool
}

// NewCollector creates a bounded, initially inactive collector.
func NewCollector(store *repo.Store) *Collector {
	return &Collector{store: store, q: make(chan batch, 128), stop: make(chan struct{}), done: make(chan struct{})}
}

func (c *Collector) refresh(ctx context.Context) {
	var all []repo.Setting
	modes := map[uint64]string{}
	if err := c.store.DB(ctx).Where("id=? AND mode <> ?", "sampling", "off").Find(&all).Error; err == nil {
		for _, r := range all {
			if FeaturesFor(r.TenantID).Studio {
				modes[r.TenantID] = r.Mode
			}
		}
	}
	c.modes.Store(&modes)
}

// Start refreshes settings and drains the queue in the background.
func (c *Collector) Start() { go c.loop() }

// Close allows a bounded time for the pending writes to finish.
func (c *Collector) Close() error {
	close(c.stop)
	select {
	case <-c.done:
		return nil
	case <-time.After(3 * time.Second):
		return errors.New("quality collector shutdown timed out")
	}
}

// Dropped returns the process-local count of lost captures.
func (c *Collector) Dropped() uint64 { return c.dropped.Load() }

// Begin performs no I/O. The original authenticated principal must match
// this turn's actual session. Never use the effective owner of a shared agent.
func (c *Collector) Begin(
	ctx, origin context.Context,
	s *types.Session,
	message, query string,
	agent bool,
) (context.Context, *Capture) {
	if c == nil || s == nil || message == "" || c.modes.Load() == nil || types.PrivateEvaluation(ctx) {
		return ctx, nil
	}
	mode := (*c.modes.Load())[s.TenantID]
	if !allowed(mode, "summary", "sampled") {
		return ctx, nil
	}
	p, ok := types.PrincipalFromContext(origin)
	tid, _ := types.TenantIDFromContext(origin)
	if !ok || p.Type != types.PrincipalWebUser || p.ID == "" || p.ID != s.UserID ||
		p.ActingVia != "" || tid != s.TenantID ||
		types.PrincipalAuthSourceFromContext(origin) != types.AuthSourceWeb ||
		types.SessionRequiresAdminConsoleRead(s, "") ||
		s.Kind != "" {
		return ctx, nil
	}
	key := TraceKey(tid)
	if len(key) == 0 {
		return ctx, nil
	}
	a := Actor{Tenant: tid, User: p.ID}
	row := repo.Trace{Row: repo.NewRow(tid), SessionID: s.ID, MessageID: message, Source: "web", ActorKey: a.key()}
	hash := sha256.Sum256([]byte(a.key() + "\x00" + s.ID))
	detail := mode == "sampled" && binary.BigEndian.Uint32(hash[:4])%100 < 5
	ctx, r := trace.Start(ctx, key, detail, false)
	if !agent {
		ctx = trace.Begin(ctx, retrieval.Quick, query)
	}
	return ctx, &Capture{collector: c, recorder: r, row: row}
}

// Fail marks the turn failed even if the stream closes normally.
func (h *Capture) Fail() {
	if h != nil {
		h.failed.Store(true)
	}
}

// Both sides of a suspension know the prompt even on different replicas.
// Never substitute the most recently flushed segment for a missing parent.
func (h *Capture) suspensionID(prompt string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(Fingerprint([]any{
		h.row.TenantID, h.row.ActorKey, h.row.SessionID, h.row.MessageID, prompt,
	}))).String()
}

// Resume binds this segment to the exact prompt that started it, before capture is published.
func (h *Capture) Resume(prompt string) {
	if h != nil {
		h.row.ParentTraceID = h.suspensionID(prompt)
	}
}

// Suspend assigns a stable identity to a pending segment.
func (h *Capture) Suspend(prompt string) { h.finish("suspended", prompt) }

// Finish seals once, applies privacy rules and enqueues without blocking.
func (h *Capture) Finish(status string) { h.finish(status, "") }

func (h *Capture) finish(status, prompt string) {
	if h == nil {
		return
	}
	snap, ok := h.recorder.Seal()
	if !ok {
		return
	}
	b := batch{row: h.row}
	if prompt != "" {
		b.row.ID = h.suspensionID(prompt)
	}
	if h.failed.Load() {
		status = "failed"
	}
	now := time.Now().UTC()
	b.row.Status = status
	b.row.ExpiresAt = now.Add(7 * day)
	b.row.Coverage = snap.Coverage
	b.row.KBID = snap.SingleKB
	if snap.Personalized || snap.SingleKB == "" {
		// A private branch or cross-owner search invalidates the entire projection.
		snap = trace.Snapshot{Schema: trace.SchemaVersion, Coverage: "redacted", Duration: snap.Duration}
		b.row.Coverage = "redacted"
		b.row.KBID = ""
	}
	summary := snap.Summary()
	raw := data(summary)
	for len(raw) > 2048 {
		// Preserve call/scope identity ahead of stage totals.
		summary.Truncated = true
		longest := -1
		for i, call := range summary.Calls {
			if len(call.Stages) > 0 && (longest < 0 || len(call.Stages) > len(summary.Calls[longest].Stages)) {
				longest = i
			}
		}
		if longest < 0 {
			summary.Calls = nil
		} else {
			stages := summary.Calls[longest].Stages
			// Keep the beginning and the final decision, trimming the middle first.
			if len(stages) > 2 {
				stages = append(stages[:len(stages)/2], stages[len(stages)-1])
			} else {
				stages = stages[:len(stages)-1]
			}
			summary.Calls[longest].Stages = stages
		}
		raw = data(summary)
	}
	b.row.Summary = raw
	b.bytes = int64(len(raw))
	if snap.Coverage == "detail" {
		for _, call := range snap.Calls {
			payload := data(call)
			b.calls = append(
				b.calls,
				repo.TraceDetail{
					Row:           repo.NewRow(b.row.TenantID),
					TraceID:       b.row.ID,
					InvocationID:  call.ID,
					SchemaVersion: snap.Schema,
					Payload:       payload,
					ExpiresAt:     now.Add(day),
				},
			)
			b.bytes += int64(len(payload))
		}
	}
	c := h.collector
	if c.queued.Add(b.bytes) <= 8<<20 {
		select {
		case c.q <- b:
			return
		default:
		}
	}
	c.queued.Add(-b.bytes)
	c.dropped.Add(1)
}

func (c *Collector) loop() {
	defer close(c.done)
	defer c.emit()
	refresh := time.NewTicker(30 * time.Second)
	sweep := time.NewTicker(5 * time.Minute)
	defer refresh.Stop()
	defer sweep.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	c.refresh(ctx)
	cancel()
	for {
		select {
		case <-c.stop:
			limit, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			for len(c.q) > 0 && limit.Err() == nil {
				c.flush(limit, <-c.q)
			}
			return
		case b := <-c.q:
			c.flush(context.Background(), b)
		case <-refresh.C:
			c.emit()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			c.refresh(ctx)
			cancel()
		case <-sweep.C:
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = sweepExpired(c.store.DB(ctx), time.Now().UTC())
			cancel()
		}
	}
}

func (c *Collector) flush(parent context.Context, b batch) {
	values := []batch{b}
	for len(values) < 8 && len(c.q) > 0 {
		values = append(values, <-c.q)
	}
	for _, v := range values {
		c.queued.Add(-v.bytes)
	}
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	start := time.Now()
	err := c.store.DB(ctx).Transaction(func(tx *gorm.DB) error {
		for i := range values {
			if err := persistTrace(tx, &values[i]); err != nil {
				return err
			}
		}
		return nil
	})
	c.window.flushes++
	c.window.duration += time.Since(start)
	if err != nil {
		c.window.failed += uint64(len(values))
		c.dropped.Add(uint64(len(values)))
		return
	}
	for _, v := range values {
		switch {
		case v.stored:
			c.window.observe(v)
		case v.capped:
			c.dropped.Add(1)
			c.window.capped++
		default:
			c.window.excluded++
		}
	}
}

func persistTrace(tx *gorm.DB, b *batch) error {
	r := b.row
	t := r.TenantID
	// Lock against concurrent withdrawal and serialize the per-tenant cap.
	var cfg repo.Setting
	if err := repo.ByID(tx.Clauses(clause.Locking{Strength: "UPDATE"}), t, "sampling").Take(&cfg).Error; err != nil {
		return err
	}
	if !FeaturesFor(t).Studio || cfg.Mode == "off" {
		return nil
	}
	var owner types.Session
	q := webAnswers(tx, t)
	if r.Status == "suspended" {
		q = webTurns(tx, t).Where("m.run_state=?", types.MessageRunStateAwaitingInput)
	}
	if err := q.Select("s.user_id,s.description").
		Where("s.id=? AND m.id=?", r.SessionID, r.MessageID).
		Scan(&owner).
		Error; err != nil {
		return err
	}
	actor := Actor{Tenant: t, User: owner.UserID}
	if actor.User == "" || actor.key() != r.ActorKey || types.SessionRequiresAdminConsoleRead(&owner, "") {
		return nil
	}
	var n int64
	if err := feedbackRows(
		tx,
		actor,
		r.SessionID,
	).Model(&repo.Feedback{}).
		Where("message_id=?", r.MessageID).
		Count(&n).
		Error; err != nil ||
		n > 0 {
		return err
	}
	if err := repo.Scoped(tx.Model(&repo.Trace{}), t).Count(&n).Error; err != nil || n >= 70000 {
		b.capped = n >= 70000
		return err
	}
	if len(b.calls) > 0 {
		if err := repo.Scoped(tx.Model(&repo.TraceDetail{}), t).Count(&n).Error; err != nil {
			return err
		}
		if cfg.Mode != "sampled" || int(n)+len(b.calls) > 500 {
			b.calls = nil
			b.bytes = int64(len(r.Summary))
			r.Coverage = "summary"
		}
	}
	var prev []repo.Trace
	if err := repo.Scoped(tx, t).
		Where("message_id=? AND session_id=? AND actor_key=?", r.MessageID, r.SessionID, r.ActorKey).
		Order("created_at DESC, id DESC").
		Limit(1).
		Find(&prev).
		Error; err != nil {
		return err
	}
	if r.ParentTraceID == "" && len(prev) > 0 {
		r.ParentTraceID = prev[0].ID
	}
	b.stored = true
	if err := tx.Create(&r).Error; err != nil {
		return err
	}
	if len(b.calls) > 0 {
		return tx.Create(&b.calls).Error
	}
	return nil
}
