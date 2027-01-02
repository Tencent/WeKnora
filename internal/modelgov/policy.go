// Package modelgov governs configured model calls at the model service boundary.
// Each provider attempt, including a transport retry, reserves its own budget.
package modelgov

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	// ErrConflict indicates that another writer has updated the policy.
	ErrConflict = errors.New("model policy changed, reload before saving")
	// ErrInvalid indicates an unsupported policy or report filter.
	ErrInvalid = errors.New("invalid model policy")
	// ErrBudget blocks a new reservation that would exceed a limit.
	ErrBudget = errors.New("model budget exceeded")
	// ErrUnpriced blocks a monetary reservation without an applicable price.
	ErrUnpriced = errors.New("model price unavailable for enforced budget")
	// ErrCircuit indicates that the selected endpoint is cooling down.
	ErrCircuit = errors.New("model circuit open")
)

const (
	// ErrorCodeBudgetExceeded is the structured error code for workspace budget rejections.
	ErrorCodeBudgetExceeded = "MODEL_BUDGET_EXCEEDED"
	// ErrorCodeUnpriced is the structured error code for unpriced model rejections.
	ErrorCodeUnpriced = "MODEL_UNPRICED"
)

// ClassifyUserError maps budget and unpriced errors to structured user-facing codes and messages.
func ClassifyUserError(err error) (code string, message string, ok bool) {
	switch {
	case errors.Is(err, ErrBudget):
		return ErrorCodeBudgetExceeded, "Workspace model budget exceeded", true
	case errors.Is(err, ErrUnpriced):
		return ErrorCodeUnpriced, "Model pricing is not configured", true
	default:
		return "", "", false
	}
}

// Service owns the workspace policy, metering ledger and failover state.
type Service struct {
	db   *gorm.DB
	repo interfaces.ModelRepository
	now  func() time.Time
}

// New connects model governance to the application database and model repository.
func New(db *gorm.DB, repo interfaces.ModelRepository) *Service {
	return &Service{db: db, repo: repo, now: time.Now}
}

// Budget expresses a call or token count, or integer millionths of the given currency.
type Budget struct {
	Scope       string `json:"scope"`
	Target      string `json:"target"`
	Period      string `json:"period"`
	Metric      string `json:"metric"`
	Limit       int64  `json:"limit"`
	WarnPercent int    `json:"warn_percent"`
	Block       bool   `json:"block"`
}

