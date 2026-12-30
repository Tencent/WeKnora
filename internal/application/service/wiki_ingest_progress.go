package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// 计划格式单独版本化；未知版本必须保留队列，不能重新生成并覆盖已完成的贡献。
const wikiIngestPlanVersion = 1

// wikiDurablePlan 只保存可恢复的数据，不序列化进程内的 span、锁或缓存。
type wikiDurablePlan struct {
	Version        int
	Document       *wikiDurableDocument
	Updates        []SlugUpdate
	Folders        []string
	PlannedFolders map[string]string
	DocSummaries   map[string]string
}

type wikiDurableDocument struct {
	KnowledgeID string
	DocTitle    string
	Summary     string
	Pages       []wikiIngestPageRef
	MapStats    types.JSONMap
}

// wikiProgressBatch 仅属于本轮领取，不放进跨批共享的 service 状态。
type wikiProgressBatch struct {
	unsaved  map[int64]*types.WikiIngestPlanState
	attempts map[int64]int
	stopped  sync.Map
	// A batch resolves one synthesis model. A new delivery can use corrected credentials.
	authFailed    atomic.Bool
	claimErr      error
	prepareFailed []WikiPendingOp
	busy          sync.Map
	lockDeferred  bool
	otherFailure  sync.Map
	stage         string
	repo          interfaces.WikiIngestProgressRepository
	claims        map[int64]types.WikiProgressClaim
	canonical     map[string]WikiPendingOp
	states        map[int64]*types.WikiIngestPlanState
	settlement    *wikiDocumentSettlement
	publications  wikiProgressPublisher
}

// handoffContext 将批尾的聚合副作用绑定到全部剩余计划，不能借一个活领取代表失效文档。
// 已提前结算的快文档不参与；任一剩余授权失效只保守拒绝批尾新写，留待恢复。
func (b *wikiProgressBatch) handoffContext(ctx context.Context) context.Context {
	var claims []types.WikiProgressClaim
	for _, op := range b.canonical {
		if b.settlement.isSettled(op.dbID) || b.settlement.isHandedOff(op.dbID) {
			continue
		}
		if state := b.states[op.dbID]; state != nil && state.Plan != nil {
			claims = append(claims, b.claims[op.dbID])
		}
	}
	return types.WithWikiProgressClaims(ctx, claims)
}

