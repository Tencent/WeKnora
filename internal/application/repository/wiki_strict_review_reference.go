package repository

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/wiki/tableguard"
)

type wikiStrictTableRejection struct {
	cause error
	ref   types.WikiStrictReviewReference
}

func (e *wikiStrictTableRejection) Error() string { return "strict Wiki table review required" }
func (e *wikiStrictTableRejection) Unwrap() error { return e.cause }

func strictWikiTableRejection(previous, proposed *types.WikiPage, cause error) error {
	if cause == nil {
		return nil
	}
	class := "changed"
	if errors.Is(cause, tableguard.ErrUnsupported) {
		class = "unsupported"
	}
	return &wikiStrictTableRejection{cause: cause, ref: types.WikiStrictReviewReference{
		TenantID: previous.TenantID, KnowledgeBaseID: previous.KnowledgeBaseID,
		ProtectedPageID: previous.ID, ProtectedSlug: previous.Slug, ProtectedVersion: previous.Version,
		ProtectedBodyETag: previous.BodyDependencyETag(), ProposedContentDigest: wikiDigest(proposed.Content),
		RefusalClass: class,
	}}
}

// Called only after the page and checkpoint transactions have returned. This
// copies the exact attached handle; it never selects a latest result or acquires
// a KB lock while holding a checkpoint/physical-call write lock.
func attachStrictWikiReviewReference(ctx context.Context, cause error) error {
	var rejection *wikiStrictTableRejection
	if !errors.As(cause, &rejection) {
		return cause
	}
	linked := *rejection
	linked.cause = cause // Preserve other joined/wrapped classifications too.
	session, ok := ctx.Value(wikiRecoverySessionKey{}).(*wikiRecoverySession)
	if !ok {
		return &linked
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	handle := session.handle
	if handle == nil || handle.input.TenantID != linked.ref.TenantID ||
		handle.input.KnowledgeBaseID != linked.ref.KnowledgeBaseID ||
		handle.input.PageSlug != linked.ref.ProtectedSlug {
		return &linked
	}
	linked.ref.CheckpointKey, linked.ref.ResultSHA256 = handle.key, handle.resultHash
	linked.ref.GenerationInputPageID = handle.input.PageID
	linked.ref.GenerationInputVersion = handle.input.PageRevision
	linked.ref.GenerationInputETag = handle.input.PageETag
	linked.ref.SourceSetFingerprint = handle.input.SourceSetFingerprint
	return &linked
}

// Joined parallel refusals must all remain represented. Metadata collection
// never grants publication or source access and does not settle any work.
func strictWikiReviewReferences(cause error) []types.WikiStrictReviewReference {
	refs := []types.WikiStrictReviewReference{}
	seen := map[string]bool{}
	var visit func(error)
	visit = func(err error) {
		if err == nil {
			return
		}
		if rejection, ok := err.(*wikiStrictTableRejection); ok {
			key := wikiDigest(rejection.ref)
			if !seen[key] {
				seen[key] = true
				refs = append(refs, rejection.ref)
			}
			return
		}
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			for _, child := range joined.Unwrap() {
				visit(child)
			}
		} else if wrapped, ok := err.(interface{ Unwrap() error }); ok {
			visit(wrapped.Unwrap())
		}
	}
	visit(cause)
	return refs
}
