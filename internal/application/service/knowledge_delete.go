package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/common"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"golang.org/x/sync/errgroup"
)

// collectImageURLs extracts unique provider:// image URLs from image_info JSON strings.
func collectImageURLs(ctx context.Context, imageInfos []string) []string {
	seen := make(map[string]struct{})
	var urls []string
	for _, info := range imageInfos {
		if info == "" {
			continue
		}
		var images []*types.ImageInfo
		if err := json.Unmarshal([]byte(info), &images); err != nil {
			logger.Warnf(ctx, "Failed to parse image_info JSON: %v", err)
			continue
		}
		for _, img := range images {
			if img.URL != "" {
				if _, exists := seen[img.URL]; !exists {
					seen[img.URL] = struct{}{}
					urls = append(urls, img.URL)
				}
			}
		}
	}
	return urls
}

// mergeKnowledgeReleaseURLs unions ImageInfo URLs with derived catalog
// bindings for the knowledge entries being removed. Parsed documents often
// embed resource:// handles only in markdown; multimodal ImageInfo is empty
// until (or unless) those tasks finish, so attachment/extracted-image rows
// are the complete claim set. Source files stay out of this list: reparse
// and manual cleanup must keep the original document, and knowledge delete
// already removes FilePath separately.
//
// Only call this from a path that is removing the knowledge for good
// (executeKnowledgeDelete, ProcessKBDelete). Cleanup that runs before a
// re-index must keep collecting ImageInfo alone: the knowledge survives it,
// and DeleteFile marks the object deleted, so the re-claim that follows could
// not resolve the handles it dropped.
func mergeKnowledgeReleaseURLs(
	ctx context.Context,
	catalog interfaces.ResourceCatalog,
	knowledgeIDs []string,
	imageURLs []string,
) []string {
	seen := make(map[string]struct{}, len(imageURLs))
	out := make([]string, 0, len(imageURLs))
	add := func(url string) {
		url = strings.TrimSpace(url)
		if url == "" {
			return
		}
		if _, exists := seen[url]; exists {
			return
		}
		seen[url] = struct{}{}
		out = append(out, url)
	}
	for _, url := range imageURLs {
		add(url)
	}
	if catalog == nil || len(knowledgeIDs) == 0 {
		return out
	}
	refs, err := catalog.ListReferencesByOwner(ctx, types.ResourceOwnerKnowledge, knowledgeIDs...)
	if err != nil {
		logger.Warnf(ctx, "Failed to list knowledge resource bindings for release: %v", err)
		return out
	}
	for _, ref := range refs {
		add(ref)
	}
	return out
}

// knowledgeResourceOwners builds the releaser for a set of knowledge entries
// being deleted. A nil catalog (no resource registry) yields nil, which
// deleteExtractedImages treats as "delete unconditionally", i.e. the behaviour
// from before bindings were tracked.
func knowledgeResourceOwners(catalog interfaces.ResourceCatalog, knowledgeIDs ...string) *resourceReleaser {
	if catalog == nil || len(knowledgeIDs) == 0 {
		return nil
	}
	return &resourceReleaser{catalog: catalog, ownerType: types.ResourceOwnerKnowledge, ownerIDs: knowledgeIDs}
}

// resourceReleaser decides whether a stored file's bytes may be deleted along
// with the domain object that referenced them.
//
// A file can be claimed by more than one owner — an answer saved into the
// knowledge base shares the very blob the chat message still shows, and two
// knowledge entries can share an image. Deleting one owner must drop only that
// owner's claim; the bytes go away when the last claim does.
type resourceReleaser struct {
	catalog   interfaces.ResourceCatalog
	ownerType string
	ownerIDs  []string
}

// deletable drops this releaser's claims on ref and reports whether the bytes
// are now unreferenced.
//
// An unreadable binding count keeps the file. The cost of keeping it is an
// orphaned blob that a later delete can still reclaim; the cost of guessing
// wrong the other way is an image vanishing from a conversation or document
// that nobody deleted.
func (r *resourceReleaser) deletable(ctx context.Context, ref string) bool {
	if r == nil || r.catalog == nil {
		return true
	}
	remaining := int64(-1)
	for _, ownerID := range r.ownerIDs {
		count, err := r.catalog.Release(ctx, ref, r.ownerType, ownerID)
		if err != nil {
			logger.Warnf(ctx, "Failed to release resource %s from %s %s: %v",
				ref, r.ownerType, ownerID, err)
			return false
		}
		if count >= 0 {
			remaining = count
		}
	}
	// -1 means the reference is not a catalog handle: no claims to account
	// for, so fall back to deleting it as before.
	return remaining <= 0
}

// deleteExtractedImages deletes all extracted image files from storage.
// Standalone function — callable from both knowledgeService and knowledgeBaseService.
// Errors are logged but do not fail the overall deletion.
//
// releaser may be nil, in which case every file is deleted unconditionally.
func deleteExtractedImages(
	ctx context.Context,
	fileSvc interfaces.FileService,
	releaser *resourceReleaser,
	imageURLs []string,
) {
	deleteExtractedImagesWithResolver(ctx, func(string) interfaces.FileService { return fileSvc }, releaser, imageURLs)
}

func deleteExtractedImagesWithResolver(
	ctx context.Context,
	resolveSvc func(url string) interfaces.FileService,
	releaser *resourceReleaser,
	imageURLs []string,
) {
	if len(imageURLs) == 0 {
		return
	}
	logger.Infof(ctx, "Deleting %d extracted images", len(imageURLs))
	for _, url := range imageURLs {
		if isExternalHTTPURL(url) {
			continue
		}
		var fileSvc interfaces.FileService
		if resolveSvc != nil {
			fileSvc = resolveSvc(url)
		}
		// Never release catalog bindings if the explicit backend for this URL
		// could not be resolved — dropping bindings would strand the active row.
		if bad, err := isUnresolvedFileService(fileSvc); bad {
			logger.Errorf(ctx, "Failed to resolve storage backend for extracted image %s: %v", url, err)
			continue
		}
		if !releaser.deletable(ctx, url) {
			logger.Infof(ctx, "Keeping extracted image %s: another owner may still reference it", url)
			continue
		}
		if fileSvc != nil {
			if err := fileSvc.DeleteFile(ctx, url); err != nil {
				logger.Errorf(ctx, "Failed to delete extracted image %s: %v", url, err)
			}
		}
	}
}

