package modelgov

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type counter struct {
	TenantID                     uint64
	Scope, Target, Day, Currency string
	Calls, Tokens, Micros        int64
}

func (counter) TableName() string { return "model_usage_days" }

func adjust(tx *gorm.DB, e Event, calls, tokens, micros int64) error {
	if calls == 0 && tokens == 0 && micros == 0 {
		return nil
	}
	rows := make([]counter, 0, 12)
	for scope, target := range dimensions(e) {
		if scope != "tenant" && target == "" {
			continue
		}
		rows = append(rows, counter{e.TenantID, scope, target, e.Day, e.Currency, calls, tokens, micros})
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "tenant_id"}, {Name: "scope"}, {Name: "target"}, {Name: "day"}, {Name: "currency"},
		},
		DoUpdates: clause.Assignments(map[string]any{
			"calls":  gorm.Expr("model_usage_days.calls + excluded.calls"),
			"tokens": gorm.Expr("model_usage_days.tokens + excluded.tokens"),
			"micros": gorm.Expr("model_usage_days.micros + excluded.micros"),
		}),
	}).Create(&rows).Error
}

func (b Budget) spent(db *gorm.DB, tenant uint64, day string) (int64, error) {
	start := day
	if b.Period == "month" {
		start = day[:8] + "01"
	}
	q := db.Model(&counter{}).Where("tenant_id = ? AND scope = ? AND target = ? AND day BETWEEN ? AND ?",
		tenant, b.Scope, b.Target, start, day)
	column := b.Metric
	if column != "calls" && column != "tokens" {
		q = q.Where("currency = ?", b.Metric)
		column = "micros"
	}
	var used int64
	err := q.Select("COALESCE(SUM(" + column + "),0)").Scan(&used).Error
	return used, err
}

func authorize(tx *gorm.DB, p Policy, e Event) error {
	if len(p.Budgets) == 0 {
		return nil
	}
	dims := dimensions(e)
	for _, b := range p.Budgets {
		if !b.Block || dims[b.Scope] != b.Target {
			continue
		}
		var amount int64
		switch b.Metric {
		case "tokens":
			if e.Kind == "asr" {
				continue
			}
			amount = e.ReservedTokens
		case "calls":
			amount = 1
		default:
			if e.Currency == "" {
				return ErrUnpriced
			}
			if e.Currency != b.Metric {
				continue
			}
			amount = e.ReservedMicros
		}
		used, err := b.spent(tx, e.TenantID, e.Day)
		if err != nil {
			return err
		}
		if used >= b.Limit || amount > b.Limit-used {
			return ErrBudget
		}
	}
	return nil
}

// Circuit persists consecutive transient failures and the next eligible UTC time.
type Circuit struct {
	TenantID uint64 `json:"-" gorm:"primaryKey;autoIncrement:false"`
	ModelID  string `json:"model_id" gorm:"primaryKey"`
	Failures int    `json:"failures"`
	UntilMS  int64  `json:"until_ms" gorm:"column:until_ms"`
	ProbeID  string `json:"-" gorm:"column:probe_id"`
}

// TableName binds Circuit to the shared breaker state.
func (Circuit) TableName() string { return "model_circuits" }

func circuit(tx *gorm.DB, e Event) (Circuit, error) {
	c := Circuit{TenantID: e.TenantID, ModelID: e.ModelID}
	err := tx.Where("tenant_id = ? AND model_id = ?", e.TenantID, e.ModelID).Limit(1).Find(&c).Error
	return c, err
}

type sequence struct {
	callID, primary, reason string
	revision                int64
	step, attempt           int
}

type ticket struct {
	target   target
	hold     usage
	service  *Service
	event    Event
	rate     Price
	route    Route
	revision int64
	// probe marks a call admitted as a half-open probe. It stays set after the
	// lease lapses so a long probe (e.g. a stream) still counts when it succeeds.
	probe bool
}

