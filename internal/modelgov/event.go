package modelgov

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
)

// Event contains no prompts, response bodies, connection parameters or raw
// errors. The call ID ties all failover attempts together; ID settles once.
type Event struct {
	ID                  string `json:"id" gorm:"primaryKey"`
	TenantID            uint64 `json:"tenant_id"`
	CallID              string `json:"call_id"`
	StartedMS           int64  `json:"started_ms" gorm:"column:started_ms"`
	Day                 string `json:"day"`
	DurationMS          int64  `json:"duration_ms" gorm:"column:duration_ms"`
	ModelID             string `json:"model_id"`
	PrimaryID           string `json:"primary_id"`
	ModelName           string `json:"model_name"`
	Provider            string `json:"provider"`
	Kind                string `json:"kind"`
	Attempt             int    `json:"attempt"`
	TriggerReason       string `json:"trigger_reason"`
	Status              string `json:"status"`
	Reason              string `json:"reason"`
	types.ModelActivity `gorm:"embedded"`
	Purpose             string `json:"purpose"`
	Principal           string `json:"principal"`
	APIKeyID            string `json:"api_key_id"`
	SessionID           string `json:"session_id"`
	Quality             string `json:"quality"`
	InputTokens         int64  `json:"input_tokens"`
	OutputTokens        int64  `json:"output_tokens"`
	TotalTokens         int64  `json:"total_tokens"`
	CacheRead           int64  `json:"cache_read"`
	CacheWrite          int64  `json:"cache_write"`
	AudioMS             int64  `json:"audio_ms" gorm:"column:audio_ms"`
	CostMicros          int64  `json:"cost_micros"`
	Currency            string `json:"currency"`
	Price               string `json:"-"`
	ReservedTokens      int64  `json:"reserved_tokens"`
	ReservedMicros      int64  `json:"reserved_micros"`
}

// TableName binds Event to the append-only attempt history.
func (Event) TableName() string { return "model_usage_events" }

func dimensions(e Event) map[string]string {
	return map[string]string{
		"tenant": "", "source": e.Source, "model": e.ModelID, "principal": e.Principal, "api_key": e.APIKeyID,
		"agent": e.AgentID, "kb": e.KBID, "channel": e.ChannelID, "automation": e.AutomationID,
		"data_source": e.DataSourceID, "task": e.TaskID, "purpose": e.Purpose, "kind": e.Kind,
	}
}

type target struct {
	tenant                   uint64
	id, name, provider, kind string
	rate                     Price
	vision, shared, fixed    bool
	replayKey                string
	window, maxOutput        int
}

func describe(tenant uint64, m *types.Model, kind string) target {
	t := target{
		tenant: tenant, id: m.ID, name: m.Name, provider: m.Parameters.Provider, kind: kind,
		vision: m.Parameters.SupportsVision,
	}
	// Model IDs survive in-place edits. Bind signed continuations to the
	// issuer's destination without persisting the URL or credentials.
	if kind == "chat" {
		identity, _ := json.Marshal([]any{tenant, m.ID, m.Name, m.Source, m.Parameters.Provider, m.Parameters.BaseURL})
		digest := sha256.Sum256(identity)
		t.replayKey = hex.EncodeToString(digest[:]) + ":" + m.ID
	}
	t.window, t.maxOutput = m.Parameters.ContextWindow, m.Parameters.MaxOutputTokens
	if m.Source == types.ModelSourceLocal {
		t.provider = "local"
		return t
	}
	r, err := modelruntime.Resolve(modelruntime.Ref{
		Provider: t.provider, Model: m.Name, BaseURL: m.Parameters.BaseURL,
		ModelType: m.Type, Extra: m.Parameters.ExtraConfig, Override: m.Parameters.Spec,
	})
	if err != nil {
		return t
	}
	t.provider = r.Vendor.ID
	t.vision = t.vision || r.Spec.AcceptsImages()
	if t.window <= 0 {
		t.window = r.Spec.ContextWindow
	}
	if t.maxOutput <= 0 {
		t.maxOutput = r.Spec.MaxOutputTokens
	}
	if c := r.Spec.Cost; c != nil && (c.Input > 0 || c.Output > 0) && kind != "asr" {
		currency := strings.ToUpper(c.Currency)
		if currency == "" {
			currency = "USD"
		}
		t.rate = Price{
			Currency: currency, Input: c.Input, Output: c.Output, CacheRead: c.CacheRead, CacheWrite: c.CacheWrite,
		}
	}
	return t
}