// DeleteKnowledge deletes a knowledge entry and all related resources
func (s *knowledgeService) DeleteKnowledge(ctx context.Context, id string) error {
	plan, err := s.planKnowledgeDelete(ctx, []string{id})
	if err != nil {
		return err
	}
	if err := s.executeKnowledgeDelete(plan, true); err != nil {
		s.settleFailedDelete(ctx, plan, err)
		return err
	}
	return nil
}

// cleanupWikiOnKnowledgeDelete handles wiki pages when a source document is deleted.
//
// There are three sources of truth we must keep consistent:
//   - The knowledge row (being soft-deleted right now by the caller)
//   - Wiki pages whose source_refs include this knowledge
//   - Pending/in-flight wiki_ingest tasks that may create *new* pages pointing at it
//
// The function is deliberately best-effort and idempotent:
//   - It writes a tombstone + scrubs pending ingest ops so new pages cannot be
//     born with a stale source_ref (guards (a) queued ingest and (b) ingest
//     tasks mid-LLM call — both consult the tombstone before writing).
//   - It persists a retract task before reconciling existing pages (delete
//     if only source, or strip the source if shared), preserving retry evidence.
//     Crucially we DO NOT gate
//     enqueue on "pages currently exist": in the ingest/delete race the
//     knowledge may have pages that exist only after this function returns
//     (the ingest task fires later and, absent the tombstone, would have
//     created them). The retract handler re-queries ListPagesBySourceRef at
//     run time, so even with an empty PageSlugs it will do the right thing —
//     and at worst it's a cheap no-op.
func (s *knowledgeService) cleanupWikiOnKnowledgeDelete(ctx context.Context, knowledge *types.Knowledge) {
	if err := s.cleanupWikiReferences(ctx, knowledge, s.wikiChunkRefsForKnowledge(ctx, knowledge)); err != nil {
		logger.Warnf(ctx, "wiki cleanup failed: %v", err)
	}
}

