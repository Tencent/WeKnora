package mastery

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/hibiken/asynq"

	"github.com/Tencent/WeKnora/internal/application/service/memory"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type CitationTaskHandler struct {
	repo interfaces.MasteryRepository
}

func NewCitationTaskHandler(repo interfaces.MasteryRepository) interfaces.TaskHandler {
	return &CitationTaskHandler{repo: repo}
}

func (h *CitationTaskHandler) Handle(ctx context.Context, task *asynq.Task) error {
	var payload types.MasteryCitationPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal mastery citation payload: %w", err)
	}
	scope := interfaces.MemoryScope{TenantID: payload.TenantID, SubjectID: payload.SubjectID}
	if !scope.Valid() || len(payload.Refs) == 0 {
		return nil
	}
	return h.repo.BumpCitationEvent(ctx, scope, payload.MessageID, payload.Refs)
}

// Service implements interfaces.MasteryService. It resolves the memory scope
// from the request context (never from a client id) and delegates storage to the
// ledger repository, keeping the water-level computation a pure function.

func (s *Service) RecordCitations(ctx context.Context, messageID string, refs []types.MemoryDocAffinity) {
	if len(refs) == 0 {
		return
	}
	scope, err := memory.ResolveScope(ctx)
	if err != nil {
		return
	}
	if s.enqueuer == nil {
		if err := s.repo.BumpCitation(ctx, scope, refs); err != nil {
			logger.Warnf(ctx, "mastery: record citations failed: %v", err)
		}
		return
	}
	payload := types.MasteryCitationPayload{TenantID: scope.TenantID, SubjectID: scope.SubjectID, MessageID: messageID, Refs: refs}
	body, err := json.Marshal(payload)
	if err != nil {
		logger.Warnf(ctx, "mastery: marshal citation task failed: %v", err)
		return
	}
	if _, err := s.enqueuer.Enqueue(asynq.NewTask(types.TypeMasteryCitation, body), asynq.Queue(types.QueueMemory), asynq.MaxRetry(3)); err != nil {
		// Enqueue failure is exceptional; preserve the evidence rather than
		// dropping it, while keeping the normal answer path to one enqueue.
		logger.Warnf(ctx, "mastery: enqueue citation task failed, falling back to direct write: %v", err)
		if writeErr := s.repo.BumpCitationEvent(ctx, scope, messageID, refs); writeErr != nil {
			logger.Warnf(ctx, "mastery: fallback citation write failed: %v", writeErr)
		}
	}
}

func (s *Service) RecordAnswerLike(ctx context.Context, messageID string, refs []types.MemoryDocAffinity) {
	if messageID == "" {
		return
	}
	allocations := AllocateLikes(refs)
	if len(allocations) == 0 {
		return
	}
	scope, err := memory.ResolveScope(ctx)
	if err != nil {
		return
	}
	like := &types.MemoryAnswerLike{MessageID: messageID, Allocations: allocations}
	if err := s.repo.RecordAnswerLike(ctx, scope, like); err != nil {
		logger.Warnf(ctx, "mastery: record answer like failed: %v", err)
	}
}

func (s *Service) CancelAnswerLike(ctx context.Context, messageID string) {
	scope, err := memory.ResolveScope(ctx)
	if err != nil {
		return
	}
	if err := s.repo.CancelAnswerLike(ctx, scope, messageID); err != nil {
		logger.Warnf(ctx, "mastery: cancel answer like failed: %v", err)
	}
}

