package service

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// KnowledgeUsageService records and reports per-document usage.
//
// Recording is deliberately synchronous. The write is one upsert plus an atomic
// `counter + n` on a row selected by a unique index; measured at ~0.02 ms per
// document on the reporting deployment, against a retrieval that costs hundreds
// of milliseconds. An asynchronous hop would buy nothing at that ratio and would
// cost a queue type, a worker, and the risk of losing the tenant/user context
// that asynq does not carry across the boundary.
//
// If throughput ever makes this visible, buffer inside RecordRetrieval: the call
// sites do not change.
type KnowledgeUsageService struct {
	repo interfaces.KnowledgeUsageRepository
	now  func() time.Time
	// kbTenant resolves which workspace owns a knowledge base. Citations are
	// counted against the owner, not the caller: a guest citing a shared KB is
	// the owner's document being used, and attributing it to the guest would
	// put the hit in a report the guest cannot even see. Nil falls back to the
	// caller's tenant, which is correct for the common single-workspace case.
	kbTenant func(ctx context.Context, kbID string) uint64
}

// NewKnowledgeUsageService builds the recorder.
func NewKnowledgeUsageService(repo interfaces.KnowledgeUsageRepository) *KnowledgeUsageService {
	return &KnowledgeUsageService{repo: repo, now: time.Now}
}

// WithKBTenantResolver supplies the owner-lookup used when a citation belongs
// to a knowledge base other than the caller's. Chaining keeps the constructor
// free of a second dependency for tests that do not need one.
func (s *KnowledgeUsageService) WithKBTenantResolver(
	resolve func(ctx context.Context, kbID string) uint64,
) *KnowledgeUsageService {
	s.kbTenant = resolve
	return s
}

// RecordRetrieval aggregates one retrieval response into per-document rows and
// persists them.
//
// Deduped by document: twelve chunks of one document count as one
// RetrieveRequests. ChunkHits keeps the chunk-level detail, which is what tells
// you whether a document is being matched once at the top or sprinkled through
// the list.
//
// Failures are logged and swallowed. Usage statistics are an observability
// feature; a search that already produced a correct answer must not fail because
// its counters could not be written.
func (s *KnowledgeUsageService) RecordRetrieval(
	ctx context.Context, tenantID uint64, results []*types.SearchResult,
) {
	if len(results) == 0 {
		return
	}
	items := aggregateRetrievalByKnowledge(results)
	if len(items) == 0 {
		return
	}
	now := s.now()
	day := types.UsageStatDay(now, types.UsageLocation())
	for _, item := range items {
		row := types.NewKnowledgeUsageDaily(
			tenantID, item.KnowledgeBaseID, item.KnowledgeID, item.KnowledgeTitle, day,
		)
		row.RetrieveRequests = 1
		row.RetrieveChunkHits = item.ChunkHits
		row.ScoreSum = item.ScoreSum
		row.ScoreCount = item.ScoreCount
		row.FirstUsedAt = &now
		row.LastUsedAt = &now
		if err := s.repo.BumpKnowledgeUsage(ctx, row); err != nil {
			logger.Warnf(ctx, "knowledge usage: record retrieval for %s failed: %v", row.KnowledgeID, err)
		}
	}
}