func (s *knowledgeService) cleanupWikiReferences(
	ctx context.Context,
	knowledge *types.Knowledge,
	sourceChunkRefs map[string]bool,
) error {
	if knowledge == nil {
		return nil
	}
	kbID := knowledge.KnowledgeBaseID
	knowledgeID := knowledge.ID
	if kbID == "" || knowledgeID == "" {
		return nil
	}

	var cleanupErr error

	// (1) Tombstone + scrub pending ingest — must happen first so any
	// wiki_ingest task that wakes up between here and the retract enqueue
	// below sees "knowledge gone" and bails out.
	if s.redisClient != nil {
		key := WikiDeletedTombstoneKey(kbID, knowledgeID)
		if err := s.redisClient.Set(ctx, key, "1", wikiDeletedTTL).Err(); err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	if s.taskPendingRepo != nil {
		err := s.taskPendingRepo.DeleteByDedupKey(ctx, wikiTaskType, wikiTaskScope, kbID, knowledgeID, WikiOpIngest)
		if err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}

	// Pull title/summary from the knowledge itself — do NOT read them from
	// existing wiki pages. In the race window wiki pages may not exist yet,
	// and even when they do their "summary" is the LLM-extracted one which
	// we're about to invalidate anyway. The knowledge row still has the
	// original Title/FileName/Description, which is what the retract prompt
	// actually wants.
	docTitle := knowledge.Title
	if docTitle == "" {
		docTitle = knowledge.FileName
	}
	if docTitle == "" {
		docTitle = knowledgeID
	}
	docSummary := knowledge.Description

	// (2) Immediate reconciliation for pages already present. If ingest
	// hasn't run yet this simply finds nothing; that's fine — see (3).
	pages, err := s.wikiRepo.ListBySourceRef(ctx, kbID, knowledgeID)
	if err != nil {
		logger.Warnf(ctx, "wiki cleanup: failed to list pages by source ref %s: %v", knowledgeID, err)
		return errors.Join(cleanupErr, err)
	}

	// Prefer the on-disk summary if the summary page already exists (it's
	// richer than the raw user-provided description). Leave docSummary
	// untouched otherwise so we still pass something meaningful downstream.
	for _, page := range pages {
		if page.PageType == types.WikiPageTypeSummary && page.Summary != "" {
			docSummary = page.Summary
			break
		}
	}

	// Persist the retract page set before removing source refs. Otherwise an
	// enqueue failure would leave the retry unable to rediscover those pages.
	var pageSlugs, folderIDs []string
	for _, page := range pages {
		if page.PageType != types.WikiPageTypeIndex {
			pageSlugs = append(pageSlugs, page.Slug)
			folderIDs = append(folderIDs, page.FolderID)
		}
	}
	lang := types.LanguageFromContextOrDefault(ctx)
	tenantID, _ := types.TenantIDFromContext(ctx)
	if err := enqueueWikiRetract(ctx, s.task, s.taskPendingRepo, WikiRetractPayload{
		TenantID: tenantID, KnowledgeBaseID: kbID, KnowledgeID: knowledgeID,
		DocTitle: docTitle, DocSummary: docSummary, Language: lang,
		PageSlugs: pageSlugs, FolderIDs: uniqueWikiFolderIDs(folderIDs),
	}); err != nil {
		return errors.Join(cleanupErr, err)
	}

	var deletedSlugs []string
	for _, page := range pages {
		if page.PageType == types.WikiPageTypeIndex {
			continue
		}

		remaining := removeSourceRef(page.SourceRefs, knowledgeID)

		if len(remaining) == 0 {
			if err := s.wikiService.DeletePage(ctx, kbID, page.Slug); err != nil {
				logger.Warnf(ctx, "wiki cleanup: failed to delete page %s: %v", page.Slug, err)
				cleanupErr = errors.Join(cleanupErr, err)
			} else {
				deletedSlugs = append(deletedSlugs, page.Slug)
			}
		} else {
			page.SourceRefs = remaining
			page.ChunkRefs = removeChunkRefs(page.ChunkRefs, sourceChunkRefs)
			if err := s.wikiService.UpdatePageMeta(ctx, page); err != nil {
				logger.Warnf(ctx, "wiki cleanup: failed to update source refs for page %s: %v", page.Slug, err)
				cleanupErr = errors.Join(cleanupErr, err)
			}
		}
	}

	if len(deletedSlugs) > 0 {
		logger.Infof(ctx, "wiki cleanup: deleted %d pages after knowledge %s deletion: %v",
			len(deletedSlugs), knowledgeID, deletedSlugs)
	}

	return cleanupErr
}

func (s *knowledgeService) wikiChunkRefsForKnowledge(ctx context.Context, knowledge *types.Knowledge) map[string]bool {
	if knowledge == nil || s.chunkRepo == nil {
		return nil
	}
	chunks, err := s.chunkRepo.ListAllChunksByKnowledgeID(ctx, knowledge.TenantID, knowledge.ID)
	if err != nil {
		logger.Warnf(ctx, "wiki cleanup: failed to list chunks for knowledge %s: %v", knowledge.ID, err)
		return nil
	}
	refs := make(map[string]bool, len(chunks))
	for _, chunk := range chunks {
		if chunk == nil || chunk.ID == "" {
			continue
		}
		refs[chunk.ID] = true
	}
	return refs
}

// scrubWikiPendingIngest removes queued WikiOpIngest entries for a knowledge
// from task_pending_ops. Used by both the delete path (we're about to
// soft-delete the doc, no point ingesting it) and the reparse path (the
// old chunks are about to vanish, so any pending ingest would either race
// with the cleanup or no-op on an empty chunk set — and the post-process
// task will enqueue a fresh ingest once new chunks land anyway).
//
// Retract entries stay put — delete still needs them to unlink referencing
// pages, and reparse never enqueues retracts for the doc being reparsed.
// We pass op=WikiOpIngest so DeleteByDedupKey filters to the ingest rows
// only.
func (s *knowledgeService) scrubWikiPendingIngest(ctx context.Context, kbID, knowledgeID, reason string) {
	if s.taskPendingRepo == nil || kbID == "" || knowledgeID == "" {
		return
	}
	err := s.taskPendingRepo.DeleteByDedupKey(ctx, wikiTaskType, wikiTaskScope, kbID, knowledgeID, WikiOpIngest)
	if err != nil {
		logger.Warnf(ctx, "wiki %s: failed to scrub pending ingest ops for knowledge %s: %v", reason, knowledgeID, err)
		return
	}
	logger.Infof(ctx, "wiki %s: scrubbed pending ingest ops for knowledge %s", reason, knowledgeID)
}

// prepareWikiForReparse is the reparse counterpart to
// cleanupWikiOnKnowledgeDelete. It aligns reparse with the same "pending
// queue hygiene" the delete path already enforces, without taking any
// destructive action against existing pages.
//
// Why no retract / tombstone here: reparse is not a "K is gone" event, it's
// a "K's contribution is about to be swapped for a new version" event. The
// actual swap happens asynchronously inside mapOneDocument (see its
// oldPageSlugs handling) — that's where we have both the old page set and
// the freshly extracted candidate slugs, which is exactly the information
// the WikiPageModifyUserPrompt needs to do a correct replace-not-append.
//
// So the only thing worth doing synchronously at reparse time is keeping
// the Redis pending list clean so the re-ingest enqueued by
// KnowledgePostProcess doesn't race with a stale ingest op that would
// fire mid-flight against zero chunks.
func (s *knowledgeService) prepareWikiForReparse(ctx context.Context, knowledge *types.Knowledge) {
	if knowledge == nil {
		return
	}
	kbID := knowledge.KnowledgeBaseID
	knowledgeID := knowledge.ID
	if kbID == "" || knowledgeID == "" {
		return
	}
	s.scrubWikiPendingIngest(ctx, kbID, knowledgeID, "reparse")
}

// removeSourceRef removes entries from source_refs that match a knowledge ID.
// Handles both old format ("knowledgeID") and new format ("knowledgeID|title").
func removeSourceRef(refs types.StringArray, knowledgeID string) types.StringArray {
	var result types.StringArray
	for _, ref := range refs {
		if types.WikiSourceRefMatchesKnowledge(ref, knowledgeID) {
			continue
		}
		result = append(result, ref)
	}
	return result
}

func removeChunkRefs(refs types.StringArray, removed map[string]bool) types.StringArray {
	if len(refs) == 0 || len(removed) == 0 {
		return refs
	}
	result := make(types.StringArray, 0, len(refs))
	for _, ref := range refs {
		if removed[ref] {
			continue
		}
		result = append(result, ref)
	}
	return result
}

type knowledgeVectorDeleteGroup struct {
	VectorStoreID    string
	EmbeddingModelID string
	Type             string
	KnowledgeIDs     []string
}

func buildKnowledgeVectorDeleteGroups(
	knowledges []*types.Knowledge,
	knowledgeBases map[string]*types.KnowledgeBase,
) []knowledgeVectorDeleteGroup {
	type groupKey struct {
		VectorStoreID    string
		EmbeddingModelID string
		Type             string
	}

	grouped := make(map[groupKey][]string)
	for _, knowledge := range knowledges {
		if knowledge == nil {
			continue
		}
		var vectorStoreID string
		if kb := knowledgeBases[knowledge.KnowledgeBaseID]; kb != nil && kb.VectorStoreID != nil {
			vectorStoreID = strings.TrimSpace(*kb.VectorStoreID)
		}
		key := groupKey{
			VectorStoreID:    vectorStoreID,
			EmbeddingModelID: knowledge.EmbeddingModelID,
			Type:             knowledge.Type,
		}
		grouped[key] = append(grouped[key], knowledge.ID)
	}

	groups := make([]knowledgeVectorDeleteGroup, 0, len(grouped))
	for key, knowledgeIDs := range grouped {
		groups = append(groups, knowledgeVectorDeleteGroup{
			VectorStoreID:    key.VectorStoreID,
			EmbeddingModelID: key.EmbeddingModelID,
			Type:             key.Type,
			KnowledgeIDs:     knowledgeIDs,
		})
	}
	return groups
}

// deleteClaimMessage is recorded while a row is claimed for deletion so a
// stranded 'deleting' row explains itself if the delete fails midway.
const deleteClaimMessage = "deleting"

// shouldDequeueParseTasks reports whether a delete claim needs to sweep queued
// parse tasks: every in-flight parse status owns queued work, including the
// finalizing fan-out window where most subtasks are enqueued.
//
// 'deleting' is included even though isInFlightParseStatus excludes it on
// purpose. The HTTP handler pre-claims the row as 'deleting' so enrichment
// fan-out stops at request time, which means a worker that plans afterwards
// replans against a row that already reads 'deleting'. Skipping the sweep there
// would leave every queued subtask alive, which is exactly the orphan backlog
// this sweep exists to prevent. The pass is idempotent and only runs for
// claims, never for the cancel path.
func shouldDequeueParseTasks(status string) bool {
	return isInFlightParseStatus(status) || status == types.ParseStatusDeleting
}

// PreclaimKnowledgeDeletion claims rows for deletion from the request path.
//
// Doing this in the request thread is what makes a delete look immediate to the
// user: the delete task itself waits in the low priority queue, and until it
// runs the row still reads 'processing', so enrichment keeps fanning out
// subtasks that the worker then has to sweep. The claim is a compare-and-set on
// each caller snapshot, so a stale snapshot, a row another delete already owns,
// or a row that moved to another knowledge base is left to the worker, which
// replans and classifies the current state.
//
// Both steps are best-effort by design: the delete task has already been
// admitted by the time this runs, and the worker repeats the claim, so a
// failure here only delays the claim instead of failing the request.
func (s *knowledgeService) PreclaimKnowledgeDeletion(
	ctx context.Context, knowledgeList []*types.Knowledge,
) {
	if len(knowledgeList) == 0 {
		return
	}
	// Detached from the request on purpose: the client hangs up on exactly the
	// deletes that take longest, and those are the ones where the claim matters
	// most. A cancelled request context would fail every write below and leave
	// the rows to the worker. Bounded so a database that stopped answering
	// cannot pin the handler.
	//
	// The claim and the signal take separate budgets. Sharing one made the signal
	// the first thing to die: a slow claim exhausted the window, and the inspector
	// reads an expired context as "no active tasks", so nothing was signalled and
	// nothing was logged either.
	base := context.WithoutCancel(ctx)

	// Claims are grouped by (knowledge base, snapshot status) because the
	// compare-and-set lives in the WHERE clause: one statement per group instead
	// of one per document, which is what makes a knowledge-base-wide delete stay
	// bounded on the request path.
	type claimGroup struct {
		tenantID uint64
		kbID     string
		status   string
	}
	groups := make(map[claimGroup][]string)
	ids := make([]string, 0, len(knowledgeList))
	for _, knowledge := range knowledgeList {
		if knowledge == nil || knowledge.ID == "" {
			continue
		}
		ids = append(ids, knowledge.ID)
		if knowledge.TenantID == 0 || knowledge.KnowledgeBaseID == "" || knowledge.ParseStatus == "" {
			// The worker re-reads the row and claims it with its full identity.
			continue
		}
		group := claimGroup{
			tenantID: knowledge.TenantID,
			kbID:     knowledge.KnowledgeBaseID,
			status:   knowledge.ParseStatus,
		}
		groups[group] = append(groups[group], knowledge.ID)
	}
	claimCtx, cancelClaim := context.WithTimeout(base, preclaimClaimTimeout)
	defer cancelClaim()
	claimed := int64(0)
	for group, groupIDs := range groups {
		groupClaimed := int64(0)
		for start := 0; start < len(groupIDs); start += preclaimClaimChunkSize {
			end := min(start+preclaimClaimChunkSize, len(groupIDs))
			// Chunked because every id rides in the statement as a bind parameter,
			// and both drivers have a hard parameter limit. Above it the whole
			// statement fails and the preclaim silently becomes worker-only work,
			// which is the cost this path exists to avoid.
			rows, err := s.repo.ClaimKnowledgeForDeletion(
				claimCtx, group.tenantID, group.kbID, group.status, groupIDs[start:end], deleteClaimMessage,
			)
			if err != nil {
				logger.Warnf(claimCtx,
					"PreclaimKnowledgeDeletion: claim %d rows of knowledge base %s failed, "+
						"falling back to the delete worker: %v", end-start, group.kbID, err)
				continue
			}
			groupClaimed += rows
		}
		claimed += groupClaimed
		// A row that was not claimed went stale: a finishing subtask rewrote it,
		// a concurrent delete owns it, or it was soft deleted. Nothing is decided
		// here - the worker re-reads and classifies each one - but a shortfall is
		// the regression signal for this whole optimisation, so it is a warning
		// carrying the group it happened in and a sample of the row ids.
		if shortfall := int64(len(groupIDs)) - groupClaimed; shortfall > 0 {
			logger.Warnf(base,
				"PreclaimKnowledgeDeletion: knowledge base %s claimed %d of %d rows in status %q, "+
					"%d left to the delete worker (sample ids: %v)",
				group.kbID, groupClaimed, len(groupIDs), group.status, shortfall,
				sampleClaimIDs(groupIDs, preclaimMissSampleSize))
		}
	}
	logger.Infof(base,
		"PreclaimKnowledgeDeletion: claimed %d of %d knowledge entries for deletion", claimed, len(ids))

	// Stop the workers already running these rows' tasks. Unconditional: the
	// user asked for the rows to go away, and a stale snapshot does not mean
	// their running tasks should keep burning compute.
	targets := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		targets[id] = struct{}{}
	}
	signalCtx, cancelSignal := context.WithTimeout(base, preclaimSignalTimeout)
	defer cancelSignal()
	s.signalActiveCancellationForIDs(signalCtx, targets)
}

