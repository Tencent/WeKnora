package mastery

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service/memory"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type Service struct {
	repo     interfaces.MasteryRepository
	enqueuer interfaces.TaskEnqueuer
	config   Config
}

// NewMasteryService creates the knowledge-guidance service.
func NewMasteryService(repo interfaces.MasteryRepository, enqueuers ...interfaces.TaskEnqueuer) interfaces.MasteryService {
	var enqueuer interfaces.TaskEnqueuer
	if len(enqueuers) > 0 {
		enqueuer = enqueuers[0]
	}
	return &Service{repo: repo, enqueuer: enqueuer, config: DefaultConfig()}
}

// ViewSlice is one calendar day of view evidence for a node. The aggregate keeps
// the lumped count/duration for recency and the saturation verdict, and these
// slices for decay.
//
// Why both: a lumped total carries a single "last viewed" timestamp, so a
// five-second glance today refreshes a month of accumulated reading — the same
// overstatement per-signal decay exists to remove, one level further down.
// Slicing by day makes each day's reading pay its own decay.
type ViewSlice struct {
	Day      time.Time // the bucket's calendar day (server-local midnight)
	Views    int       // counted views that day (the dedup window's folding applied)
	Duration int64     // effective seconds that day (never folded)
}

// SpreadSlice is one calendar day of neighbour-spread credit for a node: seconds
// of reading time that leaked in from adjacent pages. Like view evidence it is
// kept per day so each day pays its own decay, and a day-multiple never lets a
// fresh neighbour visit refresh a month of warmth.
type SpreadSlice struct {
	Day     time.Time
	Seconds int64 // credited source seconds (undiscounted; SpreadFactor applies at read time)
}

func (s *Service) RecordPageView(ctx context.Context, kbID, slug string, duration int64, neighbors []string) {
	if slug == "" || duration <= 0 {
		return
	}
	// 服务端也钳制单次时长，防止绕过 handler 的调用路径刷高水位。
	if duration > types.MasteryMaxPageViewSeconds {
		duration = types.MasteryMaxPageViewSeconds
	}
	scope, err := memory.ResolveScope(ctx)
	if err != nil {
		return
	}
	if err := s.repo.BumpPageView(ctx, scope, kbID, slug, duration); err != nil {
		logger.Warnf(ctx, "mastery: record page view failed: %v", err)
		return
	}
	// 一跳邻居的「上下文预热」：按本次阅读时间折算，扫一眼几乎不产生分数。
	// 放在浏览写入成功之后，避免主证据写失败却留下扩散痕迹。
	if err := s.repo.BumpSpreadViews(ctx, scope, kbID, slug, neighbors, duration); err != nil {
		logger.Warnf(ctx, "mastery: record neighbour spread failed: %v", err)
	}
}

func (s *Service) coldCutoff() time.Time {
	if horizon := s.config.ColdHorizon(); horizon > 0 {
		return time.Now().Add(-horizon)
	}
	return time.Unix(0, 0)
}

// mergeBuckets concatenates a split daily read back into one list. Cold rows keep
// their empty EventDate, which is how the parser recognises them.
func mergeBuckets(recent, cold []types.MasteryDailyBucket) []types.MasteryDailyBucket {
	if len(cold) == 0 {
		return recent
	}
	out := make([]types.MasteryDailyBucket, 0, len(recent)+len(cold))
	out = append(out, recent...)
	out = append(out, cold...)
	return out
}

// dailySlices parses folded daily reads into per-day slices, returning the number of
// buckets it had to skip together with the first offending date. View and spread
// evidence share this one parse point so the two ledgers cannot drift apart in shape
// or folding rule.
//
// A bucket without a date of its own is a folded (cold) row: it is stamped with the
// cutoff day, which is exact rather than approximate because every day it covers
// already decays at DecayFloor.
//
// A bucket whose date cannot be parsed is skipped rather than failing the read, but
// it is counted so the caller can warn once instead of per bucket. This is not
// harmless dirty data: skipping a bucket silently zeroes neighbour warmth (which has
// no lumped fallback at all) and quietly drops view slicing back to the lumped row.
// The repository is responsible for normalizing the dialect rendering to YYYY-MM-DD.
func dailySlices(
	viewBuckets, spreadBuckets []types.MasteryDailyBucket, cutoff time.Time,
) (
	viewSlices map[string][]ViewSlice,
	spreadSlices map[string][]SpreadSlice,
	badDates int,
	firstBadDate string,
) {
	// view 证据按天切片，供 Level 逐日衰减（理由见 ViewSlice 的类型注释）。
	// 日桶由 BumpPageView 在每次浏览时写入，次数与时长与 memory_page_views 同口径。
	viewSlices = make(map[string][]ViewSlice)
	spreadSlices = make(map[string][]SpreadSlice)
	appendView := func(b types.MasteryDailyBucket, day time.Time) {
		viewSlices[b.Slug] = append(viewSlices[b.Slug], ViewSlice{
			Day:      day,
			Views:    b.Count,
			Duration: b.Seconds,
		})
	}
	appendSpread := func(b types.MasteryDailyBucket, day time.Time) {
		spreadSlices[b.Slug] = append(spreadSlices[b.Slug], SpreadSlice{Day: day, Seconds: b.Seconds})
	}
	forEachBucket := func(
		buckets []types.MasteryDailyBucket, onEach func(b types.MasteryDailyBucket, day time.Time),
	) {
		for _, b := range buckets {
			day := cutoff
			if b.EventDate != "" {
				parsed, perr := time.ParseInLocation("2006-01-02", b.EventDate, time.Local)
				if perr != nil {
					badDates++
					if firstBadDate == "" {
						firstBadDate = b.EventDate
					}
					continue
				}
				day = parsed
			}
			onEach(b, day)
		}
	}
	forEachBucket(viewBuckets, appendView)
	forEachBucket(spreadBuckets, appendSpread)
	return viewSlices, spreadSlices, badDates, firstBadDate
}

// warnBadBucketDates reports skipped buckets once per aggregation. Per-bucket
// warnings would drown the log, and this is precisely the signal that the ledger's
// date format changed.
func warnBadBucketDates(ctx context.Context, badDates int, firstBadDate string) {
	if badDates == 0 {
		return
	}
	logger.Warnf(ctx, "mastery: skipped %d daily bucket(s) whose date could not be parsed "+
		"(first %q); bucket dates must arrive normalized to YYYY-MM-DD", badDates, firstBadDate)
}

// projectEvidence builds the per-slug evidence from already-loaded ledger rows.
//
// It is shared by the KB-wide aggregation (the graph overlay) and the single-node
// one (the page-view echo), and that sharing is the point: the echo exists to return
// the same number the overlay shows, so the two must not be able to disagree about
// how a signal becomes evidence.

func (s *Service) DeleteAll(ctx context.Context) error {
	scope, err := memory.ResolveScope(ctx)
	if err != nil {
		return err
	}
	return s.repo.DeleteAll(ctx, scope)
}