func projectEvidence(
	slugSources map[string][]string,
	citations []*types.MemoryCitation,
	likes []*types.MemoryAnswerLike,
	views []*types.MemoryPageView,
	viewSlices map[string][]ViewSlice,
	spreadSlices map[string][]SpreadSlice,
) map[string]Evidence {
	citeByDoc := make(map[string]*types.MemoryCitation, len(citations))
	for _, c := range citations {
		citeByDoc[c.KnowledgeID] = c
	}

	type likeAgg struct {
		weight float64
		last   time.Time
	}
	likeByDoc := make(map[string]*likeAgg)
	for _, l := range likes {
		for _, alloc := range l.Allocations {
			agg := likeByDoc[alloc.KnowledgeID]
			if agg == nil {
				agg = &likeAgg{}
				likeByDoc[alloc.KnowledgeID] = agg
			}
			agg.weight += alloc.CreditedWeight
			if l.LikedAt.After(agg.last) {
				agg.last = l.LikedAt
			}
		}
	}

	viewBySlug := make(map[string]*types.MemoryPageView, len(views))
	for _, v := range views {
		viewBySlug[v.Slug] = v
	}

	result := make(map[string]Evidence, len(slugSources))
	for slug, docs := range slugSources {
		e := Evidence{}
		// Citation: take the strongest source doc. Summary pages map 1:1 to a
		// document; a multi-source page (entity/concept) inherits the strongest
		// source's citation strength, which keeps the projection conservative —
		// one heavily cited source never inflates a page the user barely touched.
		for _, d := range docs {
			if c, ok := citeByDoc[d]; ok {
				if c.CiteCount > e.Citations {
					e.Citations = c.CiteCount
				}
				if c.LastCitedAt.After(e.LastCitedAt) {
					e.LastCitedAt = c.LastCitedAt
				}
			}
			if agg, ok := likeByDoc[d]; ok {
				e.Likes += agg.weight
				if agg.last.After(e.LastLikedAt) {
					e.LastLikedAt = agg.last
				}
			}
		}
		if v, ok := viewBySlug[slug]; ok {
			e.Views = v.ViewCount
			e.Duration = v.TotalDuration
			e.LastViewedAt = v.LastViewAt
		}
		// nil 时 Level 回落到汇总口径（历史数据 / 无日桶的库）。
		e.ViewSlices = viewSlices[slug]
		e.SpreadSlices = spreadSlices[slug]
		result[slug] = e
	}
	return result
}

// aggregate loads the ledgers of a whole knowledge base and projects them onto
// pages, returning the evidence breakdown per slug. Citation and like evidence are
// recorded by knowledge id, so they are projected onto pages via slugSources (from
// WikiPage.SourceRefs); view evidence is recorded directly by slug.
//
// This is the graph overlay's read: it needs every page of the KB. The page-view
// echo must not use it — see nodeEvidence.
func (s *Service) aggregate(
	ctx context.Context, kbID string, slugSources map[string][]string,
) (map[string]Evidence, error) {
	scope, err := memory.ResolveScope(ctx)
	if err != nil {
		return map[string]Evidence{}, nil
	}
	// 没有节点可投影时，证据一定为空：先返回，省掉四次账本查询。
	if len(slugSources) == 0 {
		return map[string]Evidence{}, nil
	}

	citations, err := s.repo.ListCitations(ctx, scope, kbID)
	if err != nil {
		return nil, err
	}
	views, err := s.repo.ListPageViews(ctx, scope, kbID)
	if err != nil {
		return nil, err
	}
	likes, err := s.repo.ListActiveLikes(ctx, scope)
	if err != nil {
		return nil, err
	}
	cutoff := s.coldCutoff()
	recentViews, coldViews, err := s.repo.ListDailyViews(ctx, scope, kbID, cutoff)
	if err != nil {
		return nil, err
	}
	recentSpread, coldSpread, err := s.repo.ListDailySpread(ctx, scope, kbID, cutoff)
	if err != nil {
		return nil, err
	}

	viewSlices, spreadSlices, badDates, firstBadDate := dailySlices(
		mergeBuckets(recentViews, coldViews), mergeBuckets(recentSpread, coldSpread), cutoff)
	warnBadBucketDates(ctx, badDates, firstBadDate)

	return projectEvidence(slugSources, citations, likes, views, viewSlices, spreadSlices), nil
}

// nodeEvidence loads just one page's ledgers and projects them into Evidence.
//
// The page-view endpoint echoes this page's fresh level after every effective view.
// Reusing aggregate for that meant reading the whole knowledge base — every daily
// bucket in it, a set that grows with pages × days — to answer about one node, so
// the cost of reading a single page grew with the KB and with the subject's history.
// Every read behind LoadNodeLedger is a point lookup bounded by this page.
func (s *Service) nodeEvidence(
	ctx context.Context, kbID, slug string, sourceKnowledgeIDs []string,
) (Evidence, error) {
	scope, err := memory.ResolveScope(ctx)
	if err != nil || slug == "" {
		return Evidence{}, nil
	}
	cutoff := s.coldCutoff()
	ledger, err := s.repo.LoadNodeLedger(ctx, scope, kbID, slug, sourceKnowledgeIDs, cutoff)
	if err != nil {
		return Evidence{}, err
	}
	var views []*types.MemoryPageView
	if ledger.View != nil {
		views = []*types.MemoryPageView{ledger.View}
	}
	viewSlices, spreadSlices, badDates, firstBadDate := dailySlices(
		ledger.ViewBuckets, ledger.SpreadBuckets, cutoff)
	warnBadBucketDates(ctx, badDates, firstBadDate)

	return projectEvidence(
		map[string][]string{slug: sourceKnowledgeIDs},
		ledger.Citations, ledger.Likes, views, viewSlices, spreadSlices,
	)[slug], nil
}