// sampleClaimIDs returns at most limit ids for a shortfall warning, so a large
// knowledge base cannot turn one log line into thousands.
func sampleClaimIDs(ids []string, limit int) []string {
	if len(ids) <= limit {
		return ids
	}
	return ids[:limit]
}

// DeleteKnowledgeList deletes a knowledge entry and all related resources
func (s *knowledgeService) DeleteKnowledgeList(ctx context.Context, ids []string) error {
	return s.deleteKnowledgeList(ctx, ids)
}

// maxDeleteErrorMessageBytes caps the failure reason stored on a knowledge row.
// It matches the cap the dead-letter callback applies, so the same failure reads
// the same however it is reported.
const maxDeleteErrorMessageBytes = 1024

// deleteSettleTimeout bounds the detached write that records a failed delete,
// so a database that stopped answering cannot pin a worker indefinitely.
const deleteSettleTimeout = 30 * time.Second

// preclaimClaimTimeout bounds the detached write that claims rows on the request
// path. It is deliberately shorter than the settle write: claiming is an
// optimisation, and a database that is this slow has already made the worker the
// faster path.
const preclaimClaimTimeout = 10 * time.Second

// preclaimSignalTimeout bounds the detached queue signal that follows the claim.
// It needs its own budget: sharing the claim's made the signal the first thing to
// die when the database was slow, and the inspector reads an expired context as
// "no active tasks" without logging anything, so the loss was invisible.
const preclaimSignalTimeout = 5 * time.Second

// preclaimClaimChunkSize caps how many ids ride in one claim statement. Every id
// is a bind parameter and both drivers have a hard limit (PostgreSQL 65535,
// SQLite 32766); a knowledge base above it would fail the statement and quietly
// leave the whole claim to the delete worker.
const preclaimClaimChunkSize = 1000

// preclaimMissSampleSize caps how many row ids a claim shortfall warning prints.
const preclaimMissSampleSize = 10

