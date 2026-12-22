package types

import (
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

// KnowledgeUsageDaily is one day of usage counters for one document.
//
// The table answers "which documents are actually used, and which are dead
// weight". That question needs both halves of the picture, so two counters are
// kept rather than one:
//
//   - RetrieveRequests - a retrieval returned this document. Deduped per
//     request, so three chunks of the same document in one response count once.
//     This is the only signal for search that never becomes an answer: the
//     `/hybrid-search` and `/knowledge-search` APIs, MCP `retrieve`, and
//     agent-side lookup. Only retrievals that opt in via SearchParams.CountUsage
//     are counted, so internal recall stages (query expansion, FAQ TopK growth,
//     chat-history search) never inflate it.
//   - CitedAnswers - an answer's references included this document, i.e. the
//     document survived all the way into what the user was told. Deduped per
//     message. Recorded from the session answer-completion hook, so it covers
//     the chat/embed surfaces that complete a message. Channels that never run
//     that hook (MCP ask, IM, automation) can be backfilled from
//     messages.knowledge_references, which already stores the same references.
//
// A document can be retrieved constantly and cited never. Collapsing the two
// into a single "uses" counter would hide exactly the distinction the feature
// exists to surface.
// No index tags below: the indexes live in the migrations — the unique key
// (tenant_id, knowledge_base_id, knowledge_id, stat_date) that makes every
// bump an idempotent upsert, plus the two reporting indexes. Nothing calls
// AutoMigrate on this table, so repeating them as gorm tags would only make
// these lines longer without creating anything.
type KnowledgeUsageDaily struct {
	ID       string `json:"id"        gorm:"primaryKey;type:varchar(36)"`
	TenantID uint64 `json:"tenant_id" gorm:"not null"`

	KnowledgeBaseID string `json:"knowledge_base_id" gorm:"type:varchar(36);not null"`
	KnowledgeID     string `json:"knowledge_id"      gorm:"type:varchar(36);not null"`

	// StatDate is the day the counters belong to in the deployment's reporting
	// timezone, as YYYY-MM-DD, and both dialects store it as VARCHAR(10)/TEXT.
	// A PostgreSQL DATE column was rejected: it scans back as time.Time and
	// reaches Go as "2026-12-01T00:00:00Z", which breaks the documented wire
	// format.
	StatDate string `json:"stat_date" gorm:"type:varchar(10);not null"`
	// KnowledgeTitle is a snapshot. A deleted document keeps its counters and
	// still reads correctly in reports, which is the whole point of keeping
	// usage history separate from the document row.
	KnowledgeTitle string `json:"knowledge_title" gorm:"type:varchar(512);not null;default:''"`

	RetrieveRequests  int `json:"retrieve_requests"   gorm:"not null;default:0"`
	RetrieveChunkHits int `json:"retrieve_chunk_hits" gorm:"not null;default:0"`
	CitedAnswers      int `json:"cited_answers"       gorm:"not null;default:0"`
	CitedChunks       int `json:"cited_chunks"        gorm:"not null;default:0"`

	// ScoreSum / ScoreCount let the reader report an average similarity without
	// keeping every individual score.
	ScoreSum   float64 `json:"-" gorm:"not null;default:0"`
	ScoreCount int     `json:"-" gorm:"not null;default:0"`

	FirstUsedAt *time.Time `json:"first_used_at" gorm:"column:first_used_at"`
	LastUsedAt  *time.Time `json:"last_used_at"  gorm:"column:last_used_at"`

	CreatedAt time.Time `json:"created_at" gorm:"not null;default:CURRENT_TIMESTAMP"`
	UpdatedAt time.Time `json:"updated_at" gorm:"not null;default:CURRENT_TIMESTAMP"`
}

// TableName pins the table name so the model does not depend on gorm's pluralizer.
func (KnowledgeUsageDaily) TableName() string { return "knowledge_usage_daily" }

// UsageStatDateLayout is the storage and wire format of StatDate.
const UsageStatDateLayout = "2006-01-02"

// NewKnowledgeUsageDaily returns a row with its primary key already set.
//
// The id is assigned here rather than by a column default because SQLite has no
// uuid_generate_v4() and both dialects share this struct.
func NewKnowledgeUsageDaily(
	tenantID uint64, kbID, knowledgeID, title string, statDate time.Time,
) *KnowledgeUsageDaily {
	return &KnowledgeUsageDaily{
		ID:              uuid.New().String(),
		TenantID:        tenantID,
		KnowledgeBaseID: kbID,
		KnowledgeID:     knowledgeID,
		StatDate:        statDate.Format(UsageStatDateLayout),
		KnowledgeTitle:  title,
	}
}

// EnvUsageTimezone optionally pins the timezone usage days are bucketed and
// reported in. Empty falls back to time.Local, which honors the process TZ
// (the production deployment sets TZ=Asia/Shanghai).
const EnvUsageTimezone = "WEKNORA_USAGE_TIMEZONE"

// UsageLocation returns the deployment's reporting timezone for usage stats.
func UsageLocation() *time.Location {
	if name := strings.TrimSpace(os.Getenv(EnvUsageTimezone)); name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	return time.Local
}

// UsageLocationName returns a wire-friendly IANA timezone name for loc.
func UsageLocationName(loc *time.Location) string {
	if loc == nil {
		loc = UsageLocation()
	}
	if name := loc.String(); name != "" && name != "Local" {
		return name
	}
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		return tz
	}
	if data, err := os.ReadFile("/etc/timezone"); err == nil {
		if name := strings.TrimSpace(string(data)); name != "" {
			return name
		}
	}
	if _, offset := time.Now().In(loc).Zone(); offset == 0 {
		return "UTC"
	}
	return time.Now().In(loc).Format("-07:00")
}