// NodeMastery computes the water level per slug.
func (s *Service) NodeMastery(
	ctx context.Context, kbID string, slugSources map[string][]string,
) (map[string]int, error) {
	states, err := s.NodeStates(ctx, kbID, slugSources)
	if err != nil {
		return nil, err
	}
	result := make(map[string]int, len(states))
	for slug, st := range states {
		result[slug] = st.Level
	}
	return result, nil
}

// NodeStates computes the full per-node state: water level plus last-active
// time and a server-computed recency flag. RecentlyActive uses the freshness
// window (visual-only), independent of the half-life decay that drives the
// water level itself.
func (s *Service) NodeStates(
	ctx context.Context, kbID string, slugSources map[string][]string,
) (map[string]types.MasteryNodeState, error) {
	evidence, err := s.aggregate(ctx, kbID, slugSources)
	if err != nil {
		return nil, err
	}
	return s.statesFromEvidence(evidence, time.Now()), nil
}

// NodeStateForSlug returns the state of a single page. It shares the projection and
// the level mapping with NodeStates, so the value echoed back after a page view
// matches the graph overlay exactly — without reading the whole knowledge base to
// compute it.
func (s *Service) NodeStateForSlug(
	ctx context.Context, kbID, slug string, sourceKnowledgeIDs []string,
) (types.MasteryNodeState, error) {
	e, err := s.nodeEvidence(ctx, kbID, slug, sourceKnowledgeIDs)
	if err != nil {
		return types.MasteryNodeState{}, err
	}
	return stateFromEvidence(s.config, e, time.Now()), nil
}

// stateFromEvidence derives one node's state. The multi-node and single-node reads
// share it so neither can map evidence onto a level differently from the other.
func stateFromEvidence(cfg Config, e Evidence, now time.Time) types.MasteryNodeState {
	lastActive := e.LastActive()
	return types.MasteryNodeState{
		Level:          Level(cfg, e, now),
		LastActive:     lastActive,
		RecentlyActive: !lastActive.IsZero() && now.Sub(lastActive) <= time.Duration(cfg.FreshnessDays*24)*time.Hour,
	}
}

func (s *Service) statesFromEvidence(
	evidence map[string]Evidence, now time.Time,
) map[string]types.MasteryNodeState {
	result := make(map[string]types.MasteryNodeState, len(evidence))
	for slug, e := range evidence {
		result[slug] = stateFromEvidence(s.config, e, now)
	}
	return result
}

// Profile returns the evidence breakdown per node, sorted by level desc, so a
// user can inspect exactly which signals formed each node's water level.
func (s *Service) Profile(
	ctx context.Context, kbID string, slugSources map[string][]string,
) ([]types.MasteryNodeDetail, error) {
	evidence, err := s.aggregate(ctx, kbID, slugSources)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := make([]types.MasteryNodeDetail, 0, len(evidence))
	for slug, e := range evidence {
		level := Level(s.config, e, now)
		out = append(out, types.MasteryNodeDetail{
			Slug:       slug,
			Level:      level,
			Tier:       types.MasteryTierLabel(level),
			Citations:  e.Citations,
			Views:      e.Views,
			Duration:   e.Duration,
			Likes:      e.Likes,
			Spread:     e.decayedSpreadScore(s.config, now),
			LastActive: e.LastActive(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Level != out[j].Level {
			return out[i].Level > out[j].Level
		}
		return out[i].Slug < out[j].Slug
	})
	return out, nil
}

// RecordExposures records the local ripple candidates shown when the user
// clicks a center node. Each candidate carries rank = index + 1 so the
// click-through evaluation can answer "which position did the user follow".
// Deduplicated per (kb, trigger, candidate, day).
//
// One read and one write, for the whole ripple. It used to ask "has this candidate
// been shown today?" once per candidate and insert each one separately, so a node
// click cost two round trips per candidate. A ripple is the drawer's shortlist —
// at most three candidates, see the frontend's computeRecommendations — so that was
// up to six round trips for one click.
//
// The read now decides whether the whole ripple is recorded: if it fails, the ripple
// is dropped rather than written in part. A partial write is not *detectably*
// partial — the ranks it did record stay self-consistent, so a consumer cannot tell
// it from a legitimately shorter shortlist, and the distortion is silent. Recording
// nothing lands in the "no exposure today" state the consumer already handles. Both
// outcomes bias the click-through rate; only one of them is indistinguishable from
// real data. (Nothing consumes this log yet — see §6.4 — so the choice currently
// affects the quality of the future replay, not any live metric.)
