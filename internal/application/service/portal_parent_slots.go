package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
)

// Keep canonical reads bounded even when every recalled passage has one parent.
// Driver admission remains 100 candidates per KB/mode; this is not a broader grant.
const portalCanonicalCandidateLimit = 500

func (s *PortalMCPKnowledge) finalizePortalParentSlots(
	ctx context.Context, targets map[string]*access.PortalKBTarget, ranked []PortalMCPHit, limit int,
) ([]PortalMCPHit, bool, error) {
	out := make([]PortalMCPHit, 0, limit)
	slots := make(map[[3]string]int)
	for i, candidate := range ranked {
		if i == portalCanonicalCandidateLimit {
			return out, true, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		hit, err := s.canonicalPortalHit(ctx, targets[candidate.KBID], candidate)
		if err != nil {
			return nil, false, err
		}
		key := searchutil.ParentSlotIdentity(hit.KBID, hit.DocumentID, hit.ChunkID, hit.ParentChunkID)
		if index, found := slots[key]; found {
			out[index].SubChunkIDs = append(out[index].SubChunkIDs, hit.ChunkID)
			continue
		}
		slots[key] = len(out)
		out = append(out, hit)
		if len(out) == limit {
			return out, false, nil
		}
	}
	return out, false, nil
}

// Parent IDs and locators come from the same live, independently authorized
// canonical read as the emitted text. Index hints cannot manufacture a group.
func (s *PortalMCPKnowledge) canonicalPortalHit(
	ctx context.Context, target *access.PortalKBTarget, ranked PortalMCPHit,
) (PortalMCPHit, error) {
	if target == nil {
		return PortalMCPHit{}, access.ErrForbidden
	}
	row, err := s.document(ctx, target, ranked.DocumentID)
	if err != nil {
		return PortalMCPHit{}, err
	}
	if !isSearchableKnowledge(row) {
		return PortalMCPHit{}, access.ErrForbidden
	}
	read, err := s.publishedDocumentContext(ctx, ranked.DocumentID)
	if err != nil {
		return PortalMCPHit{}, err
	}
	chunk, err := s.Chunks.GetChunkByID(read, ranked.TenantID, ranked.ChunkID)
	if err != nil {
		return PortalMCPHit{}, err
	}
	if chunk == nil || chunk.KnowledgeID != row.ID || chunk.KnowledgeBaseID != ranked.KBID ||
		chunk.TenantID != ranked.TenantID || chunk.DeletedAt.Valid || !chunk.IsEnabled ||
		chunk.ChunkType != types.ChunkTypeText ||
		portalContentDigest(chunk.Content, "") != portalContentDigest(ranked.Text, ranked.canonicalDigest) {
		return PortalMCPHit{}, access.ErrForbidden
	}
	text, err := access.SanitizePortalText(chunk.Content)
	if err != nil {
		return PortalMCPHit{}, err
	}
	canonical := *chunk
	canonical.Content = text
	hit := portalHit(target, row, &canonical)
	hit.RankScore = ranked.RankScore
	return hit, nil
}

// Locator display text follows the existing inert, link-free Personal policy.
// Never mutate the repository's evidence or share its bounding-box backing array.
func portalSourceLocators(source types.SourceLocators) types.SourceLocators {
	if source == nil {
		return nil
	}
	out := append(types.SourceLocators{}, source...)
	for i := range out {
		locator := &out[i]
		locator.BBox = append([]float64(nil), locator.BBox...)
		fields := []*string{
			&locator.Type, &locator.Mapping, &locator.SourceID,
			&locator.SourceHash, &locator.Sheet, &locator.Title, &locator.Quote,
		}
		for _, field := range fields {
			clean, err := access.SanitizePortalOutputText(*field)
			if err != nil || clean != *field {
				locator.Partial = true
			}
			*field = clean
		}
	}
	return out
}

func clonePortalHits(source []PortalMCPHit) []PortalMCPHit {
	out := append([]PortalMCPHit(nil), source...)
	for i := range out {
		out[i].SourceLocators = portalSourceLocators(source[i].SourceLocators)
		out[i].SubChunkIDs = append([]string(nil), source[i].SubChunkIDs...)
	}
	return out
}