// deleteKnowledgeList runs a batch delete.
//
// Every failure settles the rows this call already claimed, whoever the caller
// is. Settling cannot abort a retry: the next attempt re-reads those rows (now
// "failed") into a fresh snapshot and claims them again, and a claim matches
// whatever status the snapshot carries. Without the settlement a failed delete
// would leave its claimed rows invisible in "deleting" until housekeeping
// rewrites them over an hour later with a generic message, and queued deletes
// would rely on a dead-letter callback that never runs for terminal errors.
func (s *knowledgeService) deleteKnowledgeList(ctx context.Context, ids []string) error {
	plan, err := s.planKnowledgeDelete(ctx, ids)
	if err != nil {
		return err
	}
	if err := s.executeKnowledgeDelete(plan, false); err != nil {
		s.settleFailedDelete(ctx, plan, err)
		return err
	}
	return nil
}

// settleFailedDelete records a failed delete on the rows it already claimed.
//
// A claimed row sits in the transient deleting state, which is invisible to
// normal queries. Left alone it stays there until housekeeping rewrites it after
// max(1h, DocumentProcessTimeout) + 10m with a generic "recovered by
// housekeeping" message, so the user watches a document stuck mid-delete and
// never learns the cause.
//
// Rows another delete already removed, or another delete is currently working
// on, are skipped by the repository's compare-and-set: it only touches rows that
// are still active and still "deleting".
func (s *knowledgeService) settleFailedDelete(
	ctx context.Context,
	plan *knowledgeDeletePlan,
	cause error,
) {
	if plan == nil || cause == nil {
		return
	}
	message := common.TruncateUTF8Bytes("delete failed: "+deleteFailureReason(cause),
		maxDeleteErrorMessageBytes)
	// The cause is very often this call's own context: an asynq task that ran
	// out of its Timeout, or a client that hung up mid-request. Settling on
	// plan.ctx would then fail with "context canceled" and leave the row in
	// deleting — exactly the zombie this function exists to prevent. Write on a
	// context detached from that cancellation, bounded so a dead database cannot
	// hold the worker.
	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deleteSettleTimeout)
	defer cancel()
	for _, knowledge := range plan.knowledge {
		if knowledge == nil {
			continue
		}
		updated, err := s.repo.UpdateActiveDeletingKnowledgeColumns(
			settleCtx,
			knowledge.TenantID,
			knowledge.KnowledgeBaseID,
			knowledge.ID,
			map[string]interface{}{
				"parse_status":  types.ParseStatusFailed,
				"error_message": message,
			},
		)
		if err != nil {
			logger.Warnf(ctx, "delete failure: failed to mark knowledge %s as failed: %v", knowledge.ID, err)
			continue
		}
		if updated {
			logger.Infof(ctx, "delete failure recorded on knowledge %s", knowledge.ID)
		}
	}
}

// deleteFailureReason renders a cause for the user-facing error_message column,
// dropping queue-control sentinels: "skip retry after task error" describes how
// the queue treats the task, not why the delete failed.
func deleteFailureReason(cause error) string {
	return strings.TrimSuffix(cause.Error(), ": "+asynq.SkipRetry.Error())
}