// Price uses currency units per million tokens or per call (flat-rate services).
type Price struct {
	Currency   string  `json:"currency"`
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`
	PerCall    float64 `json:"per_call"`
}

// Route lists eligible chat backups and the timeouts in seconds.
type Route struct {
	Primary   string   `json:"primary"`
	Backups   []string `json:"backups"`
	Threshold int      `json:"threshold"`
	Cooldown  int      `json:"cooldown"`
	Timeout   int      `json:"timeout"`
}

// Policy stores an entire workspace configuration under a single revision.
type Policy struct {
	TenantID uint64           `json:"tenant_id"`
	Revision int64            `json:"revision"`
	Budgets  []Budget         `json:"budgets"`
	Prices   map[string]Price `json:"prices"`
	Routes   []Route          `json:"routes"`
}

type policyRow struct {
	TenantID uint64 `gorm:"primaryKey;autoIncrement:false"`
	Revision int64
	Document string
}

func (policyRow) TableName() string { return "model_governance" }

func (s *Service) validate(ctx context.Context, p Policy) error {
	if p.TenantID == 0 || p.Revision < 0 || len(p.Budgets) > 128 || len(p.Routes) > 64 || len(p.Prices) > 256 {
		return ErrInvalid
	}
	for _, b := range p.Budgets {
		_, supported := dimensions(Event{})[b.Scope]
		if !supported || (b.Scope == "tenant") != (b.Target == "") || len(b.Target) > 2048 ||
			strings.TrimSpace(b.Target) != b.Target || strings.ContainsRune(b.Target, 0) ||
			(b.Period != "day" && b.Period != "month") ||
			(b.Metric != "calls" && b.Metric != "tokens" && b.Metric != "USD" && b.Metric != "CNY") ||
			b.Limit < 1 || b.Limit > 9007199254740991 || b.WarnPercent < 1 || b.WarnPercent > 100 {
			return fmt.Errorf("%w: check scope, target, period, metric and limit", ErrInvalid)
		}
	}
	// Verify existence and tenant access at save time. Re-resolve on failover
	// as a configured target may subsequently be removed or deactivated.
	if len(p.Prices)+len(p.Routes) == 0 {
		return nil
	}
	rows, err := s.repo.List(ctx, p.TenantID, "", "")
	if err != nil {
		return err
	}
	active := map[string]types.ModelType{}
	for _, m := range rows {
		if m.Status == types.ModelStatusActive {
			active[m.ID] = m.Type
		}
	}
	for id, r := range p.Prices {
		if active[id] == "" || (r.Currency != "USD" && r.Currency != "CNY") {
			return ErrInvalid
		}
		for _, v := range []float64{r.Input, r.Output, r.CacheRead, r.CacheWrite, r.PerCall} {
			if v < 0 || v > 1e6 || math.IsNaN(v) {
				return ErrInvalid
			}
		}
		if r.PerCall > 0 && (r.Input+r.Output+r.CacheWrite+r.CacheRead) > 0 {
			return ErrInvalid
		}
		if active[id] == types.ModelTypeASR && r.PerCall == 0 {
			return ErrInvalid
		}
	}
	seen := map[string]bool{}
	for _, r := range p.Routes {
		if seen[r.Primary] || len(r.Backups) == 0 || len(r.Backups) > 5 ||
			r.Threshold < 1 || r.Threshold > 100 || r.Cooldown < 1 || r.Cooldown > 86400 ||
			r.Timeout < 1 || r.Timeout > 600 {
			return ErrInvalid
		}
		seen[r.Primary] = true
		local := map[string]bool{}
		for _, id := range append([]string{r.Primary}, r.Backups...) {
			if local[id] || active[id] != types.ModelTypeKnowledgeQA {
				return fmt.Errorf("%w: select distinct active chat models in this workspace", ErrInvalid)
			}
			local[id] = true
		}
	}
	return nil
}

// Save validates the models and atomically replaces the supplied revision.
func (s *Service) Save(ctx context.Context, p Policy) (Policy, error) {
	if err := s.validate(ctx, p); err != nil {
		return Policy{}, err
	}
	if p.Budgets == nil {
		p.Budgets = []Budget{}
	}
	if p.Prices == nil {
		p.Prices = map[string]Price{}
	}
	if p.Routes == nil {
		p.Routes = []Route{}
	}
	p.Revision++
	data, err := json.Marshal(p)
	if err != nil {
		return Policy{}, ErrInvalid
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prev, err := readPolicy(tx, p.TenantID, true)
		if err != nil {
			return err
		}
		if prev.Revision != p.Revision-1 {
			return ErrConflict
		}
		return tx.Model(&policyRow{}).Where("tenant_id = ?", p.TenantID).
			Updates(map[string]any{"revision": p.Revision, "document": string(data)}).Error
	})
	return p, err
}

// The initial INSERT acquires SQLite's writer lock before any reads. On PG
// SELECT FOR UPDATE serializes policy changes, admission and settlement per
// workspace. Never hold a transaction while calling the provider.
func readPolicy(db *gorm.DB, tenant uint64, lock bool) (Policy, error) {
	p := Policy{TenantID: tenant, Budgets: []Budget{}, Routes: []Route{}, Prices: map[string]Price{}}
	if lock {
		seed := policyRow{TenantID: tenant, Document: "{}"}
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&seed).Error; err != nil {
			return p, err
		}
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var row policyRow
	res := db.Where("tenant_id = ?", tenant).Limit(1).Find(&row)
	if res.Error != nil || res.RowsAffected == 0 {
		return p, res.Error
	}
	if err := json.Unmarshal([]byte(row.Document), &p); err != nil {
		return p, err
	}
	p.Revision, p.TenantID = row.Revision, tenant
	return p, nil
}

// Policy reads the effective configuration, defaulting to no restrictions.
func (s *Service) Policy(ctx context.Context, tenant uint64) (Policy, error) {
	return readPolicy(s.db.WithContext(ctx), tenant, false)
}