// claimWikiProgressBatch 在 Lite 模式也使用持久领取，旧进程晚返回时由代次拒绝写入。
func (s *wikiIngestService) claimWikiProgressBatch(
	ctx context.Context,
	payload WikiIngestPayload,
	limit int,
) ([]WikiPendingOp, []int64, *wikiProgressBatch, error) {
	if limit <= 0 {
		limit = wikiMaxDocsPerBatch
	}
	var rows []*types.TaskPendingOp
	var err error
	if payload.KnowledgeID != "" {
		// 指定文档仍走同一套持久计划恢复，只限制领取范围；不能退回普通批次。
		claimer, ok := s.pendingRepo.(interfaces.TaskPendingOpsKnowledgeClaimer)
		if !ok {
			return nil, nil, nil, errors.New("wiki ingest: selected document claims are unavailable")
		}
		rows, err = claimer.ClaimKnowledge(
			ctx, wikiTaskType, wikiTaskScope, payload.KnowledgeBaseID, payload.KnowledgeID,
			time.Now().UTC().Add(-wikiClaimLifetime()),
		)
	} else {
		rows, err = s.pendingRepo.ClaimBatch(
			ctx, wikiTaskType, wikiTaskScope, payload.KnowledgeBaseID, limit,
			time.Now().UTC().Add(-wikiClaimLifetime()),
		)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	b := &wikiProgressBatch{
		repo: s.progressRepo, attempts: make(map[int64]int), stage: "planning",
		claims:    make(map[int64]types.WikiProgressClaim),
		canonical: make(map[string]WikiPendingOp),
		states:    make(map[int64]*types.WikiIngestPlanState),
	}
	ops, ids := s.decodePendingRows(ctx, rows)
	for _, r := range rows {
		var op WikiPendingOp
		_ = json.Unmarshal(r.Payload, &op)
		b.claims[r.ID] = types.WikiProgressClaim{
			PendingOpID:     r.ID,
			SourceAttempt:   types.WikiSourceAttemptUnbound,
			Epoch:           r.ClaimEpoch,
			TenantID:        r.TenantID,
			KnowledgeBaseID: r.ScopeID,
			KnowledgeID:     r.DedupKey,
			Op:              r.Op,
			Attempt:         op.Attempt,
		}
	}
	validOps := make([]WikiPendingOp, 0, len(ops))
	for _, op := range ops {
		b.canonical[op.KnowledgeID] = op
		state, loadErr := b.repo.LoadWikiIngestPlan(ctx, b.claims[op.dbID])
		if errors.Is(loadErr, types.ErrWikiProgressOwnerGone) {
			// 删除/移走遗留的队列不能拖住同批有效文档；不释放新归属的计数。
			var discardErrors []error
			// 去重只保留最后一条执行，但失效源的同批旧行也必须清理，不能留下 fresh claim。
			for id, claim := range b.claims {
				if claim.KnowledgeID != op.KnowledgeID {
					continue
				}
				if _, err := b.repo.SettleWikiIngestClaim(ctx, claim, false, true); err != nil {
					discardErrors = append(discardErrors, err)
				} else {
					delete(b.claims, id)
				}
			}
			if len(discardErrors) == 0 {
				delete(b.canonical, op.KnowledgeID)
				continue
			}
			loadErr = errors.Join(discardErrors...)
		}
		if errors.Is(loadErr, types.ErrWikiProgressClaimLost) {
			delete(b.claims, op.dbID)
			delete(b.canonical, op.KnowledgeID)
			continue
		}
		if loadErr != nil {
			b.rejectDocument(ctx, op, loadErr)
			continue
		}
		claim := b.claims[op.dbID]
		claim.SourceAttempt = state.SourceAttempt
		if state.Plan != nil {
			claim.SourceAttempt = state.Plan.SourceAttempt
		}
		b.claims[op.dbID] = claim
		count, allowed, err := b.repo.ReserveWikiAttempt(ctx, claim, wikiDocumentAttempts)
		if err == nil && !allowed {
			err = b.fail(ctx, claim, "Wiki retry limit reached after interrupted work")
			if err == nil {
				delete(b.canonical, op.KnowledgeID)
				for id, c := range b.claims {
					if c.KnowledgeID == op.KnowledgeID {
						delete(b.claims, id)
					}
				}
				continue
			}
		}
		if err != nil {
			b.rejectDocument(ctx, op, err)
			continue
		}
		b.attempts[op.dbID] = count
		b.states[op.dbID] = state
		validOps = append(validOps, op)
	}
	if len(validOps) == 0 {
		// 外层空批次会在安装异常退出 defer 前返回，必须在这里释放仍归本轮的其余行。
		releaseCtx, cancel := wikiIngestCleanupContext(ctx)
		err := errors.Join(b.claimErr, b.release(releaseCtx))
		cancel()
		if err != nil {
			return nil, nil, nil, err
		}
	}
	remainingIDs := ids[:0]
	for _, id := range ids {
		if _, ok := b.claims[id]; ok {
			remainingIDs = append(remainingIDs, id)
		}
	}
	return validOps, remainingIDs, b, nil
}

// Keep a broken archive or claim out of this delivery. Report the error after
// healthy siblings settle so the task queue can retry the failed work with backoff.
func (b *wikiProgressBatch) rejectDocument(ctx context.Context, op WikiPendingOp, cause error) {
	var rejected []types.WikiProgressClaim
	for id, c := range b.claims {
		if c.KnowledgeID == op.KnowledgeID {
			rejected = append(rejected, c)
			delete(b.claims, id)
		}
	}
	delete(b.canonical, op.KnowledgeID)
	cleanup, cancel := wikiIngestCleanupContext(ctx)
	defer cancel()
	b.claimErr = errors.Join(b.claimErr, cause, b.repo.ReleaseWikiIngestClaims(cleanup, rejected))
}

func (b *wikiProgressBatch) release(ctx context.Context) error {
	claims := make([]types.WikiProgressClaim, 0, len(b.claims))
	for _, c := range b.claims {
		if b.settlement != nil && b.settlement.isSettled(c.PendingOpID) {
			continue
		}
		claims = append(claims, c)
	}
	return b.repo.ReleaseWikiIngestClaims(ctx, claims)
}

func (b *wikiProgressBatch) restored(op WikiPendingOp) bool {
	state := b.states[op.dbID]
	return state != nil && state.Plan != nil
}

func decodeWikiDurablePlan(state *types.WikiIngestPlanState) (*wikiDurablePlan, error) {
	if state == nil || state.Plan == nil {
		return nil, types.ErrWikiProgressPlanMissing
	}
	var plan wikiDurablePlan
	if err := json.Unmarshal(state.Plan.Payload, &plan); err != nil {
		return nil, fmt.Errorf("decode wiki plan: %w", err)
	}
	if plan.Version != wikiIngestPlanVersion {
		return nil, fmt.Errorf("unsupported wiki plan version %d", plan.Version)
	}
	for i := range plan.Updates {
		if plan.Updates[i].DocSummary == "" {
			plan.Updates[i].DocSummary = plan.DocSummaries[plan.Updates[i].KnowledgeID]
		}
	}
	return &plan, nil
}

// compactWikiDurablePlan stores one shared DocSummary per document instead of
// repeating it on every SlugUpdate, which pushes large plans past jsonb's limit.
func compactWikiDurablePlan(plan wikiDurablePlan) wikiDurablePlan {
	out := plan
	out.Updates = append([]SlugUpdate(nil), plan.Updates...)
	for i := range out.Updates {
		u := &out.Updates[i]
		if u.DocSummary == "" {
			continue
		}
		if out.DocSummaries == nil {
			out.DocSummaries = make(map[string]string)
		}
		out.DocSummaries[u.KnowledgeID] = u.DocSummary
		u.DocSummary = ""
	}
	return out
}

func lostWikiProgress(err error) bool {
	return errors.Is(err, types.ErrWikiProgressClaimLost) || errors.Is(err, types.ErrWikiProgressOwnerGone)
}

// prepare 冻结 Map/目录结果，然后只把未应用的贡献交给 Reduce；已完成页仍参与批次收尾。
func (b *wikiProgressBatch) prepare(
	ctx context.Context,
	s *wikiIngestService,
	ops,
	failed []WikiPendingOp,
	docs []*docIngestResult,
	updates map[string][]SlugUpdate,
	foldersByKID map[string][]string,
	batchCtx *WikiBatchContext,
) (map[string][]SlugUpdate, []*docIngestResult, []string, error) {
	if batchCtx.PlannedFolderID == nil {
		batchCtx.PlannedFolderID = make(map[string]string)
	}
	failedIDs := make(map[int64]bool, len(failed))
	for _, op := range failed {
		failedIDs[op.dbID] = true
	}
	docByID := make(map[string]*docIngestResult, len(docs))
	for _, doc := range docs {
		if doc != nil {
			docByID[doc.KnowledgeID] = doc
		}
	}
	pending := make(map[string][]SlugUpdate)
	var recoveredDocs []*docIngestResult
	var prepareErrors []error
	affectedSet := make(map[string]bool)
	for _, op := range ops {
		if failedIDs[op.dbID] {
			delete(b.canonical, op.KnowledgeID)
			continue
		}
		doc := docByID[op.KnowledgeID]
		group, recovered, changed, err := b.prepareDocument(
			ctx, s, op, doc, updates, foldersByKID[op.KnowledgeID], batchCtx,
		)
		if err != nil {
			// Only fully prepared documents may publish or hand off pages. Retain
			// the claim for the normal per-document retry/archival path.
			delete(b.canonical, op.KnowledgeID)
			delete(b.states, op.dbID)
			if doc != nil && doc.WikiSpan != nil {
				cleanup, cancel := wikiIngestCleanupContext(ctx)
				s.tracker().FailSpan(cleanup, doc.WikiSpan, "WIKI_PLAN_FAILED", "Could not prepare Wiki plan", err)
				cancel()
			}
			b.prepareFailed = append(b.prepareFailed, op)
			prepareErrors = append(prepareErrors, fmt.Errorf("prepare Wiki document %s: %w", op.KnowledgeID, err))
			continue
		}
		for _, u := range group {
			pending[u.Slug] = append(pending[u.Slug], u)
		}
		if recovered != nil {
			recoveredDocs = append(recoveredDocs, recovered)
		}
		for _, slug := range changed {
			affectedSet[slug] = true
		}
	}
	affected := make([]string, 0, len(affectedSet))
	for slug := range affectedSet {
		affected = append(affected, slug)
	}
	sort.Strings(affected)
	return pending, recoveredDocs, affected, errors.Join(prepareErrors...)
}

func (b *wikiProgressBatch) prepareDocument(
	ctx context.Context, s *wikiIngestService, op WikiPendingOp, doc *docIngestResult,
	updates map[string][]SlugUpdate, folders []string, batchCtx *WikiBatchContext,
) ([]SlugUpdate, *docIngestResult, []string, error) {
	var pending []SlugUpdate
	var recovered *docIngestResult
	var affected []string
	claim := b.claims[op.dbID]
	state := b.states[op.dbID]
	if state == nil || state.Plan == nil {
		plan := wikiDurablePlan{
			Version:        wikiIngestPlanVersion,
			Folders:        append([]string(nil), folders...),
			PlannedFolders: make(map[string]string),
		}
		if doc != nil {
			plan.Document = &wikiDurableDocument{
				KnowledgeID: doc.KnowledgeID,
				DocTitle:    doc.DocTitle,
				Summary:     doc.Summary,
				Pages:       doc.Pages,
				MapStats:    doc.MapStats,
			}
		}
		slugs := make([]string, 0)
		for slug, group := range updates {
			included := false
			for _, u := range group {
				if u.KnowledgeID == op.KnowledgeID {
					plan.Updates = append(plan.Updates, u)
					included = true
				}
			}
			if included {
				slugs = append(slugs, slug)
				plan.PlannedFolders[slug] = batchCtx.PlannedFolderID[slug]
			}
		}
		sort.Strings(slugs)
		if plan.Document != nil {
			// 文档索引也冻结规范化之后的 slug，避免恢复时仍指向 Map 的临时拼写。
			refs := make(map[string]string)
			for _, ref := range plan.Document.Pages {
				refs[ref.Slug] = ref.Title
			}
			for _, u := range plan.Updates {
				if _, exists := refs[u.Slug]; exists {
					continue
				}
				switch u.Type {
				case types.WikiPageTypeEntity, types.WikiPageTypeConcept:
					refs[u.Slug] = u.Item.Name
				case "summary":
					refs[u.Slug] = u.DocTitle
				}
			}
			plan.Document.Pages = nil
			for _, slug := range slugs {
				if title, ok := refs[slug]; ok {
					plan.Document.Pages = append(plan.Document.Pages, wikiIngestPageRef{Slug: slug, Title: title})
				}
			}
		}
		raw, err := json.Marshal(compactWikiDurablePlan(plan))
		if err != nil {
			return nil, nil, nil, err
		}
		// Retry the database write with the same output. Repeating Map
		// cannot fix a checkpoint failure and bills the whole document.
		for attempt := 1; attempt <= 3; attempt++ {
			state, err = b.repo.SaveWikiIngestPlan(ctx, claim, raw, slugs)
			if err == nil || ctx.Err() != nil || lostWikiProgress(err) {
				break
			}
			if attempt < 3 {
				select {
				case <-ctx.Done():
					return nil, nil, nil, ctx.Err()
				case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
				}
			}
		}
		if err != nil {
			if ctx.Err() == nil && !lostWikiProgress(err) {
				b.keepUnsavedPlan(claim, raw, slugs)
				b.stop(op.dbID, "Could not save Wiki plan after three writes")
			}
			return nil, nil, nil, err
		}
		b.states[op.dbID] = state
	}
	plan, err := decodeWikiDurablePlan(state)
	if err != nil {
		return nil, nil, nil, err
	}
	if plan.Document != nil {
		d := plan.Document
		recovered = &docIngestResult{
			KnowledgeID: d.KnowledgeID,
			DocTitle:    d.DocTitle,
			Summary:     d.Summary,
			Pages:       d.Pages,
			MapStats:    d.MapStats,
		}
		if doc != nil {
			recovered.WikiSpan = doc.WikiSpan
		}
	}
	progress := make(map[string]types.WikiIngestPageProgress, len(state.Pages))
	for _, p := range state.Pages {
		progress[p.Slug] = p
		if p.Applied {
			if err := b.finish(ctx, s, claim, p); err != nil {
				return nil, nil, nil, err
			}
			if p.Changed {
				affected = append(affected, p.Slug)
			}
		}
	}
	for _, u := range plan.Updates {
		p, ok := progress[u.Slug]
		if !ok {
			return nil, nil, nil, fmt.Errorf("wiki plan missing page progress: %s", u.Slug)
		}
		if !p.Applied {
			pending = append(pending, u)
		}
	}
	for slug, folder := range plan.PlannedFolders {
		batchCtx.PlannedFolderID[slug] = folder
	}
	return pending, recovered, affected, nil
}

// finish 只补已提交页面的收尾，不再次调用模型或写正文；失败保留 Applied 回执。
func (b *wikiProgressBatch) finish(
	ctx context.Context,
	s *wikiIngestService,
	claim types.WikiProgressClaim,
	p types.WikiIngestPageProgress,
) error {
	if p.EffectsDone {
		return nil
	}
	if p.Changed {
		finisher, ok := s.wikiService.(interfaces.WikiPageProgressFinisher)
		if !ok {
			return errors.New("wiki page service cannot resume applied page effects")
		}
		if err := finisher.ReconcileAppliedPage(
			types.WithoutWikiPageProgressCommit(ctx), claim.TenantID, claim.KnowledgeBaseID, p,
		); err != nil {
			return err
		}
	}
	return b.repo.FinishWikiPageEffects(ctx, types.WikiPageProgressCommit{
		Claims: []types.WikiProgressClaim{claim}, Slug: p.Slug,
	})
}

// reduce 将页面贡献与主页面写入绑定。模型失败、取消和延后写入都不能转成成功回执。
func (b *wikiProgressBatch) reduce(
	ctx context.Context,
	s *wikiIngestService,
	slug string,
	updates []SlugUpdate,
	call func(context.Context, []SlugUpdate) (bool, string, bool, bool, error),
) (bool, string, bool, bool, error) {
	commit := types.WikiPageProgressCommit{Slug: slug}
	seen := make(map[int64]bool)
	for _, u := range updates {
		op, ok := b.canonical[u.KnowledgeID]
		if !ok {
			return false, "", false, false, types.ErrWikiProgressPlanMissing
		}
		if !seen[op.dbID] {
			commit.Claims = append(commit.Claims, b.claims[op.dbID])
			seen[op.dbID] = true
		}
	}
	if len(commit.Claims) == 0 {
		return false, "", false, false, types.ErrWikiProgressPlanMissing
	}
	ctx = b.meter(ctx, commit.Claims...)
	changed, kind, additionFailed, deferred, err := call(types.WithWikiPageProgressCommit(ctx, &commit), updates)
	reason := wikiStopReason(err)
	if deferred {
		reason = wikiStopReason(ErrWikiWriteDroppedTableRows)
	}
	for _, claim := range commit.Claims {
		b.stop(claim.PendingOpID, reason)
	}
	if err != nil || deferred || additionFailed {
		return changed, kind, additionFailed, deferred, err
	}
	if !changed {
		// The no-op transaction also marks effects done for every contributor.
		return false, kind, false, false, b.repo.CompleteWikiPageNoop(ctx, commit)
	}
	for _, claim := range commit.Claims {
		page, err := b.repo.LoadWikiPageReceipt(ctx, claim, slug)
		if err != nil {
			return changed, kind, false, false, err
		}
		if !page.Applied {
			return changed, kind, false, false, types.ErrWikiProgressIncomplete
		}
		if err := b.finish(ctx, s, claim, page); err != nil {
			return changed, kind, false, false, err
		}
	}
	return changed, kind, false, false, nil
}

// settle 消费批尾尚未结算的任务；计数释放与删除队列同事务，避免重复扣减。
func (b *wikiProgressBatch) settle(ctx context.Context, s *wikiIngestService, ids []int64) error {
	var errs []error
	for _, id := range ids {
		if b.settlement != nil && b.settlement.isSettled(id) {
			continue
		}
		claim := b.claims[id]
		op, canonical := b.canonical[claim.KnowledgeID]
		canonical = canonical && op.dbID == id
		finalize := canonical && claim.Op == WikiOpIngest &&
			!attemptSuperseded(ctx, s.tracker(), claim.KnowledgeID, claim.Attempt)
		_, err := b.repo.SettleWikiIngestClaim(ctx, claim, finalize, !canonical)
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// affectedIdentities 按回执身份筛选统计页面；发布权限另由回执版本约束。
func (b *wikiProgressBatch) affectedIdentities(
	ctx context.Context,
	s *wikiIngestService,
	slugs []string,
) ([]string, map[string]string, error) {
	return b.pageIdentities(ctx, s, slugs, false)
}

// unsettledIdentities 筛选未结算贡献涉及的页面身份，供批尾交接；发布前仍须校验回执版本。
func (b *wikiProgressBatch) unsettledIdentities(
	ctx context.Context, s *wikiIngestService, slugs []string,
) ([]string, map[string]string, error) {
	return b.pageIdentities(ctx, s, slugs, true)
}

// pageIdentities 在 pendingOnly 时排除已结算文档；完整快照仅用于批次统计。
func (b *wikiProgressBatch) pageIdentities(
	ctx context.Context, s *wikiIngestService, slugs []string, pendingOnly bool,
) ([]string, map[string]string, error) {
	expected := make(map[string]map[string]bool)
	for _, op := range b.canonical {
		if pendingOnly && b.settlement.isSettled(op.dbID) {
			continue
		}
		var state *types.WikiIngestPlanState
		if b.settlement != nil {
			state, _ = b.settlement.settledState(op.dbID)
		}
		if state == nil {
			var err error
			state, err = b.repo.LoadWikiIngestPlan(ctx, b.claims[op.dbID])
			if err != nil {
				return nil, nil, err
			}
		}
		for _, page := range state.Pages {
			if !page.Applied || !page.Changed {
				continue
			}
			if expected[page.Slug] == nil {
				expected[page.Slug] = make(map[string]bool)
			}
			expected[page.Slug][page.PageID] = true
		}
	}
	ids := make(map[string]string)
	var affected []string
	for _, slug := range slugs {
		if ids[slug] != "" {
			continue
		}
		page, err := s.wikiService.GetPageBySlug(ctx, b.scopeID(), slug)
		if errors.Is(err, apprepo.ErrWikiPageNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if page != nil && expected[slug][page.ID] {
			ids[slug] = page.ID
			affected = append(affected, slug)
		}
	}
	return affected, ids, nil
}

func (b *wikiProgressBatch) scopeID() string {
	for _, claim := range b.claims {
		return claim.KnowledgeBaseID
	}
	return ""
}

// seedIdentities 让本批新文档沿用冻结计划的规范 slug，不把重启后的同名实体拆成两页。
// 已冻结的不同计划保持原值，不能为去重重写已经应用的贡献。
func (b *wikiProgressBatch) seedIdentities(batchCtx *WikiBatchContext) {
	batchCtx.frozenIdentityClaims = make(map[string]string)
	ids := make([]int64, 0, len(b.states))
	for id := range b.states {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		state := b.states[id]
		if state == nil || state.Plan == nil {
			continue
		}
		plan, err := decodeWikiDurablePlan(state)
		if err != nil {
			// prepareDocument reports this error against its owner. Do not
			// abort unrelated documents before their Map phase.
			continue
		}
		for _, u := range plan.Updates {
			if u.Type != types.WikiPageTypeEntity && u.Type != types.WikiPageTypeConcept {
				continue
			}
			identity := normalizeWikiIdentityTitle(u.Item.Name)
			if identity == "" {
				continue
			}
			key := u.Type + "\x00" + identity
			if batchCtx.frozenIdentityClaims[key] == "" {
				batchCtx.frozenIdentityClaims[key] = u.Slug
			}
		}
	}
}