func (s *knowledgeService) executeKnowledgeDelete(plan *knowledgeDeletePlan, single bool) error {
	if len(plan.ids) == 0 {
		return nil
	}
	ctx, ids, knowledgeList := plan.ctx, plan.ids, plan.knowledge
	knowledgeBases, kbFileServices := plan.kbs, plan.files
	tenantInfo, _ := types.TenantInfoFromContext(ctx)

	// Mark all as deleting first to prevent async task conflicts.
	// The claim is a compare-and-set on the snapshot taken while planning: a
	// snapshot that went stale (a finishing enrich subtask rewrote updated_at,
	// or a concurrent delete already claimed the row) must not overwrite
	// whatever the row has become, so it is re-read once and classified.
	// Remember which entries still had queued / in-flight downstream tasks
	// so we can dequeue them in one pass after a successful claim.
	var inFlightIDs []string
	remaining := make(map[string]struct{}, len(knowledgeList))
	for _, knowledge := range knowledgeList {
		prev := knowledge.ParseStatus
		before := *knowledge
		if !plan.rowsDeleted {
			claimed, err := s.repo.MarkKnowledgeDeleting(ctx, &before, deleteClaimMessage)
			if err != nil {
				logger.GetLogger(ctx).WithField("error", err).WithField("knowledge_id", knowledge.ID).
					Errorf("DeleteKnowledgeList failed to claim knowledge for deletion")
				return err
			}
			if !claimed {
				// Stale snapshot: re-read once and classify the current row.
				current, rerr := s.repo.GetKnowledgeByIDOnly(ctx, before.ID)
				switch {
				case errors.Is(rerr, apprepo.ErrKnowledgeNotFound) || (rerr == nil && current == nil):
					// Already gone: idempotent success. The row is dropped from
					// the plan so nothing below touches a document that another
					// delete already removed.
					logger.Infof(ctx, "knowledge %s already deleted, skipping", before.ID)
					continue
				case rerr != nil:
					return fmt.Errorf("reread knowledge %s for delete claim: %w", before.ID, rerr)
				case current.KnowledgeBaseID != before.KnowledgeBaseID:
					return fmt.Errorf("knowledge %s moved to another knowledge base: %w",
						before.ID, asynq.SkipRetry)
				case current.ParseStatus != types.ParseStatusDeleting:
					// The row is still here and the user still wants it gone: its
					// snapshot only went stale because parsing moved it on
					// (processing -> finalizing, or a finalize/complete handoff).
					// Retry instead of giving up. The next attempt re-reads this row
					// as its snapshot, claims it, and finishes the whole batch;
					// returning a terminal error here would strand every row claimed
					// before this point, with no retry left to finish them.
					return fmt.Errorf("knowledge %s changed to %s while claiming for deletion",
						before.ID, current.ParseStatus)
				}
				// Already deleting: another delete owns the row, treat as claimed.
			}
		}
		knowledge.ParseStatus = types.ParseStatusDeleting
		remaining[knowledge.ID] = struct{}{}
		if shouldDequeueParseTasks(prev) {
			inFlightIDs = append(inFlightIDs, knowledge.ID)
		}
	}
	if len(remaining) == 0 {
		logger.Infof(ctx, "All %d knowledge entries were already deleted", len(plan.ids))
		return nil
	}
	if len(remaining) != len(knowledgeList) {
		keptIDs := make([]string, 0, len(remaining))
		for _, id := range ids {
			if _, ok := remaining[id]; ok {
				keptIDs = append(keptIDs, id)
			}
		}
		keptKnowledge := make([]*types.Knowledge, 0, len(remaining))
		for _, knowledge := range knowledgeList {
			if _, ok := remaining[knowledge.ID]; ok {
				keptKnowledge = append(keptKnowledge, knowledge)
			}
		}
		ids, knowledgeList = keptIDs, keptKnowledge
	}
	logger.Infof(ctx, "Marked %d knowledge entries as deleting", len(knowledgeList))

	// Best-effort dequeue of downstream tasks for in-flight entries.
	// Workers also check deletion state; this avoids waking them unnecessarily.
	s.dequeueKnowledgeTasksForIDs(ctx, inFlightIDs)

	// Image claims belong to rows that survived the claim; a row another delete
	// already removed must not have its images released here.
	chunkImageInfos := make([]interfaces.ChunkImageInfo, 0, len(plan.imageInfo))
	for _, ci := range plan.imageInfo {
		if _, ok := remaining[ci.KnowledgeID]; ok {
			chunkImageInfos = append(chunkImageInfos, ci)
		}
	}
	knowledgeToKB := make(map[string]string)
	for _, k := range knowledgeList {
		knowledgeToKB[k.ID] = k.KnowledgeBaseID
	}
	kbImageInfos := make(map[string][]string) // kbID → []imageInfo JSON
	for _, ci := range chunkImageInfos {
		kbID := knowledgeToKB[ci.KnowledgeID]
		kbImageInfos[kbID] = append(kbImageInfos[kbID], ci.ImageInfo)
	}
	kbImageURLs := make(map[string][]string) // kbID → []imageURL (deduplicated)
	for kbID, infos := range kbImageInfos {
		kbImageURLs[kbID] = collectImageURLs(ctx, infos)
	}
	kbKnowledgeIDs := make(map[string][]string) // kbID → knowledge IDs releasing their claims
	for _, k := range knowledgeList {
		kbKnowledgeIDs[k.KnowledgeBaseID] = append(kbKnowledgeIDs[k.KnowledgeBaseID], k.ID)
	}
	for kbID, ids := range kbKnowledgeIDs {
		kbImageURLs[kbID] = mergeKnowledgeReleaseURLs(ctx, s.resourceCatalog, ids, kbImageURLs[kbID])
	}

	wg := errgroup.Group{}
	// 2. Delete knowledge embeddings from vector store
	wg.Go(func() error {
		tenantID := types.MustTenantIDFromContext(ctx)
		for _, group := range buildKnowledgeVectorDeleteGroups(knowledgeList, knowledgeBases) {
			// Wiki-only knowledge never had embeddings written to the vector store,
			// and its EmbeddingModelID is intentionally empty. Skip the whole group
			// to avoid the spurious "model ID cannot be empty" failure.
			if strings.TrimSpace(group.EmbeddingModelID) == "" {
				logger.Infof(ctx, "Skipping vector store cleanup for %d knowledge entries without embedding model", len(group.KnowledgeIDs))
				continue
			}

			var vectorStoreID *string
			if group.VectorStoreID != "" {
				storeID := group.VectorStoreID
				vectorStoreID = &storeID
			}
			retrieveEngine, err := retriever.CreateRetrieveEngineForKB(
				ctx, s.retrieveEngine, s.ownership, tenantID, vectorStoreID)
			if err != nil {
				logger.GetLogger(ctx).WithField("error", err).Errorf("DeleteKnowledge delete knowledge embedding failed")
				return err
			}
			embeddingModel, err := s.modelService.GetEmbeddingModel(ctx, group.EmbeddingModelID)
			if err != nil {
				logger.GetLogger(ctx).WithField("error", err).Errorf("DeleteKnowledge get embedding model failed")
				return err
			}
			if err := retrieveEngine.DeleteByKnowledgeIDList(ctx, group.KnowledgeIDs, embeddingModel.GetDimensions(), group.Type); err != nil {
				logger.GetLogger(ctx).
					WithField("error", err).
					Errorf("DeleteKnowledge delete knowledge embedding failed")
				return err
			}
		}
		return nil
	})

	// 3. Clean wiki pages before deleting chunks so cleanup can still identify
	// which chunk_refs belonged to each source document.
	for _, knowledge := range knowledgeList {
		kb := knowledgeBases[knowledge.KnowledgeBaseID]
		if kb != nil && kb.IsWikiEnabled() {
			s.cleanupWikiOnKnowledgeDelete(ctx, knowledge)
		}
	}

	// 4. Delete all chunks associated with this knowledge
	wg.Go(func() error {
		if err := s.chunkRepo.DeleteByKnowledgeList(ctx, tenantInfo.ID, ids); err != nil {
			logger.GetLogger(ctx).WithField("error", err).Errorf("DeleteKnowledge delete chunks failed")
			return err
		}
		return nil
	})

	// Delete the knowledge graph
	wg.Go(func() error {
		namespaces := []types.NameSpace{}
		for _, knowledge := range knowledgeList {
			namespaces = append(
				namespaces,
				types.NameSpace{KnowledgeBase: knowledge.KnowledgeBaseID, Knowledge: knowledge.ID},
			)
		}
		if err := s.graphEngine.DelGraph(ctx, namespaces); err != nil {
			logger.GetLogger(ctx).WithField("error", err).Errorf("DeleteKnowledge delete knowledge graph failed")
			return err
		}
		return nil
	})

	if err := wg.Wait(); err != nil {
		return err
	}
	for _, knowledgeID := range ids {
		if err := s.repo.DeleteKnowledgeTagRelations(ctx, knowledgeID); err != nil {
			logger.Warnf(ctx, "Failed to delete tag relations for knowledge %s: %v", knowledgeID, err)
		}
	}
	// 6. Delete the knowledge rows FIRST, then drop their physical files. See
	// Deferring file removal until the rows are
	// gone avoids "file missing but row present" zombies that break reparse /
	// re-delete when an earlier cleanup step failed (issue #2192). A failure below
	// only orphans storage.
	//
	// The soft delete also arbitrates the side effects below: it is the only
	// point where two concurrent deletes of the same document are ordered, so a
	// delete that arrives second must learn it owns none of these rows instead of
	// deducting storage and writing an audit record a second time.
	ownedIDs := ids
	if !plan.rowsDeleted {
		// The soft delete and the tenant's storage deduction commit together, so a
		// document is either gone and uncharged, or still present and still
		// counted. Deducting in a separate statement left the tenant over-reporting
		// usage whenever that statement failed, with no path to recover.
		//
		// The replacement path sets rowsDeleted because ReplaceKnowledge already
		// retired the row, and that transaction charged the same deduction: any
		// charge left here would deduct a replaced document twice.
		reported, _, err := s.repo.DeleteKnowledgeListReportingAndChargeStorage(ctx, tenantInfo.ID, ids)
		if err != nil {
			return err
		}
		ownedIDs = reported
	}
	owned := make(map[string]struct{}, len(ownedIDs))
	for _, id := range ownedIDs {
		owned[id] = struct{}{}
	}
	if len(owned) == 0 {
		logger.Infof(ctx, "DeleteKnowledge: all %d rows were already removed by a concurrent delete", len(ids))
		return nil
	}
	if len(owned) != len(ids) {
		logger.Warnf(ctx, "DeleteKnowledge: %d of %d rows were already removed by a concurrent delete",
			len(ids)-len(owned), len(ids))
	}

	kbPathResolvers := make(map[string]func(string) interfaces.FileService, len(knowledgeBases))
	for kbID, kb := range knowledgeBases {
		kbPathResolvers[kbID] = s.newPathFileServiceResolver(ctx, kb, kbFileServices[kbID])
	}

	sourceOwnersByPath := make(map[string][]string)
	sourcePathKB := make(map[string]string)
	var sourcePaths []string
	for _, knowledge := range knowledgeList {
		// Only rows this call removed still own their source files; a concurrent
		// delete that released them first must not release them twice.
		if _, ok := owned[knowledge.ID]; !ok {
			continue
		}
		p := strings.TrimSpace(knowledge.FilePath)
		if p == "" {
			continue
		}
		if _, seen := sourcePathKB[p]; !seen {
			sourcePathKB[p] = knowledge.KnowledgeBaseID
			sourcePaths = append(sourcePaths, p)
		}
		sourceOwnersByPath[p] = append(sourceOwnersByPath[p], knowledge.ID)
	}
	for _, filePath := range sourcePaths {
		kbID := sourcePathKB[filePath]
		fSvc := kbPathResolvers[kbID](filePath)
		if bad, err := isUnresolvedFileService(fSvc); bad {
			logger.GetLogger(ctx).WithField("error", err).Errorf("DeleteKnowledge resolve storage backend failed")
			continue
		}
		releaser := knowledgeResourceOwners(s.resourceCatalog, sourceOwnersByPath[filePath]...)
		if !releaser.deletable(ctx, filePath) {
			logger.Infof(ctx, "Keeping source file %s: another owner still references it", filePath)
			continue
		}
		if fSvc != nil {
			if err := fSvc.DeleteFile(ctx, filePath); err != nil {
				logger.GetLogger(ctx).WithField("error", err).Errorf("DeleteKnowledge delete file failed")
			}
		}
	}
	// Delete extracted images per KB, resolving self-describing resource:// and
	// storage:// references to their own bound backend.
	for kbID, urls := range kbImageURLs {
		if kbFileServices[kbID] == nil {
			logger.Warnf(ctx, "No file service for KB %s, skipping %d image deletions", kbID, len(urls))
			continue
		}
		deleteExtractedImagesWithResolver(
			ctx,
			kbPathResolvers[kbID],
			knowledgeResourceOwners(s.resourceCatalog, kbKnowledgeIDs[kbID]...),
			urls,
		)
	}
	byKB := make(map[string][]*types.Knowledge)
	for i := range knowledgeList {
		knowledge := knowledgeList[i]
		// Audit only the rows this call removed: a concurrent delete already
		// recorded them, and a second entry would misreport the operation.
		if _, ok := owned[knowledge.ID]; !ok {
			continue
		}
		byKB[knowledge.KnowledgeBaseID] = append(byKB[knowledge.KnowledgeBaseID], knowledge)
	}
	for kbID, knowledges := range byKB {
		// Deleted documents simply drop out of the description aggregation;
		// the refresh recomputes counts and topics from what remains.
		_ = requestKnowledgeBaseProfileRefresh(ctx, s.task, knowledgeBases[kbID], false)
		knowledgeIDs := make([]string, 0, len(knowledges))
		titles := make([]string, 0, len(knowledges))
		for _, knowledge := range knowledges {
			knowledgeIDs = append(knowledgeIDs, knowledge.ID)
			titles = append(titles, knowledge.Title)
		}
		details := map[string]any{"count": len(knowledgeIDs)}
		if len(knowledgeIDs) <= 20 {
			details["knowledge_ids"] = knowledgeIDs
		}
		kbActivityAppendSampleTitles(details, titles...)
		if single {
			knowledge := knowledges[0]
			recordKBActivity(ctx, s.audit, tenantInfo.ID, kbID, types.AuditActionKnowledgeDeleted,
				"knowledge", knowledge.ID, types.AuditOutcomeSuccess,
				map[string]any{"title": knowledge.Title, "type": knowledge.Type})
			continue
		}
		recordKBActivity(ctx, s.audit, tenantInfo.ID, kbID, types.AuditActionKnowledgeBatchDeleted,
			"knowledge", "", types.AuditOutcomeSuccess, details)
	}
	return nil
}