// RecordCitations records that an answer cited these documents.
//
// Unlike a retrieval, a citation is per message: seen maps a document to the
// number of distinct chunks of it that the answer cited, which becomes
// CitedChunks. CitedAnswers increments once per document regardless.
func (s *KnowledgeUsageService) RecordCitations(
	ctx context.Context, tenantID uint64, refs []*types.SearchResult,
) {
	if len(refs) == 0 {
		return
	}
	items := aggregateRetrievalByKnowledge(refs)
	if len(items) == 0 {
		return
	}
	now := s.now()
	day := types.UsageStatDay(now, types.UsageLocation())
	ownerByKB := make(map[string]uint64, len(items))
	for _, item := range items {
		owner := tenantID
		if item.KnowledgeBaseID != "" {
			if cached, ok := ownerByKB[item.KnowledgeBaseID]; ok {
				owner = cached
			} else if s.kbTenant != nil {
				if resolved := s.kbTenant(ctx, item.KnowledgeBaseID); resolved != 0 {
					owner = resolved
				}
				ownerByKB[item.KnowledgeBaseID] = owner
			}
		}
		if owner == 0 {
			// No workspace to credit: an unattributable citation is dropped
			// rather than written as a tenant-0 orphan no report can see.
			continue
		}
		row := types.NewKnowledgeUsageDaily(
			owner, item.KnowledgeBaseID, item.KnowledgeID, item.KnowledgeTitle, day,
		)
		row.CitedAnswers = 1
		row.CitedChunks = item.ChunkHits
		row.ScoreSum = item.ScoreSum
		row.ScoreCount = item.ScoreCount
		row.FirstUsedAt = &now
		row.LastUsedAt = &now
		if err := s.repo.BumpKnowledgeUsage(ctx, row); err != nil {
			logger.Warnf(ctx, "knowledge usage: record citation for %s failed: %v", row.KnowledgeID, err)
		}
	}
}

// aggregateRetrievalByKnowledge folds a result list into one item per document,
// preserving first-seen order so the output is deterministic.
//
// Results without a knowledge_id are dropped: they cannot be attributed to a
// document, and inventing a bucket for them would corrupt the zero-usage list.
func aggregateRetrievalByKnowledge(results []*types.SearchResult) []*types.RetrievalUsageItem {
	byKnowledge := make(map[string]*types.RetrievalUsageItem, len(results))
	order := make([]string, 0, len(results))
	for _, r := range results {
		if r == nil || r.KnowledgeID == "" {
			continue
		}
		// Context attached for readability is not a hit: the query never
		// matched it. Counting it would turn one match into three.
		if !r.MatchType.IsDirectMatch() {
			continue
		}
		item, ok := byKnowledge[r.KnowledgeID]
		if !ok {
			item = &types.RetrievalUsageItem{
				KnowledgeID:     r.KnowledgeID,
				KnowledgeBaseID: r.KnowledgeBaseID,
				KnowledgeTitle:  r.KnowledgeTitle,
			}
			byKnowledge[r.KnowledgeID] = item
			order = append(order, r.KnowledgeID)
		}
		// A later row can carry the KB id when an earlier one did not (replayed
		// references) or the title when the document was renamed mid-window.
		if item.KnowledgeBaseID == "" {
			item.KnowledgeBaseID = r.KnowledgeBaseID
		}
		if item.KnowledgeTitle == "" {
			item.KnowledgeTitle = r.KnowledgeTitle
		}
		// A chunk counted twice overstates the hit; the same chunk can appear
		// twice when two recall paths returned it before fusion.
		_, duplicate := item.SeenChunks[r.ID]
		if r.ID == "" || !duplicate {
			if r.ID != "" {
				if item.SeenChunks == nil {
					item.SeenChunks = make(map[string]struct{}, 4)
				}
				item.SeenChunks[r.ID] = struct{}{}
			}
			item.ChunkHits++
			if r.Score != 0 {
				item.ScoreSum += r.Score
				item.ScoreCount++
			}
		}
	}
	out := make([]*types.RetrievalUsageItem, 0, len(order))
	for _, id := range order {
		out = append(out, byKnowledge[id])
	}
	return out
}

const (
	defaultUsageTopLimit  = 50
	maxUsageTopLimit      = 500
	defaultZeroUsageLimit = 100
	// trendDays caps the daily series so a decade-long range cannot return an
	// unbounded list.
	maxUsageTrendDays = 366
)

