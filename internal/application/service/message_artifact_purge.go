package service

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

const artifactPurgePageSize = 200

// HasLiveArtifactReferences checks physical aliases as well as resource handles;
// a legacy row may still store the provider path behind a newly registered handle.
func (s *messageService) HasLiveArtifactReferences(ctx context.Context, urls ...string) (bool, error) {
	for _, url := range urls {
		live, err := s.messageRepo.CountLiveArtifactsByURL(ctx, url)
		if err != nil {
			return false, err
		}
		if live > 0 {
			return true, nil
		}
	}
	return false, nil
}

// PrepareDeletedEmbedArtifacts preserves tombstone URLs for retries. Releasing
// bindings is separate from deleting bytes: a fork with a live artifact row may
// retain the object without having its own catalog binding.
func (s *messageService) PrepareDeletedEmbedArtifacts(
	ctx context.Context, sessionID string, after types.ArtifactPurgeCursor,
) (*types.ArtifactPurgePage, error) {
	rows, err := s.messageRepo.ListDeletedEmbedArtifacts(
		ctx, types.MustTenantIDFromContext(ctx), sessionID, after, artifactPurgePageSize+1,
	)
	if err != nil {
		return nil, err
	}
	page := &types.ArtifactPurgePage{}
	if len(rows) > artifactPurgePageSize {
		rows = rows[:artifactPurgePageSize]
		last := rows[len(rows)-1]
		page.Next = &types.ArtifactPurgeCursor{MessageID: last.MessageID, Position: last.Position}
	}
	page.Scanned = len(rows)
	refs := make([]types.ArtifactRef, 0, len(rows))
	for _, row := range rows {
		refs = append(refs, types.ArtifactRef{MessageID: row.MessageID, Position: row.Position})
	}
	if _, err := s.messageRepo.SoftDeleteSessionArtifacts(ctx, sessionID, refs, time.Now()); err != nil {
		return nil, err
	}
	// Include already-tombstoned rows: a previous request may have failed after
	// marking them but before deleting the storage object.
	for _, ref := range artifactReclaimList(rows, refs) {
		live, err := s.messageRepo.CountLiveArtifactsByURL(ctx, ref.URL)
		if err != nil {
			return nil, err
		}
		page.Candidates = append(page.Candidates, types.ArtifactPurgeCandidate{
			ArtifactBlobRef: ref, CanDelete: live == 0,
		})
	}
	return page, nil
}