func (s *Service) begin(ctx context.Context, t target, reservation usage, seq sequence) (*ticket, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a := &ticket{target: t, hold: reservation, service: s, rate: t.rate, event: t.event(ctx, s.now())}
	e := &a.event
	if seq.primary != "" {
		e.PrimaryID, e.TriggerReason = seq.primary, seq.reason
	}
	if seq.attempt > 0 {
		e.CallID, e.Attempt = seq.callID, seq.attempt+1
	}
	var rejected error
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		p, err := readPolicy(tx, t.tenant, true)
		if err != nil {
			return err
		}
		a.revision = p.Revision
		if t.kind == "chat" && e.Source != "shared" && !t.fixed && !fixedModel(ctx) {
			for _, r := range p.Routes {
				if r.Primary == e.PrimaryID {
					a.route = r
					break
				}
			}
		}
		if seq.step > 0 && seq.primary != t.id && (p.Revision != seq.revision || len(a.route.Backups) < seq.step ||
			a.route.Backups[seq.step-1] != t.id) {
			return ErrConflict
		}
		if price, ok := p.Prices[t.id]; ok {
			a.rate = price
		}
		e.reserve(a.rate, reservation)
		var probe *Circuit
		if a.route.Threshold > 0 {
			c, err := circuit(tx, *e)
			if err != nil {
				return err
			}
			switch {
			case c.UntilMS > e.StartedMS:
				rejected = ErrCircuit
			case c.Failures >= a.route.Threshold:
				// Half-open: the policy row lock serializes admissions, so only
				// the first caller after the cooldown probes the model.
				probe = &c
			}
		}
		if rejected == nil {
			err = authorize(tx, p, *e)
			switch {
			case errors.Is(err, ErrBudget), errors.Is(err, ErrUnpriced):
				rejected = err
			case err != nil:
				return err
			}
		}
		if rejected == nil && probe != nil {
			// Hold the circuit open for one more cooldown as the probe's lease.
			// If the probing worker dies, the next caller after it probes again.
			probe.ProbeID, a.probe = e.ID, true
			probe.UntilMS = s.now().Add(time.Duration(a.route.Cooldown) * time.Second).UnixMilli()
			if err := tx.Save(probe).Error; err != nil {
				return err
			}
		}
		if rejected != nil {
			e.Status, e.Reason = "blocked", classify(rejected)
			e.ReservedMicros, e.ReservedTokens = 0, 0
		} else if err := adjust(tx, *e, 1, e.ReservedTokens, e.ReservedMicros); err != nil {
			return err
		}
		return tx.Create(e).Error
	})
	if err != nil {
		return nil, err
	}
	return a, rejected
}

// Receipt and counter adjustment are committed together. A late or duplicate
// finalizer cannot release another call's reservation. A crashed worker leaves
// its pending reservation visible and counted until the UTC window ends.
func (a *ticket) settle(ctx context.Context, u usage, callErr error) error {
	e := a.event
	now := a.service.now()
	e.DurationMS = max(0, now.UnixMilli()-e.StartedMS)
	e.Status, e.Reason = "success", classify(callErr)
	if callErr != nil {
		e.Status = "failed"
	}
	if e.Reason == "cancelled" {
		e.Status = "cancelled"
	}
	if u.quality != "" {
		e.Quality = u.quality
	}
	e.InputTokens, e.OutputTokens, e.TotalTokens = u.input, u.output, u.total
	e.CacheRead, e.CacheWrite, e.AudioMS = u.read, u.write, u.audioMS
	if u.quality != "" || (a.rate.PerCall > 0 && callErr == nil) {
		e.CostMicros = a.rate.cost(u, false)
	}
	// A transport failure or cancellation may still have incurred charges.
	// Preserve the hold separately from known usage, never label it as reported.
	tokens, micros := e.TotalTokens, e.CostMicros
	if e.Quality == "unknown" && e.Reason != "rate_limit" && e.Reason != "http" && e.Reason != "server" {
		tokens, micros = e.ReservedTokens, e.ReservedMicros
	}
	return a.service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := readPolicy(tx, e.TenantID, true); err != nil {
			return err
		}
		res := tx.Model(&Event{}).Where("tenant_id = ? AND id = ? AND status = 'pending'", e.TenantID, e.ID).
			Select("status", "reason", "duration_ms", "quality", "input_tokens", "output_tokens", "total_tokens",
				"cache_read", "cache_write", "cost_micros", "audio_ms").Updates(&e)
		if res.Error != nil || res.RowsAffected != 1 {
			return res.Error
		}
		if err := adjust(tx, e, 0, tokens-e.ReservedTokens, micros-e.ReservedMicros); err != nil {
			return err
		}
		if a.route.Threshold == 0 {
			return nil
		}
		// Serialize breaker updates across workers. Earlier in-flight successes
		// must not close a circuit opened after those calls were admitted,
		// but a half-open probe's success always closes it.
		c, err := circuit(tx, e)
		if err != nil {
			return err
		}
		leased := c.ProbeID != "" && c.ProbeID == e.ID
		switch {
		case callErr == nil && a.probe && c.ProbeID != "":
			// A probe whose lease was taken over (it outlived the cooldown) still
			// proves recovery while the circuit is half-open.
			return tx.Where("tenant_id = ? AND model_id = ?", e.TenantID, e.ModelID).Delete(&Circuit{}).Error
		case !leased && c.UntilMS > e.StartedMS:
			return nil
		case callErr != nil && !transient(e.Reason):
			if !leased {
				return nil
			}
			// An inconclusive probe (e.g. cancelled) releases its lease at once.
			c.ProbeID, c.UntilMS = "", now.UnixMilli()
			return tx.Save(&c).Error
		case callErr == nil:
			return tx.Where("tenant_id = ? AND model_id = ?", e.TenantID, e.ModelID).Delete(&Circuit{}).Error
		}
		c.Failures++
		c.ProbeID = ""
		if c.Failures >= a.route.Threshold {
			c.UntilMS = now.Add(time.Duration(a.route.Cooldown) * time.Second).UnixMilli()
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&c).Error
	})
}

func (a *ticket) finish(ctx context.Context, u usage, err error) {
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if failure := a.settle(persist, u, err); failure != nil {
		logger.Errorf(persist, "model usage settlement failed for %s: %v", a.event.ID, failure)
	}
}