// Stats builds the usage-stats response for one knowledge base.
func (s *KnowledgeUsageService) Stats(
	ctx context.Context, q types.KnowledgeUsageQuery,
) (*types.KnowledgeUsageStatsResponse, error) {
	loc := q.Location
	if loc == nil {
		loc = types.UsageLocation()
	}
	fromDay := types.UsageStatDay(q.From, loc)
	toDay := types.UsageStatDay(q.To, loc)
	if toDay.Before(fromDay) {
		fromDay, toDay = toDay, fromDay
	}
	fromStr := fromDay.Format(types.UsageStatDateLayout)
	toStr := toDay.Format(types.UsageStatDateLayout)

	rows, err := s.repo.ListKnowledgeUsage(ctx, q.TenantID, q.KnowledgeBaseID, fromStr, toStr)
	if err != nil {
		return nil, err
	}

	// Collapse the per-day rows into one entry per document. The window is
	// already narrowed by the query, so this runs over a small set.
	byKnowledge := make(map[string]*types.KnowledgeUsageStat, len(rows))
	trendByDate := make(map[string]*types.KnowledgeUsageTrendPoint)
	// Kept beside the stats rather than on the wire type: the response exposes
	// only the resulting average, never the raw sum.
	scoreSum := make(map[string]float64, len(rows))
	scoreCount := make(map[string]int, len(rows))
	for _, row := range rows {
		stat, ok := byKnowledge[row.KnowledgeID]
		if !ok {
			stat = &types.KnowledgeUsageStat{
				KnowledgeID:     row.KnowledgeID,
				KnowledgeTitle:  row.KnowledgeTitle,
				KnowledgeBaseID: row.KnowledgeBaseID,
			}
			byKnowledge[row.KnowledgeID] = stat
		}
		// Keep the newest non-empty title: a document renamed mid-window should
		// read as its current name.
		if row.KnowledgeTitle != "" {
			stat.KnowledgeTitle = row.KnowledgeTitle
		}
		stat.RetrieveRequests += row.RetrieveRequests
		stat.RetrieveChunkHits += row.RetrieveChunkHits
		stat.CitedAnswers += row.CitedAnswers
		stat.CitedChunks += row.CitedChunks
		// Weighted so the average is over all scored hits, not per day.
		scoreSum[row.KnowledgeID] += row.ScoreSum
		scoreCount[row.KnowledgeID] += row.ScoreCount
		if row.FirstUsedAt != nil && (stat.FirstUsedAt == nil || row.FirstUsedAt.Before(*stat.FirstUsedAt)) {
			t := *row.FirstUsedAt
			stat.FirstUsedAt = &t
		}
		if row.LastUsedAt != nil && (stat.LastUsedAt == nil || row.LastUsedAt.After(*stat.LastUsedAt)) {
			t := *row.LastUsedAt
			stat.LastUsedAt = &t
		}

		point, ok := trendByDate[row.StatDate]
		if !ok {
			point = &types.KnowledgeUsageTrendPoint{Date: row.StatDate}
			trendByDate[row.StatDate] = point
		}
		point.RetrieveRequests += row.RetrieveRequests
		point.RetrieveChunkHits += row.RetrieveChunkHits
		point.CitedAnswers += row.CitedAnswers
		point.CitedChunks += row.CitedChunks
	}

	top := make([]types.KnowledgeUsageStat, 0, len(byKnowledge))
	for id, stat := range byKnowledge {
		if c := scoreCount[id]; c > 0 {
			stat.AvgScore = scoreSum[id] / float64(c)
		}
		top = append(top, *stat)
	}
	sortUsageStats(top)

	topLimit := q.TopLimit
	if topLimit <= 0 {
		topLimit = defaultUsageTopLimit
	}
	if topLimit > maxUsageTopLimit {
		topLimit = maxUsageTopLimit
	}
	if len(top) > topLimit {
		top = top[:topLimit]
	}

	zeroLimit := q.ZeroUsageLimit
	if zeroLimit <= 0 {
		zeroLimit = defaultZeroUsageLimit
	}
	zeroRows, zeroTotal, err := s.repo.ListZeroUsageKnowledge(
		ctx, q.TenantID, q.KnowledgeBaseID, fromStr, toStr, zeroLimit,
	)
	if err != nil {
		return nil, err
	}
	// The repository returns pointers so it can reuse one query helper for both
	// the count and the page; the wire type is a value slice.
	zero := make([]types.KnowledgeUsageStat, 0, len(zeroRows))
	for _, row := range zeroRows {
		if row != nil {
			zero = append(zero, *row)
		}
	}
	docTotal, err := s.repo.CountLiveKnowledge(ctx, q.TenantID, q.KnowledgeBaseID)
	if err != nil {
		return nil, err
	}

	// Read before assembling the response so a caller can tell an empty window
	// from an untracked one. A failure here is not fatal to the report — the
	// rest of it is still correct — so the field degrades to "" rather than
	// turning a usable report into a 500.
	trackingSince, err := s.repo.EarliestUsageDate(ctx, q.TenantID, q.KnowledgeBaseID)
	if err != nil {
		logger.Warnf(ctx, "knowledge usage: earliest usage date unavailable for kb %s: %v",
			q.KnowledgeBaseID, err)
		trackingSince = ""
	}
	// The window is fully tracked only when counting started on or before its
	// first day. Both sides are YYYY-MM-DD, so a string compare is a date
	// compare; an empty trackingSince means nothing was ever recorded and the
	// window cannot be complete.
	trackingComplete := trackingSince != "" && fromStr >= trackingSince

	trend := make([]types.KnowledgeUsageTrendPoint, 0, len(trendByDate))
	for _, point := range trendByDate {
		trend = append(trend, *point)
	}
	sort.Slice(trend, func(i, j int) bool { return trend[i].Date < trend[j].Date })
	if len(trend) > maxUsageTrendDays {
		trend = trend[len(trend)-maxUsageTrendDays:]
	}

	// Active is derived, not counted from byKnowledge: usage rows outlive the
	// documents they describe (that is the point of the title snapshot), so
	// byKnowledge can include documents that no longer exist. Subtracting the
	// live-but-unused count keeps active + zero == total, which is the invariant
	// a reader will check first.
	active := docTotal - zeroTotal
	if active < 0 {
		active = 0
	}

	return &types.KnowledgeUsageStatsResponse{
		KnowledgeBaseID:     q.KnowledgeBaseID,
		From:                fromStr,
		To:                  toStr,
		Timezone:            types.UsageLocationName(loc),
		TrackingSince:       trackingSince,
		TrackingComplete:    trackingComplete,
		Top:                 top,
		ZeroUsage:           zero,
		ZeroUsageTotal:      zeroTotal,
		DocumentTotal:       docTotal,
		ActiveDocumentTotal: active,
		Trend:               trend,
	}, nil
}

