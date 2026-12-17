package modelgov

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// Totals summarizes one group and currency without converting exchange rates.
type Totals struct {
	Key          string `json:"key"`
	Currency     string `json:"currency"`
	Calls        int64  `json:"calls"`
	Failed       int64  `json:"failed"`
	Blocked      int64  `json:"blocked"`
	Pending      int64  `json:"pending"`
	Fallbacks    int64  `json:"fallbacks"`
	Estimated    int64  `json:"estimated"`
	Unknown      int64  `json:"unknown"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	CacheRead    int64  `json:"cache_read"`
	CacheWrite   int64  `json:"cache_write"`
	AudioMS      int64  `json:"audio_ms" gorm:"column:audio_ms"`
	CostMicros   int64  `json:"cost_micros"`
}

// Balance includes current reservations when determining budget warnings.
type Balance struct {
	Budget
	Used  int64 `json:"used"`
	Alert bool  `json:"alert"`
}

// Report contains grouped activity and, for a single workspace, recent attempts.
type Report struct {
	TenantID uint64    `json:"tenant_id"`
	From     string    `json:"from"`
	Until    string    `json:"until"`
	Groups   []Totals  `json:"groups"`
	Daily    []Totals  `json:"daily"`
	Recent   []Event   `json:"recent"`
	Balances []Balance `json:"balances"`
	Circuits []Circuit `json:"circuits"`
}

// Filter selects a half-open UTC date range and optional model and grouping.
type Filter struct {
	From  string `form:"from"`
	Until string `form:"until"`
	Group string `form:"group"`
	Model string `form:"model"`
}

var groupColumns = map[string]string{
	"model": "model_id", "source": "source", "purpose": "purpose", "principal": "principal", "agent": "agent_id",
	"kb": "kb_id", "provider": "provider", "task": "task_id", "automation": "automation_id", "channel": "channel_id",
	"data_source": "data_source_id", "document": "document_id", "session": "session_id", "api_key": "api_key_id",
	"kind": "kind", "reason": "reason",
}

const aggregates = `,currency,
 SUM(CASE WHEN status <> 'blocked' THEN 1 ELSE 0 END) AS calls,
 SUM(CASE WHEN status IN ('failed','cancelled') THEN 1 ELSE 0 END) AS failed,
 SUM(CASE WHEN status='blocked' THEN 1 ELSE 0 END) AS blocked,
 SUM(CASE WHEN status='pending' THEN 1 ELSE 0 END) AS pending,
 SUM(CASE WHEN primary_id<>model_id AND status<>'blocked' THEN 1 ELSE 0 END) AS fallbacks,
 SUM(CASE WHEN quality='estimated' THEN 1 ELSE 0 END) AS estimated,
 SUM(CASE WHEN quality='unknown' AND status NOT IN ('blocked','pending') THEN 1 ELSE 0 END) AS unknown,
 SUM(input_tokens) AS input_tokens, SUM(output_tokens) AS output_tokens, SUM(total_tokens) AS total_tokens,
 SUM(cache_read) AS cache_read, SUM(cache_write) AS cache_write,
 SUM(audio_ms) AS audio_ms, SUM(cost_micros) AS cost_micros`

func summarize(q *gorm.DB, column string) ([]Totals, error) {
	var rows []Totals
	err := q.Select("CAST(" + column + " AS TEXT) AS key" + aggregates).Group(column + ",currency").
		Order("calls DESC, key, currency").Limit(500).Scan(&rows).Error
	return rows, err
}

func (s *Service) report(ctx context.Context, tenant uint64, f Filter, platform bool) (Report, error) {
	r := Report{TenantID: tenant, From: f.From, Until: f.Until}
	today := s.now().UTC()
	if r.Until == "" {
		r.Until = today.AddDate(0, 0, 1).Format(time.DateOnly)
	}
	end, err := time.Parse(time.DateOnly, r.Until)
	if err != nil {
		return r, ErrInvalid
	}
	if r.From == "" {
		r.From = end.AddDate(0, 0, -30).Format(time.DateOnly)
	}
	start, err := time.Parse(time.DateOnly, r.From)
	if err != nil || !start.Before(end) || end.Sub(start) > 93*24*time.Hour {
		return r, ErrInvalid
	}
	if f.Group == "" {
		f.Group = "model"
	}
	col := groupColumns[f.Group]
	db := s.db.WithContext(ctx)
	q := db.Model(&Event{}).Where("day >= ? AND day < ?", r.From, r.Until)
	if platform {
		col = "tenant_id"
	} else if tenant > 0 && col != "" {
		q = q.Where("tenant_id = ?", tenant)
		if f.Model != "" {
			q = q.Where("model_id = ?", f.Model)
		}
	} else {
		return r, ErrInvalid
	}
	q = q.Session(&gorm.Session{})
	if r.Daily, err = summarize(q, "day"); err != nil {
		return r, err
	}
	if r.Groups, err = summarize(q, col); err != nil || platform {
		return r, err
	}
	if err = q.Order("started_ms DESC, attempt DESC").Limit(100).Find(&r.Recent).Error; err != nil {
		return r, err
	}
	policy, err := readPolicy(db, tenant, false)
	if err != nil {
		return r, err
	}
	for _, b := range policy.Budgets {
		used, err := b.spent(db, tenant, today.Format(time.DateOnly))
		if err != nil {
			return r, fmt.Errorf("budget balance: %w", err)
		}
		r.Balances = append(r.Balances, Balance{b, used, float64(used)*100 >= float64(b.Limit)*float64(b.WarnPercent)})
	}
	err = db.Where("tenant_id = ? AND until_ms > ?", tenant, today.UnixMilli()).Find(&r.Circuits).Error
	return r, err
}

// Usage summarizes model attempts within one workspace.
func (s *Service) Usage(ctx context.Context, tenant uint64, f Filter) (Report, error) {
	return s.report(ctx, tenant, f, false)
}

// Platform returns workspace totals without access to individual events.
func (s *Service) Platform(ctx context.Context, f Filter) (Report, error) {
	return s.report(ctx, 0, f, true)
}