func (s *knowledgeService) cleanupKnowledgeResources(ctx context.Context, knowledge *types.Knowledge) error {
	logger.GetLogger(ctx).Infof("Cleaning knowledge resources before manual update, knowledge ID: %s", knowledge.ID)

	var cleanupErr error

	if knowledge.ParseStatus == types.ManualKnowledgeStatusDraft && knowledge.StorageSize == 0 {
		// Draft without indexed data, skip cleanup.
		return nil
	}

	kb, err := knowledgeWriteKB(ctx, s.kbService, knowledge)
	if err != nil {
		return fmt.Errorf("resolve cleanup knowledge base: %w", err)
	}
	tenantInfo := ctx.Value(types.TenantInfoContextKey).(*types.Tenant)
	if knowledge.EmbeddingModelID != "" {
		retrieveEngine, err := retriever.CreateRetrieveEngineForKB(
			ctx, s.retrieveEngine, s.ownership, tenantInfo.ID, kb.VectorStoreID)
		if err != nil {
			logger.GetLogger(ctx).WithField("error", err).Error("Failed to init retrieve engine during cleanup")
			cleanupErr = errors.Join(cleanupErr, err)
		} else {
			embeddingModel, modelErr := s.modelService.GetEmbeddingModel(ctx, knowledge.EmbeddingModelID)
			if modelErr != nil {
				logger.GetLogger(ctx).WithField("error", modelErr).Error("Failed to get embedding model during cleanup")
				cleanupErr = errors.Join(cleanupErr, modelErr)
			} else {
				if err := retrieveEngine.DeleteByKnowledgeIDList(ctx, []string{knowledge.ID}, embeddingModel.GetDimensions(), knowledge.Type); err != nil {
					logger.GetLogger(ctx).WithField("error", err).Error("Failed to delete manual knowledge index")
					cleanupErr = errors.Join(cleanupErr, err)
				}
			}
		}
	}

	// Collect image URLs before chunks are deleted
	fileSvc := s.resolveFileService(ctx, kb)
	chunkImageInfos, imgErr := s.chunkService.GetRepository().ListImageInfoByKnowledgeIDs(ctx, tenantInfo.ID, []string{knowledge.ID})
	if imgErr != nil {
		logger.GetLogger(ctx).WithField("error", imgErr).Error("Failed to collect image URLs for cleanup")
		cleanupErr = errors.Join(cleanupErr, imgErr)
	}
	var imageInfoStrs []string
	for _, ci := range chunkImageInfos {
		imageInfoStrs = append(imageInfoStrs, ci.ImageInfo)
	}
	// Release only what ImageInfo accounts for. This cleanup runs before the
	// knowledge is re-indexed (manual update, reparse, move with reparse), not
	// before it goes away, and the re-claim in triggerManualProcessing can only
	// succeed while the object is alive: DeleteFile marks the resource deleted,
	// and Bind resolves through a state=active lookup, so the handle could never
	// be re-bound. Unioning in catalog bindings here would therefore delete
	// markdown-only images that the new body still references. The paths that
	// actually remove a knowledge entry do union -- see mergeKnowledgeReleaseURLs.
	imageURLs := collectImageURLs(ctx, imageInfoStrs)
	// Preserve the document's own source file: reparse/moveKnowledgeReparse
	// runs after this cleanup and still needs knowledge.FilePath intact.
	if knowledge.FilePath != "" && len(imageURLs) > 0 {
		filtered := make([]string, 0, len(imageURLs))
		for _, url := range imageURLs {
			if url != knowledge.FilePath {
				filtered = append(filtered, url)
			}
		}
		imageURLs = filtered
	}

	if err := s.chunkRepo.DeleteChunksByKnowledgeID(ctx, knowledge.TenantID, knowledge.ID); err != nil {
		logger.GetLogger(ctx).WithField("error", err).Error("Failed to delete manual knowledge chunks")
		cleanupErr = errors.Join(cleanupErr, err)
	}

	// Delete extracted images after chunks are deleted. The claims released
	// here are re-taken by triggerManualProcessing, which always runs after
	// this cleanup and re-binds whatever the new body still references.
	deleteExtractedImagesWithResolver(
		ctx,
		s.newPathFileServiceResolver(ctx, kb, fileSvc),
		knowledgeResourceOwners(s.resourceCatalog, knowledge.ID),
		imageURLs,
	)

	namespace := types.NameSpace{KnowledgeBase: knowledge.KnowledgeBaseID, Knowledge: knowledge.ID}
	if err := s.graphEngine.DelGraph(ctx, []types.NameSpace{namespace}); err != nil {
		logger.GetLogger(ctx).WithField("error", err).Error("Failed to delete manual knowledge graph data")
		cleanupErr = errors.Join(cleanupErr, err)
	}

	if knowledge.StorageSize > 0 {
		tenantInfo.StorageUsed -= knowledge.StorageSize
		if tenantInfo.StorageUsed < 0 {
			tenantInfo.StorageUsed = 0
		}
		if err := s.tenantRepo.AdjustStorageUsed(ctx, tenantInfo.ID, -knowledge.StorageSize); err != nil {
			logger.GetLogger(ctx).WithField("error", err).Error("Failed to adjust storage usage during manual cleanup")
			cleanupErr = errors.Join(cleanupErr, err)
		}
		knowledge.StorageSize = 0
	}

	return cleanupErr
}