// sortUsageStats orders by retrievals, then citations, then id. The id tiebreak
// keeps the order stable across calls, which matters for tests and for a table
// a user is watching.
func sortUsageStats(stats []types.KnowledgeUsageStat) {
	sort.SliceStable(stats, func(i, j int) bool {
		a, b := stats[i], stats[j]
		if a.RetrieveRequests != b.RetrieveRequests {
			return a.RetrieveRequests > b.RetrieveRequests
		}
		if a.CitedAnswers != b.CitedAnswers {
			return a.CitedAnswers > b.CitedAnswers
		}
		return a.KnowledgeID < b.KnowledgeID
	})
}

const (
	defaultSystemUsageDays     = 30
	defaultSystemUsagePageSize = 20
	maxSystemUsagePageSize     = 100
)

// Overview builds the platform-wide SystemAdmin knowledge usage report.
func (s *KnowledgeUsageService) Overview(
	ctx context.Context, q types.SystemKnowledgeUsageQuery,
) (*types.SystemKnowledgeUsageOverviewResponse, error) {
	loc := q.Location
	if loc == nil {
		loc = types.UsageLocation()
	}
	fromDay := q.From
	toDay := q.To
	if fromDay.IsZero() || toDay.IsZero() {
		today := types.UsageStatDay(s.now(), loc)
		toDay = today
		fromDay = today.AddDate(0, 0, -(defaultSystemUsageDays - 1))
	}
	fromDay = types.UsageStatDay(fromDay, loc)
	toDay = types.UsageStatDay(toDay, loc)
	if toDay.Before(fromDay) {
		fromDay, toDay = toDay, fromDay
	}
	fromStr := fromDay.Format(types.UsageStatDateLayout)
	toStr := toDay.Format(types.UsageStatDateLayout)

	rows, workspaceOptions, err := s.repo.ListKnowledgeUsageOverview(ctx, fromStr, toStr)
	if err != nil {
		return nil, err
	}

	search := strings.ToLower(strings.TrimSpace(q.Search))
	items := make([]types.SystemKnowledgeUsageKBRow, 0, len(rows))
	summary := types.SystemKnowledgeUsageSummary{}
	workspaceSet := make(map[uint64]struct{})
	for _, row := range rows {
		if row == nil {
			continue
		}
		if q.TenantID != 0 && row.TenantID != q.TenantID {
			continue
		}
		if search != "" {
			haystack := strings.ToLower(row.KnowledgeBaseName + "\x00" + row.TenantName)
			if !strings.Contains(haystack, search) {
				continue
			}
		}
		active := row.DocumentTotal - row.ZeroUsageTotal
		if active < 0 {
			active = 0
		}
		item := types.SystemKnowledgeUsageKBRow{
			TenantID:            row.TenantID,
			TenantName:          row.TenantName,
			KnowledgeBaseID:     row.KnowledgeBaseID,
			KnowledgeBaseName:   row.KnowledgeBaseName,
			DocumentTotal:       row.DocumentTotal,
			ActiveDocumentTotal: active,
			ZeroUsageTotal:      row.ZeroUsageTotal,
			RetrieveRequests:    row.RetrieveRequests,
			RetrieveChunkHits:   row.RetrieveChunkHits,
			CitedAnswers:        row.CitedAnswers,
			CitedChunks:         row.CitedChunks,
			LastUsedAt:          row.LastUsedAt,
		}
		items = append(items, item)
		summary.KnowledgeBaseCount++
		summary.DocumentTotal += item.DocumentTotal
		summary.ActiveDocumentTotal += item.ActiveDocumentTotal
		summary.ZeroUsageTotal += item.ZeroUsageTotal
		summary.RetrieveRequests += item.RetrieveRequests
		summary.RetrieveChunkHits += item.RetrieveChunkHits
		summary.CitedAnswers += item.CitedAnswers
		summary.CitedChunks += item.CitedChunks
		workspaceSet[item.TenantID] = struct{}{}
	}
	summary.WorkspaceCount = len(workspaceSet)

	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		var ai, bi int
		switch q.Sort {
		case "cited_answers":
			ai, bi = a.CitedAnswers, b.CitedAnswers
		case "zero_usage_total":
			ai, bi = a.ZeroUsageTotal, b.ZeroUsageTotal
		case "document_total":
			ai, bi = a.DocumentTotal, b.DocumentTotal
		default:
			ai, bi = a.RetrieveRequests, b.RetrieveRequests
		}
		if ai != bi {
			return ai > bi
		}
		if a.CitedAnswers != b.CitedAnswers {
			return a.CitedAnswers > b.CitedAnswers
		}
		if a.KnowledgeBaseName != b.KnowledgeBaseName {
			return a.KnowledgeBaseName < b.KnowledgeBaseName
		}
		return a.KnowledgeBaseID < b.KnowledgeBaseID
	})

	page := q.Page
	if page < 1 {
		page = 1
	}
	pageSize := q.PageSize
	if pageSize <= 0 {
		pageSize = defaultSystemUsagePageSize
	}
	if pageSize > maxSystemUsagePageSize {
		pageSize = maxSystemUsagePageSize
	}
	total := len(items)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	paged := items[start:end]
	if paged == nil {
		paged = []types.SystemKnowledgeUsageKBRow{}
	}

	workspaces := make([]types.KnowledgeUsageWorkspaceOption, 0, len(workspaceOptions))
	for _, option := range workspaceOptions {
		if option != nil {
			workspaces = append(workspaces, *option)
		}
	}
	return &types.SystemKnowledgeUsageOverviewResponse{
		Timezone:   types.UsageLocationName(loc),
		From:       fromStr,
		To:         toStr,
		Summary:    summary,
		Workspaces: workspaces,
		Items:      paged,
		Total:      total,
		Page:       page,
		PageSize:   pageSize,
	}, nil
}