// UsageStatDay buckets an instant into the calendar day of loc.
func UsageStatDay(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = UsageLocation()
	}
	local := t.In(loc)
	y, m, d := local.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// RetrievalUsageItem is one document's contribution to a single retrieval,
// aggregated across the chunks that retrieval returned for it.
type RetrievalUsageItem struct {
	KnowledgeID     string
	KnowledgeBaseID string
	KnowledgeTitle  string
	// ChunkHits is how many distinct chunks of this document the response
	// carried. A chunk returned twice by two recall paths counts once.
	ChunkHits  int
	ScoreSum   float64
	ScoreCount int

	// SeenChunks dedupes chunks within one aggregation. Exported only because
	// the aggregator lives in another package; it is not persisted or serialized.
	SeenChunks map[string]struct{} `json:"-" gorm:"-"`
}

// KnowledgeUsageQuery selects the usage report for one knowledge base over a
// date window. Both ends are inclusive and are calendar days in Location
// (falling back to UsageLocation).
type KnowledgeUsageQuery struct {
	TenantID        uint64
	KnowledgeBaseID string
	From            time.Time
	To              time.Time
	Location        *time.Location
	// TopLimit caps the Top list. Zero means the service default.
	TopLimit int
	// ZeroUsageLimit caps the zero-usage list. Zero means the service default.
	ZeroUsageLimit int
}

// KnowledgeUsageStat is one row of a usage-stats response.
type KnowledgeUsageStat struct {
	KnowledgeID     string `json:"knowledge_id" extensions:"x-agent,x-agent-response"`
	KnowledgeTitle  string `json:"knowledge_title" extensions:"x-agent,x-agent-response"`
	KnowledgeBaseID string `json:"knowledge_base_id" extensions:"x-agent,x-agent-response"`

	RetrieveRequests  int `json:"retrieve_requests" extensions:"x-agent,x-agent-response"`
	RetrieveChunkHits int `json:"retrieve_chunk_hits" extensions:"x-agent,x-agent-response"`
	CitedAnswers      int `json:"cited_answers" extensions:"x-agent,x-agent-response"`
	CitedChunks       int `json:"cited_chunks" extensions:"x-agent,x-agent-response"`

	// AvgScore is ScoreSum/ScoreCount, 0 when nothing was scored.
	AvgScore float64 `json:"avg_score" extensions:"x-agent,x-agent-response"`

	FirstUsedAt *time.Time `json:"first_used_at,omitempty" extensions:"x-agent,x-agent-response"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty" extensions:"x-agent,x-agent-response"`
}

// KnowledgeUsageTrendPoint is one day of a document's or a KB's trend line.
type KnowledgeUsageTrendPoint struct {
	Date              string `json:"date" extensions:"x-agent,x-agent-response"`
	RetrieveRequests  int    `json:"retrieve_requests" extensions:"x-agent,x-agent-response"`
	RetrieveChunkHits int    `json:"retrieve_chunk_hits" extensions:"x-agent,x-agent-response"`
	CitedAnswers      int    `json:"cited_answers" extensions:"x-agent,x-agent-response"`
	CitedChunks       int    `json:"cited_chunks" extensions:"x-agent,x-agent-response"`
}

// KnowledgeUsageStatsResponse is the body of GET
// /knowledge-bases/:id/usage-stats.
type KnowledgeUsageStatsResponse struct {
	KnowledgeBaseID string `json:"knowledge_base_id" extensions:"x-agent,x-agent-response"`
	From            string `json:"from" extensions:"x-agent,x-agent-response"`
	To              string `json:"to" extensions:"x-agent,x-agent-response"`
	Timezone        string `json:"timezone" extensions:"x-agent,x-agent-response"`

	// TrackingSince is the earliest day this KB has a usage row for, empty when
	// it has none yet. Callers must read it before drawing conclusions from
	// zero_usage: a window that starts before tracking began reports documents
	// as unused only because nobody was counting yet. This matters most right
	// after an upgrade, when the table is new and every existing document would
	// otherwise look dead on the first report.
	TrackingSince string `json:"tracking_since" extensions:"x-agent,x-agent-response"`
	// TrackingComplete reports whether the whole requested window sits inside
	// the tracked range, i.e. from >= tracking_since. It is the flag a caller
	// should branch on before treating zero_usage as evidence: true means the
	// window is fully covered, false means it starts before counting began and
	// zero counts are not proof of disuse. Derived here so every consumer does
	// not have to re-derive the same date comparison; false when nothing has
	// been tracked yet.
	TrackingComplete bool `json:"tracking_complete" extensions:"x-agent,x-agent-response"`

	// Top lists the most-used documents in the window, ordered by
	// RetrieveRequests then CitedAnswers.
	Top []KnowledgeUsageStat `json:"top" extensions:"x-agent,x-agent-response"`
	// ZeroUsage lists live documents in the KB with no counters in the window,
	// capped so a large KB cannot blow up the response.
	ZeroUsage      []KnowledgeUsageStat `json:"zero_usage" extensions:"x-agent,x-agent-response"`
	ZeroUsageTotal int                  `json:"zero_usage_total" extensions:"x-agent,x-agent-response"`

	DocumentTotal       int `json:"document_total" extensions:"x-agent,x-agent-response"`
	ActiveDocumentTotal int `json:"active_document_total" extensions:"x-agent,x-agent-response"`

	// Trend is the KB-wide daily series across the window.
	Trend []KnowledgeUsageTrendPoint `json:"trend" extensions:"x-agent,x-agent-response"`
}