// ProcessKnowledgeListDelete handles Asynq knowledge list delete tasks
func (s *knowledgeService) ProcessKnowledgeListDelete(ctx context.Context, t *asynq.Task) error {
	var payload types.KnowledgeListDeletePayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		logger.Errorf(ctx, "Failed to unmarshal knowledge list delete payload: %v", err)
		return err
	}
	ctx = payload.Initiator.Apply(ctx)
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}
	taskID, _ := asynq.GetTaskID(ctx)
	ctx = withKBActivityTask(ctx, taskID, kbActivityTrigger(ctx))

	logger.Infof(ctx, "Processing knowledge list delete task for %d knowledge items", len(payload.KnowledgeIDs))

	if payload.TenantID == 0 {
		return fmt.Errorf("invalid delete task tenant: %w", asynq.SkipRetry)
	}
	ids, err := writeResourceIDs(payload.KnowledgeIDs)
	if err != nil {
		return fmt.Errorf("invalid delete task IDs: %w", asynq.SkipRetry)
	}
	if len(ids) == 0 {
		return nil
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)
	kbID := payload.KnowledgeBaseID
	if kbID == "" {
		// Pre-upgrade tasks were admitted by single-KB endpoints but omitted
		// the KB ID. Reconstruct only an unambiguous, same-tenant scope.
		rows, err := s.repo.GetKnowledgeBatch(ctx, payload.TenantID, ids)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, row := range rows {
			if row == nil || row.TenantID != payload.TenantID || row.KnowledgeBaseID == "" ||
				(kbID != "" && row.KnowledgeBaseID != kbID) {
				return fmt.Errorf("ambiguous legacy delete scope: %w", asynq.SkipRetry)
			}
			kbID = row.KnowledgeBaseID
		}
	}
	bindings := make(map[string]string, len(ids))
	for _, id := range ids {
		bindings[id] = kbID
	}
	ctx = withKnowledgeCleanup(ctx, payload.TenantID, bindings)
	// A failure here still settles the rows this attempt claimed (see
	// deleteKnowledgeList): the dead-letter callback never runs for a terminal
	// error, and the housekeeping sweep would only report it an hour later.
	if err := s.deleteKnowledgeList(ctx, ids); err != nil {
		var appErr *apperrors.AppError
		if errors.As(err, &appErr) && (appErr.HTTPCode == 403 || appErr.HTTPCode == 400 || appErr.HTTPCode == 409) {
			return fmt.Errorf("invalid delete task scope: %v: %w", err, asynq.SkipRetry)
		}
		return err
	}

	logger.Infof(ctx, "Successfully deleted %d knowledge items", len(payload.KnowledgeIDs))
	return nil
}