func shared(ctx context.Context, tenant uint64) bool {
	activity := types.ModelActivityFromContext(ctx)
	if activity.Source == "shared" || (activity.Origin != nil && activity.Origin.TenantID != tenant) {
		return true
	}
	caller := types.CallerFromContext(ctx).TenantID
	session, _ := types.SessionTenantIDFromContext(ctx)
	execution, _ := types.TenantIDFromContext(ctx)
	return (caller != 0 && caller != tenant) || (session != 0 && session != tenant) ||
		(execution != 0 && execution != tenant)
}

func (t target) event(ctx context.Context, now time.Time) Event {
	id := uuid.NewString()
	e := Event{
		ID: id, CallID: id, TenantID: t.tenant, StartedMS: now.UnixMilli(), Day: now.UTC().Format(time.DateOnly),
		ModelID: t.id, PrimaryID: t.id, ModelName: t.name, Provider: t.provider, Kind: t.kind, Attempt: 1,
		Status: "pending", Quality: "unknown",
	}
	e.Purpose, _ = types.LLMCallMetadataFromContext(ctx)
	// Do not leak a borrowing workspace's session or principal via a shared resource.
	if t.shared || shared(ctx, t.tenant) {
		e.Source = "shared"
		// A verified resource identifier stays with its owner even when
		// the request came from another workspace.
		if a := types.ModelActivityFromContext(ctx); a.KBOwner == t.tenant && t.tenant > 0 {
			e.KBID = a.KBID
		}
		return e
	}
	e.ModelActivity = types.ModelActivityFromContext(ctx)
	e.KBOwner = 0
	e.SessionID, _ = types.SessionIDFromContext(ctx)
	if p, ok := types.PrincipalFromContext(ctx); ok {
		e.Principal = p.StorageID()
		if strings.HasPrefix(p.ActingVia, "automation:") {
			e.AutomationID = strings.TrimPrefix(p.ActingVia, "automation:")
			e.Source = "automation"
		}
	}
	if k := types.TaskInitiatorFromContext(ctx).APIKeyID; k != 0 {
		e.APIKeyID = strconv.FormatUint(k, 10)
	}
	if origin := e.Origin; origin != nil {
		e.Origin = nil
		e.Principal, e.SessionID = origin.Principal, origin.SessionID
		if origin.APIKeyID != 0 {
			e.APIKeyID = strconv.FormatUint(origin.APIKeyID, 10)
		}
	}
	if e.Source == "" {
		switch {
		case strings.HasPrefix(e.Purpose, "wiki_"):
			e.Source = "wiki"
		case types.IsBackgroundTask(ctx):
			e.Source = "ingestion"
		case e.APIKeyID != "":
			e.Source = "api"
		case e.SessionID != "":
			e.Source = "chat"
		default:
			e.Source = "other"
		}
	}
	return e
}

type usage struct {
	input, output, total, read, write int64
	audioMS                           int64
	quality                           string
}

func reported(u types.TokenUsage) usage {
	// Clamp malformed counters and never add cache subsets to prompt totals.
	limit := int(1<<31 - 1)
	in, out := int64(min(limit, max(0, u.PromptTokens))), int64(min(limit, max(0, u.CompletionTokens)))
	read := min(in, int64(max(0, u.CacheReadTokens, u.CachedTokens)))
	write := min(in-read, int64(max(0, u.CacheWriteTokens)))
	total := max(in+out, int64(min(limit, u.TotalTokens)))
	if total == 0 {
		return usage{}
	}
	return usage{input: in, output: out, total: total, read: read, write: write, quality: "reported"}
}

func estimate(input, output int) usage {
	return usage{input: int64(input), output: int64(output), total: int64(input) + int64(output), quality: "estimated"}
}

func (p Price) cost(u usage, reserve bool) int64 {
	if p.PerCall > 0 {
		return int64(math.Ceil(p.PerCall * 1e6))
	}
	in, read, write := p.Input, p.CacheRead, p.CacheWrite
	if read == 0 {
		read = in
	}
	if write == 0 {
		write = in
	}
	if reserve {
		in = max(in, read, write)
	}
	bill := float64(u.input-u.read-u.write)*in + float64(u.read)*read + float64(u.write)*write +
		float64(u.output)*p.Output + float64(u.total-u.input-u.output)*max(in, p.Output)
	return int64(math.Ceil(bill))
}

func (e *Event) reserve(rate Price, u usage) {
	e.Currency = rate.Currency
	e.ReservedTokens = u.total
	e.ReservedMicros = rate.cost(u, true)
	b, _ := json.Marshal(rate)
	e.Price = string(b)
}
